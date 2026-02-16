package execution

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/kablamo/heimdall/internal/config"
	"github.com/kablamo/heimdall/internal/database"
	"github.com/kablamo/heimdall/internal/safeguard"
)

// newTestEngine creates an Engine backed by a SQLite in-memory database with
// the given config overrides. The returned cleanup function must be called.
func newTestEngine(t *testing.T, dbCfg config.DatabaseConfig) (*Engine, func()) {
	t.Helper()

	if dbCfg.ID == "" {
		dbCfg.ID = "test_db"
	}
	if dbCfg.Type == "" {
		dbCfg.Type = "sqlite"
	}
	if dbCfg.DSN == "" {
		dbCfg.DSN = ":memory:"
	}
	if dbCfg.MaxRows == 0 {
		dbCfg.MaxRows = 1000
	}
	if dbCfg.ReadTimeout == "" {
		dbCfg.ReadTimeout = "30s"
	}

	cfg := &config.Config{
		Databases: []config.DatabaseConfig{dbCfg},
	}

	mgr, err := database.NewManager(cfg)
	if err != nil {
		t.Fatalf("NewManager() error: %v", err)
	}

	analyzer := safeguard.NewAnalyzer()
	enforcer := safeguard.NewEnforcer(analyzer)
	limiter := safeguard.NewLimiter(analyzer)

	engine := NewEngine(mgr, enforcer, limiter, nil)

	cleanup := func() {
		mgr.Close()
	}

	return engine, cleanup
}

// execSetup runs SQL statements directly on the managed DB for test setup.
func execSetup(t *testing.T, mgr *database.Manager, dbID string, statements ...string) {
	t.Helper()
	mdb, err := mgr.Get(dbID)
	if err != nil {
		t.Fatalf("Get(%q) error: %v", dbID, err)
	}
	for _, stmt := range statements {
		if _, err := mdb.DB.Exec(stmt); err != nil {
			t.Fatalf("setup exec %q error: %v", stmt, err)
		}
	}
}

func TestExecuteQuery_BasicSelect(t *testing.T) {
	dbCfg := config.DatabaseConfig{
		AllowedOperations: []string{"SELECT"},
	}
	engine, cleanup := newTestEngine(t, dbCfg)
	defer cleanup()

	// Setup: create table and insert rows.
	mdb, _ := engine.manager.Get("test_db")
	mdb.DB.Exec("CREATE TABLE users (id INTEGER, name TEXT, active BOOLEAN)")
	mdb.DB.Exec("INSERT INTO users VALUES (1, 'Alice', 1)")
	mdb.DB.Exec("INSERT INTO users VALUES (2, 'Bob', 0)")
	mdb.DB.Exec("INSERT INTO users VALUES (3, 'Charlie', 1)")

	result, err := engine.ExecuteQuery(context.Background(), "test_db", "SELECT id, name, active FROM users ORDER BY id")
	if err != nil {
		t.Fatalf("ExecuteQuery() error: %v", err)
	}

	if result.RowCount != 3 {
		t.Errorf("RowCount = %d, want 3", result.RowCount)
	}
	if len(result.Columns) != 3 {
		t.Fatalf("len(Columns) = %d, want 3", len(result.Columns))
	}
	if result.Columns[0].Name != "id" {
		t.Errorf("Columns[0].Name = %q, want %q", result.Columns[0].Name, "id")
	}
	if result.Columns[1].Name != "name" {
		t.Errorf("Columns[1].Name = %q, want %q", result.Columns[1].Name, "name")
	}
	if result.Truncated {
		t.Error("Truncated should be false")
	}

	// Check first row values.
	if len(result.Rows) != 3 {
		t.Fatalf("len(Rows) = %d, want 3", len(result.Rows))
	}
}

func TestExecuteQuery_EnforcementBlocks(t *testing.T) {
	dbCfg := config.DatabaseConfig{
		AllowedOperations: []string{"SELECT"},
	}
	engine, cleanup := newTestEngine(t, dbCfg)
	defer cleanup()

	// Attempt an INSERT which should be blocked.
	_, err := engine.ExecuteQuery(context.Background(), "test_db", "INSERT INTO foo VALUES (1)")
	if err == nil {
		t.Fatal("expected error for disallowed INSERT")
	}

	// Verify it's a permission denied error.
	var permErr *safeguard.PermissionDeniedError
	if !containsError(err, &permErr) {
		t.Errorf("expected PermissionDeniedError, got: %T: %v", err, err)
	}
}

