package ledger

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
	"sync"
	"time"

	"github.com/pledgerail/backend/internal/shared"
)

// MockLedgerAdapter is a local, in-process stand-in for the DRUNIX ledger. It enforces
// the same invariants as chaincode/ but offers NO production-grade privacy, consensus
// or endorsement. State is optionally snapshotted via Persist so local restarts keep it.
type MockLedgerAdapter struct {
	mu      sync.Mutex
	st      mockState
	Now     func() time.Time
	Persist func(snapshot []byte) // optional
	// MaxPriceAge rejects price attestations older than this relative to Now().
	MaxPriceAge time.Duration
	// RP are the margin thresholds; must match the backend's RISK params (chaincode: contract config).
	RP shared.RiskParams
}

type mockState struct {
	Counter    int                                  `json:"counter"`
	Holdings   map[string]Holding                   `json:"holdings"`
	Pledges    map[string]*PledgeRecord             `json:"pledges"`
	Lines      map[string]*CreditLineRecord         `json:"lines"`
	Latest     map[string]shared.PriceAttestation   `json:"latest"`
	History    map[string][]shared.PriceAttestation `json:"history"`
	Publishers map[string]string                    `json:"publishers"`
	Params     map[string]AssetParams               `json:"params"`
	Liqs       map[string]*LiquidationRecord        `json:"liquidations"`
	Transfers  map[string]*TransferRecord           `json:"transfers"`
}

func NewMock() *MockLedgerAdapter {
	m := &MockLedgerAdapter{Now: time.Now, MaxPriceAge: 24 * time.Hour, RP: shared.DefaultRiskParams()}
	m.st = newState()
	return m
}

func newState() mockState {
	return mockState{Holdings: map[string]Holding{}, Pledges: map[string]*PledgeRecord{}, Lines: map[string]*CreditLineRecord{},
		Latest: map[string]shared.PriceAttestation{}, History: map[string][]shared.PriceAttestation{}, Publishers: map[string]string{},
		Params: map[string]AssetParams{}, Liqs: map[string]*LiquidationRecord{}, Transfers: map[string]*TransferRecord{}}
}

func (m *MockLedgerAdapter) Restore(b []byte) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	s := newState()
	if err := json.Unmarshal(b, &s); err != nil {
		return err
	}
	m.st = s
	return nil
}

// SyncLine overwrites a credit line's state with the authoritative values from a real
// ledger (DrunixLedger keeps this adapter as its read model).
func (m *MockLedgerAdapter) SyncLine(l CreditLineRecord) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if cur, ok := m.st.Lines[l.ID]; ok {
		l.LenderOrgID, l.BorrowerID = cur.LenderOrgID, cur.BorrowerID
	}
	m.st.Lines[l.ID] = &l
	for _, pid := range l.PledgeIDs {
		if p := m.st.Pledges[pid]; p != nil {
			p.LineID = l.ID
		}
	}
	m.save()
}

// SyncLiquidation overwrites a liquidation's approval state (see SyncLine).
func (m *MockLedgerAdapter) SyncLiquidation(q LiquidationRecord) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if cur := m.st.Liqs[q.ID]; cur != nil {
		cur.LenderOK, cur.CustodianOK, cur.Status = q.LenderOK, q.CustodianOK, q.Status
		m.save()
	}
}

// LiquidationLine returns the credit line a liquidation belongs to ("" if unknown).
func (m *MockLedgerAdapter) LiquidationLine(id string) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	if q := m.st.Liqs[id]; q != nil {
		return q.LineID
	}
	return ""
}

func (m *MockLedgerAdapter) RegisterPublisher(orgID, key string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.st.Publishers[orgID] = key
	m.save()
}

// SignPrice produces the prototype HMAC signature. A real network would verify an
// X.509/ECDSA signature or rely on the endorsing publisher peer's identity.
func SignPrice(key string, p shared.PriceAttestation) string {
	h := hmac.New(sha256.New, []byte(key))
	fmt.Fprintf(h, "%s|%d|%s|%d|%s", p.AssetID, p.Price, p.Timestamp.UTC().Format(time.RFC3339Nano), p.Sequence, p.Source)
	return hex.EncodeToString(h.Sum(nil))
}

