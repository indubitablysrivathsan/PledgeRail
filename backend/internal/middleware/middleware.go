package middleware

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"log/slog"
	"net/http"
	"runtime/debug"
	"slices"
	"strings"
	"time"

	"github.com/pledgerail/backend/internal/auth"
	"github.com/pledgerail/backend/internal/shared"
)

type statusWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusWriter) WriteHeader(c int) { w.status = c; w.ResponseWriter.WriteHeader(c) }

type ridKey struct{}

func RequestIDFrom(ctx context.Context) string { s, _ := ctx.Value(ridKey{}).(string); return s }

// WriteError renders the standard error envelope.
func WriteError(w http.ResponseWriter, ctx context.Context, err error) {
	ae := shared.AsAppError(err)
	if ae.Status >= 500 {
		slog.Error("request failed", "err", err, "request_id", RequestIDFrom(ctx))
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(ae.Status)
	_ = json.NewEncoder(w).Encode(map[string]any{"error": ae, "request_id": RequestIDFrom(ctx)})
}

func Chain(h http.Handler, origins []string) http.Handler {
	return requestID(logger(recoverer(cors(origins, h))))
}

func requestID(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := r.Header.Get("X-Request-ID")
		if id == "" || len(id) > 64 {
			id = shared.NewID()
		}
		w.Header().Set("X-Request-ID", id)
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), ridKey{}, id)))
	})
}

func logger(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sw := &statusWriter{ResponseWriter: w, status: 200}
		t := time.Now()
		next.ServeHTTP(sw, r)
		slog.Info("http", "method", r.Method, "path", r.URL.Path, "status", sw.status, "ms", time.Since(t).Milliseconds(), "request_id", RequestIDFrom(r.Context()))
	})
}

func recoverer(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if v := recover(); v != nil {
				slog.Error("panic", "value", v, "stack", string(debug.Stack()))
				WriteError(w, r.Context(), shared.Err(500, "INTERNAL", "internal error"))
			}
		}()
		next.ServeHTTP(w, r)
	})
}

func cors(origins []string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if o := r.Header.Get("Origin"); o != "" && slices.Contains(origins, o) {
			w.Header().Set("Access-Control-Allow-Origin", o)
			w.Header().Set("Vary", "Origin")
			w.Header().Set("Access-Control-Allow-Headers", "Authorization, Content-Type, X-Request-ID")
			w.Header().Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
		}
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// Authenticate resolves the bearer token to an Actor.
func Authenticate(svc *auth.Service, r *http.Request) (shared.Actor, error) {
	h := r.Header.Get("Authorization")
	if !strings.HasPrefix(h, "Bearer ") {
		return shared.Actor{}, shared.Unauthorized("missing bearer token")
	}
	c, err := svc.Verify(strings.TrimPrefix(h, "Bearer "))
	if err != nil {
		return shared.Actor{}, err
	}
	return shared.Actor{UserID: c.Sub, Role: c.Role, OrgID: c.Org, Email: c.Email, RequestID: RequestIDFrom(r.Context())}, nil
}

// RBAC wraps a handler requiring an authenticated user with one of the roles (none = any role).
func RBAC(svc *auth.Service, roles []shared.Role, next func(http.ResponseWriter, *http.Request, shared.Actor)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		a, err := Authenticate(svc, r)
		if err != nil {
			WriteError(w, r.Context(), err)
			return
		}
		if len(roles) > 0 && !slices.Contains(roles, a.Role) {
			WriteError(w, r.Context(), shared.Forbidden("role "+string(a.Role)+" is not permitted for this operation"))
			return
		}
		next(w, r.WithContext(shared.WithActor(r.Context(), a)), a)
	}
}

func ServiceKeyValid(r *http.Request, secret string) bool {
	k := r.Header.Get("X-Risk-Engine-Key")
	return secret != "" && k != "" && subtle.ConstantTimeCompare([]byte(k), []byte(secret)) == 1
}