func TestExecuteQuery_AutoLimitApplied(t *testing.T) {
	dbCfg := config.DatabaseConfig{
		AllowedOperations: []string{"SELECT"},
		MaxRows:           2,
	}
	engine, cleanup := newTestEngine(t, dbCfg)
	defer cleanup()

	mdb, _ := engine.manager.Get("test_db")
	mdb.DB.Exec("CREATE TABLE items (id INTEGER)")
	mdb.DB.Exec("INSERT INTO items VALUES (1)")
	mdb.DB.Exec("INSERT INTO items VALUES (2)")
	mdb.DB.Exec("INSERT INTO items VALUES (3)")
	mdb.DB.Exec("INSERT INTO items VALUES (4)")

	result, err := engine.ExecuteQuery(context.Background(), "test_db", "SELECT id FROM items ORDER BY id")
	if err != nil {
		t.Fatalf("ExecuteQuery() error: %v", err)
	}

	if result.RowCount != 2 {
		t.Errorf("RowCount = %d, want 2 (auto-limit should cap)", result.RowCount)
	}
	if !result.Truncated {
		t.Error("Truncated should be true when RowCount == MaxRows")
	}
}

func TestExecuteQuery_Timeout(t *testing.T) {
	dbCfg := config.DatabaseConfig{
		AllowedOperations: []string{"SELECT"},
		ReadTimeout:       "1ms",
	}
	engine, cleanup := newTestEngine(t, dbCfg)
	defer cleanup()

	mdb, _ := engine.manager.Get("test_db")
	mdb.DB.Exec("CREATE TABLE big (id INTEGER)")

	// Use an already-cancelled context to simulate timeout.
	ctx, cancel := context.WithTimeout(context.Background(), 1*time.Nanosecond)
	defer cancel()
	time.Sleep(1 * time.Millisecond) // Ensure context expires.

	_, err := engine.ExecuteQuery(ctx, "test_db", "SELECT id FROM big")
	if err == nil {
		t.Fatal("expected timeout error")
	}
}

func TestExecuteQuery_UnknownDatabase(t *testing.T) {
	dbCfg := config.DatabaseConfig{
		AllowedOperations: []string{"SELECT"},
	}
	engine, cleanup := newTestEngine(t, dbCfg)
	defer cleanup()

	_, err := engine.ExecuteQuery(context.Background(), "nonexistent", "SELECT 1")
	if err == nil {
		t.Fatal("expected error for unknown database")
	}
	if !strings.Contains(err.Error(), "not found") {
		t.Errorf("expected 'not found' in error, got: %v", err)
	}
}

func TestExecuteMutation_Insert(t *testing.T) {
	dbCfg := config.DatabaseConfig{
		AllowedOperations: []string{"SELECT", "INSERT"},
	}
	engine, cleanup := newTestEngine(t, dbCfg)
	defer cleanup()

	mdb, _ := engine.manager.Get("test_db")
	mdb.DB.Exec("CREATE TABLE products (id INTEGER, name TEXT)")

	result, err := engine.ExecuteMutation(context.Background(), "test_db", "INSERT INTO products VALUES (1, 'Widget')")
	if err != nil {
		t.Fatalf("ExecuteMutation() error: %v", err)
	}

	if result.RowsAffected != 1 {
		t.Errorf("RowsAffected = %d, want 1", result.RowsAffected)
	}
	if result.Message == "" {
		t.Error("Message should not be empty")
	}
}

func TestExecuteMutation_Update(t *testing.T) {
	dbCfg := config.DatabaseConfig{
		AllowedOperations: []string{"SELECT", "INSERT", "UPDATE"},
	}
	engine, cleanup := newTestEngine(t, dbCfg)
	defer cleanup()

	mdb, _ := engine.manager.Get("test_db")
	mdb.DB.Exec("CREATE TABLE products (id INTEGER, name TEXT)")
	mdb.DB.Exec("INSERT INTO products VALUES (1, 'Widget')")
	mdb.DB.Exec("INSERT INTO products VALUES (2, 'Gadget')")

	result, err := engine.ExecuteMutation(context.Background(), "test_db", "UPDATE products SET name = 'Updated'")
	if err != nil {
		t.Fatalf("ExecuteMutation() error: %v", err)
	}

	if result.RowsAffected != 2 {
		t.Errorf("RowsAffected = %d, want 2", result.RowsAffected)
	}
}

