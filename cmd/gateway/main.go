package main

import (
	"context"
	"errors"
	"net/http"
	"os"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"

	catalogv1 "github.com/DanielMino19/retail-pos/gen/catalog/v1"
	ordersv1 "github.com/DanielMino19/retail-pos/gen/orders/v1"
	receiptsv1 "github.com/DanielMino19/retail-pos/gen/receipts/v1"
	"github.com/DanielMino19/retail-pos/internal/gateway"
	"github.com/DanielMino19/retail-pos/internal/platform"
)

func dial(addr string) *grpc.ClientConn {
	conn, err := grpc.NewClient(addr, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		panic(err) // only fails on a malformed target
	}
	return conn
}

func main() {
	log := platform.NewLogger("gateway")
	ctx, stop := platform.SignalContext()
	defer stop()

	cat := dial(platform.Env("CATALOG_ADDR", "localhost:9001"))
	ord := dial(platform.Env("ORDERS_ADDR", "localhost:9002"))
	rec := dial(platform.Env("RECEIPTS_ADDR", "localhost:9003"))
	defer cat.Close()
	defer ord.Close()
	defer rec.Close()

	g := &gateway.Gateway{
		Catalog:  catalogv1.NewCatalogServiceClient(cat),
		Orders:   ordersv1.NewOrdersServiceClient(ord),
		Receipts: receiptsv1.NewReceiptsServiceClient(rec),
	}
	srv := &http.Server{
		Addr:              platform.Env("HTTP_ADDR", ":8080"),
		Handler:           g.Handler(),
		ReadHeaderTimeout: 5 * time.Second,
	}
	go func() {
		<-ctx.Done()
		shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		srv.Shutdown(shutdown)
	}()
	log.Info("http listening", "addr", srv.Addr)
	if err := srv.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
		log.Error("serve", "err", err)
		os.Exit(1)
	}
}
