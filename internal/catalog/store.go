// Package catalog implements the catalog service: products, prices and
// per-store stock, with idempotent stock reservations for orders.
package catalog

import (
	"context"
	"embed"
	"errors"
	"fmt"
	"sort"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed migrations/*.sql
var Migrations embed.FS

var ErrInsufficientStock = errors.New("insufficient stock")

// Product is a product as sold in one store.
type Product struct {
	ID         string
	SKU        string
	Name       string
	PriceCents int64
	TaxBps     int32
	Stock      int32
}

// Item is a quantity of one product.
type Item struct {
	ProductID string
	Quantity  int32
}

// Store is the Postgres-backed repository.
type Store struct {
	db *pgxpool.Pool
}

func NewStore(db *pgxpool.Pool) *Store { return &Store{db: db} }

const productSelect = `
SELECT p.id::text, p.sku, p.name, p.price_cents, p.tax_bps, s.quantity
FROM products p
JOIN store_stock s ON s.product_id = p.id AND s.store_id = $1`

func scanProducts(rows pgx.Rows) ([]Product, error) {
	defer rows.Close()
	var out []Product
	for rows.Next() {
		var p Product
		if err := rows.Scan(&p.ID, &p.SKU, &p.Name, &p.PriceCents, &p.TaxBps, &p.Stock); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// List returns every product sold in the store.
func (s *Store) List(ctx context.Context, storeID string) ([]Product, error) {
	rows, err := s.db.Query(ctx, productSelect+` ORDER BY p.name`, storeID)
	if err != nil {
		return nil, err
	}
	return scanProducts(rows)
}

// Get returns the requested products that are sold in the store.
func (s *Store) Get(ctx context.Context, storeID string, ids []string) ([]Product, error) {
	rows, err := s.db.Query(ctx, productSelect+` WHERE p.id = ANY($2::text[]::uuid[]) ORDER BY p.name`, storeID, ids)
	if err != nil {
		return nil, err
	}
	return scanProducts(rows)
}

// Reserve decrements stock for every item in a single transaction.
//
// It is idempotent per orderID: the reservation rows are inserted first with
// ON CONFLICT DO NOTHING, so a retry (or a concurrent duplicate) inserts
// nothing and returns without touching stock again.
func (s *Store) Reserve(ctx context.Context, orderID, storeID string, items []Item) error {
	items = mergeItems(items)
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx) //nolint:errcheck // no-op after commit

	for _, it := range items {
		tag, err := tx.Exec(ctx, `
			INSERT INTO stock_reservations (order_id, product_id, store_id, quantity)
			VALUES ($1, $2, $3, $4) ON CONFLICT DO NOTHING`,
			orderID, it.ProductID, storeID, it.Quantity)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return nil // already reserved: nothing to do
		}
		tag, err = tx.Exec(ctx, `
			UPDATE store_stock SET quantity = quantity - $3
			WHERE store_id = $1 AND product_id = $2 AND quantity >= $3`,
			storeID, it.ProductID, it.Quantity)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return fmt.Errorf("%w: product %s", ErrInsufficientStock, it.ProductID)
		}
	}
	return tx.Commit(ctx)
}

// Release returns reserved stock to the store. Idempotent: rows already
// released are skipped thanks to the released_at IS NULL filter.
func (s *Store) Release(ctx context.Context, orderID string) error {
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx) //nolint:errcheck

	_, err = tx.Exec(ctx, `
		WITH released AS (
			UPDATE stock_reservations SET released_at = now()
			WHERE order_id = $1 AND released_at IS NULL
			RETURNING store_id, product_id, quantity
		)
		UPDATE store_stock s SET quantity = s.quantity + r.quantity
		FROM released r
		WHERE s.store_id = r.store_id AND s.product_id = r.product_id`, orderID)
	if err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// mergeItems sums duplicate products and sorts by product id so concurrent
// reservations lock rows in the same order (avoids deadlocks).
func mergeItems(items []Item) []Item {
	sum := map[string]int32{}
	for _, it := range items {
		sum[it.ProductID] += it.Quantity
	}
	out := make([]Item, 0, len(sum))
	for id, q := range sum {
		out = append(out, Item{ProductID: id, Quantity: q})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ProductID < out[j].ProductID })
	return out
}
