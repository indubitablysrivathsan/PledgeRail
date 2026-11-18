//go:build !fabric

package ledger

import "fmt"

// NewFabric is only available when built with `-tags fabric` (see fabric.go.example).
func NewFabric(string) (Ledger, error) {
	return nil, fmt.Errorf("FabricLedgerAdapter not compiled in: build with -tags fabric after completing fabric.go (see docs/ledger-integration.md)")
}
