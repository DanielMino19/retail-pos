package main

import (
	"os"

	"google.golang.org/grpc"

	catalogv1 "github.com/DanielMino19/retail-pos/gen/catalog/v1"
	"github.com/DanielMino19/retail-pos/internal/catalog"
	"github.com/DanielMino19/retail-pos/internal/platform"
)

func main() {
	log := platform.NewLogger("catalog")
	ctx, stop := platform.SignalContext()
	defer stop()

	dbURL := platform.Env("DATABASE_URL", "postgres://pos:pos@localhost:5432/catalog?sslmode=disable")
	if err := platform.Migrate(dbURL, catalog.Migrations, "migrations"); err != nil {
		log.Error("migrate", "err", err)
		os.Exit(1)
	}
	db, err := platform.OpenDB(ctx, dbURL)
	if err != nil {
		log.Error("db", "err", err)
		os.Exit(1)
	}
	defer db.Close()

	srv := grpc.NewServer()
	catalogv1.RegisterCatalogServiceServer(srv, catalog.NewServer(catalog.NewStore(db)))
	if err := platform.ServeGRPC(ctx, platform.Env("GRPC_ADDR", ":9001"), srv, log); err != nil {
		log.Error("serve", "err", err)
		os.Exit(1)
	}
}
