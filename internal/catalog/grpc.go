package catalog

import (
	"context"
	"errors"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	catalogv1 "github.com/DanielMino19/retail-pos/gen/catalog/v1"
)

// Server adapts Store to the gRPC API.
type Server struct {
	catalogv1.UnimplementedCatalogServiceServer
	store *Store
}

func NewServer(store *Store) *Server { return &Server{store: store} }

func toProto(ps []Product) []*catalogv1.Product {
	out := make([]*catalogv1.Product, 0, len(ps))
	for _, p := range ps {
		out = append(out, &catalogv1.Product{
			Id: p.ID, Sku: p.SKU, Name: p.Name,
			PriceCents: p.PriceCents, TaxBps: p.TaxBps, Stock: p.Stock,
		})
	}
	return out
}

func (s *Server) ListProducts(ctx context.Context, req *catalogv1.ListProductsRequest) (*catalogv1.ListProductsResponse, error) {
	if req.StoreId == "" {
		return nil, status.Error(codes.InvalidArgument, "store_id is required")
	}
	ps, err := s.store.List(ctx, req.StoreId)
	if err != nil {
		return nil, status.Error(codes.Internal, "list products failed")
	}
	return &catalogv1.ListProductsResponse{Products: toProto(ps)}, nil
}

func (s *Server) GetProducts(ctx context.Context, req *catalogv1.GetProductsRequest) (*catalogv1.GetProductsResponse, error) {
	if req.StoreId == "" || len(req.ProductIds) == 0 {
		return nil, status.Error(codes.InvalidArgument, "store_id and product_ids are required")
	}
	ps, err := s.store.Get(ctx, req.StoreId, req.ProductIds)
	if err != nil {
		// Most likely a malformed uuid; do not leak driver details.
		return nil, status.Error(codes.InvalidArgument, "invalid product ids")
	}
	return &catalogv1.GetProductsResponse{Products: toProto(ps)}, nil
}

func (s *Server) ReserveStock(ctx context.Context, req *catalogv1.ReserveStockRequest) (*catalogv1.ReserveStockResponse, error) {
	if req.OrderId == "" || req.StoreId == "" || len(req.Items) == 0 {
		return nil, status.Error(codes.InvalidArgument, "order_id, store_id and items are required")
	}
	items := make([]Item, 0, len(req.Items))
	for _, it := range req.Items {
		if it.Quantity <= 0 {
			return nil, status.Error(codes.InvalidArgument, "quantity must be positive")
		}
		items = append(items, Item{ProductID: it.ProductId, Quantity: it.Quantity})
	}
	if err := s.store.Reserve(ctx, req.OrderId, req.StoreId, items); err != nil {
		if errors.Is(err, ErrInsufficientStock) {
			return nil, status.Error(codes.FailedPrecondition, err.Error())
		}
		return nil, status.Error(codes.Internal, "reserve stock failed")
	}
	return &catalogv1.ReserveStockResponse{}, nil
}

func (s *Server) ReleaseStock(ctx context.Context, req *catalogv1.ReleaseStockRequest) (*catalogv1.ReleaseStockResponse, error) {
	if req.OrderId == "" {
		return nil, status.Error(codes.InvalidArgument, "order_id is required")
	}
	if err := s.store.Release(ctx, req.OrderId); err != nil {
		return nil, status.Error(codes.Internal, "release stock failed")
	}
	return &catalogv1.ReleaseStockResponse{}, nil
}
