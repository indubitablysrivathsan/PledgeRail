package notifications

import (
	"context"
	"encoding/json"
	"time"

	"github.com/pledgerail/backend/internal/ledger"
	"github.com/pledgerail/backend/internal/repository"
	"github.com/pledgerail/backend/internal/shared"
)

type Service struct {
	store *repository.Store
	Now   func() time.Time
}

func New(s *repository.Store) *Service { return &Service{store: s, Now: time.Now} }

func (s *Service) Notify(ctx context.Context, userID, orgID, kind, msg string) {
	_ = s.store.Notifications.Put(ctx, shared.Notification{ID: shared.NewID(), UserID: userID, OrgID: orgID, Kind: kind, Message: msg, CreatedAt: s.Now().UTC()})
}

func (s *Service) ForUser(ctx context.Context, userID, orgID string) ([]shared.Notification, error) {
	return s.store.Notifications.List(ctx, func(n shared.Notification) bool {
		return (n.UserID != "" && n.UserID == userID) || (n.OrgID != "" && n.OrgID == orgID)
	})
}

// Audit records a financially significant action with actor, org, request id and states.
func (s *Service) Audit(ctx context.Context, action, entityType, entityID, txID string, prev, next any) {
	a := shared.ActorFrom(ctx)
	enc := func(v any) string {
		if v == nil {
			return ""
		}
		b, _ := json.Marshal(v)
		return string(b)
	}
	_ = s.store.Audits.Put(ctx, shared.AuditLog{ID: shared.NewID(), ActorID: a.UserID, OrgID: a.OrgID, Action: action, EntityType: entityType,
		EntityID: entityID, RequestID: a.RequestID, LedgerTxID: txID, Previous: enc(prev), Result: enc(next), CreatedAt: s.Now().UTC()})
}

// RecordTx stores the ledger transaction reference/status (including failures).
func (s *Service) RecordTx(ctx context.Context, tx ledger.TxResult, entityType, entityID string) {
	if tx.Operation == "" {
		return
	}
	id := shared.NewID()
	_ = s.store.LedgerTxs.Put(ctx, shared.LedgerTransaction{ID: id, TxID: tx.TxID, Operation: tx.Operation, Status: string(tx.Status),
		EntityType: entityType, EntityID: entityID, Message: tx.Message, CreatedAt: s.Now().UTC(),
		Network: tx.Network, BlockNumber: tx.BlockNumber, ValidationCode: tx.ValidationCode})
}
