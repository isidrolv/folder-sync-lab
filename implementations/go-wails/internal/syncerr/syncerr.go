// Package syncerr defines the typed error model shared by the Go port.
package syncerr

import (
	"errors"
	"fmt"
)

// Kind classifies an error following the reference error model.
type Kind string

const (
	KindIO            Kind = "io"
	KindInvalidRoot   Kind = "invalid_root"
	KindUnsupported   Kind = "unsupported"
	KindChanged       Kind = "changed"
	KindCancelled     Kind = "cancelled"
	KindDatabase      Kind = "database"
	KindSerialization Kind = "serialization"
)

// Error carries a kind, a human readable message and an optional cause.
type Error struct {
	Kind    Kind
	Message string
	Err     error
}

func (e *Error) Error() string {
	switch e.Kind {
	case KindIO:
		if e.Err != nil {
			return "I/O: " + e.Err.Error()
		}
		return "I/O: " + e.Message
	case KindInvalidRoot:
		return "Invalid root: " + e.Message
	case KindUnsupported:
		return "Unsupported: " + e.Message
	case KindChanged:
		return "Changed since validation: " + e.Message
	case KindCancelled:
		return "Operation cancelled"
	case KindDatabase:
		if e.Err != nil {
			return "Database: " + e.Err.Error()
		}
		return "Database: " + e.Message
	case KindSerialization:
		if e.Err != nil {
			return "Serialization: " + e.Err.Error()
		}
		return "Serialization: " + e.Message
	default:
		return e.Message
	}
}

func (e *Error) Unwrap() error { return e.Err }

// ErrCancelled is returned at cooperative cancellation checkpoints.
var ErrCancelled = &Error{Kind: KindCancelled, Message: "Operation cancelled"}

// IsCancelled reports whether err is or wraps ErrCancelled.
func IsCancelled(err error) bool {
	var e *Error
	return errors.As(err, &e) && e.Kind == KindCancelled
}

// IO wraps an operating system error.
func IO(err error) error {
	if err == nil {
		return nil
	}
	return &Error{Kind: KindIO, Err: err}
}

// InvalidRoot reports an unsafe or unusable root directory.
func InvalidRoot(format string, args ...any) error {
	return &Error{Kind: KindInvalidRoot, Message: fmt.Sprintf(format, args...)}
}

// Unsupported reports a filesystem or platform feature outside the supported scope.
func Unsupported(format string, args ...any) error {
	return &Error{Kind: KindUnsupported, Message: fmt.Sprintf(format, args...)}
}

// Changed reports stale validation, concurrent modification, lock contention or recovery blockage.
func Changed(format string, args ...any) error {
	return &Error{Kind: KindChanged, Message: fmt.Sprintf(format, args...)}
}

// Database wraps a persistence error.
func Database(err error) error {
	if err == nil {
		return nil
	}
	return &Error{Kind: KindDatabase, Err: err}
}

// Serialization wraps a JSON encoding or decoding error.
func Serialization(err error) error {
	if err == nil {
		return nil
	}
	return &Error{Kind: KindSerialization, Err: err}
}

// KindOf returns the error kind, or an empty string for unknown errors.
func KindOf(err error) Kind {
	var e *Error
	if errors.As(err, &e) {
		return e.Kind
	}
	return ""
}

// IsKind reports whether err is or wraps an Error of the given kind.
func IsKind(err error, kind Kind) bool {
	return KindOf(err) == kind
}
