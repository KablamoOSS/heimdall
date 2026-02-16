package tools

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"testing"

	gomcp "github.com/mark3labs/mcp-go/mcp"

	"github.com/kablamo/heimdall/internal/config"
	"github.com/kablamo/heimdall/internal/database"
	heimdallmcp "github.com/kablamo/heimdall/internal/mcp"

	// Import SQLite driver.
	_ "modernc.org/sqlite"
)

// newTestDB creates an in-memory SQLite database with a Manager for testing.
// It fills in default values on the provided config and returns the modified config.
func newTestDB(t *testing.T, dbCfg *config.DatabaseConfig) (*database.Manager, func()) {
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
		Databases: []config.DatabaseConfig{*dbCfg},
	}

	mgr, err := database.NewManager(cfg)
	if err != nil {
		t.Fatalf("NewManager() error: %v", err)
	}

	cleanup := func() {
		mgr.Close()
	}

	return mgr, cleanup
}

// execSQL runs SQL statements directly on the managed DB for test setup.
func execSQL(t *testing.T, mgr *database.Manager, dbID string, statements ...string) {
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

// callInspect invokes the inspect handler directly for testing.
func callInspect(t *testing.T, dbConfig config.DatabaseConfig, mgr *database.Manager, filter string) string {
	t.Helper()

	handler := createInspectHandler(dbConfig, mgr)

	req := gomcp.CallToolRequest{}
	req.Params.Name = fmt.Sprintf("inspect_%s", dbConfig.ID)
	if filter != "" {
		req.Params.Arguments = map[string]any{"table_name_filter": filter}
	}

	result, err := handler(context.Background(), req)
	if err != nil {
		t.Fatalf("inspect handler error: %v", err)
	}

	if len(result.Content) == 0 {
		t.Fatal("expected content in inspect result")
	}

	tc, ok := gomcp.AsTextContent(result.Content[0])
	if !ok {
		t.Fatal("expected TextContent in inspect result")
	}
	return tc.Text
}

func TestInspect_SmallDatabase_ReturnsDetailedSchema(t *testing.T) {
	dbCfg := config.DatabaseConfig{
		AllowedOperations: []string{"SELECT"},
	}
	mgr, cleanup := newTestDB(t, &dbCfg)
	defer cleanup()

	execSQL(t, mgr, "test_db",
		"CREATE TABLE users (id INTEGER NOT NULL, name TEXT, email TEXT)",
		"CREATE TABLE orders (id INTEGER NOT NULL, user_id INTEGER, total REAL)",
		"CREATE TABLE products (id INTEGER NOT NULL, name TEXT NOT NULL, price REAL)",
	)

	text := callInspect(t, dbCfg, mgr, "")

	var resp DetailedResponse
	if err := json.Unmarshal([]byte(text), &resp); err != nil {
		t.Fatalf("failed to parse response: %v", err)
	}

	if resp.Database != "test_db" {
		t.Errorf("Database = %q, want %q", resp.Database, "test_db")
	}
	if len(resp.Tables) != 3 {
		t.Fatalf("len(Tables) = %d, want 3", len(resp.Tables))
	}

	// Verify table names are present.
	tableNames := make(map[string]bool)
	for _, tbl := range resp.Tables {
		tableNames[tbl.Name] = true
	}
	for _, expected := range []string{"users", "orders", "products"} {
		if !tableNames[expected] {
			t.Errorf("expected table %q in response", expected)
		}
	}

	// Verify columns for users table.
	for _, tbl := range resp.Tables {
		if tbl.Name == "users" {
			if len(tbl.Columns) != 3 {
				t.Errorf("users table has %d columns, want 3", len(tbl.Columns))
			}
			// Check first column.
			if tbl.Columns[0].Name != "id" {
				t.Errorf("first column = %q, want %q", tbl.Columns[0].Name, "id")
			}
			if tbl.Columns[0].Nullable {
				t.Error("id column should not be nullable")
			}
			// name should be nullable.
			if tbl.Columns[1].Name != "name" {
				t.Errorf("second column = %q, want %q", tbl.Columns[1].Name, "name")
			}
			if !tbl.Columns[1].Nullable {
				t.Error("name column should be nullable")
			}
		}
	}
}

func TestInspect_LargeDatabase_ReturnsSummary(t *testing.T) {
	dbCfg := config.DatabaseConfig{
		AllowedOperations: []string{"SELECT"},
	}
	mgr, cleanup := newTestDB(t, &dbCfg)
	defer cleanup()

	// Create 60 tables (above the 50 threshold).
	for i := 0; i < 60; i++ {
		execSQL(t, mgr, "test_db",
			fmt.Sprintf("CREATE TABLE table_%03d (id INTEGER, val TEXT)", i),
		)
	}

	text := callInspect(t, dbCfg, mgr, "")

	var resp SummaryResponse
	if err := json.Unmarshal([]byte(text), &resp); err != nil {
		t.Fatalf("failed to parse summary response: %v", err)
	}

	if resp.Database != "test_db" {
		t.Errorf("Database = %q, want %q", resp.Database, "test_db")
	}
	if resp.TableCount != 60 {
		t.Errorf("TableCount = %d, want 60", resp.TableCount)
	}
	if len(resp.Tables) != 60 {
		t.Errorf("len(Tables) = %d, want 60", len(resp.Tables))
	}
	if resp.Message == "" {
		t.Error("Message should not be empty")
	}
}

func TestInspect_LargeDatabase_WithFilter_ReturnsDetails(t *testing.T) {
	dbCfg := config.DatabaseConfig{
		AllowedOperations: []string{"SELECT"},
	}
	mgr, cleanup := newTestDB(t, &dbCfg)
	defer cleanup()

	// Create 60 tables.
	for i := 0; i < 60; i++ {
		execSQL(t, mgr, "test_db",
			fmt.Sprintf("CREATE TABLE table_%03d (id INTEGER, val TEXT)", i),
		)
	}

	// Filter should return detailed schema for matching tables.
	text := callInspect(t, dbCfg, mgr, "table_00*")

	var resp DetailedResponse
	if err := json.Unmarshal([]byte(text), &resp); err != nil {
		t.Fatalf("failed to parse detailed response: %v", err)
	}

	// Should match table_000 through table_009.
	if len(resp.Tables) != 10 {
		t.Errorf("len(Tables) = %d, want 10", len(resp.Tables))
	}

	// Verify all returned tables have columns.
	for _, tbl := range resp.Tables {
		if len(tbl.Columns) == 0 {
			t.Errorf("table %q has no columns", tbl.Name)
		}
	}
}

func TestInspect_AllowList_HidesUnlistedTables(t *testing.T) {
	dbCfg := config.DatabaseConfig{
		AllowedOperations: []string{"SELECT"},
		AllowList:         []string{"users", "orders"},
	}
	mgr, cleanup := newTestDB(t, &dbCfg)
	defer cleanup()

	execSQL(t, mgr, "test_db",
		"CREATE TABLE users (id INTEGER, name TEXT)",
		"CREATE TABLE orders (id INTEGER, total REAL)",
		"CREATE TABLE secrets (id INTEGER, data TEXT)",
		"CREATE TABLE admin_logs (id INTEGER, action TEXT)",
		"CREATE TABLE internal_config (id INTEGER, val TEXT)",
	)

	text := callInspect(t, dbCfg, mgr, "")

	var resp DetailedResponse
	if err := json.Unmarshal([]byte(text), &resp); err != nil {
		t.Fatalf("failed to parse response: %v", err)
	}

	if len(resp.Tables) != 2 {
		t.Fatalf("len(Tables) = %d, want 2", len(resp.Tables))
	}

	tableNames := make(map[string]bool)
	for _, tbl := range resp.Tables {
		tableNames[tbl.Name] = true
	}
	if !tableNames["users"] {
		t.Error("expected 'users' table")
	}
	if !tableNames["orders"] {
		t.Error("expected 'orders' table")
	}
	if tableNames["secrets"] {
		t.Error("'secrets' should be hidden by allow list")
	}
}

func TestInspect_MaskingAnnotation(t *testing.T) {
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
	mgr, cleanup := newTestDB(t, &dbCfg)
	defer cleanup()

	execSQL(t, mgr, "test_db",
		"CREATE TABLE users (id INTEGER, name TEXT, email TEXT, ssn TEXT)",
	)

	text := callInspect(t, dbCfg, mgr, "")

	var resp DetailedResponse
	if err := json.Unmarshal([]byte(text), &resp); err != nil {
		t.Fatalf("failed to parse response: %v", err)
	}

	if len(resp.Tables) != 1 {
		t.Fatalf("len(Tables) = %d, want 1", len(resp.Tables))
	}

	tbl := resp.Tables[0]
	for _, col := range tbl.Columns {
		switch col.Name {
		case "email":
			if col.Masked != "hash" {
				t.Errorf("email column Masked = %q, want %q", col.Masked, "hash")
			}
		case "ssn":
			if col.Masked != "redact" {
				t.Errorf("ssn column Masked = %q, want %q", col.Masked, "redact")
			}
		case "id", "name":
			if col.Masked != "" {
				t.Errorf("%s column Masked = %q, want empty", col.Name, col.Masked)
			}
		}
	}
}

func TestInspect_ExactFilter(t *testing.T) {
	dbCfg := config.DatabaseConfig{
		AllowedOperations: []string{"SELECT"},
	}
	mgr, cleanup := newTestDB(t, &dbCfg)
	defer cleanup()

	execSQL(t, mgr, "test_db",
		"CREATE TABLE users (id INTEGER, name TEXT)",
		"CREATE TABLE orders (id INTEGER, total REAL)",
	)

	text := callInspect(t, dbCfg, mgr, "users")

	var resp DetailedResponse
	if err := json.Unmarshal([]byte(text), &resp); err != nil {
		t.Fatalf("failed to parse response: %v", err)
	}

	if len(resp.Tables) != 1 {
		t.Fatalf("len(Tables) = %d, want 1", len(resp.Tables))
	}
	if resp.Tables[0].Name != "users" {
		t.Errorf("Table name = %q, want %q", resp.Tables[0].Name, "users")
	}
}

func TestInspect_FilterNoMatch(t *testing.T) {
	dbCfg := config.DatabaseConfig{
		AllowedOperations: []string{"SELECT"},
	}
	mgr, cleanup := newTestDB(t, &dbCfg)
	defer cleanup()

	execSQL(t, mgr, "test_db",
		"CREATE TABLE users (id INTEGER)",
	)

	text := callInspect(t, dbCfg, mgr, "nonexistent")

	var resp DetailedResponse
	if err := json.Unmarshal([]byte(text), &resp); err != nil {
		t.Fatalf("failed to parse response: %v", err)
	}

	if len(resp.Tables) != 0 {
		t.Errorf("len(Tables) = %d, want 0", len(resp.Tables))
	}
}

func TestInspect_ToolRegistration(t *testing.T) {
	dbCfg := config.DatabaseConfig{
		ID:                "finance_db",
		Type:              "sqlite",
		DSN:               ":memory:",
		AllowedOperations: []string{"SELECT"},
		MaxRows:           1000,
		ReadTimeout:       "30s",
	}

	cfg := &config.Config{
		Databases: []config.DatabaseConfig{dbCfg},
	}

	mgr, err := database.NewManager(cfg)
	if err != nil {
		t.Fatalf("NewManager() error: %v", err)
	}
	defer mgr.Close()

	srv := heimdallmcp.NewServer("test", "1.0.0", nil)
	RegisterInspectTool(srv, dbCfg, mgr)

	// Verify the tool is registered.
	tools := srv.MCPServer().ListTools()
	if _, ok := tools["inspect_finance_db"]; !ok {
		t.Fatal("tool 'inspect_finance_db' not found in registered tools")
	}
}

func TestInspect_EmptyDatabase(t *testing.T) {
	dbCfg := config.DatabaseConfig{
		AllowedOperations: []string{"SELECT"},
	}
	mgr, cleanup := newTestDB(t, &dbCfg)
	defer cleanup()

	text := callInspect(t, dbCfg, mgr, "")

	var resp DetailedResponse
	if err := json.Unmarshal([]byte(text), &resp); err != nil {
		t.Fatalf("failed to parse response: %v", err)
	}

	if len(resp.Tables) != 0 {
		t.Errorf("len(Tables) = %d, want 0 for empty database", len(resp.Tables))
	}
}

func TestInspect_SubstringFilter(t *testing.T) {
	dbCfg := config.DatabaseConfig{
		AllowedOperations: []string{"SELECT"},
	}
	mgr, cleanup := newTestDB(t, &dbCfg)
	defer cleanup()

	execSQL(t, mgr, "test_db",
		"CREATE TABLE user_accounts (id INTEGER)",
		"CREATE TABLE account_log (id INTEGER)",
		"CREATE TABLE orders (id INTEGER)",
	)

	// *account* should match both tables with "account" in the name.
	text := callInspect(t, dbCfg, mgr, "*account*")

	var resp DetailedResponse
	if err := json.Unmarshal([]byte(text), &resp); err != nil {
		t.Fatalf("failed to parse response: %v", err)
	}

	if len(resp.Tables) != 2 {
		t.Errorf("len(Tables) = %d, want 2", len(resp.Tables))
	}
}

func TestInspect_CaseInsensitiveFilter(t *testing.T) {
	dbCfg := config.DatabaseConfig{
		AllowedOperations: []string{"SELECT"},
	}
	mgr, cleanup := newTestDB(t, &dbCfg)
	defer cleanup()

	execSQL(t, mgr, "test_db",
		"CREATE TABLE Users (id INTEGER)",
	)

	text := callInspect(t, dbCfg, mgr, "USERS")

	var resp DetailedResponse
	if err := json.Unmarshal([]byte(text), &resp); err != nil {
		t.Fatalf("failed to parse response: %v", err)
	}

	if len(resp.Tables) != 1 {
		t.Errorf("len(Tables) = %d, want 1", len(resp.Tables))
	}
}

func TestInspect_AllowListCaseInsensitive(t *testing.T) {
	dbCfg := config.DatabaseConfig{
		AllowedOperations: []string{"SELECT"},
		AllowList:         []string{"Users", "ORDERS"},
	}
	mgr, cleanup := newTestDB(t, &dbCfg)
	defer cleanup()

	execSQL(t, mgr, "test_db",
		"CREATE TABLE users (id INTEGER)",
		"CREATE TABLE orders (id INTEGER)",
		"CREATE TABLE secrets (id INTEGER)",
	)

	text := callInspect(t, dbCfg, mgr, "")

	var resp DetailedResponse
	if err := json.Unmarshal([]byte(text), &resp); err != nil {
		t.Fatalf("failed to parse response: %v", err)
	}

	if len(resp.Tables) != 2 {
		t.Fatalf("len(Tables) = %d, want 2", len(resp.Tables))
	}
}

func TestMatchTables(t *testing.T) {
	tables := []string{"accounts", "transactions", "transfers", "audit_log", "user_accounts"}

	tests := []struct {
		filter string
		want   int
	}{
		{"accounts", 1},
		{"trans*", 2},
		{"*log", 1},
		{"*account*", 2},
		{"nonexistent", 0},
		{"*", 5},
	}

	for _, tt := range tests {
		t.Run(tt.filter, func(t *testing.T) {
			got := matchTables(tables, tt.filter)
			if len(got) != tt.want {
				t.Errorf("matchTables(filter=%q) returned %d tables, want %d: %v", tt.filter, len(got), tt.want, got)
			}
		})
	}
}

func TestFilterByAllowList(t *testing.T) {
	tables := []string{"users", "orders", "secrets", "admin"}

	t.Run("empty allow list returns all", func(t *testing.T) {
		got := filterByAllowList(tables, nil)
		if len(got) != 4 {
			t.Errorf("got %d tables, want 4", len(got))
		}
	})

	t.Run("allow list filters correctly", func(t *testing.T) {
		got := filterByAllowList(tables, []string{"users", "orders"})
		if len(got) != 2 {
			t.Errorf("got %d tables, want 2", len(got))
		}
	})

	t.Run("case insensitive matching", func(t *testing.T) {
		got := filterByAllowList(tables, []string{"USERS", "Orders"})
		if len(got) != 2 {
			t.Errorf("got %d tables, want 2", len(got))
		}
	})
}

func TestListTables_SQLite(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatalf("failed to open SQLite: %v", err)
	}
	defer db.Close()

	db.Exec("CREATE TABLE alpha (id INTEGER)")
	db.Exec("CREATE TABLE beta (id INTEGER)")
	db.Exec("CREATE TABLE gamma (id INTEGER)")

	tables, err := listTables(context.Background(), db, "sqlite")
	if err != nil {
		t.Fatalf("listTables() error: %v", err)
	}

	if len(tables) != 3 {
		t.Fatalf("len(tables) = %d, want 3", len(tables))
	}

	// Should be sorted alphabetically.
	if tables[0] != "alpha" || tables[1] != "beta" || tables[2] != "gamma" {
		t.Errorf("tables = %v, want [alpha, beta, gamma]", tables)
	}
}

