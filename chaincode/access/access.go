// Package access defines the chaincode state/identity interface and role checks.
// In a real deployment Stub is implemented by an adapter over the Fabric contract API
// (ctx.GetStub() and the client identity MSP ID); see ../README.md. MemStub is for tests.
package access

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/pledgerail/chaincode/models"
)

type Stub interface {
	GetState(key string) ([]byte, error)
	PutState(key string, v []byte) error
	GetStateByPrefix(prefix string) ([]string, error)
	TxTime() time.Time
	CallerOrg() string // organisation (MSP) identity of the invoker
}

var (
	ErrUnauthorized = errors.New("unauthorized")
	ErrNotFound     = errors.New("not found")
	ErrInvalid      = errors.New("invalid")
	ErrConflict     = errors.New("conflict")
)

func Get[T any](s Stub, key string) (*T, error) {
	b, err := s.GetState(key)
	if err != nil {
		return nil, err
	}
	if b == nil {
		return nil, fmt.Errorf("%w: %s", ErrNotFound, key)
	}
	var v T
	return &v, json.Unmarshal(b, &v)
}

func Put(s Stub, key string, v any) error {
	b, _ := json.Marshal(v)
	return s.PutState(key, b)
}

// HasRole reports whether an organisation's registered type includes want.
// Type may hold several comma-separated roles (for example
// "CUSTODIAN,PRICE_PUBLISHER,NETWORK_OPERATOR"), so a two-organisation network
// can still play every role.
func HasRole(o models.Org, want string) bool {
	for _, r := range strings.Split(o.Type, ",") {
		if strings.TrimSpace(r) == want {
			return true
		}
	}
	return false
}

// Caller returns the invoking org and requires that it holds the wanted role.
func Caller(s Stub, want string) (string, error) {
	id := s.CallerOrg()
	o, err := Get[models.Org](s, models.Key("org", id))
	if err != nil || !HasRole(*o, want) {
		return "", fmt.Errorf("%w: %s requires %s identity", ErrUnauthorized, id, want)
	}
	return id, nil
}

// MemStub is an in-memory Stub.
type MemStub struct {
	Data map[string][]byte
	Org  string
	Now  time.Time
}

func NewMemStub() *MemStub                           { return &MemStub{Data: map[string][]byte{}, Now: time.Now()} }
func (m *MemStub) GetState(k string) ([]byte, error) { return m.Data[k], nil }
func (m *MemStub) PutState(k string, v []byte) error { m.Data[k] = v; return nil }
func (m *MemStub) TxTime() time.Time                 { return m.Now }
func (m *MemStub) CallerOrg() string                 { return m.Org }
func (m *MemStub) GetStateByPrefix(p string) ([]string, error) {
	var ks []string
	for k := range m.Data {
		if strings.HasPrefix(k, p) {
			ks = append(ks, k)
		}
	}
	sort.Strings(ks)
	return ks, nil
}
func (m *MemStub) As(org string) *MemStub { m.Org = org; return m }

// Loader adapts a Stub to models.Reader.
type Loader struct{ S Stub }

func (l Loader) Load(kind, id string, out any) error {
	b, err := l.S.GetState(models.Key(kind, id))
	if err != nil {
		return err
	}
	if b == nil {
		return ErrNotFound
	}
	return json.Unmarshal(b, out)
}

const bootstrapKey = "meta:bootstrapped"

// Bootstrap registers the founding organisations. It runs once, when the ledger
// has no organisations yet; every later change goes through RegisterOrg.
// At least one founding organisation must hold the NETWORK_OPERATOR role.
func Bootstrap(s Stub, orgs []models.Org) error {
	if b, _ := s.GetState(bootstrapKey); b != nil {
		return fmt.Errorf("%w: ledger already bootstrapped", ErrConflict)
	}
	op := false
	for _, o := range orgs {
		if o.ID == "" || o.Type == "" {
			return fmt.Errorf("%w: organisation id and type required", ErrInvalid)
		}
		op = op || HasRole(o, "NETWORK_OPERATOR")
	}
	if !op {
		return fmt.Errorf("%w: one founding organisation must be NETWORK_OPERATOR", ErrInvalid)
	}
	for _, o := range orgs {
		if err := Put(s, models.Key("org", o.ID), o); err != nil {
			return err
		}
	}
	return s.PutState(bootstrapKey, []byte("1"))
}

// RegisterOrg adds or changes an organisation. Only a NETWORK_OPERATOR may call it,
// and only after Bootstrap. (The earlier version let any unregistered caller
// register itself, with any role, and then re-label other organisations.)
func RegisterOrg(s Stub, o models.Org) error {
	if b, _ := s.GetState(bootstrapKey); b == nil {
		return fmt.Errorf("%w: call Bootstrap first", ErrInvalid)
	}
	if _, err := Caller(s, "NETWORK_OPERATOR"); err != nil {
		return err
	}
	if o.ID == "" || o.Type == "" {
		return fmt.Errorf("%w: organisation id and type required", ErrInvalid)
	}
	return Put(s, models.Key("org", o.ID), o)
}
