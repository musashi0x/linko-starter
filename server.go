package main

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"time"

	"github.com/prometheus/client_golang/prometheus/promhttp"

	"boot.dev/linko/internal/store"
)

type server struct {
	httpServer *http.Server
	store      store.Store
	cancel     context.CancelFunc
	logger     *slog.Logger
}

func newServer(store store.Store, port int, cancel context.CancelFunc, logger *slog.Logger) *server {
	mux := http.NewServeMux()

	srv := &http.Server{
		Addr:    fmt.Sprintf(":%d", port),
		Handler: mux,
	}

	s := &server{
		httpServer: srv,
		store:      store,
		cancel:     cancel,
		logger:     logger,
	}

	mux.HandleFunc("GET /", s.handlerIndex)
	mux.Handle("GET /metrics", promhttp.Handler())
	mux.Handle("POST /api/login", s.authMiddleware(http.HandlerFunc(s.handlerLogin)))
	mux.Handle("POST /api/shorten", s.authMiddleware(http.HandlerFunc(s.handlerShortenLink)))
	mux.Handle("GET /api/stats", s.authMiddleware(http.HandlerFunc(s.handlerStats)))
	mux.Handle("GET /api/urls", s.authMiddleware(http.HandlerFunc(s.handlerListURLs)))
	mux.HandleFunc("GET /{shortCode}", s.handlerRedirect)
	mux.HandleFunc("POST /admin/shutdown", s.handlerShutdown)

	srv.Handler = requestID(requestLogger(s.logger)(mux))

	return s
}

func (s *server) start() error {
	ln, err := net.Listen("tcp", s.httpServer.Addr)
	if err != nil {
		return err
	}
	s.logger.Debug(fmt.Sprintf("Linko is running on http://localhost:%d", ln.Addr().(*net.TCPAddr).Port))
	if err := s.httpServer.Serve(ln); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

func (s *server) shutdown(ctx context.Context) error {
	return s.httpServer.Shutdown(ctx)
}

type spyReadCloser struct {
	io.ReadCloser
	readBytes int64
}

func (s *spyReadCloser) Read(p []byte) (int, error) {
	n, err := s.ReadCloser.Read(p)
	s.readBytes += int64(n)
	return n, err
}

type spyResponseWriter struct {
	http.ResponseWriter
	statusCode   int
	writtenBytes int64
}

func (s *spyResponseWriter) WriteHeader(statusCode int) {
	if s.statusCode == 0 {
		s.statusCode = statusCode
	}
	s.ResponseWriter.WriteHeader(statusCode)
}

func (s *spyResponseWriter) Write(p []byte) (int, error) {
	if s.statusCode == 0 {
		s.statusCode = http.StatusOK
	}
	n, err := s.ResponseWriter.Write(p)
	s.writtenBytes += int64(n)
	return n, err
}

type LogContext struct {
	Username string
	Error    error
}

const logContextKey contextKey = "log_context"

func requestID(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reqID := r.Header.Get("X-Request-ID")
		if reqID == "" {
			reqID = rand.Text()
		}
		w.Header().Set("X-Request-ID", reqID)
		next.ServeHTTP(w, r)
	})
}

func requestLogger(logger *slog.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			start := time.Now()

			var bodySpy *spyReadCloser
			if r.Body != nil {
				bodySpy = &spyReadCloser{ReadCloser: r.Body}
				r.Body = bodySpy
			}

			wSpy := &spyResponseWriter{ResponseWriter: w}

			logCtx := &LogContext{}
			r = r.WithContext(context.WithValue(r.Context(), logContextKey, logCtx))

			next.ServeHTTP(wSpy, r)

			duration := time.Since(start)

			var reqBodyBytes int64
			if bodySpy != nil {
				reqBodyBytes = bodySpy.readBytes
			}

			status := wSpy.statusCode
			if status == 0 {
				status = http.StatusOK
			}

			logArgs := []any{
				"request_id", w.Header().Get("X-Request-ID"),
				"method", r.Method,
				"path", r.URL.Path,
				"client_ip", redactIP(r.RemoteAddr),
				"duration", duration,
				"request_body_bytes", reqBodyBytes,
				"response_status", status,
				"response_body_bytes", wSpy.writtenBytes,
			}
			if logCtx.Username != "" {
				logArgs = append(logArgs, "user", logCtx.Username)
			}
			if logCtx.Error != nil {
				logArgs = append(logArgs, "error", logCtx.Error)
			}

			logger.Info("Served request", logArgs...)
		})
	}
}

func redactIP(addr string) string {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		host = addr
	}

	ip := net.ParseIP(host)
	if ip == nil {
		return addr
	}

	ip4 := ip.To4()
	if ip4 == nil {
		return addr
	}

	return fmt.Sprintf("%d.%d.%d.x", ip4[0], ip4[1], ip4[2])
}

func httpError(ctx context.Context, w http.ResponseWriter, statusCode int, err error) {
	if logCtx, ok := ctx.Value(logContextKey).(*LogContext); ok && logCtx != nil {
		logCtx.Error = err
	}
	msg := err.Error()
	if statusCode == http.StatusUnauthorized || statusCode == http.StatusForbidden || statusCode == http.StatusInternalServerError {
		msg = http.StatusText(statusCode)
	}
	http.Error(w, msg, statusCode)
}

func (s *server) handlerShutdown(w http.ResponseWriter, r *http.Request) {
	if os.Getenv("ENV") == "production" {
		http.NotFound(w, r)
		return
	}
	w.WriteHeader(http.StatusOK)
	go s.cancel()
}
