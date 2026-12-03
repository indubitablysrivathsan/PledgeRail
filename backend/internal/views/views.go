// Package views provides read-only, cross-organisation supervisor projections.
// PostgreSQL mode filters and paginates in SQL over the JSONB entity documents;
// memory mode mirrors the same view for the local demo.
package views

import (
	"context"
	"database/sql"
	"encoding/json"
	"sort"
	"strings"
	"time"

	"github.com/pledgerail/backend/internal/repository"
	"github.com/pledgerail/backend/internal/shared"
)

const defaultPageSize = 25
const maxPageSize = 100

type Service struct {
	store *repository.Store
	db    *sql.DB
}

type databaseProvider interface {
	DB() *sql.DB
}

func New(store *repository.Store) *Service {
	s := &Service{store: store}
	if provider, ok := store.Backend.(databaseProvider); ok {
		s.db = provider.DB()
	}
	return s
}

// List returns one of the allow-listed supervisor projections. Page sizes are
// capped before reaching SQL so the endpoint cannot request an unbounded page.
func (s *Service) List(ctx context.Context, kind, lenderID string, page, pageSize int) ([]json.RawMessage, repository.Page, error) {
	page, pageSize = normalizePage(page, pageSize)
	if s.db != nil {
		return s.listSQL(ctx, kind, lenderID, page, pageSize)
	}
	return s.listMemory(ctx, kind, lenderID, page, pageSize)
}

func normalizePage(page, pageSize int) (int, int) {
	if page < 1 {
		page = 1
	}
	if pageSize < 1 {
		pageSize = defaultPageSize
	}
	if pageSize > maxPageSize {
		pageSize = maxPageSize
	}
	return page, pageSize
}

type querySpec struct {
	selectData string
	from       string
	filter     string
	orderBy    string
}

func queryFor(kind string) (querySpec, error) {
	switch kind {
	case "credit-lines":
		return querySpec{"c.data", "credit_lines c", "c.data->>'lender_id' = $1", "c.created_at DESC, c.id DESC"}, nil
	case "margin-events":
		return querySpec{"e.data", "margin_events e", "e.data->>'lender_id' = $1", "e.created_at DESC, e.id DESC"}, nil
	case "liquidations":
		return querySpec{"l.data", "liquidations l", "l.data->>'lender_id' = $1", "l.created_at DESC, l.id DESC"}, nil
	case "portability-requests":
		return querySpec{"p.data", "portability_requests p", "(p.data->>'source_lender_id' = $1 OR p.data->>'destination_lender_id' = $1)", "p.created_at DESC, p.id DESC"}, nil
	case "payments":
		return querySpec{
			"CASE WHEN cl.data->>'lender_id' IS NULL THEN p.data ELSE jsonb_set(p.data, '{lender_id}', to_jsonb(cl.data->>'lender_id'), true) END",
			"payments p LEFT JOIN credit_lines cl ON cl.id::text = p.data->>'credit_line_id'",
			"cl.data->>'lender_id' = $1", "p.created_at DESC, p.id DESC",
		}, nil
	case "ledger-transactions":
		const joins = `ledger_transactions tx
			LEFT JOIN credit_lines cl ON tx.data->>'entity_type' = 'credit_line' AND cl.id::text = tx.data->>'entity_id'
			LEFT JOIN pledges pl ON tx.data->>'entity_type' = 'pledge' AND pl.id::text = tx.data->>'entity_id'
			LEFT JOIN payments pay ON tx.data->>'entity_type' = 'payment' AND pay.id::text = tx.data->>'entity_id'
			LEFT JOIN credit_lines payline ON payline.id::text = pay.data->>'credit_line_id'
			LEFT JOIN liquidations liq ON tx.data->>'entity_type' = 'liquidation' AND liq.id::text = tx.data->>'entity_id'
			LEFT JOIN margin_events me ON tx.data->>'entity_type' = 'margin_event' AND me.id::text = tx.data->>'entity_id'
			LEFT JOIN portability_requests port ON tx.data->>'entity_type' IN ('portability', 'portability_request') AND port.id::text = tx.data->>'entity_id'`
		const lender = "COALESCE(cl.data->>'lender_id', pl.data->>'lender_id', payline.data->>'lender_id', liq.data->>'lender_id', me.data->>'lender_id', port.data->>'source_lender_id', port.data->>'destination_lender_id')"
		return querySpec{
			"CASE WHEN " + lender + " IS NULL THEN tx.data ELSE jsonb_set(tx.data, '{lender_id}', to_jsonb(" + lender + "), true) END",
			joins,
			"(" + lender + ") = $1 OR (port.data->>'destination_lender_id' = $1)",
			"tx.created_at DESC, tx.id DESC",
		}, nil
	default:
		return querySpec{}, shared.BadRequest("unknown supervisor view")
	}
}

