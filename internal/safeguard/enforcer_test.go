package safeguard

import (
	"errors"
	"testing"

	"github.com/kablamo/heimdall/internal/config"
)

func newTestEnforcer() *Enforcer {
	return NewEnforcer(NewAnalyzer())
}

func dbConfig(id string, ops []string, allowList []string) config.DatabaseConfig {
	return config.DatabaseConfig{
		ID:                id,
		AllowedOperations: ops,
		AllowList:         allowList,
	}
}

func TestEnforce_AllowedSelect(t *testing.T) {
	e := newTestEnforcer()
	err := e.Enforce(dbConfig("testdb", []string{"SELECT"}, nil), "SELECT * FROM t")
	if err != nil {
		t.Fatalf("expected nil, got %v", err)
	}
}

func TestEnforce_AllowedInsert(t *testing.T) {
	e := newTestEnforcer()
	err := e.Enforce(dbConfig("testdb", []string{"SELECT", "INSERT"}, nil), "INSERT INTO t (a) VALUES (1)")
	if err != nil {
		t.Fatalf("expected nil, got %v", err)
	}
}

func TestEnforce_DeniedDelete(t *testing.T) {
	e := newTestEnforcer()
	err := e.Enforce(dbConfig("testdb", []string{"SELECT", "INSERT"}, nil), "DELETE FROM t")
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	var permErr *PermissionDeniedError
	if !errors.As(err, &permErr) {
		t.Fatalf("expected PermissionDeniedError, got %T: %v", err, err)
	}
	if permErr.Operation != StatementDelete {
		t.Errorf("expected operation DELETE, got %s", permErr.Operation)
	}
	if permErr.DatabaseID != "testdb" {
		t.Errorf("expected database testdb, got %s", permErr.DatabaseID)
	}
}

func TestEnforce_DeniedDrop(t *testing.T) {
	e := newTestEnforcer()
	err := e.Enforce(dbConfig("testdb", []string{"SELECT"}, nil), "DROP TABLE t")
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	var permErr *PermissionDeniedError
	if !errors.As(err, &permErr) {
		t.Fatalf("expected PermissionDeniedError, got %T: %v", err, err)
	}
	if permErr.Operation != StatementDrop {
		t.Errorf("expected operation DROP, got %s", permErr.Operation)
	}
}

func TestEnforce_MultiStatement(t *testing.T) {
	e := newTestEnforcer()
	err := e.Enforce(dbConfig("testdb", []string{"SELECT"}, nil), "SELECT 1; DROP TABLE t")
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	var multiErr *MultiStatementError
	if !errors.As(err, &multiErr) {
		t.Fatalf("expected MultiStatementError, got %T: %v", err, err)
	}
	if multiErr.DatabaseID != "testdb" {
		t.Errorf("expected database testdb, got %s", multiErr.DatabaseID)
	}
}

func TestEnforce_UnknownSQL(t *testing.T) {
	e := newTestEnforcer()
	err := e.Enforce(dbConfig("testdb", []string{"SELECT"}, nil), "XYZZY foo bar")
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	var permErr *PermissionDeniedError
	if !errors.As(err, &permErr) {
		t.Fatalf("expected PermissionDeniedError, got %T: %v", err, err)
	}
	if permErr.Operation != StatementUnknown {
		t.Errorf("expected operation UNKNOWN, got %s", permErr.Operation)
	}
}

func TestEnforce_TableAllowed(t *testing.T) {
	e := newTestEnforcer()
	err := e.Enforce(
		dbConfig("testdb", []string{"SELECT"}, []string{"transactions"}),
		"SELECT * FROM transactions",
	)
	if err != nil {
		t.Fatalf("expected nil, got %v", err)
	}
}

