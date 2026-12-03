// Command chaincode runs the PledgeRail contracts on a DRUNIX (Hyperledger Fabric 2.5
// compatible) peer. Every transaction function decodes its JSON arguments, calls the
// matching contract from contracts/, and encodes the result as JSON.
//
// The caller's organisation is its MSP ID (for example "Org1MSP"); register MSP IDs
// with InitLedger before anything else.
//
// Deploy from the DRUNIX test network directory:
//
//	./network.sh deployCC -ccn pledgerail -ccp <path to this folder> -ccl go
package main

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"log"

	"github.com/hyperledger/fabric-contract-api-go/contractapi"

	"github.com/pledgerail/chaincode/access"
	"github.com/pledgerail/chaincode/contracts/creditline"
	"github.com/pledgerail/chaincode/contracts/liquidation"
	"github.com/pledgerail/chaincode/contracts/margin"
	"github.com/pledgerail/chaincode/contracts/pledge"
	"github.com/pledgerail/chaincode/contracts/portability"
	"github.com/pledgerail/chaincode/contracts/priceoracle"
	"github.com/pledgerail/chaincode/models"
)

// PledgeRail exposes every contract as one Fabric contract, so clients call
// functions by plain name ("RecordDrawdown", not "creditline:RecordDrawdown").
type PledgeRail struct {
	contractapi.Contract
}

type ctxI = contractapi.TransactionContextInterface

func st(ctx ctxI) access.Stub { return fabricStub{ctx} }

func decode[T any](js string) (T, error) {
	var v T
	if err := json.Unmarshal([]byte(js), &v); err != nil {
		return v, fmt.Errorf("%w: bad JSON argument: %v", access.ErrInvalid, err)
	}
	return v, nil
}

func encode(v any, err error) (string, error) {
	if err != nil {
		return "", err
	}
	b, err := json.Marshal(v)
	return string(b), err
}

// ---- Setup ----

// InitLedger registers the founding organisations once, from a JSON array such as
// [{"id":"Org1MSP","type":"CUSTODIAN,PRICE_PUBLISHER,NETWORK_OPERATOR"},{"id":"Org2MSP","type":"LENDER,UPI_ISSUER"}].
func (PledgeRail) InitLedger(ctx ctxI, orgsJSON string) error {
	orgs, err := decode[[]models.Org](orgsJSON)
	if err != nil {
		return err
	}
	return access.Bootstrap(st(ctx), orgs)
}

func (PledgeRail) RegisterOrg(ctx ctxI, orgJSON string) error {
	o, err := decode[models.Org](orgJSON)
	if err != nil {
		return err
	}
	return access.RegisterOrg(st(ctx), o)
}

// RegisterPublisher stores a price publisher's ed25519 public key (base64).
func (PledgeRail) RegisterPublisher(ctx ctxI, org, pubKeyB64 string) error {
	k, err := base64.StdEncoding.DecodeString(pubKeyB64)
	if err != nil || len(k) != ed25519.PublicKeySize {
		return fmt.Errorf("%w: public key must be 32 bytes, base64", access.ErrInvalid)
	}
	return priceoracle.Contract{}.RegisterPublisher(st(ctx), org, ed25519.PublicKey(k))
}

func (PledgeRail) SetAssetParams(ctx ctxI, paramsJSON string) error {
	p, err := decode[models.AssetParams](paramsJSON)
	if err != nil {
		return err
	}
	return priceoracle.Contract{}.SetAssetParams(st(ctx), p)
}

// ---- Prices ----

func (PledgeRail) SubmitPrice(ctx ctxI, priceJSON string) error {
	p, err := decode[models.PriceAttestation](priceJSON)
	if err != nil {
		return err
	}
	return priceoracle.Contract{}.SubmitPrice(st(ctx), p)
}

func (PledgeRail) GetLatestPrice(ctx ctxI, assetID string) (string, error) {
	return encode(priceoracle.Contract{}.GetLatestPrice(st(ctx), assetID))
}

// ---- Holdings and pledges ----

func (PledgeRail) AttestHolding(ctx ctxI, holdingJSON string) error {
	h, err := decode[models.Holding](holdingJSON)
	if err != nil {
		return err
	}
	return pledge.Contract{}.AttestHolding(st(ctx), h)
}

func (PledgeRail) CreatePledge(ctx ctxI, pledgeJSON string) error {
	p, err := decode[models.Pledge](pledgeJSON)
	if err != nil {
		return err
	}
	return pledge.Contract{}.CreatePledge(st(ctx), p)
}

func (PledgeRail) ApprovePledge(ctx ctxI, id string) error {
	return pledge.Contract{}.ApprovePledge(st(ctx), id)
}

func (PledgeRail) ReleasePledge(ctx ctxI, id string) error {
	return pledge.Contract{}.ReleasePledge(st(ctx), id)
}

func (PledgeRail) GetPledge(ctx ctxI, id string) (string, error) {
	return encode(pledge.Contract{}.GetPledge(st(ctx), id))
}

func (PledgeRail) CheckAvailableUnits(ctx ctxI, positionID string) (string, error) {
	return encode(pledge.Contract{}.CheckAvailableUnits(st(ctx), positionID))
}

// ---- Credit lines and UPI drawdowns ----