func (s *Service) listSQL(ctx context.Context, kind, lenderID string, page, pageSize int) ([]json.RawMessage, repository.Page, error) {
	spec, err := queryFor(kind)
	if err != nil {
		return nil, repository.Page{}, err
	}
	where := ""
	countArgs := []any{}
	pageArgs := []any{pageSize, pageOffset(page, pageSize, int(^uint(0)>>1))}
	limitParam, offsetParam := "$1", "$2"
	if lenderID != "" {
		where = " WHERE " + spec.filter
		countArgs = []any{lenderID}
		pageArgs = []any{lenderID, pageSize, pageOffset(page, pageSize, int(^uint(0)>>1))}
		limitParam, offsetParam = "$2", "$3"
	}
	var total int
	if err := s.db.QueryRowContext(ctx, "SELECT count(*) FROM "+spec.from+where, countArgs...).Scan(&total); err != nil {
		return nil, repository.Page{}, err
	}
	query := "SELECT " + spec.selectData + " FROM " + spec.from + where + " ORDER BY " + spec.orderBy + " LIMIT " + limitParam + " OFFSET " + offsetParam
	rows, err := s.db.QueryContext(ctx, query, pageArgs...)
	if err != nil {
		return nil, repository.Page{}, err
	}
	defer rows.Close()
	result := make([]json.RawMessage, 0, pageSize)
	for rows.Next() {
		var raw []byte
		if err := rows.Scan(&raw); err != nil {
			return nil, repository.Page{}, err
		}
		result = append(result, append(json.RawMessage(nil), raw...))
	}
	if err := rows.Err(); err != nil {
		return nil, repository.Page{}, err
	}
	return result, repository.Page{Page: page, PageSize: pageSize, Total: total}, nil
}

func pageOffset(page, pageSize, maxInt int) int {
	if page-1 > maxInt/pageSize {
		return maxInt
	}
	return (page - 1) * pageSize
}

type memoryRecord struct {
	data      json.RawMessage
	createdAt time.Time
	lenders   []string
}

