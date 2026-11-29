package orders

import (
	"context"
	"errors"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"

	ordersv1 "github.com/DanielMino19/retail-pos/gen/orders/v1"
)

// Server exposes Service (and the outbox) over gRPC.
type Server struct {
	ordersv1.UnimplementedOrdersServiceServer
	ordersv1.UnimplementedOutboxServiceServer
	svc *Service
}

func NewServer(svc *Service) *Server { return &Server{svc: svc} }

// toStatus maps domain errors to gRPC codes. Unknown errors become Internal
// with a generic message, so internals never leak to clients.
func toStatus(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, ErrNotFound):
		return status.Error(codes.NotFound, err.Error())
	case errors.Is(err, ErrInvalidRequest), errors.Is(err, ErrUnknownProduct),
		errors.Is(err, ErrEmptyOrder), errors.Is(err, ErrInvalidQuantity):
		return status.Error(codes.InvalidArgument, err.Error())
	case errors.Is(err, ErrIdempotencyConflict):
		return status.Error(codes.AlreadyExists, err.Error())
	case errors.Is(err, ErrInvalidTransition), errors.Is(err, ErrInsufficientStock):
		return status.Error(codes.FailedPrecondition, err.Error())
	default:
		return status.Error(codes.Internal, "internal error")
	}
}

func toProto(o *Order) *ordersv1.Order {
	p := &ordersv1.Order{
		Id: o.ID, StoreId: o.StoreID, Status: string(o.Status),
		SubtotalCents: o.SubtotalCents, TaxCents: o.TaxCents, TotalCents: o.TotalCents,
		CreatedAt: timestamppb.New(o.CreatedAt),
	}
	if o.PaidAt != nil {
		p.PaidAt = timestamppb.New(*o.PaidAt)
	}
	for _, l := range o.Lines {
		p.Lines = append(p.Lines, &ordersv1.OrderLine{
			ProductId: l.ProductID, Sku: l.SKU, Name: l.Name, Quantity: int32(l.Quantity),
			UnitPriceCents: l.UnitPriceCents, TaxBps: int32(l.TaxBps),
			NetCents: l.NetCents, TaxCents: l.TaxCents,
		})
	}
	return p
}

func (s *Server) CreateOrder(ctx context.Context, req *ordersv1.CreateOrderRequest) (*ordersv1.CreateOrderResponse, error) {
	lines := make([]RequestedLine, len(req.Lines))
	for i, l := range req.Lines {
		lines[i] = RequestedLine{ProductID: l.ProductId, Quantity: int(l.Quantity)}
	}
	o, replayed, err := s.svc.Create(ctx, CreateRequest{IdempotencyKey: req.IdempotencyKey, StoreID: req.StoreId, Lines: lines})
	if err != nil {
		return nil, toStatus(err)
	}
	return &ordersv1.CreateOrderResponse{Order: toProto(o), Replayed: replayed}, nil
}

func (s *Server) GetOrder(ctx context.Context, req *ordersv1.GetOrderRequest) (*ordersv1.GetOrderResponse, error) {
	o, err := s.svc.Get(ctx, req.OrderId)
	if err != nil {
		return nil, toStatus(err)
	}
	return &ordersv1.GetOrderResponse{Order: toProto(o)}, nil
}

func (s *Server) PayOrder(ctx context.Context, req *ordersv1.PayOrderRequest) (*ordersv1.PayOrderResponse, error) {
	o, err := s.svc.Pay(ctx, req.OrderId)
	if err != nil {
		return nil, toStatus(err)
	}
	return &ordersv1.PayOrderResponse{Order: toProto(o)}, nil
}

func (s *Server) CancelOrder(ctx context.Context, req *ordersv1.CancelOrderRequest) (*ordersv1.CancelOrderResponse, error) {
	o, err := s.svc.Cancel(ctx, req.OrderId)
	if err != nil {
		return nil, toStatus(err)
	}
	return &ordersv1.CancelOrderResponse{Order: toProto(o)}, nil
}

func (s *Server) FetchPendingEvents(ctx context.Context, req *ordersv1.FetchPendingEventsRequest) (*ordersv1.FetchPendingEventsResponse, error) {
	evs, err := s.svc.PendingEvents(ctx, int(req.Limit))
	if err != nil {
		return nil, toStatus(err)
	}
	resp := &ordersv1.FetchPendingEventsResponse{}
	for _, e := range evs {
		resp.Events = append(resp.Events, &ordersv1.OutboxEvent{
			Id: e.ID, EventType: e.Type, AggregateId: e.AggregateID,
			Payload: e.Payload, CreatedAt: timestamppb.New(e.CreatedAt),
		})
	}
	return resp, nil
}

func (s *Server) AckEvents(ctx context.Context, req *ordersv1.AckEventsRequest) (*ordersv1.AckEventsResponse, error) {
	if err := s.svc.Ack(ctx, req.Ids); err != nil {
		return nil, toStatus(err)
	}
	return &ordersv1.AckEventsResponse{}, nil
}
