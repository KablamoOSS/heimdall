//go:build integration

package integration

import (
	"context"
	"encoding/json"
	"io"
	"path/filepath"
	"strings"
	"testing"

	gomcp "github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/client"
	"github.com/mark3labs/mcp-go/client/transport"

	"github.com/kablamo/heimdall/internal/config"
	"github.com/kablamo/heimdall/internal/database"
	"github.com/kablamo/heimdall/internal/execution"
	"github.com/kablamo/heimdall/internal/masking"
	heimdallmcp "github.com/kablamo/heimdall/internal/mcp"
	"github.com/kablamo/heimdall/internal/resources"
	"github.com/kablamo/heimdall/internal/safeguard"
	"github.com/kablamo/heimdall/internal/tools"
)

// startMCPServer creates a full Heimdall MCP server with piped IO and returns a connected client.
func startMCPServer(t *testing.T, cfg *config.Config) (*client.Client, *database.Manager) {
	t.Helper()

	manager, err := database.NewManager(cfg)
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	t.Cleanup(func() { manager.Close() })

	analyzer := safeguard.NewAnalyzer()
	enforcer := safeguard.NewEnforcer(analyzer)
	limiter := safeguard.NewLimiter(analyzer)

	var salt string
	for _, db := range cfg.Databases {
		if db.Masking.Salt != "" {
			salt = db.Masking.Salt
			break
		}
	}
	masker := masking.NewMasker(salt)
	engine := execution.NewEngine(manager, enforcer, limiter, masker)

	srv := heimdallmcp.NewServer("heimdall", "test", heimdallmcp.NewStderrLogger("error"))

	for _, dbCfg := range cfg.Databases {
		tools.RegisterInspectTool(srv, dbCfg, manager)
		tools.RegisterReadTool(srv, dbCfg, engine)
		tools.RegisterTaskTool(srv, dbCfg, engine)
	}
	resources.RegisterAll(srv, cfg, manager, engine)

	// Create piped IO.
	serverReader, clientWriter := io.Pipe()
	clientReader, serverWriter := io.Pipe()

	ctx, cancel := context.WithCancel(context.Background())
	errCh := make(chan error, 1)
	go func() {
		errCh <- srv.ServeIO(ctx, serverReader, serverWriter)
	}()

	t.Cleanup(func() {
		cancel()
		clientWriter.Close()
		clientReader.Close()
		<-errCh
	})

	tr := transport.NewIO(clientReader, clientWriter, nil)
	if err := tr.Start(ctx); err != nil {
		t.Fatalf("failed to start transport: %v", err)
	}
	t.Cleanup(func() { tr.Close() })

	c := client.NewClient(tr)
	return c, manager
}

// initClient performs the MCP initialize handshake.
func initClient(t *testing.T, c *client.Client) {
	t.Helper()
	var req gomcp.InitializeRequest
	req.Params.ProtocolVersion = gomcp.LATEST_PROTOCOL_VERSION
	req.Params.ClientInfo = gomcp.Implementation{Name: "integration-test", Version: "1.0.0"}

	_, err := c.Initialize(context.Background(), req)
	if err != nil {
		t.Fatalf("Initialize: %v", err)
	}
}

