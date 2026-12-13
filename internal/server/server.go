package server

import (
	"context"
	"errors"
	"io"
	"log"
	"net"
	"sync"
	"sync/atomic"

	"tinycache/internal/commands"
	"tinycache/internal/config"
	"tinycache/internal/metrics"
	"tinycache/internal/store"
)

// Server manages the TCP listener, bounded client goroutines, and lifecycle shutdown.
type Server struct {
	cfg      config.Config
	store    *store.Store
	metrics  *metrics.Metrics
	handler  *Handler
	logger   *log.Logger
	sem      chan struct{}
	wg       sync.WaitGroup
	mu       sync.Mutex
	listener net.Listener
	conns    map[net.Conn]struct{}
	closing  atomic.Bool
	cancel   context.CancelFunc
	expDone  <-chan struct{}
}

// New constructs a TCP Server configured with cfg, s, and m.
func New(cfg config.Config, s *store.Store, m *metrics.Metrics, logger *log.Logger) *Server {
	if logger == nil {
		logger = log.New(io.Discard, "", 0)
	}
	reg := commands.NewRegistry(s, cfg, m)
	return &Server{
		cfg:     cfg,
		store:   s,
		metrics: m,
		handler: NewHandler(reg),
		logger:  logger,
		sem:     make(chan struct{}, cfg.MaxClients),
		conns:   make(map[net.Conn]struct{}),
	}
}

// ListenAndServe binds the configured TCP address and serves incoming clients until shutdown.
func (s *Server) ListenAndServe() error {
	ln, err := net.Listen("tcp", s.cfg.Address())
	if err != nil {
		return err
	}
	return s.Serve(ln)
}

// Serve accepts connections on ln until Shutdown is called or an unrecoverable error occurs.
func (s *Server) Serve(ln net.Listener) error {
	ctx, cancel := context.WithCancel(context.Background())

	s.mu.Lock()
	s.listener = ln
	s.cancel = cancel
	s.expDone = s.store.StartExpirationWorker(ctx, s.cfg.ExpireInterval)
	s.mu.Unlock()

	for {
		conn, err := ln.Accept()
		if err != nil {
			if s.closing.Load() || errors.Is(err, net.ErrClosed) {
				return nil
			}
			var ne net.Error
			if errors.As(err, &ne) && ne.Timeout() {
				continue
			}
			return err
		}

		select {
		case s.sem <- struct{}{}:
			s.trackConn(conn)
			if s.metrics != nil {
				s.metrics.IncConnectedClients()
			}
			s.wg.Add(1)
			go s.serveConn(conn)
		default:
			rejectMaxClients(conn, s.logger)
		}
	}
}

// Addr returns the bound listener address, or nil if not listening yet.
func (s *Server) Addr() net.Addr {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.listener == nil {
		return nil
	}
	return s.listener.Addr()
}

// Shutdown stops accepting new connections, closes active clients, stops the expiration worker,
// and waits for all goroutines to exit or until ctx expires.
func (s *Server) Shutdown(ctx context.Context) error {
	s.closing.Store(true)

	s.mu.Lock()
	ln := s.listener
	cancel := s.cancel
	expDone := s.expDone
	active := make([]net.Conn, 0, len(s.conns))
	for c := range s.conns {
		active = append(active, c)
	}
	s.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	var closeErr error
	if ln != nil {
		if err := ln.Close(); err != nil && !errors.Is(err, net.ErrClosed) {
			closeErr = err
		}
	}
	for _, c := range active {
		_ = c.Close()
	}

	done := make(chan struct{})
	go func() {
		s.wg.Wait()
		if expDone != nil {
			<-expDone
		}
		close(done)
	}()

	select {
	case <-done:
		return closeErr
	case <-ctx.Done():
		if closeErr != nil {
			return closeErr
		}
		return ctx.Err()
	}
}

func (s *Server) trackConn(conn net.Conn) {
	s.mu.Lock()
	s.conns[conn] = struct{}{}
	s.mu.Unlock()
}

func (s *Server) untrackConn(conn net.Conn) {
	s.mu.Lock()
	delete(s.conns, conn)
	s.mu.Unlock()
}
