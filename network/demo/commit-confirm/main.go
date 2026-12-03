package main

import (
	"context"
	"crypto/x509"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/hyperledger/fabric-gateway/pkg/client"
	"github.com/hyperledger/fabric-gateway/pkg/hash"
	"github.com/hyperledger/fabric-gateway/pkg/identity"
	"github.com/hyperledger/fabric-protos-go-apiv2/gateway"
	"github.com/hyperledger/fabric-protos-go-apiv2/msp"
	"github.com/hyperledger/fabric-protos-go-apiv2/peer"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
	"google.golang.org/protobuf/proto"
)

const (
	exitRejected             = 2
	exitAlreadyBootstrapped  = 10
	expectedBootstrapMessage = "chaincode response 500, conflict: ledger already bootstrapped"
)

type invocation struct {
	Function string   `json:"function"`
	Args     []string `json:"Args"`
}

type benchmarkResult struct {
	StartTimeUTC     string   `json:"start_time_utc"`
	TransactionID    string   `json:"transaction_id,omitempty"`
	SubmitTimeUTC    string   `json:"submit_time_utc,omitempty"`
	CommitTimeUTC    string   `json:"commit_time_utc,omitempty"`
	LatencyMS        *float64 `json:"latency_ms,omitempty"`
	BlockNumber      *uint64  `json:"block_number,omitempty"`
	ValidationCode   *int32   `json:"validation_code,omitempty"`
	ValidationStatus string   `json:"validation_status,omitempty"`
	Status           string   `json:"status"`
	Error            string   `json:"error,omitempty"`
}

type exitError struct {
	code int
	err  error
}

func (e *exitError) Error() string { return e.err.Error() }

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		var exitErr *exitError
		if errors.As(err, &exitErr) {
			os.Exit(exitErr.code)
		}
		os.Exit(1)
	}
}