func (m *MockLedgerAdapter) save() {
	if m.Persist != nil {
		if b, err := json.Marshal(m.st); err == nil {
			m.Persist(b)
		}
	}
}

func (m *MockLedgerAdapter) tx(op string) TxResult {
	m.st.Counter++
	return TxResult{TxID: fmt.Sprintf("mocktx-%08d", m.st.Counter), Status: TxCommitted, Operation: op, Timestamp: m.Now().UTC()}
}

func fail(op string, e *shared.AppError) (TxResult, error) {
	return TxResult{Status: TxFailed, Operation: op, Message: e.Message}, e
}

func requireOrg(c Caller, t shared.OrgType, op string) *shared.AppError {
	if c.OrgType != t {
		return shared.Forbidden(fmt.Sprintf("%s requires a %s identity", op, t))
	}
	return nil
}

// reserved units: pledges that are not released.
func (m *MockLedgerAdapter) reserved(pos string) int64 {
	var n int64
	for _, p := range m.st.Pledges {
		if p.PositionID == pos && p.Status != "RELEASED" {
			n += p.Units
		}
	}
	return n
}

func (m *MockLedgerAdapter) AttestHolding(_ context.Context, c Caller, h Holding) (TxResult, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if e := requireOrg(c, shared.OrgCustodian, "AttestHolding"); e != nil {
		return fail("AttestHolding", e)
	}
	if c.OrgID != h.CustodianOrgID || h.TotalUnits <= 0 {
		return fail("AttestHolding", shared.BadRequest("invalid holding attestation"))
	}
	m.st.Holdings[h.PositionID] = h
	t := m.tx("AttestHolding")
	m.save()
	return t, nil
}

func (m *MockLedgerAdapter) CreatePledge(_ context.Context, c Caller, p PledgeRecord) (TxResult, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if e := requireOrg(c, shared.OrgNetworkOperator, "CreatePledge"); e != nil {
		return fail("CreatePledge", e)
	}
	h, ok := m.st.Holdings[p.PositionID]
	if !ok || h.BorrowerID != p.BorrowerID {
		return fail("CreatePledge", shared.Unprocessable("no attested holding for borrower"))
	}
	if p.Units <= 0 {
		return fail("CreatePledge", shared.BadRequest("units must be positive"))
	}
	if p.ConsentHash == "" {
		return fail("CreatePledge", shared.BadRequest("borrower consent hash required"))
	}
	if _, dup := m.st.Pledges[p.ID]; dup {
		return fail("CreatePledge", shared.Conflict("pledge id exists"))
	}
	if p.Units > h.TotalUnits-m.reserved(p.PositionID) {
		return fail("CreatePledge", shared.Conflict("insufficient available units: double encumbrance rejected"))
	}
	p.Status, p.CustodianOrgID, p.AssetID = "PENDING", h.CustodianOrgID, h.AssetID
	m.st.Pledges[p.ID] = &p
	t := m.tx("CreatePledge")
	m.save()
	return t, nil
}

func (m *MockLedgerAdapter) ApprovePledge(_ context.Context, c Caller, id string) (TxResult, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	p, ok := m.st.Pledges[id]
	if !ok {
		return fail("ApprovePledge", shared.NotFound("pledge not found"))
	}
	if e := requireOrg(c, shared.OrgCustodian, "ApprovePledge"); e != nil || c.OrgID != p.CustodianOrgID {
		return fail("ApprovePledge", shared.Forbidden("only the holding custodian may endorse"))
	}
	if p.Status != "PENDING" {
		return fail("ApprovePledge", shared.Conflict("invalid state transition from "+p.Status))
	}
	p.Status = "ENDORSED"
	t := m.tx("ApprovePledge")
	m.save()
	return t, nil
}

func (m *MockLedgerAdapter) ReleasePledge(_ context.Context, c Caller, id string) (TxResult, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	p, ok := m.st.Pledges[id]
	if !ok {
		return fail("ReleasePledge", shared.NotFound("pledge not found"))
	}
	if e := requireOrg(c, shared.OrgCustodian, "ReleasePledge"); e != nil || c.OrgID != p.CustodianOrgID {
		return fail("ReleasePledge", shared.Forbidden("release requires custodian endorsement"))
	}
	if p.Status == "RELEASED" {
		return fail("ReleasePledge", shared.Conflict("already released"))
	}
	if p.LineID != "" {
		l := m.st.Lines[p.LineID]
		if l != nil && l.Status != shared.LineClosed {
			if l.Drawn > 0 {
				return fail("ReleasePledge", shared.Conflict("loan outstanding: release only after repayment or authorised transfer"))
			}
			l.PledgeIDs = remove(l.PledgeIDs, id)
		}
	}
	p.Status, p.LineID = "RELEASED", ""
	t := m.tx("ReleasePledge")
	m.save()
	return t, nil
}

