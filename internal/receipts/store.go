package receipts

import (
	"context"
	"embed"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed migrations/*.sql
var Migrations embed.FS

var ErrNotFound = errors.New("receipt not found")

// Store persists rendered receipts in Postgres.
type Store struct {
	db *pgxpool.Pool
}

func NewStore(db *pgxpool.Pool) *Store { return &Store{db: db} }

// Save stores a receipt. Saving the same order twice is a no-op, which is what
// makes at-least-once event delivery safe.
func (s *Store) Save(ctx context.Context, orderID string, r Receipt) error {
	_, err := s.db.Exec(ctx, `
		INSERT INTO receipts (order_id, text, escpos) VALUES ($1, $2, $3)
		ON CONFLICT (order_id) DO NOTHING`, orderID, r.Text, r.ESCPOS)
	return err
}

func (s *Store) Get(ctx context.Context, orderID string) (Receipt, error) {
	var r Receipt
	err := s.db.QueryRow(ctx, `SELECT text, escpos FROM receipts WHERE order_id = $1`, orderID).Scan(&r.Text, &r.ESCPOS)
	if errors.Is(err, pgx.ErrNoRows) {
		return Receipt{}, ErrNotFound
	}
	return r, err
}
