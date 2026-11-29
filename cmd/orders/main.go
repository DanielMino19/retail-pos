package main

import (
	"os"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"

	catalogv1 "github.com/DanielMino19/retail-pos/gen/catalog/v1"
	ordersv1 "github.com/DanielMino19/retail-pos/gen/orders/v1"
	"github.com/DanielMino19/retail-pos/internal/orders"
	"github.com/DanielMino19/retail-pos/internal/platform"
)

func main() {
	log := platform.NewLogger("orders")
	ctx, stop := platform.SignalContext()
	defer stop()

	dbURL := platform.Env("DATABASE_URL", "postgres://pos:pos@localhost:5432/orders?sslmode=disable")
	if err := platform.Migrate(dbURL, orders.Migrations, "migrations"); err != nil {
		log.Error("migrate", "err", err)
		os.Exit(1)
	}
	db, err := platform.OpenDB(ctx, dbURL)
	if err != nil {
		log.Error("db", "err", err)
		os.Exit(1)
	}
	defer db.Close()

	// grpc.NewClient connects lazily, so startup order does not matter.
	conn, err := grpc.NewClient(platform.Env("CATALOG_ADDR", "localhost:9001"),
		grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		log.Error("catalog client", "err", err)
		os.Exit(1)
	}
	defer conn.Close()

	svc := orders.NewService(orders.NewPgRepository(db), orders.NewGRPCCatalog(catalogv1.NewCatalogServiceClient(conn)))
	srv := grpc.NewServer()
	api := orders.NewServer(svc)
	ordersv1.RegisterOrdersServiceServer(srv, api)
	ordersv1.RegisterOutboxServiceServer(srv, api)
	if err := platform.ServeGRPC(ctx, platform.Env("GRPC_ADDR", ":9002"), srv, log); err != nil {
		log.Error("serve", "err", err)
		os.Exit(1)
	}
}