func (m *MockLedgerAdapter) CheckAvailableUnits(_ context.Context, pos string) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	h, ok := m.st.Holdings[pos]
	if !ok {
		return 0, shared.NotFound("holding not attested")
	}
	return h.TotalUnits - m.reserved(pos), nil
}

func remove(s []string, v string) []string {
	out := make([]string, 0, len(s))
	for _, x := range s {
		if x != v {
			out = append(out, x)
		}
	}
	return out
}

func (m *MockLedgerAdapter) params(asset string) AssetParams {
	if p, ok := m.st.Params[asset]; ok {
		return p
	}
	return AssetParams{AssetID: asset, HaircutBps: 2000, RegCapBps: 5000}
}

// compute recalculates valuation fields from ledger pledges and attested prices.
func (m *MockLedgerAdapter) compute(l *CreditLineRecord, rp shared.RiskParams, now time.Time, trigger bool) {
	var mv, adj, reg int64
	for _, pid := range l.PledgeIDs {
		p := m.st.Pledges[pid]
		if p == nil || p.Status != "ENDORSED" {
			continue
		}
		price := m.st.Latest[p.AssetID].Price
		v := shared.MarketValue(p.Units, price)
		prm := m.params(p.AssetID)
		mv += v
		adj += shared.AdjustedValue(v, prm.HaircutBps)
		reg += shared.MulDiv(v, int64(prm.RegCapBps), 10000)
	}
	l.TotalMV = mv
	l.LTVBps = shared.LTVBps(l.Drawn, mv)
	if !trigger {
		l.DrawingPower = shared.DrawingPower(adj, l.Sanctioned, reg)
		l.Available = shared.AvailableCredit(l.DrawingPower, l.Drawn)
		return
	}
	expired := l.CureDeadline != nil && now.After(*l.CureDeadline)
	prev := l.Margin
	l.Margin = shared.NextMargin(prev, l.LTVBps, rp, expired)
	dp := shared.DrawingPower(adj, l.Sanctioned, reg)
	if l.Margin.Rank() >= shared.MarginCall.Rank() {
		dp = shared.Min64(dp, l.Drawn) // breach: no further spending
		if prev.Rank() < shared.MarginCall.Rank() || l.CureDeadline == nil {
			d := now.Add(rp.CureWindow)
			l.CureDeadline = &d
		}
	} else {
		l.CureDeadline = nil
	}
	l.DrawingPower = dp
	l.Available = shared.AvailableCredit(dp, l.Drawn)
}

func (m *MockLedgerAdapter) CreateCreditLine(_ context.Context, c Caller, l CreditLineRecord) (CreditLineRecord, TxResult, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	f := func(e *shared.AppError) (CreditLineRecord, TxResult, error) {
		t, err := fail("CreateCreditLine", e)
		return CreditLineRecord{}, t, err
	}
	if e := requireOrg(c, shared.OrgLender, "CreateCreditLine"); e != nil || c.OrgID != l.LenderOrgID {
		return f(shared.Forbidden("only an authorised lender may create a credit line"))
	}
	if l.Sanctioned <= 0 || len(l.PledgeIDs) == 0 {
		return f(shared.BadRequest("sanctioned limit and pledged collateral required"))
	}
	if _, dup := m.st.Lines[l.ID]; dup {
		return f(shared.Conflict("credit line exists"))
	}
	for _, pid := range l.PledgeIDs {
		p := m.st.Pledges[pid]
		switch {
		case p == nil || p.BorrowerID != l.BorrowerID:
			return f(shared.Unprocessable("pledge " + pid + " not found for borrower"))
		case p.Status != "ENDORSED":
			return f(shared.Conflict("pledge " + pid + " is not custodian-endorsed"))
		case p.LineID != "":
			return f(shared.Conflict("pledge " + pid + " already backs a credit line"))
		case p.LenderOrgID != l.LenderOrgID:
			return f(shared.Forbidden("pledge " + pid + " is in favour of another lender"))
		}
	}
	l.Status, l.Drawn, l.Margin, l.Drawdowns = shared.LinePending, 0, shared.MarginHealthy, map[string]int64{}
	for _, pid := range l.PledgeIDs {
		m.st.Pledges[pid].LineID = l.ID
	}
	m.st.Lines[l.ID] = &l
	m.compute(&l, shared.DefaultRiskParams(), m.Now(), false)
	t := m.tx("CreateCreditLine")
	m.save()
	return l, t, nil
}

