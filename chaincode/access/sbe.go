package access

import (
	"fmt"

	"github.com/hyperledger/fabric-chaincode-go/pkg/statebased"
)

// SetKeyEndorsement sets a Fabric State-Based Endorsement (SBE) policy on key,
// requiring peer endorsement from every listed MSP ID.
func SetKeyEndorsement(s Stub, key string, mspIDs ...string) error {
	if key == "" || len(mspIDs) == 0 {
		return fmt.Errorf("%w: key and at least one mspID required", ErrInvalid)
	}
	ep, err := statebased.NewStateEP(nil)
	if err != nil {
		return err
	}
	if err := ep.AddOrgs(statebased.RoleTypePeer, mspIDs...); err != nil {
		return err
	}
	policy, err := ep.Policy()
	if err != nil {
		return err
	}
	return s.SetStateValidationParameter(key, policy)
}

// GetKeyEndorsers returns the MSP IDs currently configured in a key's SBE policy.
func GetKeyEndorsers(s Stub, key string) ([]string, error) {
	raw, err := s.GetStateValidationParameter(key)
	if err != nil {
		return nil, err
	}
	if len(raw) == 0 {
		return nil, nil
	}
	ep, err := statebased.NewStateEP(raw)
	if err != nil {
		return nil, err
	}
	return ep.ListOrgs(), nil
}

// ClearKeyEndorsement removes any key-level SBE policy, reverting to the chaincode default.
func ClearKeyEndorsement(s Stub, key string) error {
	return s.SetStateValidationParameter(key, nil)
}
