package main

import (
	"testing"

	"github.com/hyperledger/fabric-contract-api-go/contractapi"
)

// Fails if any transaction function has a signature the Fabric contract API rejects.
func TestChaincodeBuilds(t *testing.T) {
	if _, err := contractapi.NewChaincode(&PledgeRail{}); err != nil {
		t.Fatal(err)
	}
}