func TestEnforce_TableDenied(t *testing.T) {
	e := newTestEnforcer()
	err := e.Enforce(
		dbConfig("testdb", []string{"SELECT"}, []string{"transactions"}),
		"SELECT * FROM secrets",
	)
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	var tableErr *TableNotAllowedError
	if !errors.As(err, &tableErr) {
		t.Fatalf("expected TableNotAllowedError, got %T: %v", err, err)
	}
	if tableErr.Table != "secrets" {
		t.Errorf("expected table secrets, got %s", tableErr.Table)
	}
	if tableErr.DatabaseID != "testdb" {
		t.Errorf("expected database testdb, got %s", tableErr.DatabaseID)
	}
}

func TestEnforce_AllOpsAllowed(t *testing.T) {
	e := newTestEnforcer()
	err := e.Enforce(
		dbConfig("testdb", []string{"SELECT", "INSERT", "UPDATE", "DELETE"}, nil),
		"DELETE FROM t",
	)
	if err != nil {
		t.Fatalf("expected nil, got %v", err)
	}
}

func TestEnforce_EmptySQL(t *testing.T) {
	e := newTestEnforcer()
	err := e.Enforce(dbConfig("testdb", []string{"SELECT"}, nil), "")
	if err == nil {
		t.Fatal("expected error for empty SQL, got nil")
	}
	var permErr *PermissionDeniedError
	if !errors.As(err, &permErr) {
		t.Fatalf("expected PermissionDeniedError, got %T: %v", err, err)
	}
}

func TestEnforce_WhitespaceOnlySQL(t *testing.T) {
	e := newTestEnforcer()
	err := e.Enforce(dbConfig("testdb", []string{"SELECT"}, nil), "   \n\t  ")
	if err == nil {
		t.Fatal("expected error for whitespace-only SQL, got nil")
	}
}

func TestEnforce_TableAllowListCaseInsensitive(t *testing.T) {
	e := newTestEnforcer()
	err := e.Enforce(
		dbConfig("testdb", []string{"SELECT"}, []string{"Transactions"}),
		"SELECT * FROM transactions",
	)
	if err != nil {
		t.Fatalf("expected nil (case-insensitive match), got %v", err)
	}
}

func TestEnforce_MultipleTablesOneNotAllowed(t *testing.T) {
	e := newTestEnforcer()
	err := e.Enforce(
		dbConfig("testdb", []string{"SELECT"}, []string{"orders"}),
		"SELECT * FROM orders JOIN secrets ON orders.id = secrets.order_id",
	)
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	var tableErr *TableNotAllowedError
	if !errors.As(err, &tableErr) {
		t.Fatalf("expected TableNotAllowedError, got %T: %v", err, err)
	}
	if tableErr.Table != "secrets" {
		t.Errorf("expected table secrets, got %s", tableErr.Table)
	}
}

func TestEnforce_MultipleTablesAllAllowed(t *testing.T) {
	e := newTestEnforcer()
	err := e.Enforce(
		dbConfig("testdb", []string{"SELECT"}, []string{"orders", "customers"}),
		"SELECT * FROM orders JOIN customers ON orders.customer_id = customers.id",
	)
	if err != nil {
		t.Fatalf("expected nil, got %v", err)
	}
}

func TestEnforce_UpdateDenied(t *testing.T) {
	e := newTestEnforcer()
	err := e.Enforce(dbConfig("testdb", []string{"SELECT"}, nil), "UPDATE t SET a = 1")
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	var permErr *PermissionDeniedError
	if !errors.As(err, &permErr) {
		t.Fatalf("expected PermissionDeniedError, got %T: %v", err, err)
	}
	if permErr.Operation != StatementUpdate {
		t.Errorf("expected operation UPDATE, got %s", permErr.Operation)
	}
}

func TestEnforceAndDescribe_PermissionDenied(t *testing.T) {
	e := newTestEnforcer()
	msg, err := e.EnforceAndDescribe(
		dbConfig("finance_db", []string{"SELECT", "INSERT"}, nil),
		"DELETE FROM t",
	)
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	if msg == "" {
		t.Fatal("expected non-empty message")
	}
	if !containsAll(msg, "Permission denied", "DELETE", "finance_db", "SELECT", "INSERT") {
		t.Errorf("message missing expected content: %s", msg)
	}
}

