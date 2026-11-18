package deps

import (
	"context"
	"time"

	"github.com/pledgerail/backend/internal/auth"
	"github.com/pledgerail/backend/internal/config"
	"github.com/pledgerail/backend/internal/ledger"
	"github.com/pledgerail/backend/internal/notifications"
	"github.com/pledgerail/backend/internal/repository"
)

// Deps are injected into every service via constructors.
type Deps struct {
	Store  *repository.Store
	Ledger ledger.Ledger
	Auth   *auth.Service
	Notify *notifications.Service
	Cache  repository.Cache
	Cfg    config.Config
	Now    func() time.Time
}

// Tx records a ledger transaction outcome (success or failure) in the projection DB.
func (d Deps) Tx(ctx context.Context, tx ledger.TxResult, entityType, entityID string) {
	d.Notify.RecordTx(ctx, tx, entityType, entityID)
}
