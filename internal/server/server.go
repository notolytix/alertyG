package server

import (
	"context"
	"log/slog"
	"net"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Rinsuind/alertyG/internal/types"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

type Notifier interface {
	Notify(ctx context.Context, payload types.Alertmanager) error
	Route(payload types.Alertmanager) (webhookURL string, ok bool)
}

const (
	deliveryTimeout = 30 * time.Second
	routeQueueSize  = 512
)

type Server struct {
	httpSrv  *http.Server
	draining atomic.Bool
	notifier Notifier
	logger   *slog.Logger
	baseCtx  context.Context
	cancel   context.CancelFunc
	lanesMu  sync.Mutex
	lanes    map[string]chan types.Alertmanager
	drain    chan struct{}
	workerWg sync.WaitGroup
}

func NewServer(listenAddr string, notifier Notifier, logger *slog.Logger) *Server {
	if logger == nil {
		logger = slog.Default()
	}
	logger = logger.With("component", "server")

	baseCtx, cancel := context.WithCancel(context.Background())
	s := &Server{
		notifier: notifier,
		logger:   logger,
		baseCtx:  baseCtx,
		cancel:   cancel,
		lanes:    make(map[string]chan types.Alertmanager),
		drain:    make(chan struct{}),
	}

	mux := http.NewServeMux()
	mux.Handle("GET /metrics", promhttp.Handler())
	mux.HandleFunc("GET /health", s.handleHealth)
	mux.HandleFunc("POST /dispatch", s.handleDispatch)

	s.httpSrv = &http.Server{
		Addr:              listenAddr,
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      15 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
	return s
}

func (s *Server) Start() error {
	ln, err := net.Listen("tcp", s.httpSrv.Addr)
	if err != nil {
		return err
	}
	s.logger.Info("http server listening", "addr", ln.Addr().String())
	return s.httpSrv.Serve(ln)
}

func (s *Server) Shutdown(ctx context.Context) error {
	s.logger.Info("http server shutting down")
	s.draining.Store(true)

	httpErr := s.httpSrv.Shutdown(ctx)

	close(s.drain)

	done := make(chan struct{})
	go func() {
		s.workerWg.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-ctx.Done():
		s.logger.Warn("shutdown deadline reached; cancelling in-flight deliveries")
		s.cancel()
		<-done
	}
	s.cancel()

	if httpErr != nil {
		s.logger.Error("http server shutdown failed", "error", httpErr)
	} else {
		s.logger.Info("http server shutdown complete")
	}
	return httpErr
}
