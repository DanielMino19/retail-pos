package catalog

import (
	"context"
	"os"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/DanielMino19/retail-pos/internal/platform"
)

func TestMergeItems(t *testing.T) {
	tests := []struct {
		name string
		in   []Item
		want []Item
	}{
		{"empty", nil, []Item{}},
		{"sums duplicates", []Item{{"b", 1}, {"a", 2}, {"b", 3}}, []Item{{"a", 2}, {"b", 4}}},
		{"sorted by id", []Item{{"z", 1}, {"m", 1}}, []Item{{"m", 1}, {"z", 1}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := mergeItems(tt.in)
			if len(got) != len(tt.want) {
				t.Fatalf("got %v want %v", got, tt.want)
			}
			for i := range got {
				if got[i] != tt.want[i] {
					t.Fatalf("got %v want %v", got, tt.want)
				}
			}
		})
	}
}

// TestStoreReserveRelease is an integration test. It is skipped unless
// CATALOG_TEST_DATABASE_URL points at an empty, disposable Postgres database.
func TestStoreReserveRelease(t *testing.T) {
	url := os.Getenv("CATALOG_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("CATALOG_TEST_DATABASE_URL not set; skipping repository test")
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

	const (
		store = "store-2"
		espr  = "00000000-0000-4000-8000-000000000001"
		order = "11111111-1111-4111-8111-111111111111"
	)
	stock := func() int32 {
		ps, err := s.Get(ctx, store, []string{espr})
		if err != nil || len(ps) != 1 {
			t.Fatalf("get: %v %v", ps, err)
		}
		return ps[0].Stock
	}
	before := stock()

	if err := s.Reserve(ctx, order, store, []Item{{espr, 2}}); err != nil {
		t.Fatal(err)
	}
	if err := s.Reserve(ctx, order, store, []Item{{espr, 2}}); err != nil { // retry
		t.Fatal(err)
	}
	if got := stock(); got != before-2 {
		t.Fatalf("stock after double reserve = %d, want %d", got, before-2)
	}
	if err := s.Release(ctx, order); err != nil {
		t.Fatal(err)
	}
	if err := s.Release(ctx, order); err != nil { // retry
		t.Fatal(err)
	}
	if got := stock(); got != before {
		t.Fatalf("stock after release = %d, want %d", got, before)
	}
	if err := s.Reserve(ctx, "22222222-2222-4222-8222-222222222222", store, []Item{{espr, before + 1}}); err == nil {
		t.Fatal("expected insufficient stock error")
	}
}
