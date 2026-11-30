package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/smileboywtu/gatepilot/internal/config"
	"github.com/smileboywtu/gatepilot/internal/db"
	"github.com/smileboywtu/gatepilot/internal/server"
)

func main() {
	cmd := "serve"
	if len(os.Args) > 1 {
		cmd = os.Args[1]
	}

	switch cmd {
	case "serve":
		runServe()
	default:
		fmt.Fprintf(os.Stderr, "usage: gatepilot [serve]\n")
		os.Exit(2)
	}
}

func runServe() {
	cfg := config.Load()
	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()

	var store db.Store
	if cfg.DatabaseURL != "" {
		pgStore, err := db.NewPostgresStore(ctx, cfg.DatabaseURL)
		if err != nil {
			log.Fatalf("connect postgres failed: %v", err)
		}
		store = pgStore
		log.Printf("storage: PostgreSQL connected and migrations applied")
	} else {
		store = db.NewMemStore()
		log.Printf("storage: in-memory store (set GATEPILOT_DATABASE_URL for PostgreSQL)")
	}
	defer store.Close()

	app := server.New(cfg, store)
	defer app.Close()
	if cfg.DataDir != "" {
		log.Printf("persistence: data directory enabled at %s", cfg.DataDir)
	}
	httpSrv := &http.Server{
		Addr:              cfg.Addr,
		Handler:           app.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}

	go func() {
		<-ctx.Done()
		shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer shutdownCancel()
		_ = httpSrv.Shutdown(shutdownCtx)
	}()

	log.Printf("GatePilot OSS listening on http://%s (target_lab=%v)", cfg.Addr, cfg.EnableTargetLab)
	if err := httpSrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Fatalf("server error: %v", err)
	}
}
