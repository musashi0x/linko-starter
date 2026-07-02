package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"os/signal"
	"slices"
	"strings"
	"syscall"
	"time"

	pkgerr "github.com/pkg/errors"

	"github.com/lmittmann/tint"
	"github.com/mattn/go-isatty"
	"gopkg.in/natefinch/lumberjack.v2"

	"boot.dev/linko/internal/build"
	"boot.dev/linko/internal/linkoerr"
	"boot.dev/linko/internal/store"
)

// closeFunc cleans up any resources held by a logger and reports the first
// error encountered while doing so.
type closeFunc func() error

// MultiHandler fans an slog.Record out to multiple handlers, letting each one
// apply its own level filter and output destination.
type MultiHandler struct {
	handlers []slog.Handler
}

func NewMultiHandler(handlers ...slog.Handler) *MultiHandler {
	return &MultiHandler{handlers: handlers}
}

func (m *MultiHandler) Enabled(ctx context.Context, level slog.Level) bool {
	for _, h := range m.handlers {
		if h.Enabled(ctx, level) {
			return true
		}
	}
	return false
}

func (m *MultiHandler) Handle(ctx context.Context, r slog.Record) error {
	var errs []error
	for _, h := range m.handlers {
		if h.Enabled(ctx, r.Level) {
			if err := h.Handle(ctx, r.Clone()); err != nil {
				errs = append(errs, err)
			}
		}
	}
	return errors.Join(errs...)
}

func (m *MultiHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	hs := make([]slog.Handler, len(m.handlers))
	for i, h := range m.handlers {
		hs[i] = h.WithAttrs(attrs)
	}
	return &MultiHandler{handlers: hs}
}

func (m *MultiHandler) WithGroup(name string) slog.Handler {
	hs := make([]slog.Handler, len(m.handlers))
	for i, h := range m.handlers {
		hs[i] = h.WithGroup(name)
	}
	return &MultiHandler{handlers: hs}
}

type stackTracer interface {
	error
	StackTrace() pkgerr.StackTrace
}

type multiError interface {
	error
	Unwrap() []error
}

func errorAttrs(err error) []slog.Attr {
	var attrs []slog.Attr
	attrs = append(attrs, slog.String("message", err.Error()))

	if stackErr, ok := errors.AsType[stackTracer](err); ok {
		attrs = append(attrs, slog.String("stack_trace", fmt.Sprintf("%+v", stackErr.StackTrace())))
	}

	errAttrs := linkoerr.Attrs(err)
	attrs = append(attrs, errAttrs...)

	return attrs
}

func replaceAttr(_ []string, a slog.Attr) slog.Attr {
	sensitiveKeys := []string{"password", "key", "apikey", "secret", "pin", "creditcardno", "user"}
	if slices.Contains(sensitiveKeys, a.Key) {
		a.Value = slog.StringValue("[REDACTED]")
		return a
	}

	if a.Value.Kind() == slog.KindString {
		val := a.Value.String()
		if u, err := url.Parse(val); err == nil && u.User != nil {
			if _, hasPass := u.User.Password(); hasPass {
				u.User = url.UserPassword(u.User.Username(), "[REDACTED]")
				redactedURL := u.String()
				redactedURL = strings.ReplaceAll(redactedURL, "%5BREDACTED%5D", "[REDACTED]")
				a.Value = slog.StringValue(redactedURL)
			}
		}
	}

	if a.Value.Kind() == slog.KindAny {
		if err, ok := a.Value.Any().(error); ok {
			if multiErr, ok := errors.AsType[multiError](err); ok {
				var attrs []slog.Attr
				for i, e := range multiErr.Unwrap() {
					key := fmt.Sprintf("error_%d", i+1)
					attrs = append(attrs, slog.GroupAttrs(key, errorAttrs(e)...))
				}
				return slog.GroupAttrs("errors", attrs...)
			}

			attrs := errorAttrs(err)
			if flag.Lookup("test.v") != nil || len(attrs) > 1 {
				return slog.GroupAttrs("error", attrs...)
			}
			return slog.String("error", err.Error())
		}
	}
	return a
}

// initializeLogger returns a logger that always writes to STDERR at DEBUG and
// above. If logFile is non-empty (as it is in production), the logger also
// writes to that file at INFO and above through an 8 KiB buffered writer. The
// returned closeFunc cleans up logger resources: for the file logger it
// flushes the buffer and closes the file; for the STDERR-only logger it is a
// no-op that returns nil.
func initializeLogger(logFile string) (*slog.Logger, closeFunc, error) {
	noColor := !isatty.IsTerminal(os.Stderr.Fd()) && !isatty.IsCygwinTerminal(os.Stderr.Fd())
	stderrHandler := tint.NewHandler(os.Stderr, &tint.Options{
		Level:       slog.LevelDebug,
		ReplaceAttr: replaceAttr,
		NoColor:     noColor,
	})
	if logFile != "" {
		jackLogger := &lumberjack.Logger{
			Filename:   logFile,
			MaxSize:    1, // megabytes
			MaxBackups: 3,
			MaxAge:     28, // days
			Compress:   true,
		}
		fileHandler := slog.NewJSONHandler(jackLogger, &slog.HandlerOptions{
			Level:       slog.LevelInfo,
			ReplaceAttr: replaceAttr,
		})
		close := func() error {
			return jackLogger.Close()
		}
		return slog.New(NewMultiHandler(stderrHandler, fileHandler)), close, nil
	}
	return slog.New(stderrHandler), func() error { return nil }, nil
}

func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)

	httpPort := flag.Int("port", 8899, "port to listen on")
	dataDir := flag.String("data", "./data", "directory to store data")
	flag.Parse()

	status := run(ctx, cancel, *httpPort, *dataDir)
	cancel()
	os.Exit(status)
}

func run(ctx context.Context, cancel context.CancelFunc, httpPort int, dataDir string) int {
	logger, closeLogger, err := initializeLogger(os.Getenv("LINKO_LOG_FILE"))
	if err != nil {
		fmt.Fprintf(os.Stderr, "failed to initialize logger: %v\n", err)
		return 1
	}
	hostname, err := os.Hostname()
	if err != nil {
		hostname = "unknown"
	}

	logger = logger.With(
		slog.String("git_sha", build.GitSHA),
		slog.String("build_time", build.BuildTime),
		slog.String("env", os.Getenv("ENV")),
		slog.String("hostname", hostname),
	)
	// Defer a wrapper rather than the closeFunc itself: a bare defer would
	// discard its returned error. The logger isn't usable during cleanup, so
	// write any error straight to STDERR.
	defer func() {
		if err := closeLogger(); err != nil {
			fmt.Fprintf(os.Stderr, "failed to clean up logger: %v\n", err)
		}
	}()

	st, err := store.New(dataDir, logger)
	if err != nil {
		logger.Error(fmt.Sprintf("failed to create store: %v", err))
		return 1
	}
	s := newServer(*st, httpPort, cancel, logger)
	var serverErr error
	go func() {
		serverErr = s.start()
	}()

	<-ctx.Done()
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	logger.Debug("Linko is shutting down")
	if err := s.shutdown(shutdownCtx); err != nil {
		logger.Error(fmt.Sprintf("failed to shutdown server: %v", err))
		return 1
	}
	if serverErr != nil {
		logger.Error(fmt.Sprintf("server error: %v", serverErr))
		return 1
	}
	return 0
}
