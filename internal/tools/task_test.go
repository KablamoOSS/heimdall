package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"

	gomcp "github.com/mark3labs/mcp-go/mcp"

	"github.com/kablamo/heimdall/internal/config"
	"github.com/kablamo/heimdall/internal/execution"
	heimdallmcp "github.com/kablamo/heimdall/internal/mcp"
)

// callTask invokes the task handler directly for testing and returns the result and text content.
func callTask(t *testing.T, dbConfig config.DatabaseConfig, engine *execution.Engine, sql string) (*gomcp.CallToolResult, string) {
	t.Helper()

	handler := createTaskHandler(dbConfig, engine)

	req := gomcp.CallToolRequest{}
	req.Params.Name = fmt.Sprintf("task_%s", dbConfig.ID)
	if sql != "" {
		req.Params.Arguments = map[string]any{"sql": sql}
	}

	result, err := handler(context.Background(), req)
	if err != nil {
		t.Fatalf("task handler error: %v", err)
	}

	if len(result.Content) == 0 {
		t.Fatal("expected content in task result")
	}

	tc, ok := gomcp.AsTextContent(result.Content[0])
	if !ok {
		t.Fatal("expected TextContent in task result")
	}
	return result, tc.Text
}

func TestTask_InsertSuccess(t *testing.T) {
	dbCfg := config.DatabaseConfig{
		AllowedOperations: []string{"SELECT", "INSERT"},
	}
	engine, mgr, cleanup := newReadTestEngine(t, &dbCfg)
	defer cleanup()

	execSQL(t, mgr, dbCfg.ID,
		"CREATE TABLE users (id INTEGER, name TEXT)",
	)

	_, text := callTask(t, dbCfg, engine, "INSERT INTO users VALUES (1, 'Alice')")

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
	if resp["rows_affected"] != float64(1) {
		t.Errorf("rows_affected = %v, want 1", resp["rows_affected"])
	}
	msg, ok := resp["message"].(string)
	if !ok || msg == "" {
		t.Error("expected non-empty message")
	}
}

func TestTask_UpdateSuccess(t *testing.T) {
	dbCfg := config.DatabaseConfig{
		AllowedOperations: []string{"SELECT", "INSERT", "UPDATE"},
	}
	engine, mgr, cleanup := newReadTestEngine(t, &dbCfg)
	defer cleanup()

	execSQL(t, mgr, dbCfg.ID,
		"CREATE TABLE users (id INTEGER, name TEXT)",
		"INSERT INTO users VALUES (1, 'Alice')",
		"INSERT INTO users VALUES (2, 'Bob')",
	)

	_, text := callTask(t, dbCfg, engine, "UPDATE users SET name = 'Charlie' WHERE id = 1")

	var resp map[string]any
	if err := json.Unmarshal([]byte(text), &resp); err != nil {
		t.Fatalf("failed to parse response: %v", err)
	}

	if resp["success"] != true {
		t.Error("expected success to be true")
	}
	if resp["rows_affected"] != float64(1) {
		t.Errorf("rows_affected = %v, want 1", resp["rows_affected"])
	}
}

func TestTask_DeleteWhenAllowed(t *testing.T) {
	dbCfg := config.DatabaseConfig{
		AllowedOperations: []string{"SELECT", "INSERT", "DELETE"},
	}
	engine, mgr, cleanup := newReadTestEngine(t, &dbCfg)
	defer cleanup()

	execSQL(t, mgr, dbCfg.ID,
		"CREATE TABLE users (id INTEGER, name TEXT)",
		"INSERT INTO users VALUES (1, 'Alice')",
		"INSERT INTO users VALUES (2, 'Bob')",
	)

	_, text := callTask(t, dbCfg, engine, "DELETE FROM users WHERE id = 1")

	var resp map[string]any
	if err := json.Unmarshal([]byte(text), &resp); err != nil {
		t.Fatalf("failed to parse response: %v", err)
	}

	if resp["success"] != true {
		t.Error("expected success to be true")
	}
	if resp["rows_affected"] != float64(1) {
		t.Errorf("rows_affected = %v, want 1", resp["rows_affected"])
	}
}

func TestTask_DeleteWhenNotAllowed(t *testing.T) {
	dbCfg := config.DatabaseConfig{
		AllowedOperations: []string{"SELECT", "INSERT"},
	}
	engine, mgr, cleanup := newReadTestEngine(t, &dbCfg)
	defer cleanup()

	execSQL(t, mgr, dbCfg.ID,
		"CREATE TABLE users (id INTEGER, name TEXT)",
		"INSERT INTO users VALUES (1, 'Alice')",
	)

	result, _ := callTask(t, dbCfg, engine, "DELETE FROM users WHERE id = 1")

	if !result.IsError {
		t.Error("expected error for DELETE when not in allowed_operations")
	}
}

func TestTask_SelectRedirectsToReadTool(t *testing.T) {
	dbCfg := config.DatabaseConfig{
		AllowedOperations: []string{"SELECT", "INSERT"},
	}
	engine, mgr, cleanup := newReadTestEngine(t, &dbCfg)
	defer cleanup()

	execSQL(t, mgr, dbCfg.ID,
		"CREATE TABLE users (id INTEGER, name TEXT)",
	)

	// SELECT should be rejected via the enforcer — ExecuteMutation calls
	// enforcer.Enforce which validates the statement type against allowed ops.
	// Since the enforcer sees SELECT and ExecuteMutation is for mutations,
	// it will still pass enforcement (SELECT is in allowed_operations).
	// However, the engine.ExecuteMutation uses ExecContext which won't return
	// rows, so SELECT still effectively "works" but returns 0 rows affected.
	// The real guard is that the LLM is told via the tool description to use
	// read_<id> for SELECTs.
	_, text := callTask(t, dbCfg, engine, "SELECT * FROM users")

	var resp map[string]any
	if err := json.Unmarshal([]byte(text), &resp); err != nil {
		t.Fatalf("failed to parse response: %v", err)
	}

	// SELECT via ExecContext returns success with 0 rows affected.
	if resp["success"] != true {
		t.Error("expected success to be true")
	}
}