func (m *MockLedgerAdapter) line(id string) (*CreditLineRecord, *shared.AppError) {
	l, ok := m.st.Lines[id]
	if !ok {
		return nil, shared.NotFound("credit line not found")
	}
	return l, nil
}

func (m *MockLedgerAdapter) lineOp(op string, c Caller, id string, need shared.OrgType, f func(l *CreditLineRecord) *shared.AppError) (CreditLineRecord, TxResult, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	fl := func(e *shared.AppError) (CreditLineRecord, TxResult, error) {
		t, err := fail(op, e)
		return CreditLineRecord{}, t, err
	}
	l, e := m.line(id)
	if e != nil {
		return fl(e)
	}
	if c.OrgType != need {
		return fl(shared.Forbidden(op + " requires a " + string(need) + " identity"))
	}
	if need == shared.OrgLender && c.OrgID != l.LenderOrgID {
		return fl(shared.Forbidden("caller is not the lender of this credit line"))
	}
	if e := f(l); e != nil {
		return fl(e)
	}
	t := m.tx(op)
	m.save()
	return *l, t, nil
}

func (m *MockLedgerAdapter) ActivateCreditLine(_ context.Context, c Caller, id string) (CreditLineRecord, TxResult, error) {
	return m.lineOp("ActivateCreditLine", c, id, shared.OrgLender, func(l *CreditLineRecord) *shared.AppError {
		if l.Status != shared.LinePending {
			return shared.Conflict("credit line is " + string(l.Status))
		}
		m.compute(l, shared.DefaultRiskParams(), m.Now(), false)
		if l.TotalMV <= 0 || l.DrawingPower <= 0 {
			return shared.Unprocessable("no valid pledged collateral")
		}
		l.Status = shared.LineActive
		return nil
	})
}

func (m *MockLedgerAdapter) RecordDrawdown(_ context.Context, c Caller, id, key string, amount int64) (CreditLineRecord, TxResult, error) {
	return m.lineOp("RecordDrawdown", c, id, shared.OrgUPIIssuer, func(l *CreditLineRecord) *shared.AppError {
		if key == "" || amount <= 0 {
			return shared.BadRequest("idempotency key and positive amount required")
		}
		if prev, ok := l.Drawdowns[key]; ok {
			if prev != amount {
				return shared.Conflict("idempotency key reused with different amount")
			}
			return nil // replay: no duplicate drawdown
		}
		if l.Status != shared.LineActive {
			return shared.Conflict("credit line is " + string(l.Status))
		}
		// Recompute from the latest prices first, as the chaincode does, so a price
		// fall limits payments immediately rather than after the next revaluation.
		m.recompute(l)
		if l.Margin.Rank() >= shared.MarginCall.Rank() {
			return shared.Conflict("credit line is in " + string(l.Margin))
		}
		if amount > l.Available {
			return shared.Unprocessable("amount exceeds available drawing power")
		}
		if shared.LTVBps(l.Drawn+amount, l.TotalMV) >= m.RP.MarginCallBps {
			return shared.Unprocessable("drawdown would take LTV to the margin-call threshold")
		}
		l.Drawn += amount
		l.Drawdowns[key] = amount
		m.recompute(l)
		return nil
	})
}

// recompute refreshes valuation and margin state after a debt/collateral change, keeping
// the cure deadline of an open margin call.
func (m *MockLedgerAdapter) recompute(l *CreditLineRecord) {
	deadline := l.CureDeadline
	m.compute(l, m.RP, m.Now(), true)
	if l.Margin.Rank() >= shared.MarginCall.Rank() && deadline != nil {
		l.CureDeadline = deadline
	}
}

