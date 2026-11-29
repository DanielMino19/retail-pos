package orders

import (
	"context"
	"embed"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed migrations/*.sql
var Migrations embed.FS

// PgRepository is the Postgres implementation of Repository.
type PgRepository struct {
	db *pgxpool.Pool
}

func NewPgRepository(db *pgxpool.Pool) *PgRepository { return &PgRepository{db: db} }

// querier is satisfied by both *pgxpool.Pool and pgx.Tx.
type querier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

const orderColumns = `id::text, store_id, status, subtotal_cents, tax_cents, total_cents, created_at, paid_at`

func scanOrder(row pgx.Row) (*Order, error) {
	var o Order
	var status string
	err := row.Scan(&o.ID, &o.StoreID, &status, &o.SubtotalCents, &o.TaxCents, &o.TotalCents, &o.CreatedAt, &o.PaidAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	o.Status = Status(status)
	return &o, err
}

func loadLines(ctx context.Context, q querier, o *Order) error {
	rows, err := q.Query(ctx, `
		SELECT product_id::text, sku, name, quantity, unit_price_cents, tax_bps, net_cents, tax_cents
		FROM order_lines WHERE order_id = $1 ORDER BY position`, o.ID)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var l Line
		if err := rows.Scan(&l.ProductID, &l.SKU, &l.Name, &l.Quantity, &l.UnitPriceCents, &l.TaxBps, &l.NetCents, &l.TaxCents); err != nil {
			return err
		}
		o.Lines = append(o.Lines, l)
	}
	return rows.Err()
}

func (r *PgRepository) Create(ctx context.Context, o *Order, key, requestHash string) error {
	tx, err := r.db.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx) //nolint:errcheck

	_, err = tx.Exec(ctx, `
		INSERT INTO orders (id, store_id, status, subtotal_cents, tax_cents, total_cents, idempotency_key, request_hash, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)`,
		o.ID, o.StoreID, string(o.Status), o.SubtotalCents, o.TaxCents, o.TotalCents, key, requestHash, o.CreatedAt)
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" { // unique_violation
		return ErrDuplicateKey
	}
	if err != nil {
		return err
	}
	for i, l := range o.Lines {
		_, err = tx.Exec(ctx, `
			INSERT INTO order_lines (order_id, position, product_id, sku, name, quantity, unit_price_cents, tax_bps, net_cents, tax_cents)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)`,
			o.ID, i, l.ProductID, l.SKU, l.Name, l.Quantity, l.UnitPriceCents, l.TaxBps, l.NetCents, l.TaxCents)
		if err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

func (r *PgRepository) GetByID(ctx context.Context, id string) (*Order, error) {
	return r.get(ctx, r.db, `SELECT `+orderColumns+` FROM orders WHERE id = $1`, id)
}

func (r *PgRepository) GetByKey(ctx context.Context, key string) (*Order, string, error) {
	o, err := r.get(ctx, r.db, `SELECT `+orderColumns+` FROM orders WHERE idempotency_key = $1`, key)
	if err != nil {
		return nil, "", err
	}
	var hash string
	if err := r.db.QueryRow(ctx, `SELECT request_hash FROM orders WHERE id = $1`, o.ID).Scan(&hash); err != nil {
		return nil, "", err
	}
	return o, hash, nil
}

func (r *PgRepository) get(ctx context.Context, q querier, sql string, arg any) (*Order, error) {
	o, err := scanOrder(q.QueryRow(ctx, sql, arg))
	if err != nil {
		return nil, err
	}
	return o, loadLines(ctx, q, o)
}

// Update locks the order row (SELECT ... FOR UPDATE) so concurrent pay/cancel
// calls are serialised, applies fn, saves the order and writes the optional
// outbox event, all in one transaction.
func (r *PgRepository) Update(ctx context.Context, id string, fn func(*Order) (*Event, error)) (*Order, error) {
	tx, err := r.db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx) //nolint:errcheck

	o, err := r.get(ctx, tx, `SELECT `+orderColumns+` FROM orders WHERE id = $1 FOR UPDATE`, id)
	if err != nil {
		return nil, err
	}
	ev, err := fn(o)
	if err != nil {
		return nil, err
	}
	if _, err := tx.Exec(ctx, `UPDATE orders SET status = $2, paid_at = $3 WHERE id = $1`,
		o.ID, string(o.Status), o.PaidAt); err != nil {
		return nil, err
	}
	if ev != nil {
		if _, err := tx.Exec(ctx, `
			INSERT INTO outbox_events (event_type, aggregate_id, payload) VALUES ($1, $2, $3)`,
			ev.Type, ev.AggregateID, ev.Payload); err != nil {
			return nil, err
		}
	}
	return o, tx.Commit(ctx)
}

func (r *PgRepository) PendingEvents(ctx context.Context, limit int) ([]Event, error) {
	rows, err := r.db.Query(ctx, `
		SELECT id, event_type, aggregate_id::text, payload, created_at
		FROM outbox_events WHERE published_at IS NULL ORDER BY id LIMIT $1`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Event
	for rows.Next() {
		var e Event
		if err := rows.Scan(&e.ID, &e.Type, &e.AggregateID, &e.Payload, &e.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

func (r *PgRepository) Ack(ctx context.Context, ids []int64) error {
	_, err := r.db.Exec(ctx, `
		UPDATE outbox_events SET published_at = now()
		WHERE id = ANY($1) AND published_at IS NULL`, ids)
	return err
}
