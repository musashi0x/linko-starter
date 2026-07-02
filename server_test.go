package main

import (
	"bytes"
	"context"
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

	const expectedLogString = `time=2023-10-01T12:34:57.000Z level=INFO msg="Served request" request_id=test-request-id-123 method=GET path=/api/stats client_ip=192.0.2.x duration=100ms request_body_bytes=0 response_status=200 response_body_bytes=0` + "\n"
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

	const expectedLogString = `time=2023-10-01T12:34:57.000Z level=INFO msg="Served request" request_id=test-request-id-user-456 method=GET path=/api/stats client_ip=192.0.2.x duration=100ms request_body_bytes=0 response_status=200 response_body_bytes=0 user=frodo` + "\n"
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

func Test_httpError(t *testing.T) {
	tests := []struct {
		name       string
		statusCode int
		err        error
		wantBody   string
	}{
		{
			name:       "401 Unauthorized returns generic message",
			statusCode: http.StatusUnauthorized,
			err:        errors.New("db error for user lookup"),
			wantBody:   "Unauthorized\n",
		},
		{
			name:       "403 Forbidden returns generic message",
			statusCode: http.StatusForbidden,
			err:        errors.New("role mismatch: admin required"),
			wantBody:   "Forbidden\n",
		},
		{
			name:       "500 Internal Server Error returns generic message",
			statusCode: http.StatusInternalServerError,
			err:        errors.New("failed to connect to postgres"),
			wantBody:   "Internal Server Error\n",
		},
		{
			name:       "400 Bad Request returns original error text",
			statusCode: http.StatusBadRequest,
			err:        errors.New("invalid request parameter"),
			wantBody:   "invalid request parameter\n",
		},
		{
			name:       "404 Not Found returns original error text",
			statusCode: http.StatusNotFound,
			err:        errors.New("short code not found"),
			wantBody:   "short code not found\n",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			logCtx := &LogContext{}
			ctx := context.WithValue(context.Background(), logContextKey, logCtx)
			rec := httptest.NewRecorder()

			httpError(ctx, rec, tt.statusCode, tt.err)

			if rec.Code != tt.statusCode {
				t.Errorf("expected status %d, got %d", tt.statusCode, rec.Code)
			}
			if rec.Body.String() != tt.wantBody {
				t.Errorf("expected body %q, got %q", tt.wantBody, rec.Body.String())
			}
			if logCtx.Error != tt.err {
				t.Errorf("expected LogContext.Error to store %v, got %v", tt.err, logCtx.Error)
			}
		})
	}
}

func Test_redactIP(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  string
	}{
		{
			name:  "IPv4 with port",
			input: "192.168.1.42:12345",
			want:  "192.168.1.x",
		},
		{
			name:  "IPv4 without port",
			input: "192.168.1.42",
			want:  "192.168.1.x",
		},
		{
			name:  "IPv6 with port",
			input: "[2001:db8::1]:80",
			want:  "[2001:db8::1]:80",
		},
		{
			name:  "IPv6 without port",
			input: "2001:db8::1",
			want:  "2001:db8::1",
		},
		{
			name:  "Invalid IP with port",
			input: "notanip:1234",
			want:  "notanip:1234",
		},
		{
			name:  "Invalid IP without port",
			input: "notanip",
			want:  "notanip",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := redactIP(tt.input)
			if got != tt.want {
				t.Errorf("redactIP(%q) = %q; want %q", tt.input, got, tt.want)
			}
		})
	}
}

func Test_replaceAttr_SecurityFilter(t *testing.T) {
	tests := []struct {
		name     string
		key      string
		val      any
		wantJSON string
	}{
		{
			name:     "redact user key",
			key:      "user",
			val:      "alice",
			wantJSON: `"user":"[REDACTED]"`,
		},
		{
			name:     "redact password key",
			key:      "password",
			val:      "supersecret",
			wantJSON: `"password":"[REDACTED]"`,
		},
		{
			name:     "redact key key",
			key:      "key",
			val:      "some-key",
			wantJSON: `"key":"[REDACTED]"`,
		},
		{
			name:     "redact apikey key",
			key:      "apikey",
			val:      "some-apikey",
			wantJSON: `"apikey":"[REDACTED]"`,
		},
		{
			name:     "redact secret key",
			key:      "secret",
			val:      "some-secret",
			wantJSON: `"secret":"[REDACTED]"`,
		},
		{
			name:     "redact pin key",
			key:      "pin",
			val:      "1234",
			wantJSON: `"pin":"[REDACTED]"`,
		},
		{
			name:     "redact creditcardno key",
			key:      "creditcardno",
			val:      "1111222233334444",
			wantJSON: `"creditcardno":"[REDACTED]"`,
		},
		{
			name:     "do not redact unsensitive key",
			key:      "username",
			val:      "alice",
			wantJSON: `"username":"alice"`,
		},
		{
			name:     "redact URL with password",
			key:      "url",
			val:      "http://user:secret123@example.com/path",
			wantJSON: `"url":"http://user:[REDACTED]@example.com/path"`,
		},
		{
			name:     "do not redact URL without password",
			key:      "url",
			val:      "http://user@example.com/path",
			wantJSON: `"url":"http://user@example.com/path"`,
		},
		{
			name:     "do not crash on non-URL string",
			key:      "msg",
			val:      "hello world",
			wantJSON: `"msg":"hello world"`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			logBuffer := &bytes.Buffer{}
			logger := slog.New(slog.NewJSONHandler(logBuffer, &slog.HandlerOptions{
				ReplaceAttr: replaceAttr,
			}))
			logger.Info("test", tt.key, tt.val)

			got := logBuffer.String()
			if !bytes.Contains(logBuffer.Bytes(), []byte(tt.wantJSON)) {
				t.Errorf("expected log to contain %s, got: %s", tt.wantJSON, got)
			}
		})
	}
}

