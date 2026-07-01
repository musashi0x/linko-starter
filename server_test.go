package main

import (
	"bytes"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	pkgerr "github.com/pkg/errors"
)

func Test_requestLogger(t *testing.T) {
	logBuffer := &bytes.Buffer{}

	logger := slog.New(slog.NewTextHandler(logBuffer, &slog.HandlerOptions{
		ReplaceAttr: func(groups []string, a slog.Attr) slog.Attr {
			if a.Key == slog.TimeKey {
				return slog.Time(slog.TimeKey, time.Date(2023, 10, 1, 12, 34, 57, 0, time.UTC))
			}
			return a
		},
	}))

	requestLoggerMiddleware := requestLogger(logger)
	dummyHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {})
	loggedHandler := requestLoggerMiddleware(dummyHandler)

	req := httptest.NewRequest("GET", "http://lin.ko/api/stats", nil)
	rr := httptest.NewRecorder()
	loggedHandler.ServeHTTP(rr, req)

	const expectedLogString = `time=2023-10-01T12:34:57.000Z level=INFO msg="Served request" method=GET path=/api/stats client_ip=192.0.2.1:1234` + "\n"
	const expectedStatusCode = http.StatusOK

	if got := logBuffer.String(); got != expectedLogString {
		t.Errorf("unexpected log output:\n  got:  %q\n  want: %q", got, expectedLogString)
	}
	if rr.Code != expectedStatusCode {
		t.Errorf("unexpected status code: got %d, want %d", rr.Code, expectedStatusCode)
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
}

