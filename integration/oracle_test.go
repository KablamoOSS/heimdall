//go:build integration && oracle

package integration

import (
	"context"
	"errors"
	"testing"

	"github.com/kablamo/heimdall/internal/config"
	"github.com/kablamo/heimdall/internal/safeguard"
)

func TestOracle_BasicQuery(t *testing.T) {
	t.Parallel()
	dsn := setupOracle(t)
	cfg := buildTestConfig(dsn, "oracle", []string{"SELECT"})
	engine, manager := buildEngine(t, cfg)

	mdb, _ := manager.Get("test_db")
	seedDatabase(t, mdb.DB, "oracle")

	ctx := context.Background()
	result, err := engine.ExecuteQuery(ctx, "test_db", "SELECT * FROM users ORDER BY id")
	if err != nil {
		t.Fatalf("ExecuteQuery() error: %v", err)
	}

	if result.RowCount != 3 {
		t.Errorf("RowCount = %d, want 3", result.RowCount)
	}
}

func TestOracle_FetchFirstInjection(t *testing.T) {
	t.Parallel()
	dsn := setupOracle(t)
	cfg := buildTestConfig(dsn, "oracle", []string{"SELECT"}, withMaxRows(2))
	engine, manager := buildEngine(t, cfg)

	mdb, _ := manager.Get("test_db")
	seedDatabase(t, mdb.DB, "oracle")

	ctx := context.Background()
	// The limiter should append FETCH FIRST 2 ROWS ONLY for Oracle.
	result, err := engine.ExecuteQuery(ctx, "test_db", "SELECT * FROM users")
	if err != nil {
		t.Fatalf("ExecuteQuery() error: %v", err)
	}

	if result.RowCount != 2 {
		t.Errorf("RowCount = %d, want 2 (FETCH FIRST injection)", result.RowCount)
	}
	if !result.Truncated {
		t.Error("expected Truncated = true")
	}
}

func TestOracle_OperationEnforcement(t *testing.T) {
	t.Parallel()
	dsn := setupOracle(t)
	cfg := buildTestConfig(dsn, "oracle", []string{"SELECT"})
	engine, manager := buildEngine(t, cfg)

	mdb, _ := manager.Get("test_db")
	seedDatabase(t, mdb.DB, "oracle")

	ctx := context.Background()
	_, err := engine.ExecuteMutation(ctx, "test_db", "DELETE FROM users WHERE id = 1")
	if err == nil {
		t.Fatal("expected error for blocked DELETE")
	}

	var permErr *safeguard.PermissionDeniedError
	if !errors.As(err, &permErr) {
		t.Errorf("expected PermissionDeniedError, got: %T: %v", err, err)
	}
}

func TestOracle_MultiStatementBlocked(t *testing.T) {
	t.Parallel()
	dsn := setupOracle(t)
	cfg := buildTestConfig(dsn, "oracle", []string{"SELECT"})
	engine, manager := buildEngine(t, cfg)

	mdb, _ := manager.Get("test_db")
	seedDatabase(t, mdb.DB, "oracle")

	ctx := context.Background()
	_, err := engine.ExecuteQuery(ctx, "test_db", "SELECT 1 FROM DUAL; DROP TABLE users")
	if err == nil {
		t.Fatal("expected error for multi-statement query")
	}

	var multiErr *safeguard.MultiStatementError
	if !errors.As(err, &multiErr) {
		t.Errorf("expected MultiStatementError, got: %T: %v", err, err)
	}
}

func TestOracle_DataMasking(t *testing.T) {
	t.Parallel()
	dsn := setupOracle(t)
	cfg := buildTestConfig(dsn, "oracle", []string{"SELECT"},
		withMasking("oracle-salt", []config.MaskingRule{
			{Table: "users", Column: "email", Action: "redact"},
		}),
	)
	engine, manager := buildEngine(t, cfg)

	mdb, _ := manager.Get("test_db")
	seedDatabase(t, mdb.DB, "oracle")

	ctx := context.Background()
	result, err := engine.ExecuteQuery(ctx, "test_db", "SELECT name, email FROM users ORDER BY id")
	if err != nil {
		t.Fatalf("ExecuteQuery() error: %v", err)
	}

	emailIdx := -1
	for i, col := range result.Columns {
		if col.Name == "email" || col.Name == "EMAIL" {
			emailIdx = i
			break
		}
	}
	if emailIdx == -1 {
		t.Fatal("email column not found")
	}

	for i, row := range result.Rows {
		if row[emailIdx] != "[REDACTED]" {
			t.Errorf("row[%d] email = %v, want [REDACTED]", i, row[emailIdx])
		}
	}
}
