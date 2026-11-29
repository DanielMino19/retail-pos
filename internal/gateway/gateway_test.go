package gateway

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"

	ordersv1 "github.com/DanielMino19/retail-pos/gen/orders/v1"
	receiptsv1 "github.com/DanielMino19/retail-pos/gen/receipts/v1"
)

// fakeOrders embeds the client interface; only the methods under test are implemented.
type fakeOrders struct {
	ordersv1.OrdersServiceClient
	gotKey   string
	replayed bool
	err      error
}

func (f *fakeOrders) CreateOrder(_ context.Context, in *ordersv1.CreateOrderRequest, _ ...grpc.CallOption) (*ordersv1.CreateOrderResponse, error) {
	f.gotKey = in.IdempotencyKey
	if f.err != nil {
		return nil, f.err
	}
	return &ordersv1.CreateOrderResponse{
		Replayed: f.replayed,
		Order:    &ordersv1.Order{Id: "o1", Status: "open", TotalCents: 298, CreatedAt: timestamppb.Now()},
	}, nil
}

func (f *fakeOrders) PayOrder(_ context.Context, _ *ordersv1.PayOrderRequest, _ ...grpc.CallOption) (*ordersv1.PayOrderResponse, error) {
	return nil, f.err
}

type fakeReceipts struct {
	receiptsv1.ReceiptsServiceClient
}

func (fakeReceipts) GetReceipt(context.Context, *receiptsv1.GetReceiptRequest, ...grpc.CallOption) (*receiptsv1.GetReceiptResponse, error) {
	return nil, status.Error(codes.NotFound, "receipt not rendered yet")
}

func do(h http.Handler, method, path, body string, headers map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestCreateOrder(t *testing.T) {
	const body = `{"store_id":"store-1","lines":[{"product_id":"p","quantity":2}]}`
	tests := []struct {
		name     string
		body     string
		headers  map[string]string
		orders   *fakeOrders
		wantCode int
	}{
		{"created", body, map[string]string{"Idempotency-Key": "k1"}, &fakeOrders{}, http.StatusCreated},
		{"replayed returns 200", body, map[string]string{"Idempotency-Key": "k1"}, &fakeOrders{replayed: true}, http.StatusOK},
		{"missing key", body, nil, &fakeOrders{}, http.StatusBadRequest},
		{"bad json", `{`, map[string]string{"Idempotency-Key": "k"}, &fakeOrders{}, http.StatusBadRequest},
		{"unknown field", `{"nope":1}`, map[string]string{"Idempotency-Key": "k"}, &fakeOrders{}, http.StatusBadRequest},
		{"key reuse conflict", body, map[string]string{"Idempotency-Key": "k"}, &fakeOrders{err: status.Error(codes.AlreadyExists, "reused")}, http.StatusConflict},
		{"out of stock", body, map[string]string{"Idempotency-Key": "k"}, &fakeOrders{err: status.Error(codes.FailedPrecondition, "no stock")}, http.StatusConflict},
		{"upstream down", body, map[string]string{"Idempotency-Key": "k"}, &fakeOrders{err: status.Error(codes.Unavailable, "dial tcp secret-host")}, http.StatusServiceUnavailable},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := (&Gateway{Orders: tt.orders, Receipts: fakeReceipts{}}).Handler()
			rec := do(h, http.MethodPost, "/api/orders", tt.body, tt.headers)
			if rec.Code != tt.wantCode {
				t.Fatalf("code = %d, want %d (%s)", rec.Code, tt.wantCode, rec.Body)
			}
			if tt.wantCode == http.StatusCreated && tt.orders.gotKey != "k1" {
				t.Fatalf("idempotency key not forwarded: %q", tt.orders.gotKey)
			}
			if strings.Contains(rec.Body.String(), "secret-host") {
				t.Fatal("upstream error details leaked to the client")
			}
		})
	}
}

func TestCreateOrderResponseShape(t *testing.T) {
	h := (&Gateway{Orders: &fakeOrders{}}).Handler()
	rec := do(h, http.MethodPost, "/api/orders", `{"store_id":"s","lines":[{"product_id":"p","quantity":1}]}`,
		map[string]string{"Idempotency-Key": "k"})
	var got map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got["total_cents"] != float64(298) || got["status"] != "open" {
		t.Fatalf("body = %v", got)
	}
}

func TestReceiptNotReady(t *testing.T) {
	h := (&Gateway{Receipts: fakeReceipts{}}).Handler()
	if rec := do(h, http.MethodGet, "/api/orders/o1/receipt", "", nil); rec.Code != http.StatusNotFound {
		t.Fatalf("code = %d", rec.Code)
	}
}

func TestPayInvalidTransition(t *testing.T) {
	h := (&Gateway{Orders: &fakeOrders{err: status.Error(codes.FailedPrecondition, "invalid status transition")}}).Handler()
	if rec := do(h, http.MethodPost, "/api/orders/o1/pay", "", nil); rec.Code != http.StatusConflict {
		t.Fatalf("code = %d", rec.Code)
	}
}
