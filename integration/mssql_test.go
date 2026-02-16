//go:build integration

package integration

import (
	"context"
	"errors"
	"testing"

	"github.com/kablamo/heimdall/internal/config"
	"github.com/kablamo/heimdall/internal/safeguard"
)

func TestMSSQL_BasicQuery(t *testing.T) {
	t.Parallel()
	dsn := setupMSSQL(t)
	cfg := buildTestConfig(dsn, "mssql", []string{"SELECT"})
	engine, manager := buildEngine(t, cfg)

	db := getDBAndWait(t, manager, "test_db")
	seedDatabase(t, db, "mssql")

	ctx := context.Background()
	result, err := engine.ExecuteQuery(ctx, "test_db", "SELECT * FROM users ORDER BY id")
	if err != nil {
		t.Fatalf("ExecuteQuery() error: %v", err)
	}

	if result.RowCount != 3 {
		t.Errorf("RowCount = %d, want 3", result.RowCount)
	}
}

func TestMSSQL_TopPaginationInjection(t *testing.T) {
	t.Parallel()
	dsn := setupMSSQL(t)
	cfg := buildTestConfig(dsn, "mssql", []string{"SELECT"}, withMaxRows(2))
	engine, manager := buildEngine(t, cfg)

	db := getDBAndWait(t, manager, "test_db")
	seedDatabase(t, db, "mssql")

	ctx := context.Background()
	// The limiter should inject TOP 2 into the query for MSSQL.
	result, err := engine.ExecuteQuery(ctx, "test_db", "SELECT * FROM users")
	if err != nil {
		t.Fatalf("ExecuteQuery() error: %v", err)
	}

	if result.RowCount != 2 {
		t.Errorf("RowCount = %d, want 2 (TOP injection)", result.RowCount)
	}
	if !result.Truncated {
		t.Error("expected Truncated = true")
	}
}

func TestMSSQL_OperationEnforcement(t *testing.T) {
	t.Parallel()
	dsn := setupMSSQL(t)
	cfg := buildTestConfig(dsn, "mssql", []string{"SELECT"})
	engine, manager := buildEngine(t, cfg)

	db := getDBAndWait(t, manager, "test_db")
	seedDatabase(t, db, "mssql")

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

func TestMSSQL_MultiStatementBlocked(t *testing.T) {
	t.Parallel()
	dsn := setupMSSQL(t)
	cfg := buildTestConfig(dsn, "mssql", []string{"SELECT"})
	engine, manager := buildEngine(t, cfg)

	db := getDBAndWait(t, manager, "test_db")
	seedDatabase(t, db, "mssql")

	ctx := context.Background()
	_, err := engine.ExecuteQuery(ctx, "test_db", "SELECT 1; DROP TABLE users")
	if err == nil {
		t.Fatal("expected error for multi-statement query")
	}

	var multiErr *safeguard.MultiStatementError
	if !errors.As(err, &multiErr) {
		t.Errorf("expected MultiStatementError, got: %T: %v", err, err)
	}
}

func TestMSSQL_DataMasking(t *testing.T) {
	t.Parallel()
	dsn := setupMSSQL(t)
	cfg := buildTestConfig(dsn, "mssql", []string{"SELECT"},
		withMasking("mssql-salt", []config.MaskingRule{
			{Table: "users", Column: "email", Action: "redact"},
		}),
	)
	engine, manager := buildEngine(t, cfg)

	db := getDBAndWait(t, manager, "test_db")
	seedDatabase(t, db, "mssql")

	ctx := context.Background()
	result, err := engine.ExecuteQuery(ctx, "test_db", "SELECT name, email FROM users ORDER BY id")
	if err != nil {
		t.Fatalf("ExecuteQuery() error: %v", err)
	}

	emailIdx := -1
	for i, col := range result.Columns {
		if col.Name == "email" {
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

func TestMSSQL_InsertAndQuery(t *testing.T) {
	t.Parallel()
	dsn := setupMSSQL(t)
	cfg := buildTestConfig(dsn, "mssql", []string{"SELECT", "INSERT"})
	engine, manager := buildEngine(t, cfg)

	db := getDBAndWait(t, manager, "test_db")
	seedDatabase(t, db, "mssql")

	ctx := context.Background()

	mutResult, err := engine.ExecuteMutation(ctx, "test_db",
		"INSERT INTO users (name, email, active) VALUES ('Dave', 'dave@example.com', 1)")
	if err != nil {
		t.Fatalf("INSERT error: %v", err)
	}
	if mutResult.RowsAffected != 1 {
		t.Errorf("RowsAffected = %d, want 1", mutResult.RowsAffected)
	}

	result, err := engine.ExecuteQuery(ctx, "test_db", "SELECT * FROM users ORDER BY id")
	if err != nil {
		t.Fatalf("SELECT error: %v", err)
	}
	if result.RowCount != 4 {
		t.Errorf("RowCount = %d, want 4", result.RowCount)
	}
}