func TestExecuteMutation_Delete(t *testing.T) {
	dbCfg := config.DatabaseConfig{
		AllowedOperations: []string{"SELECT", "INSERT", "DELETE"},
	}
	engine, cleanup := newTestEngine(t, dbCfg)
	defer cleanup()

	mdb, _ := engine.manager.Get("test_db")
	mdb.DB.Exec("CREATE TABLE products (id INTEGER, name TEXT)")
	mdb.DB.Exec("INSERT INTO products VALUES (1, 'Widget')")
	mdb.DB.Exec("INSERT INTO products VALUES (2, 'Gadget')")

	result, err := engine.ExecuteMutation(context.Background(), "test_db", "DELETE FROM products WHERE id = 1")
	if err != nil {
		t.Fatalf("ExecuteMutation() error: %v", err)
	}

	if result.RowsAffected != 1 {
		t.Errorf("RowsAffected = %d, want 1", result.RowsAffected)
	}
}

func TestExecuteMutation_EnforcementBlocks(t *testing.T) {
	dbCfg := config.DatabaseConfig{
		AllowedOperations: []string{"SELECT"},
	}
	engine, cleanup := newTestEngine(t, dbCfg)
	defer cleanup()

	mdb, _ := engine.manager.Get("test_db")
	mdb.DB.Exec("CREATE TABLE products (id INTEGER)")

	_, err := engine.ExecuteMutation(context.Background(), "test_db", "INSERT INTO products VALUES (1)")
	if err == nil {
		t.Fatal("expected error for disallowed INSERT on read-only config")
	}
}

func TestExecuteQuery_NullValues(t *testing.T) {
	dbCfg := config.DatabaseConfig{
		AllowedOperations: []string{"SELECT", "INSERT"},
	}
	engine, cleanup := newTestEngine(t, dbCfg)
	defer cleanup()

	mdb, _ := engine.manager.Get("test_db")
	mdb.DB.Exec("CREATE TABLE nulltest (id INTEGER, val TEXT)")
	mdb.DB.Exec("INSERT INTO nulltest VALUES (1, NULL)")

	result, err := engine.ExecuteQuery(context.Background(), "test_db", "SELECT id, val FROM nulltest")
	if err != nil {
		t.Fatalf("ExecuteQuery() error: %v", err)
	}

	if result.RowCount != 1 {
		t.Fatalf("RowCount = %d, want 1", result.RowCount)
	}
	if result.Rows[0][1] != nil {
		t.Errorf("expected nil for NULL column, got: %v (%T)", result.Rows[0][1], result.Rows[0][1])
	}
}

func TestExecuteQuery_MixedTypes(t *testing.T) {
	dbCfg := config.DatabaseConfig{
		AllowedOperations: []string{"SELECT", "INSERT"},
	}
	engine, cleanup := newTestEngine(t, dbCfg)
	defer cleanup()

	mdb, _ := engine.manager.Get("test_db")
	mdb.DB.Exec("CREATE TABLE mixed (id INTEGER, name TEXT, score REAL, active BOOLEAN)")
	mdb.DB.Exec("INSERT INTO mixed VALUES (1, 'Alice', 95.5, 1)")

	result, err := engine.ExecuteQuery(context.Background(), "test_db", "SELECT id, name, score, active FROM mixed")
	if err != nil {
		t.Fatalf("ExecuteQuery() error: %v", err)
	}

	if result.RowCount != 1 {
		t.Fatalf("RowCount = %d, want 1", result.RowCount)
	}
	if len(result.Rows[0]) != 4 {
		t.Fatalf("row has %d columns, want 4", len(result.Rows[0]))
	}
}

func TestFormatAsText(t *testing.T) {
	result := &QueryResult{
		Columns: []ColumnInfo{
			{Name: "id", TypeName: "INTEGER"},
			{Name: "name", TypeName: "TEXT"},
		},
		Rows: [][]any{
			{int64(1), "Alice"},
			{int64(2), "Bob"},
		},
		RowCount: 2,
	}

	text := result.FormatAsText()

	// Should contain header.
	if !strings.Contains(text, "id") {
		t.Error("text output missing 'id' column header")
	}
	if !strings.Contains(text, "name") {
		t.Error("text output missing 'name' column header")
	}

	// Should contain separator.
	if !strings.Contains(text, "---") {
		t.Error("text output missing separator line")
	}

	// Should contain data.
	if !strings.Contains(text, "Alice") {
		t.Error("text output missing 'Alice'")
	}
	if !strings.Contains(text, "Bob") {
		t.Error("text output missing 'Bob'")
	}

	// Should contain row count.
	if !strings.Contains(text, "(2 row(s))") {
		t.Error("text output missing row count")
	}
}

func TestFormatAsText_Truncated(t *testing.T) {
	result := &QueryResult{
		Columns:   []ColumnInfo{{Name: "id"}},
		Rows:      [][]any{{int64(1)}},
		RowCount:  1,
		Truncated: true,
	}

	text := result.FormatAsText()
	if !strings.Contains(text, "[truncated]") {
		t.Error("text output should include [truncated] marker")
	}
}