func (m *MockLedgerAdapter) RecordRepayment(_ context.Context, c Caller, id string, amount int64) (CreditLineRecord, TxResult, error) {
	return m.lineOp("RecordRepayment", c, id, shared.OrgNetworkOperator, func(l *CreditLineRecord) *shared.AppError {
		if amount <= 0 || amount > l.Drawn {
			return shared.Unprocessable("repayment must be positive and not exceed the drawn amount")
		}
		l.Drawn -= amount
		m.recompute(l)
		return nil
	})
}

func (m *MockLedgerAdapter) FreezeCreditLine(_ context.Context, c Caller, id string) (CreditLineRecord, TxResult, error) {
	return m.lineOp("FreezeCreditLine", c, id, shared.OrgLender, func(l *CreditLineRecord) *shared.AppError {
		if l.Status != shared.LineActive {
			return shared.Conflict("only ACTIVE lines can be frozen")
		}
		l.Status = shared.LineFrozen
		return nil
	})
}

func (m *MockLedgerAdapter) LinkPledge(_ context.Context, c Caller, lineID, pledgeID string) (CreditLineRecord, TxResult, error) {
	return m.lineOp("LinkPledge", c, lineID, shared.OrgNetworkOperator, func(l *CreditLineRecord) *shared.AppError {
		p := m.st.Pledges[pledgeID]
		switch {
		case p == nil || p.BorrowerID != l.BorrowerID:
			return shared.Unprocessable("pledge not found for borrower")
		case p.Status != "ENDORSED":
			return shared.Conflict("pledge is not custodian-endorsed")
		case p.LineID != "":
			return shared.Conflict("pledge already backs a credit line")
		case p.LenderOrgID != l.LenderOrgID:
			return shared.Forbidden("pledge is in favour of another lender")
		}
		p.LineID = lineID
		l.PledgeIDs = append(l.PledgeIDs, pledgeID)
		m.recompute(l)
		return nil
	})
}

func (m *MockLedgerAdapter) SubmitPrice(_ context.Context, c Caller, p shared.PriceAttestation) (TxResult, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if e := requireOrg(c, shared.OrgPricePublisher, "SubmitPrice"); e != nil {
		return fail("SubmitPrice", e)
	}
	key, ok := m.st.Publishers[c.OrgID]
	if !ok || p.Source != c.OrgID {
		return fail("SubmitPrice", shared.Forbidden("not an authorised publisher"))
	}
	if !hmac.Equal([]byte(SignPrice(key, p)), []byte(p.Signature)) {
		return fail("SubmitPrice", shared.Unprocessable("invalid price signature"))
	}
	if p.Price <= 0 {
		return fail("SubmitPrice", shared.Unprocessable("price must be positive"))
	}
	now := m.Now()
	if now.Sub(p.Timestamp) > m.MaxPriceAge || p.Timestamp.After(now.Add(5*time.Minute)) {
		return fail("SubmitPrice", shared.Unprocessable("stale or future-dated price"))
	}
	if last, ok := m.st.Latest[p.AssetID]; ok {
		if p.Sequence <= last.Sequence {
			return fail("SubmitPrice", shared.Conflict("out-of-order sequence number"))
		}
		if p.Timestamp.Before(last.Timestamp) {
			return fail("SubmitPrice", shared.Unprocessable("stale price: older than latest attestation"))
		}
	}
	m.st.Latest[p.AssetID] = p
	m.st.History[p.AssetID] = append(m.st.History[p.AssetID], p)
	t := m.tx("SubmitPrice")
	m.save()
	return t, nil
}

func (m *MockLedgerAdapter) SetAssetParams(_ context.Context, c Caller, p AssetParams) (TxResult, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if c.OrgType != shared.OrgNetworkOperator && c.OrgType != shared.OrgPricePublisher {
		return fail("SetAssetParams", shared.Forbidden("not permitted"))
	}
	if p.HaircutBps < 0 || p.HaircutBps >= 10000 || p.RegCapBps <= 0 || p.RegCapBps > 10000 {
		return fail("SetAssetParams", shared.BadRequest("invalid parameters"))
	}
	m.st.Params[p.AssetID] = p
	t := m.tx("SetAssetParams")
	m.save()
	return t, nil
}