func (s *Service) listMemory(ctx context.Context, kind, lenderID string, page, pageSize int) ([]json.RawMessage, repository.Page, error) {
	all := make([]memoryRecord, 0)
	add := func(value any, createdAt time.Time, lenderIDs ...string) error {
		b, err := json.Marshal(value)
		if err != nil {
			return err
		}
		lenders := compact(lenderIDs)
		if len(lenders) > 0 {
			var object map[string]any
			if err := json.Unmarshal(b, &object); err != nil {
				return err
			}
			if _, exists := object["lender_id"]; !exists {
				object["lender_id"] = lenders[0]
			}
			b, err = json.Marshal(object)
			if err != nil {
				return err
			}
		}
		all = append(all, memoryRecord{json.RawMessage(b), createdAt, lenders})
		return nil
	}

	switch kind {
	case "credit-lines":
		items, err := s.store.Lines.List(ctx, nil)
		if err != nil {
			return nil, repository.Page{}, err
		}
		for _, v := range items {
			if err := add(v, v.CreatedAt, v.LenderID); err != nil {
				return nil, repository.Page{}, err
			}
		}
	case "margin-events":
		items, err := s.store.MarginEvents.List(ctx, nil)
		if err != nil {
			return nil, repository.Page{}, err
		}
		for _, v := range items {
			if err := add(v, v.EventTimestamp, v.LenderID); err != nil {
				return nil, repository.Page{}, err
			}
		}
	case "liquidations":
		items, err := s.store.Liquidations.List(ctx, nil)
		if err != nil {
			return nil, repository.Page{}, err
		}
		for _, v := range items {
			if err := add(v, v.CreatedAt, v.LenderID); err != nil {
				return nil, repository.Page{}, err
			}
		}
	case "portability-requests":
		items, err := s.store.Portability.List(ctx, nil)
		if err != nil {
			return nil, repository.Page{}, err
		}
		for _, v := range items {
			if err := add(v, v.CreatedAt, v.SourceLenderID, v.DestinationLenderID); err != nil {
				return nil, repository.Page{}, err
			}
		}
	case "payments":
		items, err := s.store.Payments.List(ctx, nil)
		if err != nil {
			return nil, repository.Page{}, err
		}
		for _, v := range items {
			l, ok, err := s.store.Lines.Get(ctx, v.CreditLineID)
			if err != nil {
				return nil, repository.Page{}, err
			}
			if ok {
				err = add(v, v.Timestamp, l.LenderID)
			} else {
				err = add(v, v.Timestamp)
			}
			if err != nil {
				return nil, repository.Page{}, err
			}
		}
	case "ledger-transactions":
		items, err := s.store.LedgerTxs.List(ctx, nil)
		if err != nil {
			return nil, repository.Page{}, err
		}
		for _, v := range items {
			lenders, err := s.lendersForTransaction(ctx, v)
			if err != nil {
				return nil, repository.Page{}, err
			}
			if err := add(v, v.CreatedAt, lenders...); err != nil {
				return nil, repository.Page{}, err
			}
		}
	default:
		return nil, repository.Page{}, shared.BadRequest("unknown supervisor view")
	}

	filtered := all[:0]
	for _, record := range all {
		if lenderID == "" || contains(record.lenders, lenderID) {
			filtered = append(filtered, record)
		}
	}
	sort.SliceStable(filtered, func(i, j int) bool { return filtered[i].createdAt.After(filtered[j].createdAt) })
	total := len(filtered)
	start := pageOffset(page, pageSize, total)
	if start > total {
		start = total
	}
	end := start + pageSize
	if end > total {
		end = total
	}
	result := make([]json.RawMessage, 0, end-start)
	for _, record := range filtered[start:end] {
		result = append(result, record.data)
	}
	return result, repository.Page{Page: page, PageSize: pageSize, Total: total}, nil
}

func (s *Service) lendersForTransaction(ctx context.Context, tx shared.LedgerTransaction) ([]string, error) {
	switch strings.ToLower(tx.EntityType) {
	case "credit_line":
		v, ok, err := s.store.Lines.Get(ctx, tx.EntityID)
		if err != nil || !ok {
			return nil, err
		}
		return []string{v.LenderID}, nil
	case "pledge":
		v, ok, err := s.store.Pledges.Get(ctx, tx.EntityID)
		if err != nil || !ok {
			return nil, err
		}
		return []string{v.LenderID}, nil
	case "payment":
		v, ok, err := s.store.Payments.Get(ctx, tx.EntityID)
		if err != nil || !ok {
			return nil, err
		}
		if !ok {
			return nil, nil
		}
		l, lineOK, err := s.store.Lines.Get(ctx, v.CreditLineID)
		if err != nil || !lineOK {
			return nil, err
		}
		return []string{l.LenderID}, nil
	case "liquidation":
		v, ok, err := s.store.Liquidations.Get(ctx, tx.EntityID)
		if err != nil || !ok {
			return nil, err
		}
		return []string{v.LenderID}, nil
	case "margin_event":
		v, ok, err := s.store.MarginEvents.Get(ctx, tx.EntityID)
		if err != nil || !ok {
			return nil, err
		}
		return []string{v.LenderID}, nil
	case "portability", "portability_request":
		v, ok, err := s.store.Portability.Get(ctx, tx.EntityID)
		if err != nil || !ok {
			return nil, err
		}
		return []string{v.SourceLenderID, v.DestinationLenderID}, nil
	default:
		return nil, nil
	}
}

func compact(values []string) []string {
	out := make([]string, 0, len(values))
	seen := make(map[string]bool, len(values))
	for _, value := range values {
		if value != "" && !seen[value] {
			out = append(out, value)
			seen[value] = true
		}
	}
	return out
}

func contains(values []string, needle string) bool {
	for _, value := range values {
		if value == needle {
			return true
		}
	}
	return false
}
