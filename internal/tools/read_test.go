package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"

	gomcp "github.com/mark3labs/mcp-go/mcp"

	"github.com/kablamo/heimdall/internal/config"
	"github.com/kablamo/heimdall/internal/database"
	"github.com/kablamo/heimdall/internal/execution"
	"github.com/kablamo/heimdall/internal/masking"
	heimdallmcp "github.com/kablamo/heimdall/internal/mcp"
	"github.com/kablamo/heimdall/internal/safeguard"
)

// newReadTestEngine creates an Engine and Manager backed by a SQLite in-memory database.
// Returns the engine, manager (for test setup), and a cleanup function.
func newReadTestEngine(t *testing.T, dbCfg *config.DatabaseConfig) (*execution.Engine, *database.Manager, func()) {
	t.Helper()

	mgr, cleanup := newTestDB(t, dbCfg)

	analyzer := safeguard.NewAnalyzer()
	enforcer := safeguard.NewEnforcer(analyzer)
	limiter := safeguard.NewLimiter(analyzer)

	var m *masking.Masker
	if len(dbCfg.Masking.Rules) > 0 {
		salt := dbCfg.Masking.Salt
		if salt == "" {
			salt = "test-salt"
		}
		m = masking.NewMasker(salt)
	}

	engine := execution.NewEngine(mgr, enforcer, limiter, m)
	return engine, mgr, cleanup
}

// callRead invokes the read handler directly for testing and returns the result and text content.
func callRead(t *testing.T, dbConfig config.DatabaseConfig, engine *execution.Engine, sql string) (*gomcp.CallToolResult, string) {
	t.Helper()

	handler := createReadHandler(dbConfig, engine)

	req := gomcp.CallToolRequest{}
	req.Params.Name = fmt.Sprintf("read_%s", dbConfig.ID)
	if sql != "" {
		req.Params.Arguments = map[string]any{"sql": sql}
	}

	result, err := handler(context.Background(), req)
	if err != nil {
		t.Fatalf("read handler error: %v", err)
	}

	if len(result.Content) == 0 {
		t.Fatal("expected content in read result")
	}

	tc, ok := gomcp.AsTextContent(result.Content[0])
	if !ok {
		t.Fatal("expected TextContent in read result")
	}
	return result, tc.Text
}

func TestRead_SuccessfulSelect(t *testing.T) {
	dbCfg := config.DatabaseConfig{
		AllowedOperations: []string{"SELECT"},
	}
	engine, mgr, cleanup := newReadTestEngine(t, &dbCfg)
	defer cleanup()

	execSQL(t, mgr, dbCfg.ID,
		"CREATE TABLE users (id INTEGER, name TEXT, email TEXT)",
		"INSERT INTO users VALUES (1, 'Alice', 'alice@example.com')",
		"INSERT INTO users VALUES (2, 'Bob', 'bob@example.com')",
	)

	_, text := callRead(t, dbCfg, engine, "SELECT id, name, email FROM users ORDER BY id")

	var resp map[string]any
	if err := json.Unmarshal([]byte(text), &resp); err != nil {
		t.Fatalf("failed to parse response: %v", err)
	}

	if resp["success"] != true {
		t.Error("expected success to be true")
	}
	if resp["database"] != dbCfg.ID {
		t.Errorf("database = %v, want %q", resp["database"], dbCfg.ID)
	}
	if resp["row_count"] != float64(2) {
		t.Errorf("row_count = %v, want 2", resp["row_count"])
	}

	rows, ok := resp["rows"].([]any)
	if !ok {
		t.Fatal("expected rows to be an array")
	}
	if len(rows) != 2 {
		t.Fatalf("len(rows) = %d, want 2", len(rows))
	}

	// Verify rows are objects with column names as keys.
	row0, ok := rows[0].(map[string]any)
	if !ok {
		t.Fatal("expected row to be an object")
	}
	if row0["name"] != "Alice" {
		t.Errorf("row0[name] = %v, want Alice", row0["name"])
	}
	if row0["email"] != "alice@example.com" {
		t.Errorf("row0[email] = %v, want alice@example.com", row0["email"])
	}

	// Verify columns metadata.
	columns, ok := resp["columns"].([]any)
	if !ok {
		t.Fatal("expected columns to be an array")
	}
	if len(columns) != 3 {
		t.Fatalf("len(columns) = %d, want 3", len(columns))
	}
}