func (m *MockLedgerAdapter) GetLatestPrice(_ context.Context, a string) (shared.PriceAttestation, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	p, ok := m.st.Latest[a]
	if !ok {
		return p, shared.NotFound("no price for asset")
	}
	return p, nil
}

func (m *MockLedgerAdapter) GetPriceHistory(_ context.Context, a string, limit int) ([]shared.PriceAttestation, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	h := m.st.History[a]
	if limit > 0 && len(h) > limit {
		h = h[len(h)-limit:]
	}
	return append([]shared.PriceAttestation(nil), h...), nil
}

func (m *MockLedgerAdapter) RevalueCreditLine(_ context.Context, c Caller, id string, rp shared.RiskParams, trigger time.Time) (RevalueResult, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if c.OrgType != shared.OrgNetworkOperator && c.OrgType != shared.OrgLender {
		_, e := fail("RevalueCreditLine", shared.Forbidden("not permitted"))
		return RevalueResult{}, e
	}
	l, e := m.line(id)
	if e != nil {
		return RevalueResult{}, e
	}
	if l.Status == shared.LineClosed || l.Status == shared.LinePending {
		return RevalueResult{}, shared.Conflict("credit line not live")
	}
	r := RevalueResult{PreviousLTV: l.LTVBps, PreviousDP: l.DrawingPower, PreviousState: l.Margin}
	m.compute(l, rp, m.Now(), true)
	r.Line, r.Tx = *l, m.tx("RevalueCreditLine")
	m.save()
	return r, nil
}

func (m *MockLedgerAdapter) InitiateLiquidation(_ context.Context, c Caller, r LiquidationRecord) (TxResult, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	l, e := m.line(r.LineID)
	if e != nil {
		return fail("InitiateLiquidation", e)
	}
	if c.OrgType != shared.OrgLender && c.OrgType != shared.OrgNetworkOperator {
		return fail("InitiateLiquidation", shared.Forbidden("not permitted"))
	}
	p := m.st.Pledges[r.PledgeID]
	if p == nil || p.LineID != l.ID {
		return fail("InitiateLiquidation", shared.Unprocessable("pledge does not back this line"))
	}
	if l.Margin.Rank() < shared.MarginCall.Rank() {
		return fail("InitiateLiquidation", shared.Conflict("liquidation only allowed in MARGIN_CALL or LIQUIDATION state"))
	}
	if r.Units <= 0 || r.Units > p.Units {
		return fail("InitiateLiquidation", shared.BadRequest("invalid units to sell"))
	}
	r.Status = "PROPOSED"
	m.st.Liqs[r.ID] = &r
	t := m.tx("InitiateLiquidation")
	m.save()
	return t, nil
}

func (m *MockLedgerAdapter) liq(id string) (*LiquidationRecord, *PledgeRecord, *shared.AppError) {
	r, ok := m.st.Liqs[id]
	if !ok {
		return nil, nil, shared.NotFound("liquidation not found")
	}
	return r, m.st.Pledges[r.PledgeID], nil
}

func (m *MockLedgerAdapter) ApproveLiquidation(_ context.Context, c Caller, id string) (LiquidationRecord, TxResult, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, p, e := m.liq(id)
	if e != nil {
		t, err := fail("ApproveLiquidation", e)
		return LiquidationRecord{}, t, err
	}
	l := m.st.Lines[r.LineID]
	switch {
	case c.OrgType == shared.OrgLender && c.OrgID == l.LenderOrgID:
		r.LenderOK = true
	case c.OrgType == shared.OrgCustodian && c.OrgID == p.CustodianOrgID:
		r.CustodianOK = true
	default:
		t, err := fail("ApproveLiquidation", shared.Forbidden("only the line's lender or the holding custodian may approve"))
		return LiquidationRecord{}, t, err
	}
	if r.Status == "PROPOSED" && r.LenderOK && r.CustodianOK {
		r.Status = "APPROVED"
	}
	t := m.tx("ApproveLiquidation")
	m.save()
	return *r, t, nil
}