func TestListColumns_SQLite(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatalf("failed to open SQLite: %v", err)
	}
	defer db.Close()

	db.Exec("CREATE TABLE test (id INTEGER NOT NULL, name TEXT, score REAL NOT NULL)")

	columns, err := listColumnsSQLite(context.Background(), db, "test")
	if err != nil {
		t.Fatalf("listColumnsSQLite() error: %v", err)
	}

	if len(columns) != 3 {
		t.Fatalf("len(columns) = %d, want 3", len(columns))
	}

	// Check id column.
	if columns[0].Name != "id" {
		t.Errorf("columns[0].Name = %q, want %q", columns[0].Name, "id")
	}
	if columns[0].Type != "integer" {
		t.Errorf("columns[0].Type = %q, want %q", columns[0].Type, "integer")
	}
	if columns[0].Nullable {
		t.Error("id should not be nullable")
	}

	// Check name column (nullable since no NOT NULL).
	if !columns[1].Nullable {
		t.Error("name should be nullable")
	}

	// Check score column.
	if columns[2].Nullable {
		t.Error("score should not be nullable")
	}
}

func TestInspect_MaskingAnnotation_CaseInsensitive(t *testing.T) {
	dbCfg := config.DatabaseConfig{
		AllowedOperations: []string{"SELECT"},
		Masking: config.MaskingConfig{
			Salt: "test-salt",
			Rules: []config.MaskingRule{
				{Table: "Users", Column: "Email", Action: "hash"},
			},
		},
	}
	mgr, cleanup := newTestDB(t, &dbCfg)
	defer cleanup()

	execSQL(t, mgr, "test_db",
		"CREATE TABLE users (id INTEGER, email TEXT)",
	)

	text := callInspect(t, dbCfg, mgr, "")

	var resp DetailedResponse
	if err := json.Unmarshal([]byte(text), &resp); err != nil {
		t.Fatalf("failed to parse response: %v", err)
	}

	found := false
	for _, col := range resp.Tables[0].Columns {
		if col.Name == "email" {
			found = true
			if col.Masked != "hash" {
				t.Errorf("email Masked = %q, want %q", col.Masked, "hash")
			}
		}
	}
	if !found {
		t.Error("email column not found in response")
	}
}