func TestRead_NonSelectRejected(t *testing.T) {
	dbCfg := config.DatabaseConfig{
		AllowedOperations: []string{"SELECT"},
	}
	engine, mgr, cleanup := newReadTestEngine(t, &dbCfg)
	defer cleanup()

	execSQL(t, mgr, dbCfg.ID,
		"CREATE TABLE users (id INTEGER, name TEXT)",
	)

	result, text := callRead(t, dbCfg, engine, "INSERT INTO users VALUES (1, 'Alice')")

	if !result.IsError {
		t.Error("expected error result for INSERT on read-only database")
	}
	if text == "" {
		t.Error("expected non-empty error message")
	}
}

func TestRead_WithMasking(t *testing.T) {
	dbCfg := config.DatabaseConfig{
		AllowedOperations: []string{"SELECT"},
		Masking: config.MaskingConfig{
			Salt: "test-salt",
			Rules: []config.MaskingRule{
				{Table: "users", Column: "email", Action: "hash"},
				{Table: "users", Column: "ssn", Action: "redact"},
			},
		},
	}
	engine, mgr, cleanup := newReadTestEngine(t, &dbCfg)
	defer cleanup()

	execSQL(t, mgr, dbCfg.ID,
		"CREATE TABLE users (id INTEGER, name TEXT, email TEXT, ssn TEXT)",
		"INSERT INTO users VALUES (1, 'Alice', 'alice@example.com', '123-45-6789')",
	)

	_, text := callRead(t, dbCfg, engine, "SELECT id, name, email, ssn FROM users")

	var resp map[string]any
	if err := json.Unmarshal([]byte(text), &resp); err != nil {
		t.Fatalf("failed to parse response: %v", err)
	}

	rows := resp["rows"].([]any)
	row := rows[0].(map[string]any)

	// Name should be unmasked.
	if row["name"] != "Alice" {
		t.Errorf("name = %v, want Alice", row["name"])
	}

	// Email should be hashed.
	email, ok := row["email"].(string)
	if !ok {
		t.Fatalf("email should be a string, got %T", row["email"])
	}
	if len(email) < 5 || email[:5] != "hash:" {
		t.Errorf("email = %v, want hash:... prefix", email)
	}

	// SSN should be redacted.
	if row["ssn"] != "[REDACTED]" {
		t.Errorf("ssn = %v, want [REDACTED]", row["ssn"])
	}
}

func TestRead_AllowListBlocksUnlistedTable(t *testing.T) {
	dbCfg := config.DatabaseConfig{
		AllowedOperations: []string{"SELECT"},
		AllowList:         []string{"users"},
	}
	engine, mgr, cleanup := newReadTestEngine(t, &dbCfg)
	defer cleanup()

	execSQL(t, mgr, dbCfg.ID,
		"CREATE TABLE users (id INTEGER, name TEXT)",
		"CREATE TABLE secrets (id INTEGER, data TEXT)",
	)

	result, _ := callRead(t, dbCfg, engine, "SELECT * FROM secrets")

	if !result.IsError {
		t.Error("expected error for query on unlisted table")
	}
}

func TestRead_EmptyResultSet(t *testing.T) {
	dbCfg := config.DatabaseConfig{
		AllowedOperations: []string{"SELECT"},
	}
	engine, mgr, cleanup := newReadTestEngine(t, &dbCfg)
	defer cleanup()

	execSQL(t, mgr, dbCfg.ID,
		"CREATE TABLE users (id INTEGER, name TEXT)",
	)

	_, text := callRead(t, dbCfg, engine, "SELECT id, name FROM users")

	var resp map[string]any
	if err := json.Unmarshal([]byte(text), &resp); err != nil {
		t.Fatalf("failed to parse response: %v", err)
	}

	if resp["success"] != true {
		t.Error("expected success to be true for empty result")
	}
	if resp["row_count"] != float64(0) {
		t.Errorf("row_count = %v, want 0", resp["row_count"])
	}

	rows, ok := resp["rows"].([]any)
	if !ok {
		t.Fatal("expected rows to be an array")
	}
	if len(rows) != 0 {
		t.Errorf("len(rows) = %d, want 0", len(rows))
	}
}

