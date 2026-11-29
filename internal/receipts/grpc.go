package receipts

import (
	"context"
	"errors"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	receiptsv1 "github.com/DanielMino19/retail-pos/gen/receipts/v1"
)

// Server exposes stored receipts over gRPC.
type Server struct {
	receiptsv1.UnimplementedReceiptsServiceServer
	store *Store
}

func NewServer(store *Store) *Server { return &Server{store: store} }

func (s *Server) GetReceipt(ctx context.Context, req *receiptsv1.GetReceiptRequest) (*receiptsv1.GetReceiptResponse, error) {
	r, err := s.store.Get(ctx, req.OrderId)
	if errors.Is(err, ErrNotFound) {
		return nil, status.Error(codes.NotFound, "receipt not rendered yet")
	}
	if err != nil {
		return nil, status.Error(codes.InvalidArgument, "invalid order id")
	}
	return &receiptsv1.GetReceiptResponse{OrderId: req.OrderId, Text: r.Text, Escpos: r.ESCPOS}, nil
}
