package orders

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/DanielMino19/retail-pos/internal/events"
)

// --- in-memory fakes -------------------------------------------------------

type fakeCatalog struct {
	products map[string]Product
	stock    map[string]int
	reserved map[string][]RequestedLine
	reserves int // number of ReserveStock calls that actually changed stock
}

// Product IDs are UUIDs because the Postgres schema stores them as uuid.
const (
	espressoID  = "11111111-1111-4111-8111-111111111111"
	croissantID = "22222222-2222-4222-8222-222222222222"
)

func newFakeCatalog() *fakeCatalog {
	return &fakeCatalog{
		products: map[string]Product{
			espressoID:  {ID: espressoID, SKU: "ESP", Name: "Espresso", PriceCents: 250, TaxBps: 1900},
			croissantID: {ID: croissantID, SKU: "CRO", Name: "Croissant", PriceCents: 320, TaxBps: 700},
		},
		stock:    map[string]int{espressoID: 5, croissantID: 1},
		reserved: map[string][]RequestedLine{},
	}
}

func (c *fakeCatalog) GetProducts(_ context.Context, _ string, ids []string) ([]Product, error) {
	var out []Product
	for _, id := range ids {
		if p, ok := c.products[id]; ok {
			out = append(out, p)
		}
	}
	return out, nil
}

func (c *fakeCatalog) ReserveStock(_ context.Context, orderID, _ string, lines []RequestedLine) error {
	if _, done := c.reserved[orderID]; done {
		return nil
	}
	for _, l := range lines {
		if c.stock[l.ProductID] < l.Quantity {
			return ErrInsufficientStock
		}
	}
	for _, l := range lines {
		c.stock[l.ProductID] -= l.Quantity
	}
	c.reserved[orderID] = lines
	c.reserves++
	return nil
}

func (c *fakeCatalog) ReleaseStock(_ context.Context, orderID string) error {
	for _, l := range c.reserved[orderID] {
		c.stock[l.ProductID] += l.Quantity
	}
	delete(c.reserved, orderID)
	return nil
}

type fakeRepo struct {
	mu     sync.Mutex
	orders map[string]*Order
	keys   map[string]string // key -> order id
	hashes map[string]string // key -> request hash
	outbox []Event
	acked  map[int64]bool
}

func newFakeRepo() *fakeRepo {
	return &fakeRepo{orders: map[string]*Order{}, keys: map[string]string{}, hashes: map[string]string{}, acked: map[int64]bool{}}
}

func (r *fakeRepo) Create(_ context.Context, o *Order, key, hash string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.keys[key]; ok {
		return ErrDuplicateKey
	}
	cp := *o
	r.orders[o.ID], r.keys[key], r.hashes[key] = &cp, o.ID, hash
	return nil
}

func (r *fakeRepo) GetByID(_ context.Context, id string) (*Order, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	o, ok := r.orders[id]
	if !ok {
		return nil, ErrNotFound
	}
	cp := *o
	return &cp, nil
}

func (r *fakeRepo) GetByKey(ctx context.Context, key string) (*Order, string, error) {
	r.mu.Lock()
	id, ok := r.keys[key]
	hash := r.hashes[key]
	r.mu.Unlock()
	if !ok {
		return nil, "", ErrNotFound
	}
	o, err := r.GetByID(ctx, id)
	return o, hash, err
}

func (r *fakeRepo) Update(_ context.Context, id string, fn func(*Order) (*Event, error)) (*Order, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	stored, ok := r.orders[id]
	if !ok {
		return nil, ErrNotFound
	}
	cp := *stored // work on a copy: a failing fn must not change stored state
	ev, err := fn(&cp)
	if err != nil {
		return nil, err
	}
	*stored = cp
	if ev != nil {
		ev.ID = int64(len(r.outbox) + 1)
		r.outbox = append(r.outbox, *ev)
	}
	out := cp
	return &out, nil
}

func (r *fakeRepo) PendingEvents(_ context.Context, limit int) ([]Event, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []Event
	for _, e := range r.outbox {
		if !r.acked[e.ID] && len(out) < limit {
			out = append(out, e)
		}
	}
	return out, nil
}

func (r *fakeRepo) Ack(_ context.Context, ids []int64) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, id := range ids {
		r.acked[id] = true
	}
	return nil
}

func newTestService() (*Service, *fakeRepo, *fakeCatalog) {
	repo, cat := newFakeRepo(), newFakeCatalog()
	svc := NewService(repo, cat)
	n := 0
	svc.newID = func() string { n++; return fmt.Sprintf("order-%d", n) }
	svc.now = func() time.Time { return time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC) }
	return svc, repo, cat
}

// --- tests -----------------------------------------------------------------

func TestCreate(t *testing.T) {
	tests := []struct {
		name    string
		req     CreateRequest
		wantErr error
		total   int64
	}{
		{"ok", CreateRequest{"k1", "store-1", []RequestedLine{{espressoID, 2}}}, nil, 595}, // 500 + 95
		{"merges duplicate lines", CreateRequest{"k2", "store-1", []RequestedLine{{espressoID, 1}, {espressoID, 1}}}, nil, 595},
		{"missing key", CreateRequest{"", "store-1", []RequestedLine{{espressoID, 1}}}, ErrInvalidRequest, 0},
		{"no lines", CreateRequest{"k3", "store-1", nil}, ErrInvalidRequest, 0},
		{"unknown product", CreateRequest{"k4", "store-1", []RequestedLine{{"nope", 1}}}, ErrUnknownProduct, 0},
		{"zero quantity", CreateRequest{"k5", "store-1", []RequestedLine{{espressoID, 0}}}, ErrInvalidRequest, 0},
		{"insufficient stock", CreateRequest{"k6", "store-1", []RequestedLine{{croissantID, 2}}}, ErrInsufficientStock, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc, _, _ := newTestService()
			o, replayed, err := svc.Create(context.Background(), tt.req)
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("err = %v, want %v", err, tt.wantErr)
			}
			if err != nil {
				return
			}
			if replayed || o.TotalCents != tt.total || o.Status != StatusOpen {
				t.Fatalf("replayed=%v total=%d status=%s", replayed, o.TotalCents, o.Status)
			}
		})
	}
}