func TestMCP_EndToEnd(t *testing.T) {
	t.Parallel()

	// Use SQLite so no Docker needed for MCP tests.
	dir := t.TempDir()
	dsn := filepath.Join(dir, "mcp_test.db")

	cfg := &config.Config{
		Version: "1.0",
		Defaults: config.DefaultsConfig{
			MaxRows:     1000,
			ReadTimeout: "30s",
		},
		Databases: []config.DatabaseConfig{
			{
				ID:                "test_db",
				Type:              "sqlite",
				DSN:               dsn,
				AllowedOperations: []string{"SELECT", "INSERT"},
				MaxRows:           1000,
				ReadTimeout:       "30s",
			},
		},
	}

	c, manager := startMCPServer(t, cfg)

	// Seed the database.
	mdb, _ := manager.Get("test_db")
	seedDatabase(t, mdb.DB, "sqlite")

	// 1. Initialize.
	initClient(t, c)

	ctx := context.Background()

	// 2. List tools — should contain inspect_test_db and read_test_db.
	toolsResult, err := c.ListTools(ctx, gomcp.ListToolsRequest{})
	if err != nil {
		t.Fatalf("ListTools: %v", err)
	}

	toolNames := make(map[string]bool)
	for _, tool := range toolsResult.Tools {
		toolNames[tool.Name] = true
	}
	if !toolNames["inspect_test_db"] {
		t.Error("expected inspect_test_db tool to be registered")
	}
	if !toolNames["read_test_db"] {
		t.Error("expected read_test_db tool to be registered")
	}
	if !toolNames["task_test_db"] {
		t.Error("expected task_test_db tool to be registered (INSERT is allowed)")
	}

	// 3. Call inspect_test_db — should return schema with users and transactions tables.
	inspectReq := gomcp.CallToolRequest{}
	inspectReq.Params.Name = "inspect_test_db"
	inspectReq.Params.Arguments = map[string]any{}

	inspectResult, err := c.CallTool(ctx, inspectReq)
	if err != nil {
		t.Fatalf("CallTool(inspect): %v", err)
	}
	if len(inspectResult.Content) == 0 {
		t.Fatal("inspect result has no content")
	}

	tc, ok := gomcp.AsTextContent(inspectResult.Content[0])
	if !ok {
		t.Fatal("expected TextContent from inspect")
	}
	if !strings.Contains(tc.Text, "users") {
		t.Error("inspect response should contain 'users' table")
	}
	if !strings.Contains(tc.Text, "transactions") {
		t.Error("inspect response should contain 'transactions' table")
	}

	// 4. Call read_test_db — SELECT query.
	readReq := gomcp.CallToolRequest{}
	readReq.Params.Name = "read_test_db"
	readReq.Params.Arguments = map[string]any{
		"sql": "SELECT name, email FROM users ORDER BY id",
	}

	readResult, err := c.CallTool(ctx, readReq)
	if err != nil {
		t.Fatalf("CallTool(read): %v", err)
	}
	if len(readResult.Content) == 0 {
		t.Fatal("read result has no content")
	}

	readTC, ok := gomcp.AsTextContent(readResult.Content[0])
	if !ok {
		t.Fatal("expected TextContent from read")
	}

	// Parse the JSON response.
	var readResponse map[string]any
	if err := json.Unmarshal([]byte(readTC.Text), &readResponse); err != nil {
		t.Fatalf("failed to parse read response: %v", err)
	}
	if readResponse["success"] != true {
		t.Error("read response should have success=true")
	}
	rowCount, ok := readResponse["row_count"].(float64) // JSON numbers are float64
	if !ok || rowCount != 3 {
		t.Errorf("row_count = %v, want 3", readResponse["row_count"])
	}

	// 5. Call task_test_db — INSERT query.
	taskReq := gomcp.CallToolRequest{}
	taskReq.Params.Name = "task_test_db"
	taskReq.Params.Arguments = map[string]any{
		"sql": "INSERT INTO users (name, email, active) VALUES ('Zara', 'zara@test.com', 1)",
	}

	taskResult, err := c.CallTool(ctx, taskReq)
	if err != nil {
		t.Fatalf("CallTool(task): %v", err)
	}
	if len(taskResult.Content) == 0 {
		t.Fatal("task result has no content")
	}

	taskTC, ok := gomcp.AsTextContent(taskResult.Content[0])
	if !ok {
		t.Fatal("expected TextContent from task")
	}

	var taskResponse map[string]any
	if err := json.Unmarshal([]byte(taskTC.Text), &taskResponse); err != nil {
		t.Fatalf("failed to parse task response: %v", err)
	}
	if taskResponse["success"] != true {
		t.Error("task response should have success=true")
	}
	if affected, ok := taskResponse["rows_affected"].(float64); !ok || affected != 1 {
		t.Errorf("rows_affected = %v, want 1", taskResponse["rows_affected"])
	}

	// 6. Verify the insert by reading again.
	readReq2 := gomcp.CallToolRequest{}
	readReq2.Params.Name = "read_test_db"
	readReq2.Params.Arguments = map[string]any{
		"sql": "SELECT * FROM users ORDER BY id",
	}

	readResult2, err := c.CallTool(ctx, readReq2)
	if err != nil {
		t.Fatalf("CallTool(read after insert): %v", err)
	}

	readTC2, ok := gomcp.AsTextContent(readResult2.Content[0])
	if !ok {
		t.Fatal("expected TextContent")
	}

	var readResponse2 map[string]any
	if err := json.Unmarshal([]byte(readTC2.Text), &readResponse2); err != nil {
		t.Fatalf("failed to parse response: %v", err)
	}
	if rc, ok := readResponse2["row_count"].(float64); !ok || rc != 4 {
		t.Errorf("row_count after insert = %v, want 4", readResponse2["row_count"])
	}

	// 7. Test enforcement — DELETE should fail (not in allowed_operations).
	deleteReq := gomcp.CallToolRequest{}
	deleteReq.Params.Name = "read_test_db"
	deleteReq.Params.Arguments = map[string]any{
		"sql": "DELETE FROM users WHERE id = 1",
	}

	deleteResult, err := c.CallTool(ctx, deleteReq)
	if err != nil {
		t.Fatalf("CallTool(delete): %v", err)
	}

	// The tool should return an error result (isError=true), not a Go error.
	if !deleteResult.IsError {
		t.Error("expected isError=true for blocked DELETE via read tool")
	}
}

