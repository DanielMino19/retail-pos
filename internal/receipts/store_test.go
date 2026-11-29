package receipts

import (
	"context"
	"errors"
	"os"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/DanielMino19/retail-pos/internal/platform"
)

// TestStore is an integration test, skipped unless RECEIPTS_TEST_DATABASE_URL
// points at an empty, disposable Postgres database.
func TestStore(t *testing.T) {
	url := os.Getenv("RECEIPTS_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("RECEIPTS_TEST_DATABASE_URL not set; skipping repository test")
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
	s := NewStore(db)

	const id = "33333333-3333-4333-8333-333333333333"
	if _, err := s.Get(ctx, id); !errors.Is(err, ErrNotFound) {
		t.Fatalf("want ErrNotFound, got %v", err)
	}
	first := Receipt{Text: "first", ESCPOS: []byte{1, 2}}
	if err := s.Save(ctx, id, first); err != nil {
		t.Fatal(err)
	}
	if err := s.Save(ctx, id, Receipt{Text: "second", ESCPOS: []byte{3}}); err != nil { // duplicate delivery
		t.Fatal(err)
	}
	got, err := s.Get(ctx, id)
	if err != nil || got.Text != "first" {
		t.Fatalf("got %+v, %v", got, err)
	}
}
