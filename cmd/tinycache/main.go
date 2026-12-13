package main

import (
	"context"
	"errors"
	"flag"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"tinycache/internal/config"
	"tinycache/internal/dashboard"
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

	var httpSrv *http.Server
	if cfg.HTTPPort > 0 {
		httpLn, err := net.Listen("tcp", cfg.HTTPAddress())
		if err != nil {
			logger.Printf("warning: visual dashboard unavailable on http://%s: %v", cfg.HTTPAddress(), err)
		} else {
			dash := dashboard.New(cfg, s, m)
			httpSrv = &http.Server{
				Handler:           dash.Handler(),
				ReadHeaderTimeout: 5 * time.Second,
			}
			logger.Printf("Visual Dashboard listening at http://%s", cfg.HTTPAddress())
			go func() {
				if err := httpSrv.Serve(httpLn); err != nil && !errors.Is(err, http.ErrServerClosed) {
					logger.Printf("dashboard stopped with error: %v", err)
				}
			}()
		}
	}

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
		if httpSrv != nil {
			if err := httpSrv.Shutdown(shutdownCtx); err != nil {
				logger.Printf("dashboard shutdown error: %v", err)
			}
		}
		if err := srv.Shutdown(shutdownCtx); err != nil {
			logger.Printf("graceful shutdown error: %v", err)
		}
		if err := <-errCh; err != nil {
			logger.Printf("listener closed with error: %v", err)
		}
		logger.Println("server stopped cleanly")
	}
}
