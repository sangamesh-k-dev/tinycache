package main

import (
	"context"
	"errors"
	"flag"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"

	"tinycache/internal/config"
	"tinycache/internal/metrics"
	"tinycache/internal/server"
	"tinycache/internal/store"
)

func main() {
	logger := log.New(os.Stdout, "[tinycache] ", log.LstdFlags)

	cfg, err := config.ParseFlags(os.Args[1:], os.Stderr)
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			os.Exit(0)
		}
		logger.Fatalf("configuration error: %v", err)
	}

	m := metrics.New()
	s := store.New(cfg.MaxMemory, store.RealClock{}, m)
	srv := server.New(cfg, s, m, logger)

	sigCtx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	errCh := make(chan error, 1)
	go func() {
		logger.Printf("TinyCache v%s listening on %s (max-memory=%d bytes, max-clients=%d)",
			metrics.Version, cfg.Address(), cfg.MaxMemory, cfg.MaxClients)
		errCh <- srv.ListenAndServe()
	}()

	select {
	case err := <-errCh:
		if err != nil {
			logger.Fatalf("server stopped with error: %v", err)
		}
	case <-sigCtx.Done():
		logger.Println("shutdown signal received, closing connections...")
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := srv.Shutdown(shutdownCtx); err != nil {
			logger.Printf("graceful shutdown error: %v", err)
		}
		if err := <-errCh; err != nil {
			logger.Printf("listener closed with error: %v", err)
		}
		logger.Println("server stopped cleanly")
	}
}