func TestCreateIdempotency(t *testing.T) {
	ctx := context.Background()
	svc, _, cat := newTestService()
	req := CreateRequest{"key-1", "store-1", []RequestedLine{{espressoID, 2}}}

	first, replayed, err := svc.Create(ctx, req)
	if err != nil || replayed {
		t.Fatalf("first: %v replayed=%v", err, replayed)
	}
	// Same key + same payload (even with lines in another shape) => same order.
	again, replayed, err := svc.Create(ctx, CreateRequest{"key-1", "store-1", []RequestedLine{{espressoID, 1}, {espressoID, 1}}})
	if err != nil || !replayed || again.ID != first.ID {
		t.Fatalf("replay: %v replayed=%v id=%v want %v", err, replayed, again, first.ID)
	}
	if cat.reserves != 1 || cat.stock[espressoID] != 3 {
		t.Fatalf("stock reserved more than once: reserves=%d stock=%d", cat.reserves, cat.stock[espressoID])
	}
	// Same key, different payload => conflict.
	_, _, err = svc.Create(ctx, CreateRequest{"key-1", "store-1", []RequestedLine{{espressoID, 3}}})
	if !errors.Is(err, ErrIdempotencyConflict) {
		t.Fatalf("err = %v, want ErrIdempotencyConflict", err)
	}
}

func TestPayWritesOutboxOnce(t *testing.T) {
	ctx := context.Background()
	svc, repo, _ := newTestService()
	o, _, _ := svc.Create(ctx, CreateRequest{"k", "store-1", []RequestedLine{{espressoID, 2}, {croissantID, 1}}})

	paid, err := svc.Pay(ctx, o.ID)
	if err != nil || paid.Status != StatusPaid || paid.PaidAt == nil {
		t.Fatalf("pay: %v %+v", err, paid)
	}
	// Paying again is a no-op: still exactly one event.
	if _, err := svc.Pay(ctx, o.ID); err != nil {
		t.Fatalf("second pay: %v", err)
	}
	evs, _ := svc.PendingEvents(ctx, 10)
	if len(evs) != 1 || evs[0].Type != events.TypeOrderPaid || evs[0].AggregateID != o.ID {
		t.Fatalf("events = %+v", evs)
	}
	var payload events.OrderPaid
	if err := json.Unmarshal(evs[0].Payload, &payload); err != nil {
		t.Fatal(err)
	}
	if payload.TotalCents != paid.TotalCents || len(payload.Lines) != 2 || payload.OrderID != o.ID {
		t.Fatalf("payload = %+v", payload)
	}
	// Ack removes it from the pending list.
	if err := svc.Ack(ctx, []int64{evs[0].ID}); err != nil {
		t.Fatal(err)
	}
	if evs, _ = svc.PendingEvents(ctx, 10); len(evs) != 0 {
		t.Fatalf("still pending: %+v", evs)
	}
	_ = repo
}

func TestCancel(t *testing.T) {
	ctx := context.Background()
	tests := []struct {
		name      string
		setup     func(svc *Service, id string)
		wantErr   error
		wantStock int
	}{
		{"open order releases stock", func(*Service, string) {}, nil, 5},
		{"cancel twice is fine", func(s *Service, id string) { s.Cancel(ctx, id) }, nil, 5},
		{"paid order cannot be cancelled", func(s *Service, id string) { s.Pay(ctx, id) }, ErrInvalidTransition, 3},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc, repo, cat := newTestService()
			o, _, _ := svc.Create(ctx, CreateRequest{"k", "store-1", []RequestedLine{{espressoID, 2}}})
			tt.setup(svc, o.ID)
			got, err := svc.Cancel(ctx, o.ID)
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("err = %v, want %v", err, tt.wantErr)
			}
			if err == nil && got.Status != StatusCancelled {
				t.Fatalf("status = %s", got.Status)
			}
			if cat.stock[espressoID] != tt.wantStock {
				t.Fatalf("stock = %d, want %d", cat.stock[espressoID], tt.wantStock)
			}
			if len(repo.outbox) > 1 {
				t.Fatalf("unexpected outbox events: %d", len(repo.outbox))
			}
		})
	}
}

func TestPayCancelledOrder(t *testing.T) {
	ctx := context.Background()
	svc, repo, _ := newTestService()
	o, _, _ := svc.Create(ctx, CreateRequest{"k", "store-1", []RequestedLine{{espressoID, 1}}})
	if _, err := svc.Cancel(ctx, o.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Pay(ctx, o.ID); !errors.Is(err, ErrInvalidTransition) {
		t.Fatalf("err = %v", err)
	}
	if len(repo.outbox) != 0 {
		t.Fatal("a cancelled order must not emit order.paid")
	}
	if _, err := svc.Pay(ctx, "missing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("err = %v", err)
	}
}
