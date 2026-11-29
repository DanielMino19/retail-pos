package orders

import (
	"context"
	"errors"
	"os"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/DanielMino19/retail-pos/internal/platform"
)

// TestPgRepository is an integration test. It is skipped unless
// ORDERS_TEST_DATABASE_URL points at an empty, disposable Postgres database.
func TestPgRepository(t *testing.T) {
	url := os.Getenv("ORDERS_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("ORDERS_TEST_DATABASE_URL not set; skipping repository test")
	}
	ctx := context.Background()
	if err := platform.Migrate(url, Migrations, "migrations"); err != nil {
		t.Fatal(err)
	}
	db, err := pgxpool.New(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	// Real repository + real Service, fake catalog.
	svc := NewService(NewPgRepository(db), newFakeCatalog())
	req := CreateRequest{IdempotencyKey: "pg-test-key-" + t.Name(), StoreID: "store-1", Lines: []RequestedLine{{espressoID, 2}}}

	o, replayed, err := svc.Create(ctx, req)
	if err != nil || replayed {
		t.Fatalf("create: %v replayed=%v", err, replayed)
	}
	again, replayed, err := svc.Create(ctx, req)
	if err != nil || !replayed || again.ID != o.ID {
		t.Fatalf("replay: %v %v", err, replayed)
	}

	if _, err := svc.Pay(ctx, o.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Pay(ctx, o.ID); err != nil {
		t.Fatal(err)
	}
	evs, err := svc.PendingEvents(ctx, 100)
	if err != nil {
		t.Fatal(err)
	}
	var mine []int64
	for _, e := range evs {
		if e.AggregateID == o.ID {
			mine = append(mine, e.ID)
		}
	}
	if len(mine) != 1 {
		t.Fatalf("want exactly one order.paid event, got %d", len(mine))
	}
	if err := svc.Ack(ctx, mine); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Cancel(ctx, o.ID); !errors.Is(err, ErrInvalidTransition) {
		t.Fatalf("cancel paid: %v", err)
	}
	got, err := svc.Get(ctx, o.ID)
	if err != nil || got.Status != StatusPaid || len(got.Lines) != 1 || got.TotalCents != o.TotalCents {
		t.Fatalf("get: %v %+v", err, got)
	}
}