func run() (runErr error) {
	callJSON := flag.String("call-json", "", "JSON call payload produced by the demo script")
	channel := flag.String("channel", "mychannel", "channel name")
	chaincode := flag.String("chaincode", "pledgerail", "chaincode name")
	statusTxID := flag.String("status-txid", "", "query commit status for an existing transaction without submitting anything")
	jsonResult := flag.Bool("json-result", false, "emit a machine-readable benchmark result record")
	flag.Parse()
	var result benchmarkResult
	if *jsonResult {
		result.StartTimeUTC = time.Now().UTC().Format(time.RFC3339Nano)
		defer func() {
			if runErr != nil {
				if result.Status == "" {
					result.Status = "FAILED"
				}
				result.Error = runErr.Error()
			}
			encoded, _ := json.Marshal(result)
			fmt.Printf("BENCH_RESULT_JSON=%s\n", encoded)
		}()
	}

	mspID := os.Getenv("CORE_PEER_LOCALMSPID")
	mspPath := os.Getenv("CORE_PEER_MSPCONFIGPATH")
	peerAddress := os.Getenv("CORE_PEER_ADDRESS")
	tlsRootPath := os.Getenv("CORE_PEER_TLS_ROOTCERT_FILE")
	peerName, expectedAddress, ok := litePeer(mspID)
	if !ok || peerAddress != expectedAddress {
		return fmt.Errorf("expected the configured %s Lite Peer at %s; got MSP=%q address=%q", mspID, expectedAddress, mspID, peerAddress)
	}

	id, sign, err := loadIdentity(mspID, mspPath)
	if err != nil {
		return err
	}
	conn, err := newGatewayConnection(peerAddress, peerName, tlsRootPath)
	if err != nil {
		return err
	}
	defer conn.Close()

	gw, err := client.Connect(id, client.WithSign(sign), client.WithClientConnection(conn),
		client.WithEndorseTimeout(30*time.Second), client.WithSubmitTimeout(10*time.Second),
		client.WithCommitStatusTimeout(60*time.Second))
	if err != nil {
		return fmt.Errorf("connect to %s Gateway: %w", peerAddress, err)
	}
	defer gw.Close()
	if *statusTxID != "" {
		return queryCommitStatus(conn, id, sign, mspID, *channel, *statusTxID)
	}

	var call invocation
	if err := json.Unmarshal([]byte(*callJSON), &call); err != nil {
		return fmt.Errorf("decode call payload: %w", err)
	}
	if call.Function == "" {
		return errors.New("call payload has no function")
	}

	contract := gw.GetNetwork(*channel).GetContract(*chaincode)
	proposal, err := contract.NewProposal(call.Function,
		client.WithArguments(call.Args...),
		client.WithEndorsingOrganizations("Org1MSP", "Org2MSP"),
	)
	if err != nil {
		return fmt.Errorf("create %s proposal: %w", call.Function, err)
	}
	txID := proposal.TransactionID()
	result.TransactionID = txID
	fmt.Printf("proposal txID=%s function=%s\n", txID, call.Function)

	endorseCtx, cancelEndorse := context.WithTimeout(context.Background(), 30*time.Second)
	tx, err := proposal.EndorseWithContext(endorseCtx)
	cancelEndorse()
	if err != nil {
		if hasExpectedBootstrapError(err) {
			result.Status = "ALREADY_BOOTSTRAPPED"
			fmt.Printf("EXPECTED_ALREADY_BOOTSTRAPPED txID=%s: %v\n", txID, err)
			return &exitError{code: exitAlreadyBootstrapped, err: errors.New("InitLedger already bootstrapped")}
		}
		if isChaincodeRejection(err) {
			result.Status = "ENDORSE_REJECTED"
			return &exitError{code: exitRejected, err: fmt.Errorf("chaincode rejected txID=%s before submission: %w", txID, err)}
		}
		result.Status = "ENDORSE_FAILED"
		return fmt.Errorf("endorse txID=%s: %w", txID, err)
	}
	fmt.Printf("endorsed txID=%s\n", tx.TransactionID())

	submitStartedAt := time.Now()
	result.SubmitTimeUTC = submitStartedAt.UTC().Format(time.RFC3339Nano)
	submitCtx, cancelSubmit := context.WithTimeout(context.Background(), 10*time.Second)
	commit, err := tx.SubmitWithContext(submitCtx)
	cancelSubmit()
	if err != nil {
		result.Status = "SUBMIT_FAILED"
		return fmt.Errorf("submit txID=%s: %w", txID, err)
	}
	fmt.Printf("submitted txID=%s; awaiting Gateway CommitStatus\n", txID)

	statusCtx, cancelStatus := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancelStatus()
	commitStatus, err := commit.StatusWithContext(statusCtx)
	if err != nil {
		result.Status = "COMMIT_STATUS_FAILED"
		return fmt.Errorf("CommitStatus txID=%s: %w", txID, err)
	}
	commitTime := time.Now()
	result.CommitTimeUTC = commitTime.UTC().Format(time.RFC3339Nano)
	latencyMS := float64(commitTime.Sub(submitStartedAt).Microseconds()) / 1000
	result.LatencyMS = &latencyMS
	blockNumber := commitStatus.BlockNumber
	result.BlockNumber = &blockNumber
	validationCode := int32(commitStatus.Code)
	result.ValidationCode = &validationCode
	result.ValidationStatus = commitStatus.Code.String()
	fmt.Printf("commit txID=%s block=%d validation=%s(%d)\n", txID, commitStatus.BlockNumber, commitStatus.Code, commitStatus.Code)
	if !commitStatus.Successful {
		result.Status = "INVALID"
		return fmt.Errorf("transaction %s committed invalid with validation code %s(%d)", txID, commitStatus.Code, commitStatus.Code)
	}
	result.Status = "VALID"
	fmt.Printf("timing submit=%s commit=%s submitToCommitMs=%.3f\n", result.SubmitTimeUTC, result.CommitTimeUTC, latencyMS)
	return nil
}

