package main

import (
	"os"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"

	ordersv1 "github.com/DanielMino19/retail-pos/gen/orders/v1"
	receiptsv1 "github.com/DanielMino19/retail-pos/gen/receipts/v1"
	"github.com/DanielMino19/retail-pos/internal/platform"
	"github.com/DanielMino19/retail-pos/internal/receipts"
)

func main() {
	log := platform.NewLogger("receipts")
	ctx, stop := platform.SignalContext()
	defer stop()

	dbURL := platform.Env("DATABASE_URL", "postgres://pos:pos@localhost:5432/receipts?sslmode=disable")
	if err := platform.Migrate(dbURL, receipts.Migrations, "migrations"); err != nil {
		log.Error("migrate", "err", err)
		os.Exit(1)
	}
	db, err := platform.OpenDB(ctx, dbURL)
	if err != nil {
		log.Error("db", "err", err)
		os.Exit(1)
	}
	defer db.Close()

	conn, err := grpc.NewClient(platform.Env("ORDERS_ADDR", "localhost:9002"),
		grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		log.Error("orders client", "err", err)
		os.Exit(1)
	}
	defer conn.Close()

	store := receipts.NewStore(db)
	worker := receipts.NewWorker(receipts.NewGRPCSource(ordersv1.NewOutboxServiceClient(conn)), store, log)
	go worker.Run(ctx, time.Second)

	srv := grpc.NewServer()
	receiptsv1.RegisterReceiptsServiceServer(srv, receipts.NewServer(store))
	if err := platform.ServeGRPC(ctx, platform.Env("GRPC_ADDR", ":9003"), srv, log); err != nil {
		log.Error("serve", "err", err)
		os.Exit(1)
	}
}
