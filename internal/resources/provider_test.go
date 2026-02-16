package resources

import (
	"context"
	"encoding/json"
	"testing"

	gomcp "github.com/mark3labs/mcp-go/mcp"

	"github.com/kablamo/heimdall/internal/config"
	"github.com/kablamo/heimdall/internal/database"
	"github.com/kablamo/heimdall/internal/execution"
	"github.com/kablamo/heimdall/internal/masking"
	heimdallmcp "github.com/kablamo/heimdall/internal/mcp"
	"github.com/kablamo/heimdall/internal/safeguard"
	"github.com/kablamo/heimdall/internal/tools"

	_ "modernc.org/sqlite"
)

// newTestSetup creates a SQLite in-memory database with a Manager and Engine for testing.
func newTestSetup(t *testing.T, dbCfg *config.DatabaseConfig) (*database.Manager, *execution.Engine, func()) {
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
	if len(dbCfg.AllowedOperations) == 0 {
		dbCfg.AllowedOperations = []string{"SELECT"}
	}

	cfg := &config.Config{
		Databases: []config.DatabaseConfig{*dbCfg},
	}

	mgr, err := database.NewManager(cfg)
	if err != nil {
		t.Fatalf("NewManager() error: %v", err)
	}

	analyzer := safeguard.NewAnalyzer()
	enforcer := safeguard.NewEnforcer(analyzer)
	limiter := safeguard.NewLimiter(analyzer)

	var msk *masking.Masker
	if dbCfg.Masking.Salt != "" {
		msk = masking.NewMasker(dbCfg.Masking.Salt)
	}

	engine := execution.NewEngine(mgr, enforcer, limiter, msk)

	return mgr, engine, func() { mgr.Close() }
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

func TestSchemaResource_ReturnsValidJSON(t *testing.T) {
	dbCfg := config.DatabaseConfig{}
	mgr, _, cleanup := newTestSetup(t, &dbCfg)
	defer cleanup()

	execSQL(t, mgr, "test_db",
		"CREATE TABLE users (id INTEGER NOT NULL, name TEXT, email TEXT)",
		"CREATE TABLE orders (id INTEGER NOT NULL, total REAL)",
	)

	handler := createSchemaHandler(dbCfg, mgr)
	req := gomcp.ReadResourceRequest{}

	contents, err := handler(context.Background(), req)
	if err != nil {
		t.Fatalf("schema handler error: %v", err)
	}

	if len(contents) != 1 {
		t.Fatalf("expected 1 content, got %d", len(contents))
	}

	tc, ok := contents[0].(gomcp.TextResourceContents)
	if !ok {
		t.Fatal("expected TextResourceContents")
	}

	if tc.MIMEType != "application/json" {
		t.Errorf("MIMEType = %q, want %q", tc.MIMEType, "application/json")
	}
	if tc.URI != "test_db://schema" {
		t.Errorf("URI = %q, want %q", tc.URI, "test_db://schema")
	}

	var schema tools.DetailedResponse
	if err := json.Unmarshal([]byte(tc.Text), &schema); err != nil {
		t.Fatalf("failed to parse schema JSON: %v", err)
	}

	if schema.Database != "test_db" {
		t.Errorf("Database = %q, want %q", schema.Database, "test_db")
	}
	if len(schema.Tables) != 2 {
		t.Fatalf("len(Tables) = %d, want 2", len(schema.Tables))
	}

	tableNames := make(map[string]bool)
	for _, tbl := range schema.Tables {
		tableNames[tbl.Name] = true
	}
	if !tableNames["users"] {
		t.Error("expected 'users' table in schema")
	}
	if !tableNames["orders"] {
		t.Error("expected 'orders' table in schema")
	}
}

func TestSchemaResource_RespectsAllowList(t *testing.T) {
	dbCfg := config.DatabaseConfig{
		AllowList: []string{"users"},
	}
	mgr, _, cleanup := newTestSetup(t, &dbCfg)
	defer cleanup()

	execSQL(t, mgr, "test_db",
		"CREATE TABLE users (id INTEGER, name TEXT)",
		"CREATE TABLE secrets (id INTEGER, data TEXT)",
	)

	handler := createSchemaHandler(dbCfg, mgr)
	contents, err := handler(context.Background(), gomcp.ReadResourceRequest{})
	if err != nil {
		t.Fatalf("schema handler error: %v", err)
	}

	tc := contents[0].(gomcp.TextResourceContents)
	var schema tools.DetailedResponse
	if err := json.Unmarshal([]byte(tc.Text), &schema); err != nil {
		t.Fatalf("failed to parse schema JSON: %v", err)
	}

	if len(schema.Tables) != 1 {
		t.Fatalf("len(Tables) = %d, want 1", len(schema.Tables))
	}
	if schema.Tables[0].Name != "users" {
		t.Errorf("expected 'users' table, got %q", schema.Tables[0].Name)
	}
}

func TestSchemaResource_IncludesMaskingAnnotations(t *testing.T) {
	dbCfg := config.DatabaseConfig{
		Masking: config.MaskingConfig{
			Salt: "test-salt",
			Rules: []config.MaskingRule{
				{Table: "users", Column: "email", Action: "hash"},
			},
		},
	}
	mgr, _, cleanup := newTestSetup(t, &dbCfg)
	defer cleanup()

	execSQL(t, mgr, "test_db",
		"CREATE TABLE users (id INTEGER, email TEXT)",
	)

	handler := createSchemaHandler(dbCfg, mgr)
	contents, err := handler(context.Background(), gomcp.ReadResourceRequest{})
	if err != nil {
		t.Fatalf("schema handler error: %v", err)
	}

	tc := contents[0].(gomcp.TextResourceContents)
	var schema tools.DetailedResponse
	if err := json.Unmarshal([]byte(tc.Text), &schema); err != nil {
		t.Fatalf("failed to parse schema JSON: %v", err)
	}

	for _, col := range schema.Tables[0].Columns {
		if col.Name == "email" && col.Masked != "hash" {
			t.Errorf("email column Masked = %q, want %q", col.Masked, "hash")
		}
	}
}

func TestQueryResource_ExecutesSQLAndReturnsResults(t *testing.T) {
	dbCfg := config.DatabaseConfig{}
	mgr, engine, cleanup := newTestSetup(t, &dbCfg)
	defer cleanup()

	execSQL(t, mgr, "test_db",
		"CREATE TABLE products (id INTEGER, name TEXT, price REAL)",
		"INSERT INTO products VALUES (1, 'Widget', 9.99)",
		"INSERT INTO products VALUES (2, 'Gadget', 19.99)",
	)

	resCfg := config.ResourceConfig{
		Name:        "product_list",
		Description: "All products",
		SQL:         "SELECT id, name, price FROM products ORDER BY id",
	}

	handler := createQueryHandler(dbCfg, resCfg, engine)
	contents, err := handler(context.Background(), gomcp.ReadResourceRequest{})
	if err != nil {
		t.Fatalf("query handler error: %v", err)
	}

	if len(contents) != 1 {
		t.Fatalf("expected 1 content, got %d", len(contents))
	}

	tc, ok := contents[0].(gomcp.TextResourceContents)
	if !ok {
		t.Fatal("expected TextResourceContents")
	}

	if tc.URI != "test_db://product_list" {
		t.Errorf("URI = %q, want %q", tc.URI, "test_db://product_list")
	}
	if tc.MIMEType != "application/json" {
		t.Errorf("MIMEType = %q, want %q", tc.MIMEType, "application/json")
	}

	var rows []map[string]any
	if err := json.Unmarshal([]byte(tc.Text), &rows); err != nil {
		t.Fatalf("failed to parse result JSON: %v", err)
	}

	if len(rows) != 2 {
		t.Fatalf("expected 2 rows, got %d", len(rows))
	}
	if rows[0]["name"] != "Widget" {
		t.Errorf("first row name = %v, want %q", rows[0]["name"], "Widget")
	}
}

func TestQueryResource_AppliesMasking(t *testing.T) {
	dbCfg := config.DatabaseConfig{
		Masking: config.MaskingConfig{
			Salt: "test-salt",
			Rules: []config.MaskingRule{
				{Table: "users", Column: "email", Action: "redact"},
			},
		},
	}
	mgr, engine, cleanup := newTestSetup(t, &dbCfg)
	defer cleanup()

	execSQL(t, mgr, "test_db",
		"CREATE TABLE users (id INTEGER, email TEXT)",
		"INSERT INTO users VALUES (1, 'alice@example.com')",
	)

	resCfg := config.ResourceConfig{
		Name: "user_emails",
		SQL:  "SELECT id, email FROM users",
	}

	handler := createQueryHandler(dbCfg, resCfg, engine)
	contents, err := handler(context.Background(), gomcp.ReadResourceRequest{})
	if err != nil {
		t.Fatalf("query handler error: %v", err)
	}

	tc := contents[0].(gomcp.TextResourceContents)
	var rows []map[string]any
	if err := json.Unmarshal([]byte(tc.Text), &rows); err != nil {
		t.Fatalf("failed to parse result JSON: %v", err)
	}

	if rows[0]["email"] != "[REDACTED]" {
		t.Errorf("email = %v, want %q", rows[0]["email"], "[REDACTED]")
	}
}

func TestQueryResource_RejectsNonSelectSQL(t *testing.T) {
	dbCfg := config.DatabaseConfig{}
	mgr, engine, cleanup := newTestSetup(t, &dbCfg)
	defer cleanup()

	execSQL(t, mgr, "test_db",
		"CREATE TABLE users (id INTEGER, name TEXT)",
	)

	resCfg := config.ResourceConfig{
		Name: "bad_resource",
		SQL:  "DELETE FROM users",
	}

	handler := createQueryHandler(dbCfg, resCfg, engine)
	_, err := handler(context.Background(), gomcp.ReadResourceRequest{})
	if err == nil {
		t.Fatal("expected error for non-SELECT SQL in resource")
	}
}

func TestSchemaResource_URIFormat(t *testing.T) {
	dbCfg := config.DatabaseConfig{
		ID: "finance_db",
	}
	mgr, _, cleanup := newTestSetup(t, &dbCfg)
	defer cleanup()

	handler := createSchemaHandler(dbCfg, mgr)
	contents, err := handler(context.Background(), gomcp.ReadResourceRequest{})
	if err != nil {
		t.Fatalf("schema handler error: %v", err)
	}

	tc := contents[0].(gomcp.TextResourceContents)
	if tc.URI != "finance_db://schema" {
		t.Errorf("URI = %q, want %q", tc.URI, "finance_db://schema")
	}
}

func TestQueryResource_URIFormat(t *testing.T) {
	dbCfg := config.DatabaseConfig{}
	mgr, engine, cleanup := newTestSetup(t, &dbCfg)
	defer cleanup()

	execSQL(t, mgr, "test_db",
		"CREATE TABLE t (id INTEGER)",
		"INSERT INTO t VALUES (1)",
	)

	resCfg := config.ResourceConfig{
		Name: "daily_summary",
		SQL:  "SELECT COUNT(*) as cnt FROM t",
	}

	handler := createQueryHandler(dbCfg, resCfg, engine)
	contents, err := handler(context.Background(), gomcp.ReadResourceRequest{})
	if err != nil {
		t.Fatalf("query handler error: %v", err)
	}

	tc := contents[0].(gomcp.TextResourceContents)
	if tc.URI != "test_db://daily_summary" {
		t.Errorf("URI = %q, want %q", tc.URI, "test_db://daily_summary")
	}
}

func TestRegisterSchemaResource_Registration(t *testing.T) {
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
	RegisterSchemaResource(srv, dbCfg, mgr)

	// The resource is registered - verify by checking the MCP server has it.
	// We can't directly list resources from the server, but we can verify
	// registration didn't panic and the function completed.
}

func TestRegisterAll_MultipleDatabases(t *testing.T) {
	db1 := config.DatabaseConfig{
		ID:                "db1",
		Type:              "sqlite",
		DSN:               ":memory:",
		AllowedOperations: []string{"SELECT"},
		MaxRows:           1000,
		ReadTimeout:       "30s",
	}
	db2 := config.DatabaseConfig{
		ID:                "db2",
		Type:              "sqlite",
		DSN:               ":memory:",
		AllowedOperations: []string{"SELECT"},
		MaxRows:           1000,
		ReadTimeout:       "30s",
		Resources: []config.ResourceConfig{
			{Name: "summary", Description: "Test summary", SQL: "SELECT 1"},
		},
	}

	cfg := &config.Config{
		Databases: []config.DatabaseConfig{db1, db2},
	}

	mgr, err := database.NewManager(cfg)
	if err != nil {
		t.Fatalf("NewManager() error: %v", err)
	}
	defer mgr.Close()

	analyzer := safeguard.NewAnalyzer()
	enforcer := safeguard.NewEnforcer(analyzer)
	limiter := safeguard.NewLimiter(analyzer)
	engine := execution.NewEngine(mgr, enforcer, limiter, nil)

	srv := heimdallmcp.NewServer("test", "1.0.0", nil)

	// Should register 2 schema resources + 1 query resource = 3 total.
	RegisterAll(srv, cfg, mgr, engine)
}

func TestSchemaResource_EmptyDatabase(t *testing.T) {
	dbCfg := config.DatabaseConfig{}
	mgr, _, cleanup := newTestSetup(t, &dbCfg)
	defer cleanup()

	handler := createSchemaHandler(dbCfg, mgr)
	contents, err := handler(context.Background(), gomcp.ReadResourceRequest{})
	if err != nil {
		t.Fatalf("schema handler error: %v", err)
	}

	tc := contents[0].(gomcp.TextResourceContents)
	var schema tools.DetailedResponse
	if err := json.Unmarshal([]byte(tc.Text), &schema); err != nil {
		t.Fatalf("failed to parse schema JSON: %v", err)
	}

	if len(schema.Tables) != 0 {
		t.Errorf("expected 0 tables for empty database, got %d", len(schema.Tables))
	}
}