func (m *MockLedgerAdapter) RecordInstruction(_ context.Context, c Caller, id string) (TxResult, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, _, e := m.liq(id)
	if e != nil {
		return fail("RecordInstruction", e)
	}
	if c.OrgType != shared.OrgLender || c.OrgID != m.st.Lines[r.LineID].LenderOrgID {
		return fail("RecordInstruction", shared.Forbidden("only the lender records the invocation instruction"))
	}
	if r.Status != "APPROVED" {
		return fail("RecordInstruction", shared.Conflict("liquidation requires lender and custodian approval first"))
	}
	r.Status = "INSTRUCTED" // the ledger records the instruction; it never sells assets itself
	t := m.tx("RecordInstruction")
	m.save()
	return t, nil
}

func (m *MockLedgerAdapter) ConfirmCustodianExecution(_ context.Context, c Caller, id string, proceeds int64) (TxResult, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, p, e := m.liq(id)
	if e != nil {
		return fail("ConfirmCustodianExecution", e)
	}
	if c.OrgType != shared.OrgCustodian || c.OrgID != p.CustodianOrgID {
		return fail("ConfirmCustodianExecution", shared.Forbidden("only the holding custodian may confirm external redemption"))
	}
	if r.Status != "INSTRUCTED" || proceeds <= 0 {
		return fail("ConfirmCustodianExecution", shared.Conflict("liquidation not instructed or invalid proceeds"))
	}
	r.Status, r.Proceeds = "CONFIRMED", proceeds
	t := m.tx("ConfirmCustodianExecution")
	m.save()
	return t, nil
}

func (m *MockLedgerAdapter) ApplyLiquidationProceeds(_ context.Context, c Caller, id string, rp shared.RiskParams, trigger time.Time) (RevalueResult, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, p, e := m.liq(id)
	if e != nil {
		return RevalueResult{}, e
	}
	if c.OrgType != shared.OrgNetworkOperator && c.OrgType != shared.OrgLender {
		return RevalueResult{}, shared.Forbidden("not permitted")
	}
	if r.Status != "CONFIRMED" {
		return RevalueResult{}, shared.Conflict("custodian has not confirmed execution")
	}
	l := m.st.Lines[r.LineID]
	res := RevalueResult{PreviousLTV: l.LTVBps, PreviousDP: l.DrawingPower, PreviousState: l.Margin}
	apply := shared.Min64(r.Proceeds, l.Drawn)
	l.Drawn -= apply
	p.Units -= r.Units
	h := m.st.Holdings[p.PositionID]
	h.TotalUnits -= r.Units
	m.st.Holdings[p.PositionID] = h
	if p.Units <= 0 {
		p.Status, p.LineID = "RELEASED", ""
		l.PledgeIDs = remove(l.PledgeIDs, p.ID)
	}
	r.Status = "SETTLED"
	m.compute(l, rp, m.Now(), true)
	res.Line, res.Tx = *l, m.tx("ApplyLiquidationProceeds")
	m.save()
	return res, nil
}

func (m *MockLedgerAdapter) InitiateTransfer(_ context.Context, c Caller, t TransferRecord) (TxResult, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	l, e := m.line(t.SourceLineID)
	if e != nil {
		return fail("InitiateTransfer", e)
	}
	if c.OrgType != shared.OrgNetworkOperator {
		return fail("InitiateTransfer", shared.Forbidden("not permitted"))
	}
	if l.Status != shared.LineActive || t.DestLenderOrg == l.LenderOrgID || t.DestSanctioned <= 0 {
		return fail("InitiateTransfer", shared.Conflict("line must be ACTIVE and destination lender different"))
	}
	t.Approvals = map[string]bool{l.LenderOrgID: false, t.DestLenderOrg: false}
	for _, pid := range l.PledgeIDs {
		t.Approvals[m.st.Pledges[pid].CustodianOrgID] = false
	}
	t.Status = "REQUESTED"
	m.st.Transfers[t.ID] = &t
	tx := m.tx("InitiateTransfer")
	m.save()
	return tx, nil
}

