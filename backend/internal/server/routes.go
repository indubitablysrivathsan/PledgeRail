package server

import (
	"net/http"
	"sort"
	"strconv"
	"time"

	"github.com/pledgerail/backend/internal/collateral"
	"github.com/pledgerail/backend/internal/creditline"
	"github.com/pledgerail/backend/internal/margin"
	"github.com/pledgerail/backend/internal/middleware"
	"github.com/pledgerail/backend/internal/payments"
	"github.com/pledgerail/backend/internal/portability"
	"github.com/pledgerail/backend/internal/shared"
)

func (s *Server) routes() {
	app := s.app
	d := app.Deps
	R := shared.Role("")
	_ = R

	s.mux.HandleFunc("GET /health", func(w http.ResponseWriter, r *http.Request) {
		write(w, r, 200, map[string]string{"status": "ok"}, nil)
	})
	s.mux.HandleFunc("GET /ready", func(w http.ResponseWriter, r *http.Request) {
		if err := d.Store.Backend.Ping(r.Context()); err != nil {
			middleware.WriteError(w, r.Context(), shared.Err(503, "NOT_READY", "database unavailable"))
			return
		}
		write(w, r, 200, map[string]string{"status": "ready"}, nil)
	})

	// --- auth ---
	s.public("POST /api/v1/auth/login", func(r *http.Request) (int, any, error) {
		var b struct{ Email, Password string }
		if err := decode(r, &b); err != nil {
			return 0, nil, err
		}
		res, err := d.Auth.Login(r.Context(), b.Email, b.Password)
		return 200, res, err
	})
	s.public("POST /api/v1/auth/register", func(r *http.Request) (int, any, error) {
		var b struct{ Name, Email, Password string }
		if err := decode(r, &b); err != nil {
			return 0, nil, err
		}
		u, err := d.Auth.Register(r.Context(), b.Name, b.Email, b.Password)
		return 201, u, err
	})
	s.route("GET /api/v1/auth/me", anyRole, func(r *http.Request, a shared.Actor) (int, any, any, error) {
		u, err := d.Auth.Me(r.Context(), a.UserID)
		return 200, u, nil, err
	})
	s.route("GET /api/v1/lenders", anyRole, func(r *http.Request, a shared.Actor) (int, any, any, error) {
		os, err := d.Store.Orgs.List(r.Context(), func(o shared.Organisation) bool { return o.OrganisationType == shared.OrgLender })
		return 200, os, nil, err
	})

	// --- borrower ---
	s.route("GET /api/v1/borrower/dashboard", borrowerR, func(r *http.Request, a shared.Actor) (int, any, any, error) {
		v, err := app.Borrower.Dashboard(r.Context(), a.UserID)
		return 200, v, nil, err
	})
	s.route("GET /api/v1/borrower/assets", borrowerR, func(r *http.Request, a shared.Actor) (int, any, any, error) {
		v, err := app.Collat.Assets(r.Context())
		if err != nil {
			return 0, nil, nil, err
		}
		return page(v, func(x shared.Asset) time.Time { return x.PriceTimestamp }, r)
	})
	s.route("GET /api/v1/borrower/collateral", borrowerR, func(r *http.Request, a shared.Actor) (int, any, any, error) {
		v, err := app.Collat.Positions(r.Context(), a.UserID)
		if err != nil {
			return 0, nil, nil, err
		}
		return page(v, func(x shared.CollateralPosition) time.Time { return x.CreatedAt }, r)
	})
	s.route("GET /api/v1/borrower/credit-lines", borrowerR, func(r *http.Request, a shared.Actor) (int, any, any, error) {
		v, err := app.Lines.List(r.Context(), a)
		if err != nil {
			return 0, nil, nil, err
		}
		return page(v, func(x shared.CreditLine) time.Time { return x.CreatedAt }, r)
	})
	s.route("GET /api/v1/borrower/transactions", borrowerR, func(r *http.Request, a shared.Actor) (int, any, any, error) {
		v, err := app.Payments.List(r.Context(), a)
		if err != nil {
			return 0, nil, nil, err
		}
		return page(v, func(x shared.Payment) time.Time { return x.Timestamp }, r)
	})
	s.route("GET /api/v1/borrower/notifications", borrowerR, func(r *http.Request, a shared.Actor) (int, any, any, error) {
		v, err := d.Notify.ForUser(r.Context(), a.UserID, a.OrgID)
		if err != nil {
			return 0, nil, nil, err
		}
		return page(v, func(x shared.Notification) time.Time { return x.CreatedAt }, r)
	})

	// --- pledges ---
	s.route("POST /api/v1/pledges", borrowerR, func(r *http.Request, a shared.Actor) (int, any, any, error) {
		var b collateral.PledgeRequest
		if err := decode(r, &b); err != nil {
			return 0, nil, nil, err
		}
		p, tx, err := app.Collat.CreatePledge(r.Context(), a, b)
		return 201, map[string]any{"pledge": p, "ledger_tx": tx}, nil, err
	})
	s.route("POST /api/v1/pledges/preview", borrowerR, func(r *http.Request, a shared.Actor) (int, any, any, error) {
		var b struct {
			PositionID string `json:"position_id"`
			Units      int64  `json:"units"`
		}
		if err := decode(r, &b); err != nil {
			return 0, nil, nil, err
		}
		v, err := app.Collat.Preview(r.Context(), a, b.PositionID, b.Units)
		return 200, v, nil, err
	})
	s.route("GET /api/v1/pledges", []shared.Role{shared.RoleBorrower, shared.RoleCustodian, shared.RoleLender, shared.RoleAdmin}, func(r *http.Request, a shared.Actor) (int, any, any, error) {
		v, err := app.Collat.ListPledges(r.Context(), a)
		if err != nil {
			return 0, nil, nil, err
		}
		return page(v, func(x shared.Pledge) time.Time { return x.CreatedAt }, r)
	})
	s.route("GET /api/v1/pledges/{id}", []shared.Role{shared.RoleBorrower, shared.RoleCustodian, shared.RoleLender, shared.RoleAdmin}, func(r *http.Request, a shared.Actor) (int, any, any, error) {
		v, err := app.Collat.GetPledge(r.Context(), a, r.PathValue("id"))
		return 200, v, nil, err
	})
	s.route("POST /api/v1/pledges/{id}/custodian-approve", custR, func(r *http.Request, a shared.Actor) (int, any, any, error) {
		p, tx, err := app.Collat.CustodianApprove(r.Context(), a, r.PathValue("id"))
		return 200, map[string]any{"pledge": p, "ledger_tx": tx}, nil, err
	})
	s.route("POST /api/v1/pledges/{id}/release", []shared.Role{shared.RoleBorrower, shared.RoleCustodian}, func(r *http.Request, a shared.Actor) (int, any, any, error) {
		p, tx, err := app.Collat.Release(r.Context(), a, r.PathValue("id"))
		return 200, map[string]any{"pledge": p, "ledger_tx": tx}, nil, err
	})
	s.route("GET /api/v1/custodian/positions", custR, func(r *http.Request, a shared.Actor) (int, any, any, error) {
		v, err := app.Collat.CustodianPositions(r.Context(), a.OrgID)
		if err != nil {
			return 0, nil, nil, err
		}
		return page(v, func(x shared.CollateralPosition) time.Time { return x.CreatedAt }, r)
	})

	// --- credit lines ---
	s.route("POST /api/v1/credit-lines", lenderR, func(r *http.Request, a shared.Actor) (int, any, any, error) {
		var b creditline.CreateRequest
		if err := decode(r, &b); err != nil {
			return 0, nil, nil, err
		}
		l, err := app.Lines.Create(r.Context(), a, b)
		return 201, l, nil, err
	})
	s.route("GET /api/v1/credit-lines", []shared.Role{shared.RoleBorrower, shared.RoleLender, shared.RoleAdmin}, func(r *http.Request, a shared.Actor) (int, any, any, error) {
		v, err := app.Lines.List(r.Context(), a)
		if err != nil {
			return 0, nil, nil, err
		}
		return page(v, func(x shared.CreditLine) time.Time { return x.CreatedAt }, r)
	})
	s.route("GET /api/v1/credit-lines/{id}", []shared.Role{shared.RoleBorrower, shared.RoleLender, shared.RoleAdmin}, func(r *http.Request, a shared.Actor) (int, any, any, error) {
		v, err := app.Lines.Get(r.Context(), a, r.PathValue("id"))
		return 200, v, nil, err
	})
	s.route("POST /api/v1/credit-lines/{id}/activate", lenderR, func(r *http.Request, a shared.Actor) (int, any, any, error) {
		v, err := app.Lines.Activate(r.Context(), a, r.PathValue("id"))
		return 200, v, nil, err
	})
	s.route("POST /api/v1/credit-lines/{id}/freeze", lenderR, func(r *http.Request, a shared.Actor) (int, any, any, error) {
		v, err := app.Lines.Freeze(r.Context(), a, r.PathValue("id"))
		return 200, v, nil, err
	})
	s.route("POST /api/v1/credit-lines/{id}/repay", borrowerR, func(r *http.Request, a shared.Actor) (int, any, any, error) {
		var b struct {
			ID     string `json:"id"`
			Amount int64  `json:"amount"`
		}
		if err := decode(r, &b); err != nil {
			return 0, nil, nil, err
		}
		if err := bodyIDMatchesPath(r, "id", b.ID); err != nil {
			return 0, nil, nil, err
		}
		l, ev, err := app.Lines.Repay(r.Context(), a, r.PathValue("id"), b.Amount)
		return 200, map[string]any{"credit_line": l, "margin_event": ev}, nil, err
	})

	// --- payments ---
	s.route("POST /api/v1/payments", borrowerR, func(r *http.Request, a shared.Actor) (int, any, any, error) {
		var b payments.PayRequest
		if err := decode(r, &b); err != nil {
			return 0, nil, nil, err
		}
		res, err := app.Payments.Pay(r.Context(), a, b)
		if err != nil {
			return 0, nil, nil, err
		}
		st := 201
		if res.Replayed {
			st = 200
		} else if res.Payment.Status == shared.PayRejected {
			st = 422 // rejected payments are returned with their reason
		}
		return st, res, nil, nil
	})
	s.route("GET /api/v1/payments", []shared.Role{shared.RoleBorrower, shared.RoleAdmin}, func(r *http.Request, a shared.Actor) (int, any, any, error) {
		v, err := app.Payments.List(r.Context(), a)
		if err != nil {
			return 0, nil, nil, err
		}
		return page(v, func(x shared.Payment) time.Time { return x.Timestamp }, r)
	})
	s.route("GET /api/v1/payments/{id}", []shared.Role{shared.RoleBorrower, shared.RoleAdmin}, func(r *http.Request, a shared.Actor) (int, any, any, error) {
		v, err := app.Payments.Get(r.Context(), a, r.PathValue("id"))
		return 200, v, nil, err
	})

	// --- margin ---
	mroles := []shared.Role{shared.RoleBorrower, shared.RoleLender, shared.RoleAdmin}
	s.route("GET /api/v1/margin/events", mroles, func(r *http.Request, a shared.Actor) (int, any, any, error) {
		v, err := app.Margin.Events(r.Context(), a)
		if err != nil {
			return 0, nil, nil, err
		}
		return page(v, func(x shared.MarginEvent) time.Time { return x.EventTimestamp }, r)
	})
	s.route("GET /api/v1/margin/events/{id}", mroles, func(r *http.Request, a shared.Actor) (int, any, any, error) {
		v, err := app.Margin.Event(r.Context(), a, r.PathValue("id"))
		return 200, v, nil, err
	})
	s.mux.HandleFunc("POST /api/v1/margin/revalue", s.revalue)
	s.mux.HandleFunc("GET /api/v1/margin/exposures", func(w http.ResponseWriter, r *http.Request) {
		if !middleware.ServiceKeyValid(r, d.Cfg.RiskEngineSecret) {
			middleware.WriteError(w, r.Context(), shared.Unauthorized("risk engine key required"))
			return
		}
		v, err := app.Margin.Exposures(r.Context())
		if err != nil {
			middleware.WriteError(w, r.Context(), err)
			return
		}
		write(w, r, 200, v, nil)
	})
	s.route("POST /api/v1/margin/{creditLineId}/cure", borrowerR, func(r *http.Request, a shared.Actor) (int, any, any, error) {
		var b struct {
			ID string `json:"id"`
			margin.CureRequest
		}
		if err := decode(r, &b); err != nil {
			return 0, nil, nil, err
		}
		if err := bodyIDMatchesPath(r, "creditLineId", b.ID); err != nil {
			return 0, nil, nil, err
		}
		v, err := app.Margin.Cure(r.Context(), a, r.PathValue("creditLineId"), b.CureRequest)
		return 200, v, nil, err
	})
	s.route("POST /api/v1/margin/{creditLineId}/add-collateral", borrowerR, func(r *http.Request, a shared.Actor) (int, any, any, error) {
		var b struct {
			ID       string `json:"id"`
			PledgeID string `json:"pledge_id"`
		}
		if err := decode(r, &b); err != nil {
			return 0, nil, nil, err
		}
		if err := bodyIDMatchesPath(r, "creditLineId", b.ID); err != nil {
			return 0, nil, nil, err
		}
		v, err := app.Margin.Cure(r.Context(), a, r.PathValue("creditLineId"), margin.CureRequest{Method: "ADD_COLLATERAL", PledgeID: b.PledgeID})
		return 200, v, nil, err
	})

	// --- liquidation ---
	lroles := []shared.Role{shared.RoleBorrower, shared.RoleLender, shared.RoleCustodian, shared.RoleAdmin}
	s.route("GET /api/v1/liquidations", lroles, func(r *http.Request, a shared.Actor) (int, any, any, error) {
		v, err := app.Liq.List(r.Context(), a)
		if err != nil {
			return 0, nil, nil, err
		}
		return page(v, func(x shared.Liquidation) time.Time { return x.CreatedAt }, r)
	})
	s.route("POST /api/v1/liquidations/{id}/approve", []shared.Role{shared.RoleLender, shared.RoleCustodian}, func(r *http.Request, a shared.Actor) (int, any, any, error) {
		v, err := app.Liq.Approve(r.Context(), a, r.PathValue("id"))
		return 200, v, nil, err
	})
	s.route("POST /api/v1/liquidations/{id}/execute", lenderR, func(r *http.Request, a shared.Actor) (int, any, any, error) {
		v, err := app.Liq.Execute(r.Context(), a, r.PathValue("id"))
		return 200, v, nil, err
	})
	s.route("POST /api/v1/liquidations/{id}/custodian-confirm", custR, func(r *http.Request, a shared.Actor) (int, any, any, error) {
		var b struct {
			ID             string `json:"id"`
			ProceedsAmount int64  `json:"proceeds_amount"`
		}
		if err := decode(r, &b); err != nil {
			return 0, nil, nil, err
		}
		if err := bodyIDMatchesPath(r, "id", b.ID); err != nil {
			return 0, nil, nil, err
		}
		v, err := app.Liq.CustodianConfirm(r.Context(), a, r.PathValue("id"), b.ProceedsAmount)
		return 200, v, nil, err
	})

	// --- portability ---
	s.route("POST /api/v1/portability", borrowerR, func(r *http.Request, a shared.Actor) (int, any, any, error) {
		var b portability.CreateRequest
		if err := decode(r, &b); err != nil {
			return 0, nil, nil, err
		}
		v, err := app.Port.Create(r.Context(), a, b)
		return 201, v, nil, err
	})
	s.route("GET /api/v1/portability", lroles, func(r *http.Request, a shared.Actor) (int, any, any, error) {
		v, err := app.Port.List(r.Context(), a)
		if err != nil {
			return 0, nil, nil, err
		}
		return page(v, func(x shared.PortabilityRequest) time.Time { return x.CreatedAt }, r)
	})
	s.route("POST /api/v1/portability/{id}/approve", []shared.Role{shared.RoleLender, shared.RoleCustodian}, func(r *http.Request, a shared.Actor) (int, any, any, error) {
		v, err := app.Port.Approve(r.Context(), a, r.PathValue("id"))
		return 200, v, nil, err
	})
	s.route("POST /api/v1/portability/{id}/complete", []shared.Role{shared.RoleBorrower, shared.RoleLender, shared.RoleAdmin}, func(r *http.Request, a shared.Actor) (int, any, any, error) {
		v, err := app.Port.Complete(r.Context(), a, r.PathValue("id"))
		return 200, v, nil, err
	})

	// --- lender console ---
	s.route("GET /api/v1/lender/dashboard", lenderAdm, func(r *http.Request, a shared.Actor) (int, any, any, error) {
		v, err := app.Borrower.LenderDashboard(r.Context(), a.OrgID)
		return 200, v, nil, err
	})
	s.route("GET /api/v1/lender/credit-lines", lenderAdm, func(r *http.Request, a shared.Actor) (int, any, any, error) {
		v, err := app.Borrower.LenderLines(r.Context(), a.OrgID)
		if err != nil {
			return 0, nil, nil, err
		}
		if st := r.URL.Query().Get("margin_state"); st != "" {
			f := v[:0]
			for _, l := range v {
				if string(l.MarginState) == st {
					f = append(f, l)
				}
			}
			v = f
		}
		if sb := r.URL.Query().Get("sort"); sb == "ltv" {
			sort.Slice(v, func(i, j int) bool { return v[i].CurrentLTV > v[j].CurrentLTV })
		}
		return page(v, func(x shared.CreditLine) time.Time { return x.CreatedAt }, r)
	})
	s.route("GET /api/v1/lender/exposures", lenderAdm, func(r *http.Request, a shared.Actor) (int, any, any, error) {
		v, err := app.Borrower.LenderExposures(r.Context(), a.OrgID)
		return 200, v, nil, err
	})
	s.route("GET /api/v1/lender/margin-events", lenderAdm, func(r *http.Request, a shared.Actor) (int, any, any, error) {
		v, err := app.Margin.Events(r.Context(), a)
		if err != nil {
			return 0, nil, nil, err
		}
		return page(v, func(x shared.MarginEvent) time.Time { return x.EventTimestamp }, r)
	})
	s.route("GET /api/v1/lender/risk-summary", lenderAdm, func(r *http.Request, a shared.Actor) (int, any, any, error) {
		v, err := app.Borrower.RiskSummary(r.Context(), a.OrgID, d.Cfg.RiskParams)
		return 200, v, nil, err
	})

	// --- cross-organisation, read-only supervisor projections ---
	s.route("GET /api/v1/admin/supervisor/{kind}", []shared.Role{shared.RoleAdmin}, func(r *http.Request, a shared.Actor) (int, any, any, error) {
		pageNumber, _ := strconv.Atoi(r.URL.Query().Get("page"))
		pageSize, _ := strconv.Atoi(r.URL.Query().Get("page_size"))
		v, meta, err := app.Views.List(r.Context(), r.PathValue("kind"), r.URL.Query().Get("lender_id"), pageNumber, pageSize)
		return http.StatusOK, v, meta, err
	})

	// --- prices ---
	s.route("POST /api/v1/prices", []shared.Role{shared.RolePricePublisher}, func(r *http.Request, a shared.Actor) (int, any, any, error) {
		var b collateral.PriceRequest
		if err := decode(r, &b); err != nil {
			return 0, nil, nil, err
		}
		att, tx, err := app.Prices.Submit(r.Context(), a, b)
		if err != nil {
			return 0, nil, nil, err
		}
		if app.Prices.OnAccepted != nil {
			app.Prices.OnAccepted(r.Context(), att)
		}
		return 201, map[string]any{"attestation": att, "ledger_tx": tx}, nil, nil
	})
	s.route("GET /api/v1/prices", anyRole, func(r *http.Request, a shared.Actor) (int, any, any, error) {
		v, err := app.Prices.Latest(r.Context())
		return 200, v, nil, err
	})
	s.route("GET /api/v1/prices/{assetId}/history", anyRole, func(r *http.Request, a shared.Actor) (int, any, any, error) {
		v, err := app.Prices.History(r.Context(), r.PathValue("assetId"))
		if err != nil {
			return 0, nil, nil, err
		}
		return page(v, func(x shared.PriceAttestation) time.Time { return x.Timestamp }, r)
	})
}

