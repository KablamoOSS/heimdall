package safeguard

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestWrapWithTimeout_Expires(t *testing.T) {
	ctx, cancel := WrapWithTimeout(context.Background(), 1*time.Millisecond)
	defer cancel()

	// Wait for the context to expire.
	<-ctx.Done()

	if !errors.Is(ctx.Err(), context.DeadlineExceeded) {
		t.Errorf("expected DeadlineExceeded, got %v", ctx.Err())
	}
}

func TestWrapWithTimeout_CancelBeforeExpiry(t *testing.T) {
	ctx, cancel := WrapWithTimeout(context.Background(), 1*time.Hour)

	// Cancel immediately.
	cancel()

	if !errors.Is(ctx.Err(), context.Canceled) {
		t.Errorf("expected Canceled, got %v", ctx.Err())
	}
}

func TestWrapWithTimeout_CancelMultipleTimes(t *testing.T) {
	_, cancel := WrapWithTimeout(context.Background(), 1*time.Hour)

	// Calling cancel multiple times must not panic.
	cancel()
	cancel()
	cancel()
}

func TestIsTimeoutError_DeadlineExceeded(t *testing.T) {
	original := context.DeadlineExceeded
	wrapped := IsTimeoutError(original, "mydb", 30*time.Second)

	var qte *QueryTimeoutError
	if !errors.As(wrapped, &qte) {
		t.Fatalf("expected *QueryTimeoutError, got %T: %v", wrapped, wrapped)
	}
	if qte.DatabaseID != "mydb" {
		t.Errorf("DatabaseID = %q; want %q", qte.DatabaseID, "mydb")
	}
	if qte.Timeout != 30*time.Second {
		t.Errorf("Timeout = %v; want %v", qte.Timeout, 30*time.Second)
	}
}

func TestIsTimeoutError_WrappedDeadlineExceeded(t *testing.T) {
	// errors.Is traverses wrapped errors, so a wrapped DeadlineExceeded should match.
	inner := context.DeadlineExceeded
	wrapped := errors.Join(errors.New("query failed"), inner)

	result := IsTimeoutError(wrapped, "db1", 5*time.Second)

	var qte *QueryTimeoutError
	if !errors.As(result, &qte) {
		t.Fatalf("expected *QueryTimeoutError for wrapped deadline, got %T: %v", result, result)
	}
}

func TestIsTimeoutError_NonTimeout(t *testing.T) {
	original := errors.New("connection refused")
	result := IsTimeoutError(original, "mydb", 30*time.Second)

	if result != original {
		t.Errorf("expected original error returned unchanged, got %v", result)
	}
}

func TestIsTimeoutError_NilError(t *testing.T) {
	result := IsTimeoutError(nil, "mydb", 30*time.Second)
	if result != nil {
		t.Errorf("expected nil, got %v", result)
	}
}

func TestQueryTimeoutError_Message(t *testing.T) {
	err := &QueryTimeoutError{
		DatabaseID: "finance_db",
		Timeout:    10 * time.Second,
	}

	want := `query on database "finance_db" exceeded timeout of 10s — consider simplifying the query or adding filters`
	if err.Error() != want {
		t.Errorf("Error() = %q; want %q", err.Error(), want)
	}
}