func (m *MockLedgerAdapter) ApproveTransfer(_ context.Context, c Caller, id string) (TransferRecord, TxResult, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	t, ok := m.st.Transfers[id]
	if !ok {
		tx, err := fail("ApproveTransfer", shared.NotFound("transfer not found"))
		return TransferRecord{}, tx, err
	}
	if _, req := t.Approvals[c.OrgID]; !req || t.Status != "REQUESTED" {
		tx, err := fail("ApproveTransfer", shared.Forbidden("caller is not a required approver or transfer not pending"))
		return TransferRecord{}, tx, err
	}
	t.Approvals[c.OrgID] = true
	all := true
	for _, v := range t.Approvals {
		all = all && v
	}
	if all {
		t.Status = "APPROVED"
	}
	tx := m.tx("ApproveTransfer")
	m.save()
	return *t, tx, nil
}

// CompleteTransfer re-points collateral and debt to the destination lender in one atomic
// ledger transaction, so collateral is never unprotected between lenders.
func (m *MockLedgerAdapter) CompleteTransfer(_ context.Context, c Caller, id, newLineID string) (CreditLineRecord, TxResult, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	f := func(e *shared.AppError) (CreditLineRecord, TxResult, error) {
		tx, err := fail("CompleteTransfer", e)
		return CreditLineRecord{}, tx, err
	}
	t, ok := m.st.Transfers[id]
	if !ok || t.Status != "APPROVED" {
		return f(shared.Conflict("transfer not approved by source lender, destination lender and custodian(s)"))
	}
	if c.OrgType != shared.OrgNetworkOperator {
		return f(shared.Forbidden("not permitted"))
	}
	src := m.st.Lines[t.SourceLineID]
	if src.Status != shared.LineActive {
		return f(shared.Conflict("source line no longer active"))
	}
	nl := &CreditLineRecord{ID: newLineID, BorrowerID: src.BorrowerID, LenderOrgID: t.DestLenderOrg, PledgeIDs: append([]string(nil), src.PledgeIDs...),
		Sanctioned: t.DestSanctioned, Drawn: src.Drawn, Status: shared.LineActive, Margin: shared.MarginHealthy, Drawdowns: map[string]int64{}}
	m.compute(nl, shared.DefaultRiskParams(), m.Now(), false)
	if nl.DrawingPower < nl.Drawn {
		return f(shared.Unprocessable("destination drawing power cannot cover outstanding amount"))
	}
	for _, pid := range nl.PledgeIDs {
		p := m.st.Pledges[pid]
		p.LenderOrgID, p.LineID = t.DestLenderOrg, newLineID
	}
	src.Drawn, src.PledgeIDs, src.Status, src.DrawingPower, src.Available = 0, nil, shared.LineClosed, 0, 0
	m.st.Lines[newLineID] = nl
	t.Status = "COMPLETED"
	tx := m.tx("CompleteTransfer")
	m.save()
	return *nl, tx, nil
}

func (m *MockLedgerAdapter) CancelTransfer(_ context.Context, c Caller, id string) (TxResult, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	t, ok := m.st.Transfers[id]
	if !ok || t.Status == "COMPLETED" || t.Status == "CANCELLED" {
		return fail("CancelTransfer", shared.Conflict("transfer cannot be cancelled"))
	}
	if _, req := t.Approvals[c.OrgID]; !req && c.OrgType != shared.OrgNetworkOperator {
		return fail("CancelTransfer", shared.Forbidden("not permitted"))
	}
	t.Status = "CANCELLED"
	tx := m.tx("CancelTransfer")
	m.save()
	return tx, nil
}

func (m *MockLedgerAdapter) GetPledge(_ context.Context, id string) (PledgeRecord, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if p, ok := m.st.Pledges[id]; ok {
		return *p, nil
	}
	return PledgeRecord{}, shared.NotFound("pledge not found")
}

func (m *MockLedgerAdapter) GetCreditLine(_ context.Context, id string) (CreditLineRecord, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if l, ok := m.st.Lines[id]; ok {
		return *l, nil
	}
	return CreditLineRecord{}, shared.NotFound("credit line not found")
}

// LineIDsForAsset lists live lines backed by endorsed pledges of an asset (mock helper).
func (m *MockLedgerAdapter) LineIDsForAsset(asset string) []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	set := map[string]bool{}
	for _, p := range m.st.Pledges {
		if p.AssetID == asset && p.Status == "ENDORSED" && p.LineID != "" {
			set[p.LineID] = true
		}
	}
	out := make([]string, 0, len(set))
	for k := range set {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

var _ Ledger = (*MockLedgerAdapter)(nil)
