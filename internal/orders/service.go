package orders

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/DanielMino19/retail-pos/internal/events"
)

var (
	ErrNotFound            = errors.New("order not found")
	ErrDuplicateKey        = errors.New("idempotency key already used")
	ErrIdempotencyConflict = errors.New("idempotency key reused with a different request")
	ErrInvalidRequest      = errors.New("invalid request")
	ErrUnknownProduct      = errors.New("unknown product for this store")
	ErrInsufficientStock   = errors.New("insufficient stock")
)

// Product is the price snapshot returned by the catalog.
type Product struct {
	ID         string
	SKU        string
	Name       string
	PriceCents int64
	TaxBps     int
}

// RequestedLine is what the client asks for.
type RequestedLine struct {
	ProductID string
	Quantity  int
}

// Event is an outbox row.
type Event struct {
	ID          int64
	Type        string
	AggregateID string
	Payload     []byte
	CreatedAt   time.Time
}

// Catalog is the part of the catalog service that orders depends on.
type Catalog interface {
	GetProducts(ctx context.Context, storeID string, ids []string) ([]Product, error)
	ReserveStock(ctx context.Context, orderID, storeID string, lines []RequestedLine) error
	ReleaseStock(ctx context.Context, orderID string) error
}

// Repository persists orders and the outbox.
type Repository interface {
	// Create stores a new order. It returns ErrDuplicateKey if key is taken.
	Create(ctx context.Context, o *Order, key, requestHash string) error
	GetByID(ctx context.Context, id string) (*Order, error)
	GetByKey(ctx context.Context, key string) (o *Order, requestHash string, err error)
	// Update runs fn on the locked order in one transaction. If fn returns an
	// event, it is written to the outbox in that same transaction.
	Update(ctx context.Context, id string, fn func(*Order) (*Event, error)) (*Order, error)
	PendingEvents(ctx context.Context, limit int) ([]Event, error)
	Ack(ctx context.Context, ids []int64) error
}

// Service holds the use cases. Clock and id generation are injectable for tests.
type Service struct {
	repo    Repository
	catalog Catalog
	now     func() time.Time
	newID   func() string
}

func NewService(repo Repository, catalog Catalog) *Service {
	return &Service{repo: repo, catalog: catalog, now: time.Now, newID: uuid.NewString}
}

// CreateRequest is the input of Create.
type CreateRequest struct {
	IdempotencyKey string
	StoreID        string
	Lines          []RequestedLine
}

// Create builds, prices and stores an order. Calling it again with the same
// idempotency key and the same payload returns the original order
// (replayed=true) without reserving stock twice.
func (s *Service) Create(ctx context.Context, req CreateRequest) (order *Order, replayed bool, err error) {
	if req.IdempotencyKey == "" || req.StoreID == "" || len(req.Lines) == 0 {
		return nil, false, fmt.Errorf("%w: idempotency key, store and lines are required", ErrInvalidRequest)
	}
	lines := mergeLines(req.Lines)
	hash := requestHash(req.StoreID, lines)

	if o, err := s.replay(ctx, req.IdempotencyKey, hash); err != nil || o != nil {
		return o, o != nil, err
	}

	ids := make([]string, len(lines))
	for i, l := range lines {
		ids[i] = l.ProductID
	}
	products, err := s.catalog.GetProducts(ctx, req.StoreID, ids)
	if err != nil {
		return nil, false, err
	}
	byID := make(map[string]Product, len(products))
	for _, p := range products {
		byID[p.ID] = p
	}
	priced := make([]Line, 0, len(lines))
	for _, l := range lines {
		p, ok := byID[l.ProductID]
		if !ok {
			return nil, false, fmt.Errorf("%w: %s", ErrUnknownProduct, l.ProductID)
		}
		line, err := NewLine(p.ID, p.SKU, p.Name, l.Quantity, p.PriceCents, p.TaxBps)
		if err != nil {
			return nil, false, fmt.Errorf("%w: %v", ErrInvalidRequest, err)
		}
		priced = append(priced, line)
	}
	o, err := NewOrder(s.newID(), req.StoreID, priced, s.now())
	if err != nil {
		return nil, false, fmt.Errorf("%w: %v", ErrInvalidRequest, err)
	}

	// Reserve stock first, then persist. If persisting fails we release the
	// reservation (a small saga; see docs/adr/0002 and the walkthrough).
	if err := s.catalog.ReserveStock(ctx, o.ID, o.StoreID, lines); err != nil {
		return nil, false, err
	}
	if err := s.repo.Create(ctx, o, req.IdempotencyKey, hash); err != nil {
		_ = s.catalog.ReleaseStock(ctx, o.ID)
		if errors.Is(err, ErrDuplicateKey) { // lost a race with a concurrent identical request
			existing, rerr := s.replay(ctx, req.IdempotencyKey, hash)
			return existing, existing != nil, rerr
		}
		return nil, false, err
	}
	return o, false, nil
}

