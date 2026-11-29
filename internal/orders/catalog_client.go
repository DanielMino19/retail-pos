package orders

import (
	"context"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	catalogv1 "github.com/DanielMino19/retail-pos/gen/catalog/v1"
)

// GRPCCatalog implements Catalog by calling the catalog service over gRPC.
type GRPCCatalog struct {
	client catalogv1.CatalogServiceClient
}

func NewGRPCCatalog(c catalogv1.CatalogServiceClient) *GRPCCatalog { return &GRPCCatalog{client: c} }

func (g *GRPCCatalog) GetProducts(ctx context.Context, storeID string, ids []string) ([]Product, error) {
	resp, err := g.client.GetProducts(ctx, &catalogv1.GetProductsRequest{StoreId: storeID, ProductIds: ids})
	if err != nil {
		return nil, mapCatalogErr(err)
	}
	out := make([]Product, 0, len(resp.Products))
	for _, p := range resp.Products {
		out = append(out, Product{ID: p.Id, SKU: p.Sku, Name: p.Name, PriceCents: p.PriceCents, TaxBps: int(p.TaxBps)})
	}
	return out, nil
}

func (g *GRPCCatalog) ReserveStock(ctx context.Context, orderID, storeID string, lines []RequestedLine) error {
	items := make([]*catalogv1.StockItem, len(lines))
	for i, l := range lines {
		items[i] = &catalogv1.StockItem{ProductId: l.ProductID, Quantity: int32(l.Quantity)}
	}
	_, err := g.client.ReserveStock(ctx, &catalogv1.ReserveStockRequest{OrderId: orderID, StoreId: storeID, Items: items})
	return mapCatalogErr(err)
}

func (g *GRPCCatalog) ReleaseStock(ctx context.Context, orderID string) error {
	_, err := g.client.ReleaseStock(ctx, &catalogv1.ReleaseStockRequest{OrderId: orderID})
	return mapCatalogErr(err)
}

// mapCatalogErr translates gRPC status codes into this package's errors, so the
// service layer does not depend on gRPC.
func mapCatalogErr(err error) error {
	switch status.Code(err) {
	case codes.OK:
		return nil
	case codes.FailedPrecondition:
		return ErrInsufficientStock
	case codes.InvalidArgument:
		return ErrInvalidRequest
	default:
		return err
	}
}
