// Package gateway is the REST/JSON facade the browser talks to. It owns no
// data: every handler translates HTTP into one gRPC call and back.
package gateway

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	catalogv1 "github.com/DanielMino19/retail-pos/gen/catalog/v1"
	ordersv1 "github.com/DanielMino19/retail-pos/gen/orders/v1"
	receiptsv1 "github.com/DanielMino19/retail-pos/gen/receipts/v1"
)

const (
	callTimeout  = 5 * time.Second
	maxBodyBytes = 1 << 20
)

// Gateway holds the gRPC clients (interfaces, so tests can fake them).
type Gateway struct {
	Catalog  catalogv1.CatalogServiceClient
	Orders   ordersv1.OrdersServiceClient
	Receipts receiptsv1.ReceiptsServiceClient
}

// Handler returns the HTTP routes. Go 1.22+ patterns give us method and path
// parameters without a third-party router.
func (g *Gateway) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte("ok")) })
	mux.HandleFunc("GET /api/products", g.listProducts)
	mux.HandleFunc("POST /api/orders", g.createOrder)
	mux.HandleFunc("GET /api/orders/{id}", g.getOrder)
	mux.HandleFunc("POST /api/orders/{id}/pay", g.payOrder)
	mux.HandleFunc("POST /api/orders/{id}/cancel", g.cancelOrder)
	mux.HandleFunc("GET /api/orders/{id}/receipt", g.getReceipt)
	return mux
}

// --- JSON shapes -----------------------------------------------------------

type productJSON struct {
	ID         string `json:"id"`
	SKU        string `json:"sku"`
	Name       string `json:"name"`
	PriceCents int64  `json:"price_cents"`
	TaxBps     int32  `json:"tax_bps"`
	Stock      int32  `json:"stock"`
}

type lineJSON struct {
	ProductID      string `json:"product_id"`
	SKU            string `json:"sku"`
	Name           string `json:"name"`
	Quantity       int32  `json:"quantity"`
	UnitPriceCents int64  `json:"unit_price_cents"`
	TaxBps         int32  `json:"tax_bps"`
	NetCents       int64  `json:"net_cents"`
	TaxCents       int64  `json:"tax_cents"`
}

type orderJSON struct {
	ID            string     `json:"id"`
	StoreID       string     `json:"store_id"`
	Status        string     `json:"status"`
	Lines         []lineJSON `json:"lines"`
	SubtotalCents int64      `json:"subtotal_cents"`
	TaxCents      int64      `json:"tax_cents"`
	TotalCents    int64      `json:"total_cents"`
	CreatedAt     time.Time  `json:"created_at"`
	PaidAt        *time.Time `json:"paid_at,omitempty"`
}

type createOrderBody struct {
	StoreID string `json:"store_id"`
	Lines   []struct {
		ProductID string `json:"product_id"`
		Quantity  int32  `json:"quantity"`
	} `json:"lines"`
}

func orderToJSON(o *ordersv1.Order) orderJSON {
	out := orderJSON{
		ID: o.Id, StoreID: o.StoreId, Status: o.Status, Lines: []lineJSON{},
		SubtotalCents: o.SubtotalCents, TaxCents: o.TaxCents, TotalCents: o.TotalCents,
		CreatedAt: o.CreatedAt.AsTime(),
	}
	if o.PaidAt != nil {
		t := o.PaidAt.AsTime()
		out.PaidAt = &t
	}
	for _, l := range o.Lines {
		out.Lines = append(out.Lines, lineJSON{
			ProductID: l.ProductId, SKU: l.Sku, Name: l.Name, Quantity: l.Quantity,
			UnitPriceCents: l.UnitPriceCents, TaxBps: l.TaxBps, NetCents: l.NetCents, TaxCents: l.TaxCents,
		})
	}
	return out
}

// --- handlers --------------------------------------------------------------

