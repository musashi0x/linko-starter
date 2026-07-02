package linkoerr

import (
	"errors"
	"log/slog"
)

type errWithAttrs struct {
	err   error
	attrs []slog.Attr
}

func (e *errWithAttrs) Error() string {
	return e.err.Error()
}

func (e *errWithAttrs) Unwrap() error {
	return e.err
}

// WithAttrs returns a wrapped error with the given key-value attributes.
// If err is nil, it returns nil.
func WithAttrs(err error, keysAndValues ...any) error {
	if err == nil {
		return nil
	}
	var attrs []slog.Attr
	for i := 0; i < len(keysAndValues); i += 2 {
		if i+1 < len(keysAndValues) {
			key, ok := keysAndValues[i].(string)
			if !ok {
				continue
			}
			attrs = append(attrs, slog.Any(key, keysAndValues[i+1]))
		}
	}
	return &errWithAttrs{
		err:   err,
		attrs: attrs,
	}
}

// Attrs extracts all slog.Attr attributes from the error chain, starting from
// the outermost error down to the innermost error.
func Attrs(err error) []slog.Attr {
	var attrs []slog.Attr
	for err != nil {
		if e, ok := err.(*errWithAttrs); ok {
			attrs = append(attrs, e.attrs...)
		}
		err = errors.Unwrap(err)
	}
	return attrs
}