func TestEnforceAndDescribe_MultiStatement(t *testing.T) {
	e := newTestEnforcer()
	msg, err := e.EnforceAndDescribe(
		dbConfig("finance_db", []string{"SELECT"}, nil),
		"SELECT 1; DROP TABLE t",
	)
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	if !containsAll(msg, "multi-statement", "finance_db") {
		t.Errorf("message missing expected content: %s", msg)
	}
}

func TestEnforceAndDescribe_TableNotAllowed(t *testing.T) {
	e := newTestEnforcer()
	msg, err := e.EnforceAndDescribe(
		dbConfig("finance_db", []string{"SELECT"}, []string{"transactions"}),
		"SELECT * FROM secrets",
	)
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	if !containsAll(msg, "secrets", "finance_db", "allow list") {
		t.Errorf("message missing expected content: %s", msg)
	}
}

func TestEnforceAndDescribe_Allowed(t *testing.T) {
	e := newTestEnforcer()
	msg, err := e.EnforceAndDescribe(
		dbConfig("finance_db", []string{"SELECT"}, nil),
		"SELECT 1",
	)
	if err != nil {
		t.Fatalf("expected nil, got %v", err)
	}
	if msg != "" {
		t.Errorf("expected empty message, got %q", msg)
	}
}

func TestErrorMessages(t *testing.T) {
	t.Run("PermissionDeniedError", func(t *testing.T) {
		err := &PermissionDeniedError{
			DatabaseID: "mydb",
			Operation:  StatementDelete,
			AllowedOps: []string{"SELECT", "INSERT"},
		}
		msg := err.Error()
		if !containsAll(msg, "DELETE", "mydb", "SELECT", "INSERT") {
			t.Errorf("error message missing content: %s", msg)
		}
	})

	t.Run("MultiStatementError", func(t *testing.T) {
		err := &MultiStatementError{DatabaseID: "mydb"}
		msg := err.Error()
		if !containsAll(msg, "multi-statement", "mydb") {
			t.Errorf("error message missing content: %s", msg)
		}
	})

	t.Run("TableNotAllowedError", func(t *testing.T) {
		err := &TableNotAllowedError{DatabaseID: "mydb", Table: "secrets"}
		msg := err.Error()
		if !containsAll(msg, "secrets", "mydb", "allow list") {
			t.Errorf("error message missing content: %s", msg)
		}
	})
}

func TestExtractTables(t *testing.T) {
	a := NewAnalyzer()

	tests := []struct {
		name     string
		sql      string
		expected []string
	}{
		{"simple select", "SELECT * FROM users", []string{"users"}},
		{"join", "SELECT * FROM orders JOIN customers ON orders.cid = customers.id", []string{"customers", "orders"}},
		{"insert", "INSERT INTO logs (msg) VALUES ('hi')", []string{"logs"}},
		{"update", "UPDATE users SET name = 'a'", []string{"users"}},
		{"delete", "DELETE FROM old_records", []string{"old_records"}},
		{"empty", "", nil},
		{"unparseable", "XYZZY foo bar", nil},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tables, err := a.ExtractTables(tt.sql)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if len(tables) != len(tt.expected) {
				t.Fatalf("expected %v, got %v", tt.expected, tables)
			}
			for i, tbl := range tables {
				if tbl != tt.expected[i] {
					t.Errorf("table[%d]: expected %q, got %q", i, tt.expected[i], tbl)
				}
			}
		})
	}
}

// containsAll checks that s contains all of the given substrings.
func containsAll(s string, subs ...string) bool {
	for _, sub := range subs {
		found := false
		for i := 0; i <= len(s)-len(sub); i++ {
			if s[i:i+len(sub)] == sub {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}
