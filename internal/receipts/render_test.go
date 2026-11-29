package receipts

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"github.com/DanielMino19/retail-pos/internal/events"
)

func sampleEvent() events.OrderPaid {
	return events.OrderPaid{
		OrderID: "0a1b2c3d-aaaa-bbbb-cccc-000000000000",
		StoreID: "store-1",
		PaidAt:  time.Date(2026, 1, 2, 15, 4, 0, 0, time.UTC),
		Lines: []events.Line{
			{SKU: "ESP", Name: "Espresso", Quantity: 2, UnitPriceCents: 250, TaxBps: 1900, NetCents: 500, TaxCents: 95},
			{SKU: "CRO", Name: "Croissant", Quantity: 1, UnitPriceCents: 320, TaxBps: 700, NetCents: 320, TaxCents: 22},
		},
		SubtotalCents: 820, TaxCents: 117, TotalCents: 937,
	}
}

func TestMoney(t *testing.T) {
	tests := []struct {
		in   int64
		want string
	}{
		{0, "0.00"}, {5, "0.05"}, {100, "1.00"}, {937, "9.37"}, {123456, "1234.56"}, {-250, "-2.50"},
	}
	for _, tt := range tests {
		if got := Money(tt.in); got != tt.want {
			t.Errorf("Money(%d) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

func TestTwoCols(t *testing.T) {
	tests := []struct {
		name, l, r string
	}{
		{"short", "TOTAL", "9.37"},
		{"overflow is truncated", strings.Repeat("x", 80), "12.34"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := twoCols(tt.l, tt.r)
			if len(got) != Width {
				t.Fatalf("len = %d, want %d: %q", len(got), Width, got)
			}
			if !strings.HasSuffix(got, tt.r) {
				t.Fatalf("right column lost: %q", got)
			}
		})
	}
}

func TestASCII(t *testing.T) {
	tests := []struct{ in, want string }{
		{"Café", "Cafe"}, {"Niño", "Nino"}, {"Crème", "Cr?me"}, {"日本", "??"}, {"a\tb", "a?b"},
	}
	for _, tt := range tests {
		if got := ascii(tt.in); got != tt.want {
			t.Errorf("ascii(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

func TestRenderText(t *testing.T) {
	r := Render(sampleEvent())
	for _, want := range []string{
		"RETAIL POS", "Store store-1", "2026-01-02 15:04 UTC", "Order 0a1b2c3d",
		"2 x 2.50  (tax 19%)", "1 x 3.20  (tax 7%)", "9.37", "Thank you!",
	} {
		if !strings.Contains(r.Text, want) {
			t.Errorf("preview is missing %q\n%s", want, r.Text)
		}
	}
	for _, line := range strings.Split(strings.TrimRight(r.Text, "\n"), "\n") {
		if len(line) > Width {
			t.Errorf("line longer than %d: %q", Width, line)
		}
	}
	if !strings.Contains(r.Text, "TOTAL"+strings.Repeat(" ", Width-len("TOTAL")-len("9.37"))+"9.37") {
		t.Errorf("TOTAL row not right aligned\n%s", r.Text)
	}
}

func TestRenderESCPOS(t *testing.T) {
	out := Render(sampleEvent()).ESCPOS
	tests := []struct {
		name string
		want []byte
	}{
		{"starts with init", cmdInit},
		{"selects code page", cmdCodepage},
		{"uses center alignment", cmdAlignCenter},
		{"uses bold", cmdBoldOn},
		{"uses double size", cmdDoubleOn},
		{"contains line text", []byte("Espresso")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if !bytes.Contains(out, tt.want) {
				t.Fatalf("output lacks %x", tt.want)
			}
		})
	}
	if !bytes.HasPrefix(out, cmdInit) {
		t.Error("stream must start with ESC @")
	}
	if !bytes.HasSuffix(out, cmdFeedCut) {
		t.Error("stream must end with feed + cut")
	}
	// Every ESC/POS "double on" must be balanced by "double off".
	if bytes.Count(out, cmdDoubleOn) != bytes.Count(out, cmdDoubleOff) {
		t.Error("unbalanced double-size commands")
	}
	if bytes.Count(out, cmdBoldOn) != bytes.Count(out, cmdBoldOff) {
		t.Error("unbalanced bold commands")
	}
}