func TestInspect_ThresholdBoundary(t *testing.T) {
	// Exactly 50 tables should return detailed (threshold is >50).
	dbCfg := config.DatabaseConfig{
		AllowedOperations: []string{"SELECT"},
	}
	mgr, cleanup := newTestDB(t, &dbCfg)
	defer cleanup()

	for i := 0; i < 50; i++ {
		execSQL(t, mgr, "test_db",
			fmt.Sprintf("CREATE TABLE table_%03d (id INTEGER)", i),
		)
	}

	text := callInspect(t, dbCfg, mgr, "")

	var resp DetailedResponse
	if err := json.Unmarshal([]byte(text), &resp); err != nil {
		t.Fatalf("50 tables should return detailed response, got parse error: %v", err)
	}

	if len(resp.Tables) != 50 {
		t.Errorf("len(Tables) = %d, want 50", len(resp.Tables))
	}
}

func TestInspect_ThresholdBoundaryExceeded(t *testing.T) {
	// 51 tables should return summary.
	dbCfg := config.DatabaseConfig{
		AllowedOperations: []string{"SELECT"},
	}
	mgr, cleanup := newTestDB(t, &dbCfg)
	defer cleanup()

	for i := 0; i < 51; i++ {
		execSQL(t, mgr, "test_db",
			fmt.Sprintf("CREATE TABLE table_%03d (id INTEGER)", i),
		)
	}

	text := callInspect(t, dbCfg, mgr, "")

	var resp SummaryResponse
	if err := json.Unmarshal([]byte(text), &resp); err != nil {
		t.Fatalf("51 tables should return summary response, got parse error: %v", err)
	}

	if resp.TableCount != 51 {
		t.Errorf("TableCount = %d, want 51", resp.TableCount)
	}
}
