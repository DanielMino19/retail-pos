// Package orders implements the orders service: order pricing, the status
// state machine, idempotent creation and the transactional outbox.
package orders

import (
	"errors"
	"fmt"
	"time"
)

// Status is the lifecycle state of an order.
type Status string

const (
	StatusOpen      Status = "open"
	StatusPaid      Status = "paid"
	StatusCancelled Status = "cancelled"
)

var (
	ErrInvalidTransition = errors.New("invalid status transition")
	ErrEmptyOrder        = errors.New("order has no lines")
	ErrInvalidQuantity   = errors.New("quantity must be between 1 and 999")
)

// allowed lists the legal transitions. paid and cancelled are terminal.
var allowed = map[Status][]Status{
	StatusOpen: {StatusPaid, StatusCancelled},
}

// CanTransitionTo reports whether moving from s to next is allowed.
func (s Status) CanTransitionTo(next Status) bool {
	for _, a := range allowed[s] {
		if a == next {
			return true
		}
	}
	return false
}

// Line is one priced line of an order. Prices are snapshots taken at creation
// time, so later catalog changes never alter an existing order.
type Line struct {
	ProductID      string
	SKU            string
	Name           string
	Quantity       int
	UnitPriceCents int64 // tax excluded
	TaxBps         int   // basis points: 1900 = 19%
	NetCents       int64
	TaxCents       int64
}

// Order is the aggregate root.
type Order struct {
	ID            string
	StoreID       string
	Status        Status
	Lines         []Line
	SubtotalCents int64
	TaxCents      int64
	TotalCents    int64
	CreatedAt     time.Time
	PaidAt        *time.Time
}

// LineAmounts computes net and tax for a line. Tax is rounded half-up per
// line (the usual rule for receipts), so the total is always the sum of the
// printed line amounts.
func LineAmounts(quantity int, unitPriceCents int64, taxBps int) (net, tax int64) {
	net = int64(quantity) * unitPriceCents
	tax = (net*int64(taxBps) + 5000) / 10000
	return net, tax
}

// NewLine validates and prices a line.
func NewLine(productID, sku, name string, quantity int, unitPriceCents int64, taxBps int) (Line, error) {
	if quantity < 1 || quantity > 999 {
		return Line{}, ErrInvalidQuantity
	}
	net, tax := LineAmounts(quantity, unitPriceCents, taxBps)
	return Line{
		ProductID: productID, SKU: sku, Name: name, Quantity: quantity,
		UnitPriceCents: unitPriceCents, TaxBps: taxBps, NetCents: net, TaxCents: tax,
	}, nil
}

// NewOrder builds an open order and computes its totals.
func NewOrder(id, storeID string, lines []Line, now time.Time) (*Order, error) {
	if len(lines) == 0 {
		return nil, ErrEmptyOrder
	}
	o := &Order{ID: id, StoreID: storeID, Status: StatusOpen, Lines: lines, CreatedAt: now}
	o.recalculate()
	return o, nil
}

func (o *Order) recalculate() {
	o.SubtotalCents, o.TaxCents = 0, 0
	for _, l := range o.Lines {
		o.SubtotalCents += l.NetCents
		o.TaxCents += l.TaxCents
	}
	o.TotalCents = o.SubtotalCents + o.TaxCents
}

func (o *Order) transition(next Status) error {
	if !o.Status.CanTransitionTo(next) {
		return fmt.Errorf("%w: %s -> %s", ErrInvalidTransition, o.Status, next)
	}
	o.Status = next
	return nil
}

// Pay moves an open order to paid.
func (o *Order) Pay(now time.Time) error {
	if err := o.transition(StatusPaid); err != nil {
		return err
	}
	o.PaidAt = &now
	return nil
}

// Cancel moves an open order to cancelled.
func (o *Order) Cancel() error { return o.transition(StatusCancelled) }
