package linkoerr

import (
	"errors"
	"testing"
)

func TestWithAttrs(t *testing.T) {
	err := errors.New("base error")
	wrapped := WithAttrs(err, "foo", "bar", "num", 42)

	if wrapped.Error() != "base error" {
		t.Errorf("expected Error() to be 'base error', got %q", wrapped.Error())
	}

	unwrapped := errors.Unwrap(wrapped)
	if unwrapped != err {
		t.Errorf("expected unwrapped error to be base error, got %v", unwrapped)
	}

	attrs := Attrs(wrapped)
	if len(attrs) != 2 {
		t.Fatalf("expected 2 attributes, got %d", len(attrs))
	}

	if attrs[0].Key != "foo" || attrs[0].Value.String() != "bar" {
		t.Errorf("unexpected first attribute: %v", attrs[0])
	}

	if attrs[1].Key != "num" || attrs[1].Value.Int64() != 42 {
		t.Errorf("unexpected second attribute: %v", attrs[1])
	}
}

func TestAttrsRecursive(t *testing.T) {
	err := errors.New("base error")
	err1 := WithAttrs(err, "level1", "val1")
	err2 := WithAttrs(err1, "level2", "val2")
	err3 := errors.New("middle wrapper")
	// Wrap again via fmt.Errorf / errors.Join or similar wrapped error
	err4 := WithAttrs(err3, "level4", "val4")

	// Chain standard wrap: err2 wraps err1 wraps err
	attrs := Attrs(err2)
	if len(attrs) != 2 {
		t.Fatalf("expected 2 attributes from nested linkoerr, got %d", len(attrs))
	}
	// Note: Attrs walks outer-to-inner, so err2 (level2) comes first, then err1 (level1)
	if attrs[0].Key != "level2" || attrs[0].Value.String() != "val2" {
		t.Errorf("expected outer level2 first, got %v", attrs[0])
	}
	if attrs[1].Key != "level1" || attrs[1].Value.String() != "val1" {
		t.Errorf("expected inner level1 second, got %v", attrs[1])
	}

	if len(Attrs(err4)) != 1 {
		t.Errorf("expected 1 attribute, got %d", len(Attrs(err4)))
	}
}

func TestWithAttrsNil(t *testing.T) {
	if WithAttrs(nil, "key", "val") != nil {
		t.Error("expected WithAttrs(nil) to return nil")
	}
}