func TestFormatAsText_NoColumns(t *testing.T) {
	result := &QueryResult{}
	text := result.FormatAsText()
	if text != "(no columns)" {
		t.Errorf("FormatAsText() = %q, want %q", text, "(no columns)")
	}
}

func TestFormatAsText_NullValues(t *testing.T) {
	result := &QueryResult{
		Columns:  []ColumnInfo{{Name: "val"}},
		Rows:     [][]any{{nil}},
		RowCount: 1,
	}

	text := result.FormatAsText()
	if !strings.Contains(text, "NULL") {
		t.Error("text output should show NULL for nil values")
	}
}

func TestFormatAsJSON(t *testing.T) {
	result := &QueryResult{
		Columns: []ColumnInfo{
			{Name: "id"},
			{Name: "name"},
		},
		Rows: [][]any{
			{int64(1), "Alice"},
			{int64(2), "Bob"},
		},
		RowCount: 2,
	}

	jsonStr, err := result.FormatAsJSON()
	if err != nil {
		t.Fatalf("FormatAsJSON() error: %v", err)
	}

	var parsed []map[string]any
	if err := json.Unmarshal([]byte(jsonStr), &parsed); err != nil {
		t.Fatalf("invalid JSON output: %v", err)
	}

	if len(parsed) != 2 {
		t.Fatalf("JSON array length = %d, want 2", len(parsed))
	}

	if parsed[0]["name"] != "Alice" {
		t.Errorf("parsed[0][\"name\"] = %v, want %q", parsed[0]["name"], "Alice")
	}
	if parsed[1]["name"] != "Bob" {
		t.Errorf("parsed[1][\"name\"] = %v, want %q", parsed[1]["name"], "Bob")
	}
}

func TestFormatAsJSON_NullValues(t *testing.T) {
	result := &QueryResult{
		Columns:  []ColumnInfo{{Name: "val"}},
		Rows:     [][]any{{nil}},
		RowCount: 1,
	}

	jsonStr, err := result.FormatAsJSON()
	if err != nil {
		t.Fatalf("FormatAsJSON() error: %v", err)
	}

	var parsed []map[string]any
	if err := json.Unmarshal([]byte(jsonStr), &parsed); err != nil {
		t.Fatalf("invalid JSON output: %v", err)
	}

	if parsed[0]["val"] != nil {
		t.Errorf("expected null in JSON, got: %v", parsed[0]["val"])
	}
}

func TestFormatAsJSON_Empty(t *testing.T) {
	result := &QueryResult{
		Columns:  []ColumnInfo{{Name: "id"}},
		Rows:     nil,
		RowCount: 0,
	}

	jsonStr, err := result.FormatAsJSON()
	if err != nil {
		t.Fatalf("FormatAsJSON() error: %v", err)
	}

	if jsonStr != "[]" {
		t.Errorf("FormatAsJSON() = %q, want %q", jsonStr, "[]")
	}
}

func TestExecutionError(t *testing.T) {
	err := &ExecutionError{
		DatabaseID: "mydb",
		SQL:        "SELECT * FROM users",
		Cause:      context.DeadlineExceeded,
	}

	msg := err.Error()
	if !strings.Contains(msg, "mydb") {
		t.Error("error message should contain database ID")
	}
	if !strings.Contains(msg, "SELECT * FROM users") {
		t.Error("error message should contain SQL")
	}

	// Test Unwrap.
	if err.Unwrap() != context.DeadlineExceeded {
		t.Error("Unwrap() should return the cause")
	}
}

func TestTruncateSQL(t *testing.T) {
	short := "SELECT 1"
	if got := truncateSQL(short); got != short {
		t.Errorf("truncateSQL(%q) = %q, want %q", short, got, short)
	}

	long := strings.Repeat("x", 300)
	got := truncateSQL(long)
	if len(got) != 203 { // 200 + "..."
		t.Errorf("truncateSQL(long) length = %d, want 203", len(got))
	}
	if !strings.HasSuffix(got, "...") {
		t.Error("truncateSQL(long) should end with '...'")
	}
}

// containsError checks if err or any wrapped error matches the target type.
func containsError[T error](err error, target *T) bool {
	if err == nil {
		return false
	}
	// Direct type assertion.
	if _, ok := err.(T); ok {
		return true
	}
	// Check unwrapped.
	type unwrapper interface {
		Unwrap() error
	}
	if u, ok := err.(unwrapper); ok {
		return containsError(u.Unwrap(), target)
	}
	return false
}
