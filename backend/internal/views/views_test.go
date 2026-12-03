package views

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/pledgerail/backend/internal/repository"
	"github.com/pledgerail/backend/internal/shared"
)

func TestCreditLinesAreFilteredAndPaginated(t *testing.T) {
	store := repository.NewStore(repository.NewMemory())
	now := time.Now().UTC()
	for _, line := range []shared.CreditLine{
		{ID: "a-old", LenderID: "lender-a", CreatedAt: now.Add(-time.Hour)},
		{ID: "a-new", LenderID: "lender-a", CreatedAt: now},
		{ID: "b-new", LenderID: "lender-b", CreatedAt: now.Add(time.Minute)},
	} {
		if err := store.Lines.Put(context.Background(), line); err != nil {
			t.Fatal(err)
		}
	}

	rows, meta, err := New(store).List(context.Background(), "credit-lines", "lender-a", 1, 1)
	if err != nil {
		t.Fatal(err)
	}
	if meta.Total != 2 || meta.Page != 1 || meta.PageSize != 1 || len(rows) != 1 {
		t.Fatalf("unexpected page metadata or size: meta=%+v rows=%d", meta, len(rows))
	}
	var line shared.CreditLine
	if err := json.Unmarshal(rows[0], &line); err != nil {
		t.Fatal(err)
	}
	if line.ID != "a-new" {
		t.Fatalf("page 1 returned %q, want newest matching line", line.ID)
	}
}

func TestPaymentsCanBeFilteredByCreditLineLender(t *testing.T) {
	store := repository.NewStore(repository.NewMemory())
	ctx := context.Background()
	for _, line := range []shared.CreditLine{{ID: "line-a", LenderID: "lender-a"}, {ID: "line-b", LenderID: "lender-b"}} {
		if err := store.Lines.Put(ctx, line); err != nil {
			t.Fatal(err)
		}
	}
	for _, payment := range []shared.Payment{
		{ID: "pay-a", CreditLineID: "line-a", Timestamp: time.Now()},
		{ID: "pay-b", CreditLineID: "line-b", Timestamp: time.Now()},
	} {
		if err := store.Payments.Put(ctx, payment); err != nil {
			t.Fatal(err)
		}
	}

	rows, meta, err := New(store).List(ctx, "payments", "lender-a", 1, 25)
	if err != nil {
		t.Fatal(err)
	}
	if meta.Total != 1 || len(rows) != 1 {
		t.Fatalf("lender filter returned total=%d rows=%d, want one", meta.Total, len(rows))
	}
	var payment map[string]any
	if err := json.Unmarshal(rows[0], &payment); err != nil {
		t.Fatal(err)
	}
	if payment["id"] != "pay-a" || payment["lender_id"] != "lender-a" {
		t.Fatalf("payment view missing associated lender: %v", payment)
	}
}
