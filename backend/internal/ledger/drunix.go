package ledger

// DrunixLedger runs PledgeRail on a real DRUNIX network.
//
// Every write is a PledgeRail chaincode transaction, endorsed by both organisations' Lite
// Peers through the Fabric Gateway and confirmed with Gateway CommitStatus (the path
// verified on DRUNIX; DeliverFiltered commit events do not arrive from Lite Peers). Only
// after the transaction is committed VALID is the same operation applied to Local, the
// application's read model, so pages stay fast while the chain stays authoritative:
//
//   - a chaincode rejection (limit exceeded, line in margin call, double pledge, ...) is
//     returned to the caller and never reaches Local;
//   - the valuation of a committed credit line (drawn, drawing power, LTV, margin state) is
//     copied from the chain into Local, so the numbers on screen are the ledger's numbers;
//   - every TxResult carries the real DRUNIX transaction ID, block number and validation code.
//
// Organisations: the chaincode identifies the caller by MSP ID, and the DRUNIX test network
// has two. Org1MSP holds the CUSTODIAN, PRICE_PUBLISHER and NETWORK_OPERATOR roles, Org2MSP
// LENDER and UPI_ISSUER (the same split as network/demo/priya-on-drunix.sh). Application
// organisations map onto them by type. Portability between two lenders therefore needs a
// third organisation on the channel and is refused with a clear message until there is one.

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/hyperledger/fabric-gateway/pkg/client"
	"github.com/hyperledger/fabric-gateway/pkg/hash"
	"github.com/hyperledger/fabric-gateway/pkg/identity"
	"github.com/hyperledger/fabric-protos-go-apiv2/common"
	"github.com/hyperledger/fabric-protos-go-apiv2/gateway"
	"github.com/hyperledger/fabric-protos-go-apiv2/msp"
	"github.com/hyperledger/fabric-protos-go-apiv2/peer"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/pledgerail/backend/internal/shared"
)

const (
	Org1MSP = "Org1MSP" // custodian, price publisher, network operator
	Org2MSP = "Org2MSP" // lender, UPI issuer
)

// FoundingOrgs is the InitLedger argument: the role split of the two-organisation network.
const FoundingOrgs = `[{"id":"Org1MSP","type":"CUSTODIAN,PRICE_PUBLISHER,NETWORK_OPERATOR"},{"id":"Org2MSP","type":"LENDER,UPI_ISSUER"}]`

type DrunixConfig struct {
	TestNetworkDir string // drunix-network/test-network: crypto material lives under organizations/
	Channel        string
	Chaincode      string
	Org1Peer       string // host:port of Org1's Lite Peer Gateway
	Org2Peer       string // host:port of Org2's Lite Peer Gateway
	Org1Committer  string // host:port of Org1's committing peer (holds the blocks; read-only use)
	Org2Committer  string // host:port of Org2's committing peer
	PublisherSeed  string // base64 32-byte ed25519 seed: the price publisher's signing key
}

type drunixOrg struct {
	msp, peer, endpoint string
	id                  *identity.X509Identity
	sign                identity.Sign
	conn                *grpc.ClientConn
	gw                  *client.Gateway
	contract            *client.Contract
	// The committing peer stores the blocks; Lite Peers do not, so chain height is read here,
	// with a direct (non-Gateway) query proposal, as `peer channel getinfo` does.
	cpName string
	cpConn *grpc.ClientConn
}

type DrunixLedger struct {
	Local *MockLedgerAdapter
	cfg   DrunixConfig
	org1  *drunixOrg
	org2  *drunixOrg
	price ed25519.PrivateKey
	Now   func() time.Time

	mu     sync.Mutex
	lastOK time.Time // last committed transaction, for the status endpoint
	lastMs float64
}

// NewDrunix connects to both organisations' Lite Peer Gateways. It does not contact the
// chaincode; call Bootstrap for that.
func NewDrunix(cfg DrunixConfig, local *MockLedgerAdapter) (*DrunixLedger, error) {
	if cfg.TestNetworkDir == "" || cfg.Channel == "" || cfg.Chaincode == "" {
		return nil, errors.New("drunix: DRUNIX_TEST_NETWORK, DRUNIX_CHANNEL and DRUNIX_CHAINCODE are required")
	}
	seed, err := base64.StdEncoding.DecodeString(cfg.PublisherSeed)
	if err != nil || len(seed) != ed25519.SeedSize {
		return nil, errors.New("drunix: DRUNIX_PUBLISHER_SEED must be 32 bytes, base64")
	}
	d := &DrunixLedger{Local: local, cfg: cfg, price: ed25519.NewKeyFromSeed(seed), Now: time.Now}
	if d.org1, err = d.connect(Org1MSP, "org1.example.com", cfg.Org1Peer, cfg.Org1Committer); err != nil {
		return nil, err
	}
	if d.org2, err = d.connect(Org2MSP, "org2.example.com", cfg.Org2Peer, cfg.Org2Committer); err != nil {
		d.org1.close()
		return nil, err
	}
	return d, nil
}