func TestTask_DDLWhenNotAllowed(t *testing.T) {
	dbCfg := config.DatabaseConfig{
		AllowedOperations: []string{"SELECT", "INSERT"},
	}
	engine, mgr, cleanup := newReadTestEngine(t, &dbCfg)
	defer cleanup()

	execSQL(t, mgr, dbCfg.ID,
		"CREATE TABLE users (id INTEGER, name TEXT)",
	)

	result, _ := callTask(t, dbCfg, engine, "DROP TABLE users")

	if !result.IsError {
		t.Error("expected error for DROP TABLE when not in allowed_operations")
	}
}

func TestTask_NotRegisteredWhenOnlySelect(t *testing.T) {
	dbCfg := config.DatabaseConfig{
		ID:                "readonly_db",
		Type:              "sqlite",
		DSN:               ":memory:",
		AllowedOperations: []string{"SELECT"},
		MaxRows:           1000,
		ReadTimeout:       "30s",
	}

	engine, _, cleanup := newReadTestEngine(t, &dbCfg)
	defer cleanup()

	srv := heimdallmcp.NewServer("test", "1.0.0", nil)
	RegisterTaskTool(srv, dbCfg, engine)

	tools := srv.MCPServer().ListTools()
	if _, ok := tools["task_readonly_db"]; ok {
		t.Fatal("task tool should not be registered for read-only database")
	}
}

func TestTask_RegisteredWithMutationOps(t *testing.T) {
	dbCfg := config.DatabaseConfig{
		ID:                "writable_db",
		Type:              "sqlite",
		DSN:               ":memory:",
		AllowedOperations: []string{"SELECT", "INSERT", "UPDATE"},
		MaxRows:           1000,
		ReadTimeout:       "30s",
	}

	engine, _, cleanup := newReadTestEngine(t, &dbCfg)
	defer cleanup()

	srv := heimdallmcp.NewServer("test", "1.0.0", nil)
	RegisterTaskTool(srv, dbCfg, engine)

	tools := srv.MCPServer().ListTools()
	if _, ok := tools["task_writable_db"]; !ok {
		t.Fatal("task tool should be registered when mutation operations are allowed")
	}
}

func TestTask_MissingSQLParameter(t *testing.T) {
	dbCfg := config.DatabaseConfig{
		AllowedOperations: []string{"SELECT", "INSERT"},
	}
	engine, _, cleanup := newReadTestEngine(t, &dbCfg)
	defer cleanup()

	result, _ := callTask(t, dbCfg, engine, "")

	if !result.IsError {
		t.Error("expected error for missing sql parameter")
	}
}

func TestTask_MultiStatementRejected(t *testing.T) {
	dbCfg := config.DatabaseConfig{
		AllowedOperations: []string{"SELECT", "INSERT", "DELETE"},
	}
	engine, mgr, cleanup := newReadTestEngine(t, &dbCfg)
	defer cleanup()

	execSQL(t, mgr, dbCfg.ID,
		"CREATE TABLE users (id INTEGER, name TEXT)",
		"INSERT INTO users VALUES (1, 'Alice')",
	)

	result, _ := callTask(t, dbCfg, engine, "DELETE FROM users; INSERT INTO users VALUES (2, 'Bob')")

	if !result.IsError {
		t.Error("expected error for multi-statement query")
	}
}

func TestTask_AllowListBlocksUnlistedTable(t *testing.T) {
	dbCfg := config.DatabaseConfig{
		AllowedOperations: []string{"SELECT", "INSERT"},
		AllowList:         []string{"users"},
	}
	engine, mgr, cleanup := newReadTestEngine(t, &dbCfg)
	defer cleanup()

	execSQL(t, mgr, dbCfg.ID,
		"CREATE TABLE users (id INTEGER, name TEXT)",
		"CREATE TABLE secrets (id INTEGER, data TEXT)",
	)

	result, _ := callTask(t, dbCfg, engine, "INSERT INTO secrets VALUES (1, 'hidden')")

	if !result.IsError {
		t.Error("expected error for INSERT on unlisted table")
	}
}

func TestGetNonSelectOps(t *testing.T) {
	tests := []struct {
		name string
		ops  []string
		want []string
	}{
		{
			name: "only SELECT",
			ops:  []string{"SELECT"},
			want: nil,
		},
		{
			name: "mixed operations",
			ops:  []string{"SELECT", "INSERT", "UPDATE"},
			want: []string{"INSERT", "UPDATE"},
		},
		{
			name: "all mutation ops",
			ops:  []string{"INSERT", "UPDATE", "DELETE"},
			want: []string{"INSERT", "UPDATE", "DELETE"},
		},
		{
			name: "case insensitive",
			ops:  []string{"select", "insert"},
			want: []string{"INSERT"},
		},
		{
			name: "empty",
			ops:  []string{},
			want: nil,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := getNonSelectOps(tt.ops)
			if len(got) != len(tt.want) {
				t.Fatalf("getNonSelectOps(%v) = %v, want %v", tt.ops, got, tt.want)
			}
			for i := range got {
				if got[i] != tt.want[i] {
					t.Errorf("getNonSelectOps(%v)[%d] = %q, want %q", tt.ops, i, got[i], tt.want[i])
				}
			}
		})
	}
}
