package main

import (
	"bytes"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"boot.dev/linko/internal/linkoerr"
	pkgerr "github.com/pkg/errors"
)

func Test_requestLogger(t *testing.T) {
	logBuffer := &bytes.Buffer{}

	logger := slog.New(slog.NewTextHandler(logBuffer, &slog.HandlerOptions{
		ReplaceAttr: func(groups []string, a slog.Attr) slog.Attr {
			if a.Key == slog.TimeKey {
				return slog.Time(slog.TimeKey, time.Date(2023, 10, 1, 12, 34, 57, 0, time.UTC))
			}
			if a.Key == "duration" {
				return slog.Duration("duration", 100*time.Millisecond)
			}
			return a
		},
	}))

	requestLoggerMiddleware := requestLogger(logger)
	dummyHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {})
	loggedHandler := requestID(requestLoggerMiddleware(dummyHandler))

	req := httptest.NewRequest("GET", "http://lin.ko/api/stats", nil)
	req.Header.Set("X-Request-ID", "test-request-id-123")
	rr := httptest.NewRecorder()
	loggedHandler.ServeHTTP(rr, req)

	const expectedLogString = `time=2023-10-01T12:34:57.000Z level=INFO msg="Served request" request_id=test-request-id-123 method=GET path=/api/stats client_ip=192.0.2.1:1234 duration=100ms request_body_bytes=0 response_status=200 response_body_bytes=0` + "\n"
	const expectedStatusCode = http.StatusOK

	if got := logBuffer.String(); got != expectedLogString {
		t.Errorf("unexpected log output:\n  got:  %q\n  want: %q", got, expectedLogString)
	}
	if rr.Code != expectedStatusCode {
		t.Errorf("unexpected status code: got %d, want %d", rr.Code, expectedStatusCode)
	}
	if rr.Header().Get("X-Request-ID") != "test-request-id-123" {
		t.Errorf("expected response header X-Request-ID to be %q, got %q", "test-request-id-123", rr.Header().Get("X-Request-ID"))
	}
}

func Test_requestLogger_with_user(t *testing.T) {
	logBuffer := &bytes.Buffer{}

	logger := slog.New(slog.NewTextHandler(logBuffer, &slog.HandlerOptions{
		ReplaceAttr: func(groups []string, a slog.Attr) slog.Attr {
			if a.Key == slog.TimeKey {
				return slog.Time(slog.TimeKey, time.Date(2023, 10, 1, 12, 34, 57, 0, time.UTC))
			}
			if a.Key == "duration" {
				return slog.Duration("duration", 100*time.Millisecond)
			}
			return a
		},
	}))

	requestLoggerMiddleware := requestLogger(logger)
	dummyHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if logCtx, ok := r.Context().Value(logContextKey).(*LogContext); ok {
			logCtx.Username = "frodo"
		}
	})
	loggedHandler := requestID(requestLoggerMiddleware(dummyHandler))

	req := httptest.NewRequest("GET", "http://lin.ko/api/stats", nil)
	req.Header.Set("X-Request-ID", "test-request-id-user-456")
	rr := httptest.NewRecorder()
	loggedHandler.ServeHTTP(rr, req)

	const expectedLogString = `time=2023-10-01T12:34:57.000Z level=INFO msg="Served request" request_id=test-request-id-user-456 method=GET path=/api/stats client_ip=192.0.2.1:1234 duration=100ms request_body_bytes=0 response_status=200 response_body_bytes=0 user=frodo` + "\n"
	const expectedStatusCode = http.StatusOK

	if got := logBuffer.String(); got != expectedLogString {
		t.Errorf("unexpected log output:\n  got:  %q\n  want: %q", got, expectedLogString)
	}
	if rr.Code != expectedStatusCode {
		t.Errorf("unexpected status code: got %d, want %d", rr.Code, expectedStatusCode)
	}
	if rr.Header().Get("X-Request-ID") != "test-request-id-user-456" {
		t.Errorf("expected response header X-Request-ID to be %q, got %q", "test-request-id-user-456", rr.Header().Get("X-Request-ID"))
	}
}