func TestMCP_ReadOnlyDatabase(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	dsn := filepath.Join(dir, "readonly_test.db")

	cfg := &config.Config{
		Version: "1.0",
		Defaults: config.DefaultsConfig{
			MaxRows:     1000,
			ReadTimeout: "30s",
		},
		Databases: []config.DatabaseConfig{
			{
				ID:                "readonly_db",
				Type:              "sqlite",
				DSN:               dsn,
				AllowedOperations: []string{"SELECT"},
				MaxRows:           1000,
				ReadTimeout:       "30s",
			},
		},
	}

	c, manager := startMCPServer(t, cfg)

	mdb, _ := manager.Get("readonly_db")
	seedDatabase(t, mdb.DB, "sqlite")

	initClient(t, c)

	ctx := context.Background()

	// List tools — task_readonly_db should NOT be registered (read-only).
	toolsResult, err := c.ListTools(ctx, gomcp.ListToolsRequest{})
	if err != nil {
		t.Fatalf("ListTools: %v", err)
	}

	for _, tool := range toolsResult.Tools {
		if tool.Name == "task_readonly_db" {
			t.Error("task_readonly_db should NOT be registered for read-only database")
		}
	}

	// read_readonly_db should exist.
	found := false
	for _, tool := range toolsResult.Tools {
		if tool.Name == "read_readonly_db" {
			found = true
			break
		}
	}
	if !found {
		t.Error("read_readonly_db should be registered")
	}
}

func TestMCP_WithMasking(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	dsn := filepath.Join(dir, "masked_test.db")

	cfg := &config.Config{
		Version: "1.0",
		Defaults: config.DefaultsConfig{
			MaxRows:     1000,
			ReadTimeout: "30s",
		},
		Databases: []config.DatabaseConfig{
			{
				ID:                "masked_db",
				Type:              "sqlite",
				DSN:               dsn,
				AllowedOperations: []string{"SELECT"},
				MaxRows:           1000,
				ReadTimeout:       "30s",
				Masking: config.MaskingConfig{
					Salt: "integration-test-salt",
					Rules: []config.MaskingRule{
						{Table: "users", Column: "email", Action: "redact"},
					},
				},
			},
		},
	}

	c, manager := startMCPServer(t, cfg)

	mdb, _ := manager.Get("masked_db")
	seedDatabase(t, mdb.DB, "sqlite")

	initClient(t, c)

	ctx := context.Background()

	readReq := gomcp.CallToolRequest{}
	readReq.Params.Name = "read_masked_db"
	readReq.Params.Arguments = map[string]any{
		"sql": "SELECT name, email FROM users ORDER BY id",
	}

	readResult, err := c.CallTool(ctx, readReq)
	if err != nil {
		t.Fatalf("CallTool(read): %v", err)
	}

	tc, ok := gomcp.AsTextContent(readResult.Content[0])
	if !ok {
		t.Fatal("expected TextContent")
	}

	var response map[string]any
	if err := json.Unmarshal([]byte(tc.Text), &response); err != nil {
		t.Fatalf("parse response: %v", err)
	}

	rows, ok := response["rows"].([]any)
	if !ok {
		t.Fatal("expected rows array in response")
	}

	for i, row := range rows {
		rowMap, ok := row.(map[string]any)
		if !ok {
			t.Fatalf("row[%d] is not a map", i)
		}
		if rowMap["email"] != "[REDACTED]" {
			t.Errorf("row[%d] email = %v, want [REDACTED]", i, rowMap["email"])
		}
	}
}
