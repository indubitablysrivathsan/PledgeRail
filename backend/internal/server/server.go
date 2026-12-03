package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/pledgerail/backend/internal/borrower"
	"github.com/pledgerail/backend/internal/collateral"
	"github.com/pledgerail/backend/internal/creditline"
	"github.com/pledgerail/backend/internal/liquidation"
	"github.com/pledgerail/backend/internal/margin"
	"github.com/pledgerail/backend/internal/middleware"
	"github.com/pledgerail/backend/internal/payments"
	"github.com/pledgerail/backend/internal/portability"
	"github.com/pledgerail/backend/internal/repository"
	"github.com/pledgerail/backend/internal/riskclient"
	"github.com/pledgerail/backend/internal/shared"
	"github.com/pledgerail/backend/internal/shared/deps"
	"github.com/pledgerail/backend/internal/views"
)

// App wires every service; it is also used by tests and the seed command.
type App struct {
	Deps     deps.Deps
	Collat   *collateral.Service
	Prices   *collateral.PriceService
	Lines    *creditline.Service
	Payments *payments.Service
	Margin   *margin.Service
	Liq      *liquidation.Service
	Port     *portability.Service
	Borrower *borrower.Service
	Views    *views.Service
	Risk     *riskclient.Client
}

func NewApp(d deps.Deps) *App {
	a := &App{Deps: d}
	a.Collat = collateral.New(d)
	a.Prices = collateral.NewPriceService(d)
	a.Lines = creditline.New(d)
	a.Payments = payments.New(d, a.Lines)
	a.Liq = liquidation.New(d, a.Lines)
	a.Margin = margin.New(d, a.Lines, a.Liq)
	a.Port = portability.New(d)
	a.Borrower = borrower.New(d, a.Collat)
	a.Views = views.New(d.Store)
	a.Risk = riskclient.New(d.Cfg.RiskEngineURL, d.Cfg.RiskEngineSecret)
	// After the ledger commits a price: notify the risk engine; if absent/unreachable and
	// AUTO_REVALUE_ON_PRICE is set, revalue locally so correctness never depends on it.
	a.Prices.OnAccepted = func(ctx context.Context, p shared.PriceAttestation) {
		if a.Risk.Enabled() {
			err := a.Risk.PublishPrice(ctx, riskclient.PricePayload{EventID: "price-" + p.ID, AssetID: p.AssetID, Price: p.Price, Timestamp: p.Timestamp, Source: p.Source, Sequence: p.Sequence})
			if err == nil {
				return
			}
		}
		if d.Cfg.AutoRevalue {
			a.Margin.OnPriceAccepted(ctx, p)
		}
	}
	return a
}

type Server struct {
	app *App
	mux *http.ServeMux
}

func New(app *App) http.Handler {
	s := &Server{app: app, mux: http.NewServeMux()}
	s.routes()
	s.ledgerRoutes()
	return middleware.Chain(s.mux, app.Deps.Cfg.CORSOrigins)
}

type envelope struct {
	Data      any    `json:"data"`
	Meta      any    `json:"meta,omitempty"`
	RequestID string `json:"request_id"`
}

func write(w http.ResponseWriter, r *http.Request, status int, data, meta any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(envelope{data, meta, middleware.RequestIDFrom(r.Context())})
}

func decode(r *http.Request, v any) error {
	r.Body = http.MaxBytesReader(nil, r.Body, 1<<20)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		var mbe *http.MaxBytesError
		if errors.As(err, &mbe) {
			return shared.BadRequest("request body too large")
		}
		return shared.BadRequest("invalid JSON body: " + err.Error())
	}
	return nil
}

// bodyIDMatchesPath accepts an optional "id" in a request body that repeats the ID in the URL
// (the web client sends {id, ...} for actions on one record). Bodies are decoded with unknown
// fields disallowed, so routes that take a body declare the field and check it here: a
// different ID is refused, never silently ignored.
func bodyIDMatchesPath(r *http.Request, param, bodyID string) error {
	if bodyID != "" && bodyID != r.PathValue(param) {
		return shared.BadRequest("id in the request body does not match the URL")
	}
	return nil
}

type handler func(r *http.Request, a shared.Actor) (status int, data any, meta any, err error)

func (s *Server) route(pattern string, roles []shared.Role, h handler) {
	s.mux.HandleFunc(pattern, middleware.RBAC(s.app.Deps.Auth, roles, func(w http.ResponseWriter, r *http.Request, a shared.Actor) {
		st, data, meta, err := h(r, a)
		if err != nil {
			middleware.WriteError(w, r.Context(), err)
			return
		}
		write(w, r, st, data, meta)
	}))
}

func (s *Server) public(pattern string, h func(r *http.Request) (int, any, error)) {
	s.mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
		st, data, err := h(r)
		if err != nil {
			middleware.WriteError(w, r.Context(), err)
			return
		}
		write(w, r, st, data, nil)
	})
}

func page[T any](items []T, created func(T) time.Time, r *http.Request) (int, any, any, error) {
	p, m := repository.Paginate(items, created, r)
	return http.StatusOK, p, m, nil
}

var (
	anyRole   = []shared.Role{}
	borrowerR = []shared.Role{shared.RoleBorrower}
	lenderR   = []shared.Role{shared.RoleLender}
	custR     = []shared.Role{shared.RoleCustodian}
	lenderAdm = []shared.Role{shared.RoleLender, shared.RoleAdmin}
)