func (d *DrunixLedger) connect(mspID, domain, endpoint, committer string) (*drunixOrg, error) {
	base := filepath.Join(d.cfg.TestNetworkDir, "organizations", "peerOrganizations", domain)
	peerName := "peer0." + domain
	mspDir := filepath.Join(base, "users", "User1@"+domain, "msp")
	certPEM, err := firstFile(filepath.Join(mspDir, "signcerts"))
	if err != nil {
		return nil, fmt.Errorf("drunix %s: signing certificate: %w", mspID, err)
	}
	cert, err := identity.CertificateFromPEM(certPEM)
	if err != nil {
		return nil, fmt.Errorf("drunix %s: %w", mspID, err)
	}
	id, err := identity.NewX509Identity(mspID, cert)
	if err != nil {
		return nil, fmt.Errorf("drunix %s: %w", mspID, err)
	}
	keyPEM, err := firstFile(filepath.Join(mspDir, "keystore"))
	if err != nil {
		return nil, fmt.Errorf("drunix %s: private key: %w", mspID, err)
	}
	pk, err := identity.PrivateKeyFromPEM(keyPEM)
	if err != nil {
		return nil, fmt.Errorf("drunix %s: %w", mspID, err)
	}
	sign, err := identity.NewPrivateKeySign(pk)
	if err != nil {
		return nil, fmt.Errorf("drunix %s: %w", mspID, err)
	}
	rootPEM, err := os.ReadFile(filepath.Join(base, "peers", peerName, "tls", "ca.crt"))
	if err != nil {
		return nil, fmt.Errorf("drunix %s: TLS root: %w", mspID, err)
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(rootPEM) {
		return nil, fmt.Errorf("drunix %s: TLS root has no certificates", mspID)
	}
	conn, err := grpc.NewClient(endpoint, grpc.WithTransportCredentials(credentials.NewClientTLSFromCert(roots, peerName)))
	if err != nil {
		return nil, fmt.Errorf("drunix %s: gateway connection: %w", mspID, err)
	}
	gw, err := client.Connect(id, client.WithSign(sign), client.WithHash(hash.SHA256), client.WithClientConnection(conn),
		client.WithEvaluateTimeout(15*time.Second), client.WithEndorseTimeout(30*time.Second),
		client.WithSubmitTimeout(15*time.Second), client.WithCommitStatusTimeout(60*time.Second))
	if err != nil {
		conn.Close()
		return nil, fmt.Errorf("drunix %s: gateway: %w", mspID, err)
	}
	o := &drunixOrg{msp: mspID, peer: peerName, endpoint: endpoint, id: id, sign: sign, conn: conn, gw: gw,
		contract: gw.GetNetwork(d.cfg.Channel).GetContract(d.cfg.Chaincode)}
	if committer != "" {
		o.cpName = "peer1." + domain
		if cpConn, err := grpc.NewClient(committer, grpc.WithTransportCredentials(credentials.NewClientTLSFromCert(roots, o.cpName))); err == nil {
			o.cpConn = cpConn
		}
	}
	return o, nil
}

func (o *drunixOrg) close() {
	if o == nil {
		return
	}
	o.gw.Close()
	o.conn.Close()
	if o.cpConn != nil {
		o.cpConn.Close()
	}
}

func (d *DrunixLedger) Close() { d.org1.close(); d.org2.close() }

func firstFile(dir string) ([]byte, error) {
	es, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	for _, e := range es {
		if !e.IsDir() {
			return os.ReadFile(filepath.Join(dir, e.Name()))
		}
	}
	return nil, fmt.Errorf("no file in %s", dir)
}

// orgFor is the DRUNIX organisation that acts for an application organisation type.
func (d *DrunixLedger) orgFor(t shared.OrgType) *drunixOrg {
	if t == shared.OrgLender || t == shared.OrgUPIIssuer {
		return d.org2
	}
	return d.org1
}

// ---------------------------------------------------------------- transactions

// submit endorses fn on both organisations' peers, submits it to the orderer and waits for
// the commit. The TxResult always names the operation; on success it is COMMITTED with the
// block number. A chaincode rejection is mapped to the matching application error.
func (d *DrunixLedger) submit(ctx context.Context, o *drunixOrg, fn string, args ...string) ([]byte, TxResult, error) {
	t := TxResult{Operation: fn, Status: TxSubmitted, Timestamp: d.Now().UTC(), Network: "DRUNIX"}
	fail := func(e *shared.AppError) ([]byte, TxResult, error) {
		t.Status, t.Message = TxFailed, e.Message
		return nil, t, e
	}
	prop, err := o.contract.NewProposal(fn, client.WithArguments(args...), client.WithEndorsingOrganizations(Org1MSP, Org2MSP))
	if err != nil {
		return fail(unavailable(fn, err))
	}
	t.TxID = prop.TransactionID()
	tx, err := prop.Endorse()
	if err != nil {
		return fail(chainError(fn, err))
	}
	t.Status = TxEndorsed
	started := time.Now()
	commit, err := tx.Submit()
	if err != nil {
		return fail(unavailable(fn, err))
	}
	st, err := commit.StatusWithContext(ctx)
	if err != nil {
		return fail(unavailable(fn, err))
	}
	t.BlockNumber, t.ValidationCode = st.BlockNumber, st.Code.String()
	if !st.Successful {
		if st.Code == peer.TxValidationCode_MVCC_READ_CONFLICT || st.Code == peer.TxValidationCode_PHANTOM_READ_CONFLICT {
			return fail(shared.Conflict(fn + ": a concurrent transaction changed the same ledger record; please retry"))
		}
		return fail(shared.Err(502, "LEDGER_INVALID", fmt.Sprintf("%s committed in block %d as %s", fn, st.BlockNumber, st.Code)))
	}
	// CommitStatus answered for the submitting organisation's committing peer only. The next
	// transaction is endorsed by BOTH organisations, so wait until the other organisation's
	// committing peer has this block too; otherwise its endorsement reads the old state (seen
	// as "not found" for a pledge created one transaction earlier).
	other := d.org1
	if o == d.org1 {
		other = d.org2
	}
	if _, err := d.commitStatus(ctx, other, t.TxID, 30*time.Second); err != nil {
		slog.Warn("drunix: committed, but the other organisation's peer has not confirmed it", "op", fn, "tx", t.TxID, "err", err)
	}
	t.Status, t.Timestamp = TxCommitted, d.Now().UTC()
	d.mu.Lock()
	d.lastOK, d.lastMs = t.Timestamp, float64(time.Since(started).Microseconds())/1000
	d.mu.Unlock()
	return tx.Result(), t, nil
}

func (d *DrunixLedger) evaluate(ctx context.Context, o *drunixOrg, fn string, args ...string) ([]byte, error) {
	b, err := o.contract.EvaluateWithContext(ctx, fn, client.WithArguments(args...))
	if err != nil {
		return nil, chainError(fn, err)
	}
	return b, nil
}

func unavailable(fn string, err error) *shared.AppError {
	slog.Error("drunix", "op", fn, "err", err)
	return shared.Err(503, "LEDGER_UNAVAILABLE", "DRUNIX ledger unavailable ("+fn+"): "+err.Error())
}

// chainError maps a Gateway error. The chaincode's own errors arrive as
// "chaincode response 500, <kind>: <message>" in the error details.
func chainError(fn string, err error) *shared.AppError {
	type detailed interface{ Details() []*gateway.ErrorDetail }
	var de detailed
	if errors.As(err, &de) {
		for _, det := range de.Details() {
			msg, ok := strings.CutPrefix(det.GetMessage(), "chaincode response 500, ")
			if !ok {
				continue
			}
			switch {
			case strings.HasPrefix(msg, "unauthorized"):
				return shared.Forbidden("DRUNIX chaincode refused " + fn + ": " + msg)
			case strings.HasPrefix(msg, "not found"):
				return shared.NotFound("DRUNIX chaincode: " + msg)
			case strings.HasPrefix(msg, "conflict"):
				return shared.Conflict("DRUNIX chaincode rejected " + fn + ": " + msg)
			default:
				return shared.Unprocessable("DRUNIX chaincode rejected " + fn + ": " + msg)
			}
		}
	}
	return unavailable(fn, err)
}

// write commits fn on the chain, then applies the same operation to the read model. A read
// model that disagrees with a committed transaction is logged: the chain has already decided.
func (d *DrunixLedger) write(ctx context.Context, o *drunixOrg, fn string, args []string, local func() error) ([]byte, TxResult, error) {
	res, t, err := d.submit(ctx, o, fn, args...)
	if err != nil {
		return nil, t, err
	}
	if lerr := local(); lerr != nil {
		slog.Warn("drunix: read model refused a committed transaction", "op", fn, "tx", t.TxID, "err", lerr)
	}
	return res, t, nil
}

func js(v any) string { b, _ := json.Marshal(v); return string(b) }

// ---------------------------------------------------------------- chaincode records
// Field names match chaincode/models (no JSON tags there, so Go's default names).

type ccHolding struct {
	PositionID, BorrowerID, AssetID, CustodianOrg string
	TotalUnits, ReservedUnits                     int64
}

type ccPledge struct {
	ID, PositionID, BorrowerID, AssetID, CustodianOrg, LenderOrg string
	Units                                                        int64
	Priority                                                     int
	Status, ConsentHash, LineID                                  string
}

type ccLine struct {
	ID, BorrowerID, LenderOrg string
	PledgeIDs                 []string
	Sanctioned, Drawn         int64
	DrawingPower, Available   int64
	TotalMV                   int64
	LTVBps                    int
	Margin, Status            string
	CureDeadline              time.Time
	Drawdowns                 map[string]int64
}

type ccPrice struct {
	AssetID   string
	Price     int64
	Source    string
	Timestamp time.Time
	Sequence  int64
	Signature []byte
}

type ccParams struct {
	AssetID               string
	HaircutBps, RegCapBps int
}

type ccLiq struct {
	ID, LineID, PledgeID  string
	Units, Estimated      int64
	LenderOK, CustodianOK bool
	Status                string
	Proceeds              int64
}

type ccTransfer struct {
	ID, SourceLineID, DestLenderOrg string
	DestSanctioned                  int64
	Approvals                       map[string]bool
	Status                          string
}

// applyChainLine copies the chain's valuation of a line onto the read model's record (which
// keeps the application's organisation IDs) and stores it in Local.
func (d *DrunixLedger) applyChainLine(res []byte, rec CreditLineRecord) CreditLineRecord {
	var c ccLine
	if len(res) == 0 || json.Unmarshal(res, &c) != nil || c.ID == "" {
		return rec
	}
	if rec.ID == "" {
		rec.ID = c.ID
	}
	rec.PledgeIDs = c.PledgeIDs
	rec.Sanctioned, rec.Drawn, rec.DrawingPower, rec.Available = c.Sanctioned, c.Drawn, c.DrawingPower, c.Available
	rec.TotalMV, rec.LTVBps = c.TotalMV, c.LTVBps
	rec.Margin, rec.Status = shared.MarginState(c.Margin), shared.LineStatus(c.Status)
	rec.CureDeadline = nil
	if !c.CureDeadline.IsZero() {
		cd := c.CureDeadline.UTC()
		rec.CureDeadline = &cd
	}
	if c.Drawdowns != nil {
		rec.Drawdowns = c.Drawdowns
	}
	d.Local.SyncLine(rec)
	return rec
}

// syncLine reads a line from the chain and copies its valuation into Local.
func (d *DrunixLedger) syncLine(ctx context.Context, id string) CreditLineRecord {
	rec, _ := d.Local.GetCreditLine(ctx, id)
	res, err := d.evaluate(ctx, d.org2, "GetCreditLine", id)
	if err != nil {
		slog.Warn("drunix: could not read line back", "line", id, "err", err)
		return rec
	}
	return d.applyChainLine(res, rec)
}

// ---------------------------------------------------------------- Ledger: pledges

func (d *DrunixLedger) AttestHolding(ctx context.Context, c Caller, h Holding) (TxResult, error) {
	arg := js(ccHolding{PositionID: h.PositionID, BorrowerID: h.BorrowerID, AssetID: h.AssetID, CustodianOrg: Org1MSP, TotalUnits: h.TotalUnits})
	_, t, err := d.write(ctx, d.org1, "AttestHolding", []string{arg}, func() error { _, e := d.Local.AttestHolding(ctx, c, h); return e })
	return t, err
}

func (d *DrunixLedger) CreatePledge(ctx context.Context, c Caller, p PledgeRecord) (TxResult, error) {
	arg := js(ccPledge{ID: p.ID, PositionID: p.PositionID, BorrowerID: p.BorrowerID, LenderOrg: Org2MSP, Units: p.Units, Priority: p.Priority, ConsentHash: p.ConsentHash})
	_, t, err := d.write(ctx, d.org1, "CreatePledge", []string{arg}, func() error { _, e := d.Local.CreatePledge(ctx, c, p); return e })
	return t, err
}

func (d *DrunixLedger) ApprovePledge(ctx context.Context, c Caller, id string) (TxResult, error) {
	_, t, err := d.write(ctx, d.org1, "ApprovePledge", []string{id}, func() error { _, e := d.Local.ApprovePledge(ctx, c, id); return e })
	return t, err
}

func (d *DrunixLedger) ReleasePledge(ctx context.Context, c Caller, id string) (TxResult, error) {
	_, t, err := d.write(ctx, d.org1, "ReleasePledge", []string{id}, func() error { _, e := d.Local.ReleasePledge(ctx, c, id); return e })
	return t, err
}

func (d *DrunixLedger) CheckAvailableUnits(ctx context.Context, positionID string) (int64, error) {
	return d.Local.CheckAvailableUnits(ctx, positionID)
}

// ---------------------------------------------------------------- Ledger: credit lines

// lineWrite commits a chaincode function that returns the updated line, applies op to the
// read model, then overwrites the read model's valuation with the chain's.
func (d *DrunixLedger) lineWrite(ctx context.Context, o *drunixOrg, fn string, args []string, op func() (CreditLineRecord, error)) (CreditLineRecord, TxResult, error) {
	var rec CreditLineRecord
	res, t, err := d.write(ctx, o, fn, args, func() error { var e error; rec, e = op(); return e })
	if err != nil {
		return CreditLineRecord{}, t, err
	}
	if rec.ID == "" && len(args) > 0 {
		rec, _ = d.Local.GetCreditLine(ctx, args[0])
	}
	return d.applyChainLine(res, rec), t, nil
}

func (d *DrunixLedger) CreateCreditLine(ctx context.Context, c Caller, l CreditLineRecord) (CreditLineRecord, TxResult, error) {
	arg := js(ccLine{ID: l.ID, BorrowerID: l.BorrowerID, LenderOrg: Org2MSP, PledgeIDs: l.PledgeIDs, Sanctioned: l.Sanctioned})
	var rec CreditLineRecord
	_, t, err := d.write(ctx, d.org2, "CreateCreditLine", []string{arg}, func() error {
		var e error
		rec, _, e = d.Local.CreateCreditLine(ctx, c, l)
		return e
	})
	if err != nil {
		return CreditLineRecord{}, t, err
	}
	if rec.ID == "" {
		rec = l
	}
	if synced := d.syncLine(ctx, l.ID); synced.ID != "" {
		rec = synced
	}
	return rec, t, nil
}

func (d *DrunixLedger) ActivateCreditLine(ctx context.Context, c Caller, id string) (CreditLineRecord, TxResult, error) {
	return d.lineWrite(ctx, d.org2, "ActivateCreditLine", []string{id}, func() (CreditLineRecord, error) {
		r, _, e := d.Local.ActivateCreditLine(ctx, c, id)
		return r, e
	})
}

func (d *DrunixLedger) RecordDrawdown(ctx context.Context, c Caller, id, key string, amount int64) (CreditLineRecord, TxResult, error) {
	return d.lineWrite(ctx, d.org2, "RecordDrawdown", []string{id, key, strconv.FormatInt(amount, 10)}, func() (CreditLineRecord, error) {
		r, _, e := d.Local.RecordDrawdown(ctx, c, id, key, amount)
		return r, e
	})
}

func (d *DrunixLedger) RecordRepayment(ctx context.Context, c Caller, id string, amount int64) (CreditLineRecord, TxResult, error) {
	return d.lineWrite(ctx, d.org1, "RecordRepayment", []string{id, strconv.FormatInt(amount, 10)}, func() (CreditLineRecord, error) {
		r, _, e := d.Local.RecordRepayment(ctx, c, id, amount)
		return r, e
	})
}

func (d *DrunixLedger) FreezeCreditLine(ctx context.Context, c Caller, id string) (CreditLineRecord, TxResult, error) {
	return d.lineWrite(ctx, d.org2, "FreezeCreditLine", []string{id}, func() (CreditLineRecord, error) {
		r, _, e := d.Local.FreezeCreditLine(ctx, c, id)
		return r, e
	})
}

func (d *DrunixLedger) LinkPledge(ctx context.Context, c Caller, lineID, pledgeID string) (CreditLineRecord, TxResult, error) {
	return d.lineWrite(ctx, d.org1, "LinkPledge", []string{lineID, pledgeID}, func() (CreditLineRecord, error) {
		r, _, e := d.Local.LinkPledge(ctx, c, lineID, pledgeID)
		return r, e
	})
}

// ---------------------------------------------------------------- Ledger: prices

// CanonicalPrice is the byte string the chaincode verifies (chaincode/contracts/priceoracle).
func CanonicalPrice(p ccPrice) []byte {
	return []byte(fmt.Sprintf("%s|%d|%s|%d|%s", p.AssetID, p.Price, p.Timestamp.UTC().Format(time.RFC3339Nano), p.Sequence, p.Source))
}

func (d *DrunixLedger) PublisherPublicKey() string {
	return base64.StdEncoding.EncodeToString(d.price.Public().(ed25519.PublicKey))
}

// SubmitPrice re-signs the attestation with the publisher's ed25519 key, in the form the
// chaincode verifies, with Org1MSP (the publisher organisation) as its source.
func (d *DrunixLedger) SubmitPrice(ctx context.Context, c Caller, p shared.PriceAttestation) (TxResult, error) {
	cp := ccPrice{AssetID: p.AssetID, Price: p.Price, Source: Org1MSP, Timestamp: p.Timestamp.UTC(), Sequence: p.Sequence}
	cp.Signature = ed25519.Sign(d.price, CanonicalPrice(cp))
	_, t, err := d.write(ctx, d.org1, "SubmitPrice", []string{js(cp)}, func() error { _, e := d.Local.SubmitPrice(ctx, c, p); return e })
	return t, err
}

func (d *DrunixLedger) SetAssetParams(ctx context.Context, c Caller, p AssetParams) (TxResult, error) {
	arg := js(ccParams{AssetID: p.AssetID, HaircutBps: p.HaircutBps, RegCapBps: p.RegCapBps})
	_, t, err := d.write(ctx, d.org1, "SetAssetParams", []string{arg}, func() error { _, e := d.Local.SetAssetParams(ctx, c, p); return e })
	return t, err
}

func (d *DrunixLedger) GetLatestPrice(ctx context.Context, assetID string) (shared.PriceAttestation, error) {
	return d.Local.GetLatestPrice(ctx, assetID)
}

func (d *DrunixLedger) GetPriceHistory(ctx context.Context, assetID string, limit int) ([]shared.PriceAttestation, error) {
	return d.Local.GetPriceHistory(ctx, assetID, limit)
}

// ---------------------------------------------------------------- Ledger: margin

// revalue wraps a chaincode function returning the revalued line into a RevalueResult whose
// line is the chain's and whose previous values come from the read model.
func (d *DrunixLedger) revalue(ctx context.Context, fn string, args []string, local func() (RevalueResult, error)) (RevalueResult, error) {
	prev, _ := d.Local.GetCreditLine(ctx, args[0])
	var r RevalueResult
	res, t, err := d.write(ctx, d.org1, fn, args, func() error { var e error; r, e = local(); return e })
	if err != nil {
		return RevalueResult{Tx: t}, err
	}
	if r.Line.ID == "" {
		r.Line = prev
	}
	r.PreviousLTV, r.PreviousDP, r.PreviousState = prev.LTVBps, prev.DrawingPower, prev.Margin
	r.Line, r.Tx = d.applyChainLine(res, r.Line), t
	return r, nil
}

func (d *DrunixLedger) RevalueCreditLine(ctx context.Context, c Caller, id string, rp shared.RiskParams, trigger time.Time) (RevalueResult, error) {
	return d.revalue(ctx, "RevalueCreditLine", []string{id}, func() (RevalueResult, error) {
		return d.Local.RevalueCreditLine(ctx, c, id, rp, trigger)
	})
}

// ---------------------------------------------------------------- Ledger: liquidation

func (d *DrunixLedger) InitiateLiquidation(ctx context.Context, c Caller, l LiquidationRecord) (TxResult, error) {
	arg := js(ccLiq{ID: l.ID, LineID: l.LineID, PledgeID: l.PledgeID, Units: l.Units, Estimated: l.EstimatedValue})
	_, t, err := d.write(ctx, d.orgFor(c.OrgType), "InitiateLiquidation", []string{arg}, func() error { _, e := d.Local.InitiateLiquidation(ctx, c, l); return e })
	return t, err
}

func (d *DrunixLedger) ApproveLiquidation(ctx context.Context, c Caller, id string) (LiquidationRecord, TxResult, error) {
	var rec LiquidationRecord
	res, t, err := d.write(ctx, d.orgFor(c.OrgType), "ApproveLiquidation", []string{id}, func() error {
		var e error
		rec, _, e = d.Local.ApproveLiquidation(ctx, c, id)
		return e
	})
	if err != nil {
		return LiquidationRecord{}, t, err
	}
	var q ccLiq
	if json.Unmarshal(res, &q) == nil && q.ID != "" {
		rec.ID, rec.LenderOK, rec.CustodianOK, rec.Status = q.ID, q.LenderOK, q.CustodianOK, q.Status
		d.Local.SyncLiquidation(rec)
	}
	return rec, t, nil
}

func (d *DrunixLedger) RecordInstruction(ctx context.Context, c Caller, id string) (TxResult, error) {
	_, t, err := d.write(ctx, d.org2, "RecordInstruction", []string{id}, func() error { _, e := d.Local.RecordInstruction(ctx, c, id); return e })
	return t, err
}

func (d *DrunixLedger) ConfirmCustodianExecution(ctx context.Context, c Caller, id string, proceeds int64) (TxResult, error) {
	_, t, err := d.write(ctx, d.org1, "ConfirmCustodianExecution", []string{id, strconv.FormatInt(proceeds, 10)}, func() error {
		_, e := d.Local.ConfirmCustodianExecution(ctx, c, id, proceeds)
		return e
	})
	return t, err
}

func (d *DrunixLedger) ApplyLiquidationProceeds(ctx context.Context, c Caller, id string, rp shared.RiskParams, trigger time.Time) (RevalueResult, error) {
	lineID := d.Local.LiquidationLine(id)
	prev, _ := d.Local.GetCreditLine(ctx, lineID)
	var r RevalueResult
	res, t, err := d.write(ctx, d.org1, "ApplyLiquidationProceeds", []string{id}, func() error {
		var e error
		r, e = d.Local.ApplyLiquidationProceeds(ctx, c, id, rp, trigger)
		return e
	})
	if err != nil {
		return RevalueResult{Tx: t}, err
	}
	if r.Line.ID == "" {
		r.Line = prev
	}
	r.PreviousLTV, r.PreviousDP, r.PreviousState = prev.LTVBps, prev.DrawingPower, prev.Margin
	r.Line, r.Tx = d.applyChainLine(res, r.Line), t
	return r, nil
}

// ---------------------------------------------------------------- Ledger: portability

var errOneLender = shared.Conflict("portability moves a loan between two lender organisations, and this DRUNIX network has one lender organisation (Org2MSP); add a third organisation to the channel to enable it")

func (d *DrunixLedger) InitiateTransfer(ctx context.Context, c Caller, tr TransferRecord) (TxResult, error) {
	// Every lender maps to Org2MSP, so the chaincode would see a transfer to the same lender.
	return TxResult{Operation: "InitiateTransfer", Status: TxFailed, Message: errOneLender.Message, Network: "DRUNIX"}, errOneLender
}

func (d *DrunixLedger) ApproveTransfer(ctx context.Context, c Caller, id string) (TransferRecord, TxResult, error) {
	var rec TransferRecord
	res, t, err := d.write(ctx, d.orgFor(c.OrgType), "ApproveTransfer", []string{id}, func() error {
		var e error
		rec, _, e = d.Local.ApproveTransfer(ctx, c, id)
		return e
	})
	if err == nil {
		var tr ccTransfer
		if json.Unmarshal(res, &tr) == nil && tr.ID != "" {
			rec.Status = tr.Status
		}
	}
	return rec, t, err
}

func (d *DrunixLedger) CompleteTransfer(ctx context.Context, c Caller, id, newLineID string) (CreditLineRecord, TxResult, error) {
	return d.lineWrite(ctx, d.org1, "CompleteTransfer", []string{id, newLineID}, func() (CreditLineRecord, error) {
		r, _, e := d.Local.CompleteTransfer(ctx, c, id, newLineID)
		return r, e
	})
}

func (d *DrunixLedger) CancelTransfer(ctx context.Context, c Caller, id string) (TxResult, error) {
	_, t, err := d.write(ctx, d.orgFor(c.OrgType), "CancelTransfer", []string{id}, func() error { _, e := d.Local.CancelTransfer(ctx, c, id); return e })
	return t, err
}

// ---------------------------------------------------------------- Ledger: queries (read model)

func (d *DrunixLedger) GetPledge(ctx context.Context, id string) (PledgeRecord, error) {
	return d.Local.GetPledge(ctx, id)
}

func (d *DrunixLedger) GetCreditLine(ctx context.Context, id string) (CreditLineRecord, error) {
	return d.Local.GetCreditLine(ctx, id)
}

// ---------------------------------------------------------------- bootstrap and proofs

// Bootstrap registers the two founding organisations (once per chaincode) and the price
// publisher's ed25519 key. Safe to call on every start.
func (d *DrunixLedger) Bootstrap(ctx context.Context) error {
	if _, _, err := d.submit(ctx, d.org1, "InitLedger", FoundingOrgs); err != nil {
		var ae *shared.AppError
		if !errors.As(err, &ae) || !strings.Contains(ae.Message, "already bootstrapped") {
			return fmt.Errorf("InitLedger: %w", err)
		}
	}
	if _, t, err := d.submit(ctx, d.org1, "RegisterPublisher", Org1MSP, d.PublisherPublicKey()); err != nil {
		return fmt.Errorf("RegisterPublisher: %w", err)
	} else {
		slog.Info("drunix: publisher key registered", "tx", t.TxID, "block", t.BlockNumber)
	}
	return nil
}

// ChainStatus describes the network for the status page.
type ChainStatus struct {
	Network        string          `json:"network"`
	Channel        string          `json:"channel"`
	Chaincode      string          `json:"chaincode"`
	BlockHeight    uint64          `json:"block_height"`
	Peers          []PeerStatus    `json:"peers"`
	Ledger         json.RawMessage `json:"ledger,omitempty"`
	LastCommitAt   *time.Time      `json:"last_commit_at,omitempty"`
	LastCommitMs   float64         `json:"last_commit_ms,omitempty"`
	Error          string          `json:"error,omitempty"`
	PublisherKey   string          `json:"publisher_key"`
	EndorsingOrgs  []string        `json:"endorsing_orgs"`
	CommitTracking string          `json:"commit_tracking"`
}

type PeerStatus struct {
	MSP         string `json:"msp"`
	Peer        string `json:"peer"`
	Committer   string `json:"committing_peer,omitempty"`
	Role        string `json:"role"`
	BlockHeight uint64 `json:"block_height"`
	OK          bool   `json:"ok"`
	Error       string `json:"error,omitempty"`
}

// height is the chain height on the organisation's committing peer (Lite Peers keep no blocks
// and report 1). It sends qscc GetChainInfo as a signed proposal straight to that peer's
// endorser service, which is what `peer channel getinfo` does.
func (d *DrunixLedger) height(ctx context.Context, o *drunixOrg) (uint64, error) {
	if o.cpConn == nil {
		return 0, errors.New("no committing-peer connection configured")
	}
	creator, err := proto.Marshal(&msp.SerializedIdentity{Mspid: o.msp, IdBytes: o.id.Credentials()})
	if err != nil {
		return 0, err
	}
	nonce := make([]byte, 24)
	if _, err := rand.Read(nonce); err != nil {
		return 0, err
	}
	txID := sha256.Sum256(append(append([]byte{}, nonce...), creator...))
	ccID := &peer.ChaincodeID{Name: "qscc"}
	ext, _ := proto.Marshal(&peer.ChaincodeHeaderExtension{ChaincodeId: ccID})
	chdr, _ := proto.Marshal(&common.ChannelHeader{Type: int32(common.HeaderType_ENDORSER_TRANSACTION), TxId: hex.EncodeToString(txID[:]),
		Timestamp: timestamppb.Now(), Extension: ext})
	shdr, _ := proto.Marshal(&common.SignatureHeader{Creator: creator, Nonce: nonce})
	hdr, _ := proto.Marshal(&common.Header{ChannelHeader: chdr, SignatureHeader: shdr})
	cis, _ := proto.Marshal(&peer.ChaincodeInvocationSpec{ChaincodeSpec: &peer.ChaincodeSpec{Type: peer.ChaincodeSpec_GOLANG, ChaincodeId: ccID,
		Input: &peer.ChaincodeInput{Args: [][]byte{[]byte("GetChainInfo"), []byte(d.cfg.Channel)}}}})
	payload, _ := proto.Marshal(&peer.ChaincodeProposalPayload{Input: cis})
	prop, err := proto.Marshal(&peer.Proposal{Header: hdr, Payload: payload})
	if err != nil {
		return 0, err
	}
	sig, err := o.sign(hash.SHA256(prop))
	if err != nil {
		return 0, err
	}
	resp, err := peer.NewEndorserClient(o.cpConn).ProcessProposal(ctx, &peer.SignedProposal{ProposalBytes: prop, Signature: sig})
	if err != nil {
		return 0, err
	}
	if resp.GetResponse().GetStatus() != 200 {
		return 0, fmt.Errorf("GetChainInfo: %s", resp.GetResponse().GetMessage())
	}
	var info common.BlockchainInfo
	if err := proto.Unmarshal(resp.GetResponse().GetPayload(), &info); err != nil {
		return 0, err
	}
	return info.GetHeight(), nil
}

func (d *DrunixLedger) Status(ctx context.Context) ChainStatus {
	s := ChainStatus{Network: "DRUNIX", Channel: d.cfg.Channel, Chaincode: d.cfg.Chaincode, PublisherKey: d.PublisherPublicKey(),
		EndorsingOrgs: []string{Org1MSP, Org2MSP}, CommitTracking: "Gateway CommitStatus"}
	for _, o := range []*drunixOrg{d.org1, d.org2} {
		ps := PeerStatus{MSP: o.msp, Peer: o.peer + " (Lite Peer)", Committer: o.cpName, Role: "custodian, price publisher, network operator"}
		if o == d.org2 {
			ps.Role = "lender, UPI issuer"
		}
		cctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		h, err := d.height(cctx, o)
		cancel()
		ps.BlockHeight, ps.OK = h, err == nil
		if err != nil {
			ps.Error = err.Error()
		}
		if h > s.BlockHeight {
			s.BlockHeight = h
		}
		s.Peers = append(s.Peers, ps)
	}
	cctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if b, err := d.evaluate(cctx, d.org1, "GetLedgerInfo"); err == nil {
		s.Ledger = b
	} else {
		s.Error = err.Error()
	}
	d.mu.Lock()
	if !d.lastOK.IsZero() {
		at := d.lastOK
		s.LastCommitAt, s.LastCommitMs = &at, d.lastMs
	}
	d.mu.Unlock()
	return s
}

// TxProof is what the peers say about a transaction ID right now.
type TxProof struct {
	TxID           string `json:"tx_id"`
	Channel        string `json:"channel"`
	BlockNumber    uint64 `json:"block_number"`
	ValidationCode string `json:"validation_code"`
	Valid          bool   `json:"valid"`
	CheckedOn      string `json:"checked_on"`
}

// commitStatus asks an organisation's Lite Peer Gateway (which forwards to that
// organisation's committing peer) for a transaction's commit status. The call waits until
// the transaction is committed there, or until timeout.
func (d *DrunixLedger) commitStatus(ctx context.Context, o *drunixOrg, txID string, timeout time.Duration) (*gateway.CommitStatusResponse, error) {
	creator, err := proto.Marshal(&msp.SerializedIdentity{Mspid: o.msp, IdBytes: o.id.Credentials()})
	if err != nil {
		return nil, err
	}
	req, err := proto.Marshal(&gateway.CommitStatusRequest{ChannelId: d.cfg.Channel, TransactionId: txID, Identity: creator})
	if err != nil {
		return nil, err
	}
	sig, err := o.sign(hash.SHA256(req))
	if err != nil {
		return nil, err
	}
	cctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	return gateway.NewGatewayClient(o.conn).CommitStatus(cctx, &gateway.SignedCommitStatusRequest{Request: req, Signature: sig})
}

// TxStatus asks Org1's Lite Peer Gateway for the commit status of a transaction.
func (d *DrunixLedger) TxStatus(ctx context.Context, txID string) (TxProof, error) {
	if len(txID) != 64 || strings.Trim(txID, "0123456789abcdef") != "" {
		return TxProof{}, shared.BadRequest("a DRUNIX transaction ID is 64 hex characters")
	}
	resp, err := d.commitStatus(ctx, d.org1, txID, 5*time.Second)
	if err != nil {
		return TxProof{}, shared.NotFound("DRUNIX has no committed transaction " + txID)
	}
	return TxProof{TxID: txID, Channel: d.cfg.Channel, BlockNumber: resp.GetBlockNumber(), ValidationCode: resp.GetResult().String(),
		Valid: resp.GetResult() == peer.TxValidationCode_VALID, CheckedOn: d.org1.peer}, nil
}

// ChainCreditLine reads a credit line straight from the chaincode (as the lender
// organisation, a member of the private loan collection), valued at the current prices.
func (d *DrunixLedger) ChainCreditLine(ctx context.Context, id string) (json.RawMessage, error) {
	return d.evaluate(ctx, d.org2, "GetCreditLine", id)
}