// revalue accepts either a risk-engine event (service key) or a manual lender/admin trigger (JWT).
func (s *Server) revalue(w http.ResponseWriter, r *http.Request) {
	app := s.app
	ctx := r.Context()
	if middleware.ServiceKeyValid(r, app.Deps.Cfg.RiskEngineSecret) {
		var b margin.RevalueRequest
		if err := decode(r, &b); err != nil {
			middleware.WriteError(w, ctx, err)
			return
		}
		ctx = shared.WithActor(ctx, shared.Actor{UserID: "risk-engine", Role: shared.RoleAdmin, OrgID: "risk-engine", RequestID: middleware.RequestIDFrom(ctx)})
		ack, err := app.Margin.Process(ctx, b)
		if err != nil {
			middleware.WriteError(w, ctx, err)
			return
		}
		write(w, r, 200, ack, nil)
		return
	}
	middleware.RBAC(app.Deps.Auth, lenderAdm, func(w http.ResponseWriter, r *http.Request, a shared.Actor) {
		var b struct {
			CreditLineID string `json:"credit_line_id"`
		}
		if err := decode(r, &b); err != nil || b.CreditLineID == "" {
			middleware.WriteError(w, r.Context(), shared.BadRequest("credit_line_id required (or authenticate as the risk engine)"))
			return
		}
		l, err := app.Margin.RevalueLine(r.Context(), a, b.CreditLineID)
		if err != nil {
			middleware.WriteError(w, r.Context(), err)
			return
		}
		write(w, r, 200, l, nil)
	})(w, r)
}

var _ = creditline.CanSee
