package safeguard

import (
	"context"
	"errors"
	"fmt"
	"time"
)

// QueryTimeoutError provides an LLM-friendly message when a query
// exceeds its configured timeout.
type QueryTimeoutError struct {
	DatabaseID string
	Timeout    time.Duration
}

func (e *QueryTimeoutError) Error() string {
	return fmt.Sprintf(
		"query on database %q exceeded timeout of %s — consider simplifying the query or adding filters",
		e.DatabaseID, e.Timeout,
	)
}

// WrapWithTimeout creates a child context with the configured timeout.
// Returns the new context and cancel function.
// The caller MUST call cancel() when done (typically via defer).
func WrapWithTimeout(parent context.Context, timeout time.Duration) (context.Context, context.CancelFunc) {
	return context.WithTimeout(parent, timeout)
}

// IsTimeoutError checks if an error is a context deadline exceeded error
// and wraps it in a QueryTimeoutError for better LLM feedback.
// If the error is not a timeout, it is returned unchanged.
func IsTimeoutError(err error, dbID string, timeout time.Duration) error {
	if errors.Is(err, context.DeadlineExceeded) {
		return &QueryTimeoutError{DatabaseID: dbID, Timeout: timeout}
	}
	return err
}