func (PledgeRail) CreateCreditLine(ctx ctxI, lineJSON string) error {
	l, err := decode[models.CreditLine](lineJSON)
	if err != nil {
		return err
	}
	return creditline.Contract{}.CreateCreditLine(st(ctx), l)
}

func (PledgeRail) ActivateCreditLine(ctx ctxI, id string) (string, error) {
	return encode(creditline.Contract{}.ActivateCreditLine(st(ctx), id))
}

func (PledgeRail) FreezeCreditLine(ctx ctxI, id string) (string, error) {
	return encode(creditline.Contract{}.FreezeCreditLine(st(ctx), id))
}

func (PledgeRail) GetCreditLine(ctx ctxI, id string) (string, error) {
	return encode(creditline.Contract{}.GetCreditLine(st(ctx), id))
}

// RecordDrawdown is called by the UPI issuer for each debit. upiRef makes retries safe.
// Amounts are in paise.
func (PledgeRail) RecordDrawdown(ctx ctxI, lineID, upiRef string, amount int64) (string, error) {
	return encode(creditline.Contract{}.RecordDrawdown(st(ctx), lineID, upiRef, amount))
}

func (PledgeRail) RecordRepayment(ctx ctxI, lineID string, amount int64) (string, error) {
	return encode(creditline.Contract{}.RecordRepayment(st(ctx), lineID, amount))
}

// LinkPledge adds an endorsed pledge to an existing line (additional-collateral cure).
func (PledgeRail) LinkPledge(ctx ctxI, lineID, pledgeID string) (string, error) {
	return encode(creditline.Contract{}.LinkPledge(st(ctx), lineID, pledgeID))
}

// GetLedgerInfo reports which organisations the ledger knows, for client health checks.
func (PledgeRail) GetLedgerInfo(ctx ctxI) (string, error) {
	keys, err := st(ctx).GetStateByPrefix("org:")
	if err != nil {
		return "", err
	}
	orgs := make([]models.Org, 0, len(keys))
	for _, k := range keys {
		if o, err := access.Get[models.Org](st(ctx), k); err == nil {
			orgs = append(orgs, *o)
		}
	}
	b, _ := st(ctx).GetState("meta:bootstrapped")
	return encode(map[string]any{"bootstrapped": b != nil, "organisations": orgs, "caller": st(ctx).CallerOrg()}, nil)
}

// ---- Margin ----

func (PledgeRail) RevalueCreditLine(ctx ctxI, lineID string) (string, error) {
	return encode(margin.Contract{}.RevalueCreditLine(st(ctx), lineID))
}

func (PledgeRail) TriggerMarginCall(ctx ctxI, lineID string) (string, error) {
	return encode(margin.Contract{}.TriggerMarginCall(st(ctx), lineID))
}

func (PledgeRail) CureMarginCall(ctx ctxI, lineID string) (string, error) {
	return encode(margin.Contract{}.CureMarginCall(st(ctx), lineID))
}

func (PledgeRail) GetMarginState(ctx ctxI, lineID string) (string, error) {
	return margin.Contract{}.GetMarginState(st(ctx), lineID)
}

// ---- Liquidation ----

func (PledgeRail) InitiateLiquidation(ctx ctxI, liqJSON string) error {
	q, err := decode[models.Liquidation](liqJSON)
	if err != nil {
		return err
	}
	return liquidation.Contract{}.InitiateLiquidation(st(ctx), q)
}

func (PledgeRail) ApproveLiquidation(ctx ctxI, id string) (string, error) {
	return encode(liquidation.Contract{}.ApproveLiquidation(st(ctx), id))
}

func (PledgeRail) RecordInstruction(ctx ctxI, id string) error {
	return liquidation.Contract{}.RecordInstruction(st(ctx), id)
}

func (PledgeRail) ConfirmCustodianExecution(ctx ctxI, id string, proceeds int64) error {
	return liquidation.Contract{}.ConfirmCustodianExecution(st(ctx), id, proceeds)
}

func (PledgeRail) ApplyLiquidationProceeds(ctx ctxI, id string) (string, error) {
	return encode(liquidation.Contract{}.ApplyLiquidationProceeds(st(ctx), id))
}

// ---- Portability ----

func (PledgeRail) InitiateTransfer(ctx ctxI, transferJSON string) error {
	t, err := decode[models.Transfer](transferJSON)
	if err != nil {
		return err
	}
	return portability.Contract{}.InitiateTransfer(st(ctx), t)
}

func (PledgeRail) ApproveTransfer(ctx ctxI, id string) (string, error) {
	return encode(portability.Contract{}.ApproveTransfer(st(ctx), id))
}

func (PledgeRail) CompleteTransfer(ctx ctxI, id, newLineID string) (string, error) {
	return encode(portability.Contract{}.CompleteTransfer(st(ctx), id, newLineID))
}

func (PledgeRail) CancelTransfer(ctx ctxI, id string) error {
	return portability.Contract{}.CancelTransfer(st(ctx), id)
}

func main() {
	cc, err := contractapi.NewChaincode(&PledgeRail{})
	if err != nil {
		log.Panicf("create chaincode: %v", err)
	}
	cc.Info.Title = "PledgeRail"
	cc.Info.Version = "1.0.0"
	if err := cc.Start(); err != nil {
		log.Panicf("start chaincode: %v", err)
	}
}
