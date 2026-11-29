package orders

import (
	"errors"
	"testing"
	"time"
)

func TestLineAmounts(t *testing.T) {
	tests := []struct {
		name         string
		qty          int
		unit         int64
		bps          int
		wantNet, tax int64
	}{
		{"no tax", 2, 250, 0, 500, 0},
		{"19% exact", 1, 10000, 1900, 10000, 1900},
		{"rounds half up", 1, 250, 1900, 250, 48},        // 47.5 -> 48
		{"rounds down", 1, 320, 700, 320, 22},            // 22.4 -> 22
		{"quantity multiplies", 3, 390, 1900, 1170, 222}, // 222.3 -> 222
		{"tiny amount", 1, 1, 700, 1, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			net, tax := LineAmounts(tt.qty, tt.unit, tt.bps)
			if net != tt.wantNet || tax != tt.tax {
				t.Fatalf("got net=%d tax=%d, want net=%d tax=%d", net, tax, tt.wantNet, tt.tax)
			}
		})
	}
}

func TestNewLineValidation(t *testing.T) {
	tests := []struct {
		name string
		qty  int
		err  error
	}{
		{"zero", 0, ErrInvalidQuantity},
		{"negative", -1, ErrInvalidQuantity},
		{"too many", 1000, ErrInvalidQuantity},
		{"ok", 5, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := NewLine("p", "SKU", "n", tt.qty, 100, 0)
			if !errors.Is(err, tt.err) {
				t.Fatalf("err = %v, want %v", err, tt.err)
			}
		})
	}
}

func TestNewOrderTotals(t *testing.T) {
	mk := func(qty int, unit int64, bps int) Line {
		l, err := NewLine("p", "S", "n", qty, unit, bps)
		if err != nil {
			t.Fatal(err)
		}
		return l
	}
	tests := []struct {
		name            string
		lines           []Line
		sub, tax, total int64
		wantErr         error
	}{
		{"empty", nil, 0, 0, 0, ErrEmptyOrder},
		{"single", []Line{mk(1, 250, 1900)}, 250, 48, 298, nil},
		{"mixed rates", []Line{mk(2, 390, 1900), mk(1, 320, 700)}, 1100, 148 + 22, 1270, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			o, err := NewOrder("id", "store-1", tt.lines, time.Now())
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("err = %v, want %v", err, tt.wantErr)
			}
			if err != nil {
				return
			}
			if o.SubtotalCents != tt.sub || o.TaxCents != tt.tax || o.TotalCents != tt.total {
				t.Fatalf("got %d/%d/%d want %d/%d/%d", o.SubtotalCents, o.TaxCents, o.TotalCents, tt.sub, tt.tax, tt.total)
			}
			if o.Status != StatusOpen {
				t.Fatalf("new order status = %s", o.Status)
			}
		})
	}
}

func TestStatusTransitions(t *testing.T) {
	tests := []struct {
		from, to Status
		ok       bool
	}{
		{StatusOpen, StatusPaid, true},
		{StatusOpen, StatusCancelled, true},
		{StatusPaid, StatusCancelled, false},
		{StatusPaid, StatusOpen, false},
		{StatusCancelled, StatusPaid, false},
		{StatusCancelled, StatusOpen, false},
		{StatusOpen, StatusOpen, false},
	}
	for _, tt := range tests {
		t.Run(string(tt.from)+"->"+string(tt.to), func(t *testing.T) {
			if got := tt.from.CanTransitionTo(tt.to); got != tt.ok {
				t.Fatalf("got %v want %v", got, tt.ok)
			}
		})
	}
}

func TestPayAndCancel(t *testing.T) {
	line, _ := NewLine("p", "S", "n", 1, 100, 0)
	newOrder := func() *Order {
		o, _ := NewOrder("id", "s", []Line{line}, time.Now())
		return o
	}

	o := newOrder()
	now := time.Now()
	if err := o.Pay(now); err != nil || o.Status != StatusPaid || o.PaidAt == nil {
		t.Fatalf("pay failed: %v %+v", err, o)
	}
	if err := o.Cancel(); !errors.Is(err, ErrInvalidTransition) {
		t.Fatalf("cancel after pay: %v", err)
	}
	if err := o.Pay(now); !errors.Is(err, ErrInvalidTransition) {
		t.Fatalf("double pay: %v", err)
	}

	o = newOrder()
	if err := o.Cancel(); err != nil || o.Status != StatusCancelled {
		t.Fatalf("cancel failed: %v", err)
	}
	if err := o.Pay(now); !errors.Is(err, ErrInvalidTransition) {
		t.Fatalf("pay after cancel: %v", err)
	}
	if o.PaidAt != nil {
		t.Fatal("PaidAt must stay nil")
	}
}
