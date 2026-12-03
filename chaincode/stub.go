package main

import (
	"time"
	"unicode/utf8"

	"github.com/hyperledger/fabric-contract-api-go/contractapi"
)

// fabricStub implements access.Stub over a Fabric transaction context, so the
// contracts in contracts/ run unchanged on a DRUNIX peer.
type fabricStub struct {
	ctx contractapi.TransactionContextInterface
}

func (f fabricStub) GetState(k string) ([]byte, error) { return f.ctx.GetStub().GetState(k) }

func (f fabricStub) PutState(k string, v []byte) error { return f.ctx.GetStub().PutState(k, v) }

// GetStateByPrefix returns the keys that start with prefix, in key order.
// Keys are plain strings such as "pledgeb:priya:p1", so a range scan is enough.
func (f fabricStub) GetStateByPrefix(prefix string) ([]string, error) {
	it, err := f.ctx.GetStub().GetStateByRange(prefix, prefix+string(utf8.MaxRune))
	if err != nil {
		return nil, err
	}
	defer it.Close()
	var keys []string
	for it.HasNext() {
		kv, err := it.Next()
		if err != nil {
			return nil, err
		}
		keys = append(keys, kv.Key)
	}
	return keys, nil
}

func (f fabricStub) GetPrivateData(col, k string) ([]byte, error) {
	return f.ctx.GetStub().GetPrivateData(col, k)
}

func (f fabricStub) PutPrivateData(col, k string, v []byte) error {
	return f.ctx.GetStub().PutPrivateData(col, k, v)
}

func (f fabricStub) GetPrivateDataByPrefix(col, prefix string) ([]string, error) {
	it, err := f.ctx.GetStub().GetPrivateDataByRange(col, prefix, prefix+string(utf8.MaxRune))
	if err != nil {
		return nil, err
	}
	defer it.Close()
	var keys []string
	for it.HasNext() {
		kv, err := it.Next()
		if err != nil {
			return nil, err
		}
		keys = append(keys, kv.Key)
	}
	return keys, nil
}

func (f fabricStub) SetStateValidationParameter(k string, ep []byte) error {
	return f.ctx.GetStub().SetStateValidationParameter(k, ep)
}

func (f fabricStub) GetStateValidationParameter(k string) ([]byte, error) {
	return f.ctx.GetStub().GetStateValidationParameter(k)
}

// TxTime is the client-set transaction timestamp. Every endorser sees the same
// value, so contracts stay deterministic; never use time.Now in chaincode.
func (f fabricStub) TxTime() time.Time {
	ts, err := f.ctx.GetStub().GetTxTimestamp()
	if err != nil || ts == nil {
		return time.Time{}
	}
	return time.Unix(ts.GetSeconds(), int64(ts.GetNanos())).UTC()
}

// CallerOrg is the MSP ID of the identity that signed the proposal.
func (f fabricStub) CallerOrg() string {
	id, err := f.ctx.GetClientIdentity().GetMSPID()
	if err != nil {
		return ""
	}
	return id
}