func queryCommitStatus(conn *grpc.ClientConn, id *identity.X509Identity, sign identity.Sign, mspID, channel, txID string) error {
	creator, err := proto.Marshal(&msp.SerializedIdentity{Mspid: mspID, IdBytes: id.Credentials()})
	if err != nil {
		return fmt.Errorf("serialize commit-status identity: %w", err)
	}
	request, err := proto.Marshal(&gateway.CommitStatusRequest{
		ChannelId: channel, TransactionId: txID, Identity: creator,
	})
	if err != nil {
		return fmt.Errorf("marshal commit-status request: %w", err)
	}
	digest := hash.SHA256(request)
	signature, err := sign(digest)
	if err != nil {
		return fmt.Errorf("sign commit-status request: %w", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	response, err := gateway.NewGatewayClient(conn).CommitStatus(ctx, &gateway.SignedCommitStatusRequest{
		Request: request, Signature: signature,
	})
	if err != nil {
		return fmt.Errorf("CommitStatus txID=%s: %w", txID, err)
	}
	fmt.Printf("commit txID=%s block=%d validation=%s(%d)\n", txID, response.GetBlockNumber(), response.GetResult(), response.GetResult())
	if response.GetResult() != peer.TxValidationCode_VALID {
		return fmt.Errorf("transaction %s is not VALID: %s(%d)", txID, response.GetResult(), response.GetResult())
	}
	return nil
}

func litePeer(mspID string) (peerName, address string, ok bool) {
	switch mspID {
	case "Org1MSP":
		return "peer0.org1.example.com", "localhost:7051", true
	case "Org2MSP":
		return "peer0.org2.example.com", "localhost:9051", true
	default:
		return "", "", false
	}
}

func loadIdentity(mspID, mspPath string) (*identity.X509Identity, identity.Sign, error) {
	certPEM, err := readFirstFile(filepath.Join(mspPath, "signcerts"))
	if err != nil {
		return nil, nil, fmt.Errorf("read %s signing certificate: %w", mspID, err)
	}
	cert, err := identity.CertificateFromPEM(certPEM)
	if err != nil {
		return nil, nil, fmt.Errorf("parse %s signing certificate: %w", mspID, err)
	}
	id, err := identity.NewX509Identity(mspID, cert)
	if err != nil {
		return nil, nil, fmt.Errorf("create %s identity: %w", mspID, err)
	}

	keyPEM, err := readFirstFile(filepath.Join(mspPath, "keystore"))
	if err != nil {
		return nil, nil, fmt.Errorf("read %s private key: %w", mspID, err)
	}
	privateKey, err := identity.PrivateKeyFromPEM(keyPEM)
	if err != nil {
		return nil, nil, fmt.Errorf("parse %s private key: %w", mspID, err)
	}
	sign, err := identity.NewPrivateKeySign(privateKey)
	if err != nil {
		return nil, nil, fmt.Errorf("create %s signer: %w", mspID, err)
	}
	return id, sign, nil
}

func readFirstFile(dir string) ([]byte, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	for _, entry := range entries {
		if !entry.IsDir() {
			return os.ReadFile(filepath.Join(dir, entry.Name()))
		}
	}
	return nil, fmt.Errorf("no files found in %s", dir)
}

func newGatewayConnection(address, peerName, tlsRootPath string) (*grpc.ClientConn, error) {
	rootPEM, err := os.ReadFile(tlsRootPath)
	if err != nil {
		return nil, fmt.Errorf("read TLS root certificate: %w", err)
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(rootPEM) {
		return nil, fmt.Errorf("TLS root certificate %s contains no certificates", tlsRootPath)
	}
	transport := credentials.NewClientTLSFromCert(roots, peerName)
	conn, err := grpc.NewClient(address, grpc.WithTransportCredentials(transport))
	if err != nil {
		return nil, fmt.Errorf("create Gateway connection to %s: %w", address, err)
	}
	return conn, nil
}

type detailError interface {
	Details() []*gateway.ErrorDetail
}

func errorDetails(err error) []*gateway.ErrorDetail {
	var details detailError
	if !errors.As(err, &details) {
		return nil
	}
	return details.Details()
}

func hasExpectedBootstrapError(err error) bool {
	for _, detail := range errorDetails(err) {
		if detail.GetMessage() == expectedBootstrapMessage {
			return true
		}
	}
	return false
}

func isChaincodeRejection(err error) bool {
	for _, detail := range errorDetails(err) {
		if strings.HasPrefix(detail.GetMessage(), "chaincode response 500, ") {
			return true
		}
	}
	return false
}
