// Package repository provides typed collections over a pluggable document backend.
// Each entity is stored as a JSONB document keyed by id (see migrations). The database
// is an application projection; the ledger remains authoritative for collateral and
// financial state (see docs/domain-model.md).
package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"sort"
	"sync"
	"time"

	_ "github.com/lib/pq"
	"github.com/pledgerail/backend/internal/shared"
)

type Backend interface {
	Put(ctx context.Context, table, id string, doc []byte) error
	Get(ctx context.Context, table, id string) ([]byte, bool, error)
	List(ctx context.Context, table string) ([][]byte, error)
	// ClaimKey atomically records an idempotency key. If it already exists the
	// previously stored reference is returned with claimed=false.
	ClaimKey(ctx context.Context, scope, key, ref string) (existing string, claimed bool, err error)
	GetKey(ctx context.Context, scope, key string) (string, bool, error)
	Ping(ctx context.Context) error
}

type Collection[T any] struct {
	b     Backend
	table string
	id    func(T) string
}

func (c *Collection[T]) Put(ctx context.Context, v T) error {
	doc, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return c.b.Put(ctx, c.table, c.id(v), doc)
}

func (c *Collection[T]) Get(ctx context.Context, id string) (T, bool, error) {
	var v T
	doc, ok, err := c.b.Get(ctx, c.table, id)
	if err != nil || !ok {
		return v, false, err
	}
	return v, true, json.Unmarshal(doc, &v)
}

// List returns all documents matching filter (nil = all). Filtering is in-process in
// this prototype; production would push predicates into SQL on indexed columns.
func (c *Collection[T]) List(ctx context.Context, filter func(T) bool) ([]T, error) {
	docs, err := c.b.List(ctx, c.table)
	if err != nil {
		return nil, err
	}
	out := make([]T, 0, len(docs))
	for _, d := range docs {
		var v T
		if err := json.Unmarshal(d, &v); err != nil {
			return nil, err
		}
		if filter == nil || filter(v) {
			out = append(out, v)
		}
	}
	return out, nil
}

func (c *Collection[T]) Find(ctx context.Context, filter func(T) bool) (T, bool, error) {
	l, err := c.List(ctx, filter)
	var z T
	if err != nil || len(l) == 0 {
		return z, false, err
	}
	return l[0], true, nil
}

type Store struct {
	Backend       Backend
	Users         *Collection[shared.User]
	Orgs          *Collection[shared.Organisation]
	Assets        *Collection[shared.Asset]
	PriceHistory  *Collection[shared.PriceAttestation]
	Positions     *Collection[shared.CollateralPosition]
	Pledges       *Collection[shared.Pledge]
	Lines         *Collection[shared.CreditLine]
	Payments      *Collection[shared.Payment]
	MarginEvents  *Collection[shared.MarginEvent]
	Liquidations  *Collection[shared.Liquidation]
	Portability   *Collection[shared.PortabilityRequest]
	Notifications *Collection[shared.Notification]
	LedgerTxs     *Collection[shared.LedgerTransaction]
	Audits        *Collection[shared.AuditLog]
	LedgerState   *Collection[LedgerSnapshot]

	// Mu serialises application read-modify-write sequences within one API instance.
	// Cross-instance safety (e.g. double pledge) is enforced by the ledger, not by Mu.
	Mu sync.Mutex
}

type LedgerSnapshot struct {
	ID   string          `json:"id"`
	Data json.RawMessage `json:"data"`
}

func NewStore(b Backend) *Store {
	return &Store{Backend: b,
		Users:         &Collection[shared.User]{b, "users", func(v shared.User) string { return v.ID }},
		Orgs:          &Collection[shared.Organisation]{b, "organisations", func(v shared.Organisation) string { return v.ID }},
		Assets:        &Collection[shared.Asset]{b, "assets", func(v shared.Asset) string { return v.ID }},
		PriceHistory:  &Collection[shared.PriceAttestation]{b, "price_history", func(v shared.PriceAttestation) string { return v.ID }},
		Positions:     &Collection[shared.CollateralPosition]{b, "collateral_positions", func(v shared.CollateralPosition) string { return v.ID }},
		Pledges:       &Collection[shared.Pledge]{b, "pledges", func(v shared.Pledge) string { return v.ID }},
		Lines:         &Collection[shared.CreditLine]{b, "credit_lines", func(v shared.CreditLine) string { return v.ID }},
		Payments:      &Collection[shared.Payment]{b, "payments", func(v shared.Payment) string { return v.ID }},
		MarginEvents:  &Collection[shared.MarginEvent]{b, "margin_events", func(v shared.MarginEvent) string { return v.ID }},
		Liquidations:  &Collection[shared.Liquidation]{b, "liquidations", func(v shared.Liquidation) string { return v.ID }},
		Portability:   &Collection[shared.PortabilityRequest]{b, "portability_requests", func(v shared.PortabilityRequest) string { return v.ID }},
		Notifications: &Collection[shared.Notification]{b, "notifications", func(v shared.Notification) string { return v.ID }},
		LedgerTxs:     &Collection[shared.LedgerTransaction]{b, "ledger_transactions", func(v shared.LedgerTransaction) string { return v.ID }},
		Audits:        &Collection[shared.AuditLog]{b, "audit_logs", func(v shared.AuditLog) string { return v.ID }},
		LedgerState:   &Collection[LedgerSnapshot]{b, "mock_ledger_state", func(v LedgerSnapshot) string { return v.ID }},
	}
}