// replay returns the stored order for key, nil if the key is new, or
// ErrIdempotencyConflict if the key was used with a different request.
func (s *Service) replay(ctx context.Context, key, hash string) (*Order, error) {
	o, storedHash, err := s.repo.GetByKey(ctx, key)
	if errors.Is(err, ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if storedHash != hash {
		return nil, ErrIdempotencyConflict
	}
	return o, nil
}

func (s *Service) Get(ctx context.Context, id string) (*Order, error) {
	return s.repo.GetByID(ctx, id)
}

// Pay moves the order to paid and, in the same DB transaction, records the
// order.paid event in the outbox. Paying an already-paid order is a no-op.
func (s *Service) Pay(ctx context.Context, id string) (*Order, error) {
	return s.repo.Update(ctx, id, func(o *Order) (*Event, error) {
		if o.Status == StatusPaid {
			return nil, nil
		}
		if err := o.Pay(s.now()); err != nil {
			return nil, err
		}
		payload, err := json.Marshal(paidEvent(o))
		if err != nil {
			return nil, err
		}
		return &Event{Type: events.TypeOrderPaid, AggregateID: o.ID, Payload: payload}, nil
	})
}

// Cancel cancels an open order and releases its stock. Cancelling an
// already-cancelled order retries the (idempotent) release.
func (s *Service) Cancel(ctx context.Context, id string) (*Order, error) {
	o, err := s.repo.Update(ctx, id, func(o *Order) (*Event, error) {
		if o.Status == StatusCancelled {
			return nil, nil
		}
		return nil, o.Cancel()
	})
	if err != nil {
		return nil, err
	}
	if err := s.catalog.ReleaseStock(ctx, o.ID); err != nil {
		return nil, fmt.Errorf("order cancelled but stock release failed, retry cancel: %w", err)
	}
	return o, nil
}

func (s *Service) PendingEvents(ctx context.Context, limit int) ([]Event, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	return s.repo.PendingEvents(ctx, limit)
}

func (s *Service) Ack(ctx context.Context, ids []int64) error { return s.repo.Ack(ctx, ids) }

func paidEvent(o *Order) events.OrderPaid {
	e := events.OrderPaid{
		OrderID: o.ID, StoreID: o.StoreID,
		SubtotalCents: o.SubtotalCents, TaxCents: o.TaxCents, TotalCents: o.TotalCents,
	}
	if o.PaidAt != nil {
		e.PaidAt = *o.PaidAt
	}
	for _, l := range o.Lines {
		e.Lines = append(e.Lines, events.Line{
			SKU: l.SKU, Name: l.Name, Quantity: l.Quantity, UnitPriceCents: l.UnitPriceCents,
			TaxBps: l.TaxBps, NetCents: l.NetCents, TaxCents: l.TaxCents,
		})
	}
	return e
}

// mergeLines sums duplicate products and sorts by product id, so equivalent
// carts always produce the same request hash.
func mergeLines(in []RequestedLine) []RequestedLine {
	sum := map[string]int{}
	for _, l := range in {
		sum[l.ProductID] += l.Quantity
	}
	out := make([]RequestedLine, 0, len(sum))
	for id, q := range sum {
		out = append(out, RequestedLine{ProductID: id, Quantity: q})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ProductID < out[j].ProductID })
	return out
}

func requestHash(storeID string, lines []RequestedLine) string {
	var b strings.Builder
	b.WriteString(storeID)
	for _, l := range lines {
		fmt.Fprintf(&b, "|%s:%d", l.ProductID, l.Quantity)
	}
	sum := sha256.Sum256([]byte(b.String()))
	return hex.EncodeToString(sum[:])
}
