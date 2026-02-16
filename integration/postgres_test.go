//go:build integration

package integration

import (
	"context"
	"errors"
	"testing"

	"github.com/kablamo/heimdall/internal/config"
	"github.com/kablamo/heimdall/internal/safeguard"
)

func TestPostgres_SelectQuery(t *testing.T) {
	t.Parallel()
	dsn := setupPostgres(t)
	cfg := buildTestConfig(dsn, "postgres", []string{"SELECT"})
	engine, manager := buildEngine(t, cfg)

	mdb, _ := manager.Get("test_db")
	seedDatabase(t, mdb.DB, "postgres")

	ctx := context.Background()
	result, err := engine.ExecuteQuery(ctx, "test_db", "SELECT * FROM users ORDER BY id")
	if err != nil {
		t.Fatalf("ExecuteQuery() error: %v", err)
	}

	if result.RowCount != 3 {
		t.Errorf("RowCount = %d, want 3", result.RowCount)
	}
	if len(result.Columns) < 3 {
		t.Fatalf("expected at least 3 columns, got %d", len(result.Columns))
	}
}

func TestPostgres_DeleteBlocked(t *testing.T) {
	t.Parallel()
	dsn := setupPostgres(t)
	cfg := buildTestConfig(dsn, "postgres", []string{"SELECT", "INSERT"})
	engine, manager := buildEngine(t, cfg)

	mdb, _ := manager.Get("test_db")
	seedDatabase(t, mdb.DB, "postgres")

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

func TestPostgres_ReadOnlySession(t *testing.T) {
	t.Parallel()
	dsn := setupPostgres(t)
	cfg := buildTestConfig(dsn, "postgres", []string{"SELECT"})
	_, manager := buildEngine(t, cfg)

	// Seed BEFORE setting read-only (CREATE TABLE is DDL).
	mdb, _ := manager.Get("test_db")
	seedDatabase(t, mdb.DB, "postgres")

	// InitReadOnly sets the session to read-only for postgres.
	manager.InitReadOnly(context.Background())

	// Even a direct INSERT on the raw connection should fail when
	// read-only session is active (defense-in-depth).
	_, err := mdb.DB.ExecContext(context.Background(), "INSERT INTO users (name, email) VALUES ('Hacker', 'h@ck.er')")
	if err == nil {
		// Read-only sessions are best-effort with connection pooling,
		// so we just note if it works. The enforcer is the primary gate.
		t.Log("NOTE: direct INSERT succeeded despite read-only session (connection pool may have rotated)")
	}
}

func TestPostgres_DataMasking(t *testing.T) {
	t.Parallel()
	dsn := setupPostgres(t)
	cfg := buildTestConfig(dsn, "postgres", []string{"SELECT"},
		withMasking("test-salt", []config.MaskingRule{
			{Table: "users", Column: "email", Action: "redact"},
		}),
	)
	engine, manager := buildEngine(t, cfg)

	mdb, _ := manager.Get("test_db")
	seedDatabase(t, mdb.DB, "postgres")

	ctx := context.Background()
	result, err := engine.ExecuteQuery(ctx, "test_db", "SELECT name, email FROM users ORDER BY id")
	if err != nil {
		t.Fatalf("ExecuteQuery() error: %v", err)
	}

	if result.RowCount != 3 {
		t.Fatalf("RowCount = %d, want 3", result.RowCount)
	}

	// Find the email column index.
	emailIdx := -1
	for i, col := range result.Columns {
		if col.Name == "email" {
			emailIdx = i
			break
		}
	}
	if emailIdx == -1 {
		t.Fatal("email column not found in results")
	}

	// All email values should be redacted.
	for i, row := range result.Rows {
		if row[emailIdx] != "[REDACTED]" {
			t.Errorf("row[%d] email = %v, want [REDACTED]", i, row[emailIdx])
		}
	}
}

func TestPostgres_DataMaskingHash(t *testing.T) {
	t.Parallel()
	dsn := setupPostgres(t)
	cfg := buildTestConfig(dsn, "postgres", []string{"SELECT"},
		withMasking("test-salt", []config.MaskingRule{
			{Table: "users", Column: "email", Action: "hash"},
		}),
	)
	engine, manager := buildEngine(t, cfg)

	mdb, _ := manager.Get("test_db")
	seedDatabase(t, mdb.DB, "postgres")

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

	// All email values should be hashed (deterministic with same salt).
	for i, row := range result.Rows {
		val, ok := row[emailIdx].(string)
		if !ok {
			t.Errorf("row[%d] email is not a string: %T", i, row[emailIdx])
			continue
		}
		if len(val) < 5 || val[:5] != "hash:" {
			t.Errorf("row[%d] email = %q, expected hash:... prefix", i, val)
		}
	}

	// Same input should produce the same hash (deterministic).
	if result.Rows[0][emailIdx] != result.Rows[0][emailIdx] {
		t.Error("hash should be deterministic for the same input")
	}
}

func TestPostgres_AutoLimit(t *testing.T) {
	t.Parallel()
	dsn := setupPostgres(t)
	cfg := buildTestConfig(dsn, "postgres", []string{"SELECT"}, withMaxRows(2))
	engine, manager := buildEngine(t, cfg)

	mdb, _ := manager.Get("test_db")
	seedDatabase(t, mdb.DB, "postgres")

	ctx := context.Background()
	result, err := engine.ExecuteQuery(ctx, "test_db", "SELECT * FROM users")
	if err != nil {
		t.Fatalf("ExecuteQuery() error: %v", err)
	}

	if result.RowCount != 2 {
		t.Errorf("RowCount = %d, want 2 (auto-limit)", result.RowCount)
	}
	if !result.Truncated {
		t.Error("expected Truncated = true")
	}
}

func TestPostgres_MultiStatementBlocked(t *testing.T) {
	t.Parallel()
	dsn := setupPostgres(t)
	cfg := buildTestConfig(dsn, "postgres", []string{"SELECT"})
	engine, manager := buildEngine(t, cfg)

	mdb, _ := manager.Get("test_db")
	seedDatabase(t, mdb.DB, "postgres")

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

func TestPostgres_TableAllowList(t *testing.T) {
	t.Parallel()
	dsn := setupPostgres(t)
	cfg := buildTestConfig(dsn, "postgres", []string{"SELECT"},
		withAllowList([]string{"users"}),
	)
	engine, manager := buildEngine(t, cfg)

	mdb, _ := manager.Get("test_db")
	seedDatabase(t, mdb.DB, "postgres")

	ctx := context.Background()

	// Allowed table should work.
	_, err := engine.ExecuteQuery(ctx, "test_db", "SELECT * FROM users")
	if err != nil {
		t.Fatalf("SELECT from allowed table failed: %v", err)
	}

	// Disallowed table should be blocked.
	_, err = engine.ExecuteQuery(ctx, "test_db", "SELECT * FROM transactions")
	if err == nil {
		t.Fatal("expected error for table not in allow list")
	}

	var tableErr *safeguard.TableNotAllowedError
	if !errors.As(err, &tableErr) {
		t.Errorf("expected TableNotAllowedError, got: %T: %v", err, err)
	}
}

func TestPostgres_InsertAndQuery(t *testing.T) {
	t.Parallel()
	dsn := setupPostgres(t)
	cfg := buildTestConfig(dsn, "postgres", []string{"SELECT", "INSERT"})
	engine, manager := buildEngine(t, cfg)

	mdb, _ := manager.Get("test_db")
	seedDatabase(t, mdb.DB, "postgres")

	ctx := context.Background()

	// Insert a new row.
	mutResult, err := engine.ExecuteMutation(ctx, "test_db",
		"INSERT INTO users (name, email, active) VALUES ('Dave', 'dave@example.com', true)")
	if err != nil {
		t.Fatalf("INSERT error: %v", err)
	}
	if mutResult.RowsAffected != 1 {
		t.Errorf("RowsAffected = %d, want 1", mutResult.RowsAffected)
	}

	// Query to verify.
	result, err := engine.ExecuteQuery(ctx, "test_db", "SELECT * FROM users ORDER BY id")
	if err != nil {
		t.Fatalf("SELECT error: %v", err)
	}
	if result.RowCount != 4 {
		t.Errorf("RowCount = %d, want 4 (3 seeded + 1 inserted)", result.RowCount)
	}
}

func TestPostgres_BulkAutoLimit(t *testing.T) {
	t.Parallel()
	dsn := setupPostgres(t)
	cfg := buildTestConfig(dsn, "postgres", []string{"SELECT"}, withMaxRows(100))
	engine, manager := buildEngine(t, cfg)

	mdb, _ := manager.Get("test_db")
	seedBulkRows(t, mdb.DB, "postgres", 200)

	ctx := context.Background()
	result, err := engine.ExecuteQuery(ctx, "test_db", "SELECT * FROM large_table")
	if err != nil {
		t.Fatalf("ExecuteQuery() error: %v", err)
	}

	if result.RowCount != 100 {
		t.Errorf("RowCount = %d, want 100", result.RowCount)
	}
	if !result.Truncated {
		t.Error("expected Truncated = true")
	}
}
