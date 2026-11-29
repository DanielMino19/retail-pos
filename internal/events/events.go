// Package events defines the payloads of domain events exchanged through the
// orders outbox. It is the contract between the producer (orders) and its
// consumers (receipts).
package events

import "time"

const TypeOrderPaid = "order.paid"

// OrderPaid is a self-contained snapshot of a paid order, so consumers never
// need to call back into the orders service.
type OrderPaid struct {
	OrderID       string    `json:"order_id"`
	StoreID       string    `json:"store_id"`
	PaidAt        time.Time `json:"paid_at"`
	Lines         []Line    `json:"lines"`
	SubtotalCents int64     `json:"subtotal_cents"`
	TaxCents      int64     `json:"tax_cents"`
	TotalCents    int64     `json:"total_cents"`
}

type Line struct {
	SKU            string `json:"sku"`
	Name           string `json:"name"`
	Quantity       int    `json:"quantity"`
	UnitPriceCents int64  `json:"unit_price_cents"`
	TaxBps         int    `json:"tax_bps"`
	NetCents       int64  `json:"net_cents"`
	TaxCents       int64  `json:"tax_cents"`
}