func (g *Gateway) listProducts(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), callTimeout)
	defer cancel()
	resp, err := g.Catalog.ListProducts(ctx, &catalogv1.ListProductsRequest{StoreId: r.URL.Query().Get("store_id")})
	if err != nil {
		writeGRPCError(w, err)
		return
	}
	out := make([]productJSON, 0, len(resp.Products))
	for _, p := range resp.Products {
		out = append(out, productJSON{ID: p.Id, SKU: p.Sku, Name: p.Name, PriceCents: p.PriceCents, TaxBps: p.TaxBps, Stock: p.Stock})
	}
	writeJSON(w, http.StatusOK, out)
}

func (g *Gateway) createOrder(w http.ResponseWriter, r *http.Request) {
	key := r.Header.Get("Idempotency-Key")
	if key == "" {
		writeError(w, http.StatusBadRequest, "Idempotency-Key header is required")
		return
	}
	var body createOrderBody
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBodyBytes))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	req := &ordersv1.CreateOrderRequest{IdempotencyKey: key, StoreId: body.StoreID}
	for _, l := range body.Lines {
		req.Lines = append(req.Lines, &ordersv1.RequestedLine{ProductId: l.ProductID, Quantity: l.Quantity})
	}
	ctx, cancel := context.WithTimeout(r.Context(), callTimeout)
	defer cancel()
	resp, err := g.Orders.CreateOrder(ctx, req)
	if err != nil {
		writeGRPCError(w, err)
		return
	}
	code := http.StatusCreated
	if resp.Replayed {
		code = http.StatusOK // same key replayed: not a new resource
	}
	writeJSON(w, code, orderToJSON(resp.Order))
}

func (g *Gateway) getOrder(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), callTimeout)
	defer cancel()
	resp, err := g.Orders.GetOrder(ctx, &ordersv1.GetOrderRequest{OrderId: r.PathValue("id")})
	if err != nil {
		writeGRPCError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, orderToJSON(resp.Order))
}

func (g *Gateway) payOrder(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), callTimeout)
	defer cancel()
	resp, err := g.Orders.PayOrder(ctx, &ordersv1.PayOrderRequest{OrderId: r.PathValue("id")})
	if err != nil {
		writeGRPCError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, orderToJSON(resp.Order))
}

func (g *Gateway) cancelOrder(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), callTimeout)
	defer cancel()
	resp, err := g.Orders.CancelOrder(ctx, &ordersv1.CancelOrderRequest{OrderId: r.PathValue("id")})
	if err != nil {
		writeGRPCError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, orderToJSON(resp.Order))
}

// getReceipt returns 404 until the receipts service has consumed the
// order.paid event; the frontend polls for a short while.
func (g *Gateway) getReceipt(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), callTimeout)
	defer cancel()
	resp, err := g.Receipts.GetReceipt(ctx, &receiptsv1.GetReceiptRequest{OrderId: r.PathValue("id")})
	if err != nil {
		writeGRPCError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		OrderID string `json:"order_id"`
		Text    string `json:"text"`
		ESCPOS  []byte `json:"escpos_base64"` // encoding/json encodes []byte as base64
	}{resp.OrderId, resp.Text, resp.Escpos})
}

// --- helpers ---------------------------------------------------------------

func httpStatus(c codes.Code) int {
	switch c {
	case codes.InvalidArgument:
		return http.StatusBadRequest
	case codes.NotFound:
		return http.StatusNotFound
	case codes.AlreadyExists, codes.FailedPrecondition:
		return http.StatusConflict
	case codes.Unavailable:
		return http.StatusServiceUnavailable
	case codes.DeadlineExceeded:
		return http.StatusGatewayTimeout
	default:
		return http.StatusInternalServerError
	}
}

func writeGRPCError(w http.ResponseWriter, err error) {
	st, _ := status.FromError(err) // non-gRPC errors become codes.Unknown -> 500
	code := httpStatus(st.Code())
	msg := st.Message()
	if code >= 500 {
		msg = "upstream service unavailable or failed"
	}
	writeError(w, code, msg)
}

func writeError(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]string{"error": msg})
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}