// ---- memory backend ----

type Memory struct {
	mu   sync.Mutex
	data map[string]map[string][]byte
	keys map[string]string
}

func NewMemory() *Memory {
	return &Memory{data: map[string]map[string][]byte{}, keys: map[string]string{}}
}

func (m *Memory) Put(_ context.Context, t, id string, doc []byte) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.data[t] == nil {
		m.data[t] = map[string][]byte{}
	}
	m.data[t][id] = append([]byte(nil), doc...)
	return nil
}

func (m *Memory) Get(_ context.Context, t, id string) ([]byte, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	d, ok := m.data[t][id]
	return d, ok, nil
}

func (m *Memory) List(_ context.Context, t string) ([][]byte, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	ids := make([]string, 0, len(m.data[t]))
	for id := range m.data[t] {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	out := make([][]byte, 0, len(ids))
	for _, id := range ids {
		out = append(out, m.data[t][id])
	}
	return out, nil
}

func (m *Memory) ClaimKey(_ context.Context, scope, key, ref string) (string, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	k := scope + "\x00" + key
	if e, ok := m.keys[k]; ok {
		return e, false, nil
	}
	m.keys[k] = ref
	return "", true, nil
}

func (m *Memory) Ping(context.Context) error { return nil }

// ---- postgres / yugabyte backend ----

type Postgres struct{ db *sql.DB }

var tables = map[string]bool{"users": true, "organisations": true, "assets": true, "price_history": true, "collateral_positions": true,
	"pledges": true, "credit_lines": true, "payments": true, "margin_events": true, "liquidations": true, "portability_requests": true,
	"notifications": true, "ledger_transactions": true, "audit_logs": true, "mock_ledger_state": true}

func OpenPostgres(ctx context.Context, url string) (*Postgres, error) {
	db, err := sql.Open("postgres", url)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(20)
	db.SetConnMaxLifetime(30 * time.Minute)
	var last error
	for i := 0; i < 30; i++ { // wait for Yugabyte to come up
		if last = db.PingContext(ctx); last == nil {
			return &Postgres{db}, nil
		}
		time.Sleep(2 * time.Second)
	}
	return nil, last
}

func (p *Postgres) DB() *sql.DB { return p.db }

func (p *Postgres) Put(ctx context.Context, t, id string, doc []byte) error {
	if !tables[t] {
		return fmt.Errorf("unknown table %q", t)
	}
	_, err := p.db.ExecContext(ctx, `INSERT INTO `+t+` (id, data) VALUES ($1::uuid, $2::jsonb)
		ON CONFLICT (id) DO UPDATE SET data = EXCLUDED.data, updated_at = now()`, id, string(doc))
	return err
}

func (p *Postgres) Get(ctx context.Context, t, id string) ([]byte, bool, error) {
	if !tables[t] {
		return nil, false, fmt.Errorf("unknown table %q", t)
	}
	var d []byte
	err := p.db.QueryRowContext(ctx, `SELECT data FROM `+t+` WHERE id = $1::uuid`, id).Scan(&d)
	if err == sql.ErrNoRows {
		return nil, false, nil
	}
	return d, err == nil, err
}

func (p *Postgres) List(ctx context.Context, t string) ([][]byte, error) {
	if !tables[t] {
		return nil, fmt.Errorf("unknown table %q", t)
	}
	rows, err := p.db.QueryContext(ctx, `SELECT data FROM `+t+` ORDER BY created_at, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out [][]byte
	for rows.Next() {
		var d []byte
		if err := rows.Scan(&d); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

func (p *Postgres) ClaimKey(ctx context.Context, scope, key, ref string) (string, bool, error) {
	res, err := p.db.ExecContext(ctx, `INSERT INTO idempotency_keys (scope, key, ref) VALUES ($1,$2,$3) ON CONFLICT DO NOTHING`, scope, key, ref)
	if err != nil {
		return "", false, err
	}
	if n, _ := res.RowsAffected(); n == 1 {
		return "", true, nil
	}
	var existing string
	err = p.db.QueryRowContext(ctx, `SELECT ref FROM idempotency_keys WHERE scope=$1 AND key=$2`, scope, key).Scan(&existing)
	return existing, false, err
}

func (p *Postgres) Ping(ctx context.Context) error { return p.db.PingContext(ctx) }

func (m *Memory) GetKey(_ context.Context, scope, key string) (string, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	v, ok := m.keys[scope+"\x00"+key]
	return v, ok, nil
}

func (p *Postgres) GetKey(ctx context.Context, scope, key string) (string, bool, error) {
	var ref string
	err := p.db.QueryRowContext(ctx, `SELECT ref FROM idempotency_keys WHERE scope=$1 AND key=$2`, scope, key).Scan(&ref)
	if err == sql.ErrNoRows {
		return "", false, nil
	}
	return ref, err == nil, err
}