func TestRead_TruncatedResults(t *testing.T) {
	dbCfg := config.DatabaseConfig{
		AllowedOperations: []string{"SELECT"},
		MaxRows:           2,
	}
	engine, mgr, cleanup := newReadTestEngine(t, &dbCfg)
	defer cleanup()

	execSQL(t, mgr, dbCfg.ID,
		"CREATE TABLE items (id INTEGER)",
		"INSERT INTO items VALUES (1)",
		"INSERT INTO items VALUES (2)",
		"INSERT INTO items VALUES (3)",
		"INSERT INTO items VALUES (4)",
	)

	_, text := callRead(t, dbCfg, engine, "SELECT id FROM items ORDER BY id")

	var resp map[string]any
	if err := json.Unmarshal([]byte(text), &resp); err != nil {
		t.Fatalf("failed to parse response: %v", err)
	}

	if resp["success"] != true {
		t.Error("expected success to be true")
	}
	if resp["row_count"] != float64(2) {
		t.Errorf("row_count = %v, want 2", resp["row_count"])
	}
	if resp["truncated"] != true {
		t.Error("expected truncated to be true")
	}
	msg, ok := resp["message"].(string)
	if !ok || msg == "" {
		t.Error("expected non-empty truncation message")
	}
}

func TestRead_MissingSQLParameter(t *testing.T) {
	dbCfg := config.DatabaseConfig{
		AllowedOperations: []string{"SELECT"},
	}
	engine, _, cleanup := newReadTestEngine(t, &dbCfg)
	defer cleanup()

	result, _ := callRead(t, dbCfg, engine, "")

	if !result.IsError {
		t.Error("expected error for missing sql parameter")
	}
}

func TestRead_ToolRegistration(t *testing.T) {
	dbCfg := config.DatabaseConfig{
		ID:                "finance_db",
		Type:              "sqlite",
		DSN:               ":memory:",
		AllowedOperations: []string{"SELECT"},
		MaxRows:           1000,
		ReadTimeout:       "30s",
	}

	engine, _, cleanup := newReadTestEngine(t, &dbCfg)
	defer cleanup()

	srv := heimdallmcp.NewServer("test", "1.0.0", nil)
	RegisterReadTool(srv, dbCfg, engine)

	tools := srv.MCPServer().ListTools()
	if _, ok := tools["read_finance_db"]; !ok {
		t.Fatal("tool 'read_finance_db' not found in registered tools")
	}
}

func TestRead_NotRegisteredWithoutSelect(t *testing.T) {
	dbCfg := config.DatabaseConfig{
		ID:                "write_only_db",
		Type:              "sqlite",
		DSN:               ":memory:",
		AllowedOperations: []string{"INSERT", "UPDATE"},
		MaxRows:           1000,
		ReadTimeout:       "30s",
	}

	engine, _, cleanup := newReadTestEngine(t, &dbCfg)
	defer cleanup()

	srv := heimdallmcp.NewServer("test", "1.0.0", nil)
	RegisterReadTool(srv, dbCfg, engine)

	tools := srv.MCPServer().ListTools()
	if _, ok := tools["read_write_only_db"]; ok {
		t.Fatal("tool 'read_write_only_db' should not be registered without SELECT permission")
	}
}

func TestRead_MultiStatementRejected(t *testing.T) {
	dbCfg := config.DatabaseConfig{
		AllowedOperations: []string{"SELECT"},
	}
	engine, mgr, cleanup := newReadTestEngine(t, &dbCfg)
	defer cleanup()

	execSQL(t, mgr, dbCfg.ID,
		"CREATE TABLE users (id INTEGER)",
	)

	result, _ := callRead(t, dbCfg, engine, "SELECT * FROM users; DROP TABLE users")

	if !result.IsError {
		t.Error("expected error for multi-statement query")
	}
}

func TestRead_NullValues(t *testing.T) {
	dbCfg := config.DatabaseConfig{
		AllowedOperations: []string{"SELECT"},
	}
	engine, mgr, cleanup := newReadTestEngine(t, &dbCfg)
	defer cleanup()

	execSQL(t, mgr, dbCfg.ID,
		"CREATE TABLE users (id INTEGER, name TEXT)",
		"INSERT INTO users VALUES (1, NULL)",
	)

	_, text := callRead(t, dbCfg, engine, "SELECT id, name FROM users")

	var resp map[string]any
	if err := json.Unmarshal([]byte(text), &resp); err != nil {
		t.Fatalf("failed to parse response: %v", err)
	}

	rows := resp["rows"].([]any)
	row := rows[0].(map[string]any)

	if row["name"] != nil {
		t.Errorf("name = %v, want nil for NULL", row["name"])
	}
}
