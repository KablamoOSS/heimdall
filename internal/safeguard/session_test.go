package safeguard

import (
	"context"
	"database/sql"
	"testing"

	"github.com/kablamo/heimdall/internal/database"
	_ "modernc.org/sqlite"
)

func TestSetReadOnly_SQLite_PreventsWrites(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer db.Close()

	// Create a table while still writable.
	_, err = db.Exec("CREATE TABLE test_tbl (id INTEGER PRIMARY KEY, name TEXT)")
	if err != nil {
		t.Fatalf("create table: %v", err)
	}
	_, err = db.Exec("INSERT INTO test_tbl (name) VALUES ('before')")
	if err != nil {
		t.Fatalf("insert before read-only: %v", err)
	}

	// Set read-only.
	dialect, err := database.GetDialect("sqlite")
	if err != nil {
		t.Fatalf("get dialect: %v", err)
	}

	enforcer := NewSessionEnforcer()
	err = enforcer.SetReadOnly(context.Background(), db, dialect)
	if err != nil {
		t.Fatalf("SetReadOnly: %v", err)
	}

	// SELECT should still work.
	var name string
	err = db.QueryRow("SELECT name FROM test_tbl LIMIT 1").Scan(&name)
	if err != nil {
		t.Fatalf("SELECT after read-only: %v", err)
	}
	if name != "before" {
		t.Errorf("expected 'before', got %q", name)
	}

	// INSERT should fail.
	_, err = db.Exec("INSERT INTO test_tbl (name) VALUES ('after')")
	if err == nil {
		t.Error("expected INSERT to fail after SetReadOnly, but it succeeded")
	}

	// UPDATE should fail.
	_, err = db.Exec("UPDATE test_tbl SET name = 'changed'")
	if err == nil {
		t.Error("expected UPDATE to fail after SetReadOnly, but it succeeded")
	}

	// DELETE should fail.
	_, err = db.Exec("DELETE FROM test_tbl")
	if err == nil {
		t.Error("expected DELETE to fail after SetReadOnly, but it succeeded")
	}

	// CREATE TABLE should fail.
	_, err = db.Exec("CREATE TABLE another (id INTEGER)")
	if err == nil {
		t.Error("expected CREATE TABLE to fail after SetReadOnly, but it succeeded")
	}
}

func TestSetReadOnly_UnsupportedDialect_ReturnsNil(t *testing.T) {
	enforcer := NewSessionEnforcer()

	// Test with a dialect that returns empty ReadOnlySessionSQL.
	for _, name := range []string{"mssql", "oracle"} {
		dialect, err := database.GetDialect(name)
		if err != nil {
			t.Fatalf("get dialect %s: %v", name, err)
		}

		// db is nil — we should never reach ExecContext for unsupported dialects.
		err = enforcer.SetReadOnly(context.Background(), nil, dialect)
		if err != nil {
			t.Errorf("SetReadOnly(%s) returned error: %v; want nil", name, err)
		}
	}
}

func TestSetReadOnly_SupportedDialects_ReturnSQL(t *testing.T) {
	tests := []struct {
		dialect string
		wantSQL string
	}{
		{"postgres", "SET SESSION CHARACTERISTICS AS TRANSACTION READ ONLY"},
		{"mysql", "SET SESSION TRANSACTION READ ONLY"},
		{"sqlite", "PRAGMA query_only = ON"},
	}

	for _, tt := range tests {
		dialect, err := database.GetDialect(tt.dialect)
		if err != nil {
			t.Fatalf("get dialect %s: %v", tt.dialect, err)
		}
		got := dialect.ReadOnlySessionSQL()
		if got != tt.wantSQL {
			t.Errorf("ReadOnlySessionSQL(%s) = %q; want %q", tt.dialect, got, tt.wantSQL)
		}
	}
}