func Test_replaceAttr_ErrorGrouping(t *testing.T) {
	t.Run("plain error", func(t *testing.T) {
		logBuffer := &bytes.Buffer{}
		logger := slog.New(slog.NewJSONHandler(logBuffer, &slog.HandlerOptions{
			ReplaceAttr: replaceAttr,
		}))
		err := errors.New("plain error message")
		logger.Error("some context", "error", err)

		got := logBuffer.String()
		if !bytes.Contains(logBuffer.Bytes(), []byte(`"error":{"message":"plain error message"}`)) {
			t.Errorf("expected log to contain nested plain error, got: %s", got)
		}
	})

	t.Run("wrapped error", func(t *testing.T) {
		logBuffer := &bytes.Buffer{}
		logger := slog.New(slog.NewJSONHandler(logBuffer, &slog.HandlerOptions{
			ReplaceAttr: replaceAttr,
		}))
		plainErr := errors.New("original error")
		wrappedErr := pkgerr.Wrap(plainErr, "context wrapper")
		logger.Error("some context", "error", wrappedErr)

		got := logBuffer.String()
		if !bytes.Contains(logBuffer.Bytes(), []byte(`"message":"context wrapper: original error"`)) {
			t.Errorf("expected log to contain nested wrapped error message, got: %s", got)
		}
		if !bytes.Contains(logBuffer.Bytes(), []byte(`"stack_trace"`)) {
			t.Errorf("expected log to contain nested wrapped error stack trace, got: %s", got)
		}
		if !bytes.Contains(logBuffer.Bytes(), []byte(`Test_replaceAttr_ErrorGrouping`)) {
			t.Errorf("expected stack trace to contain this test function name, got: %s", got)
		}
	})

	t.Run("linkoerr attribute error", func(t *testing.T) {
		logBuffer := &bytes.Buffer{}
		logger := slog.New(slog.NewJSONHandler(logBuffer, &slog.HandlerOptions{
			ReplaceAttr: replaceAttr,
		}))
		plainErr := errors.New("original error")
		withAttrsErr := linkoerr.WithAttrs(plainErr, "path", "/some/path", "foo", "bar")
		logger.Error("some context", "error", withAttrsErr)

		got := logBuffer.String()
		if !bytes.Contains(logBuffer.Bytes(), []byte(`"message":"original error"`)) {
			t.Errorf("expected log to contain message, got: %s", got)
		}
		if !bytes.Contains(logBuffer.Bytes(), []byte(`"path":"/some/path"`)) {
			t.Errorf("expected log to contain path, got: %s", got)
		}
		if !bytes.Contains(logBuffer.Bytes(), []byte(`"foo":"bar"`)) {
			t.Errorf("expected log to contain foo, got: %s", got)
		}
	})

	t.Run("multi-error", func(t *testing.T) {
		logBuffer := &bytes.Buffer{}
		logger := slog.New(slog.NewJSONHandler(logBuffer, &slog.HandlerOptions{
			ReplaceAttr: replaceAttr,
		}))
		err1 := errors.New("first error")
		err2 := linkoerr.WithAttrs(errors.New("second error"), "path", "/another/path")
		joinedErr := errors.Join(err1, err2)
		logger.Error("some context", "error", joinedErr)

		got := logBuffer.String()
		if !bytes.Contains(logBuffer.Bytes(), []byte(`"errors"`)) {
			t.Errorf("expected log to contain errors, got: %s", got)
		}
		if !bytes.Contains(logBuffer.Bytes(), []byte(`"error_1":{"message":"first error"}`)) {
			t.Errorf("expected log to contain error_1, got: %s", got)
		}
		if !bytes.Contains(logBuffer.Bytes(), []byte(`"error_2":{"message":"second error","path":"/another/path"}`)) {
			t.Errorf("expected log to contain error_2, got: %s", got)
		}
	})
}
