// Package receipts implements the receipts service: it consumes order.paid
// events from the orders outbox and renders each sale as an ESC/POS byte
// stream (for thermal printers) plus a plain-text preview.
package receipts

import (
	"bytes"
	"fmt"
	"strings"

	"github.com/DanielMino19/retail-pos/internal/events"
)

// Width is the number of characters per line on an 80 mm printer (font A).
const Width = 48

// ESC/POS command bytes used by the renderer.
var (
	cmdInit        = []byte{0x1B, 0x40}                               // ESC @      initialise printer
	cmdCodepage    = []byte{0x1B, 0x74, 0x00}                         // ESC t 0    PC437 code page (ASCII-safe)
	cmdAlignLeft   = []byte{0x1B, 0x61, 0x00}                         // ESC a 0
	cmdAlignCenter = []byte{0x1B, 0x61, 0x01}                         // ESC a 1
	cmdBoldOn      = []byte{0x1B, 0x45, 0x01}                         // ESC E 1
	cmdBoldOff     = []byte{0x1B, 0x45, 0x00}                         // ESC E 0
	cmdDoubleOn    = []byte{0x1D, 0x21, 0x11}                         // GS ! 0x11  double width + height
	cmdDoubleOff   = []byte{0x1D, 0x21, 0x00}                         // GS ! 0
	cmdFeedCut     = []byte{0x1B, 0x64, 0x04, 0x1D, 0x56, 0x42, 0x00} // feed 4 lines, then partial cut
)

type align int

const (
	left align = iota
	center
)

// row is one printed line. Both outputs (preview and ESC/POS) are produced
// from the same rows, so they can never drift apart.
type row struct {
	text  string
	align align
	bold  bool
	big   bool
}

// Receipt is the rendered result.
type Receipt struct {
	Text   string
	ESCPOS []byte
}

// Render turns a paid-order event into a receipt.
func Render(e events.OrderPaid) Receipt {
	rows := layout(e)

	var text strings.Builder
	for _, r := range rows {
		text.WriteString(r.plain())
		text.WriteByte('\n')
	}

	var b bytes.Buffer
	b.Write(cmdInit)
	b.Write(cmdCodepage)
	for _, r := range rows {
		r.writeESCPOS(&b)
	}
	b.Write(cmdFeedCut)
	return Receipt{Text: text.String(), ESCPOS: b.Bytes()}
}

func layout(e events.OrderPaid) []row {
	rule := strings.Repeat("-", Width)
	short := e.OrderID
	if len(short) > 8 {
		short = short[:8]
	}
	rows := []row{
		{text: "RETAIL POS", align: center, bold: true, big: true},
		{text: "Store " + e.StoreID, align: center},
		{text: e.PaidAt.UTC().Format("2006-01-02 15:04 UTC"), align: center},
		{text: "Order " + short},
		{text: rule},
	}
	for _, l := range e.Lines {
		rows = append(rows,
			row{text: twoCols(l.Name, Money(l.NetCents))},
			row{text: fmt.Sprintf("  %d x %s  (tax %s%%)", l.Quantity, Money(l.UnitPriceCents), bps(l.TaxBps))},
		)
	}
	return append(rows,
		row{text: rule},
		row{text: twoCols("Subtotal", Money(e.SubtotalCents))},
		row{text: twoCols("Tax", Money(e.TaxCents))},
		row{text: twoCols("TOTAL", Money(e.TotalCents)), bold: true},
		row{text: ""},
		row{text: "Thank you!", align: center},
	)
}

func (r row) plain() string {
	s := ascii(r.text)
	if r.align == center {
		return pad(s, Width) // the preview ignores the double size
	}
	return s
}

func (r row) writeESCPOS(b *bytes.Buffer) {
	s := ascii(r.text)
	if r.align == center {
		b.Write(cmdAlignCenter)
	} else {
		b.Write(cmdAlignLeft)
	}
	if r.bold {
		b.Write(cmdBoldOn)
	}
	if r.big {
		b.Write(cmdDoubleOn)
	}
	// Alignment is done by the printer, so centered rows are sent unpadded.
	b.WriteString(strings.TrimRight(s, " "))
	b.WriteByte('\n')
	if r.big {
		b.Write(cmdDoubleOff)
	}
	if r.bold {
		b.Write(cmdBoldOff)
	}
}

// twoCols puts left text on the left and right text flush right, truncating
// the left text if the line would overflow.
func twoCols(l, r string) string {
	maxLeft := Width - len(r) - 1
	if len(l) > maxLeft {
		l = l[:maxLeft]
	}
	return l + strings.Repeat(" ", Width-len(l)-len(r)) + r
}

func pad(s string, width int) string {
	if len(s) >= width {
		return s
	}
	left := (width - len(s)) / 2
	return strings.Repeat(" ", left) + s
}

// Money formats minor units as a decimal string: 595 -> "5.95".
func Money(cents int64) string {
	sign := ""
	if cents < 0 {
		sign, cents = "-", -cents
	}
	return fmt.Sprintf("%s%d.%02d", sign, cents/100, cents%100)
}

// bps formats basis points as a percentage: 1900 -> "19", 725 -> "7.25".
func bps(v int) string {
	if v%100 == 0 {
		return fmt.Sprint(v / 100)
	}
	return fmt.Sprintf("%d.%02d", v/100, v%100)
}

var transliterate = strings.NewReplacer(
	"á", "a", "é", "e", "í", "i", "ó", "o", "ú", "u", "ü", "u", "ñ", "n",
	"Á", "A", "É", "E", "Í", "I", "Ó", "O", "Ú", "U", "Ü", "U", "Ñ", "N",
)

// ascii keeps the output printable on any printer code page: accents are
// stripped and any other non-ASCII rune becomes '?'.
func ascii(s string) string {
	s = transliterate.Replace(s)
	var b strings.Builder
	for _, r := range s {
		if r < 0x20 || r > 0x7E {
			r = '?'
		}
		b.WriteRune(r)
	}
	return b.String()
}
