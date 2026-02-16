package config

import (
	"os"
	"strings"
	"testing"
	"time"
)

func TestLoadValidConfig(t *testing.T) {
	cfg, err := Load("../../testdata/valid_config.yaml")
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	if cfg.Version != "1.0" {
		t.Errorf("expected version 1.0, got %q", cfg.Version)
	}
	if cfg.Server.Port != 8080 {
		t.Errorf("expected port 8080, got %d", cfg.Server.Port)
	}
	if cfg.Server.LogLevel != "debug" {
		t.Errorf("expected log_level debug, got %q", cfg.Server.LogLevel)
	}
	if cfg.Defaults.ReadTimeout != "10s" {
		t.Errorf("expected defaults read_timeout 10s, got %q", cfg.Defaults.ReadTimeout)
	}
	if cfg.Defaults.MaxRows != 500 {
		t.Errorf("expected defaults max_rows 500, got %d", cfg.Defaults.MaxRows)
	}
	if len(cfg.Databases) != 2 {
		t.Fatalf("expected 2 databases, got %d", len(cfg.Databases))
	}

	finance := cfg.Databases[0]
	if finance.ID != "finance_db" {
		t.Errorf("expected id finance_db, got %q", finance.ID)
	}
	if finance.Type != "postgres" {
		t.Errorf("expected type postgres, got %q", finance.Type)
	}
	if len(finance.AllowedOperations) != 3 {
		t.Errorf("expected 3 operations, got %d", len(finance.AllowedOperations))
	}
	if finance.ReadTimeout != "5s" {
		t.Errorf("expected read_timeout 5s, got %q", finance.ReadTimeout)
	}
	if finance.MaxRows != 200 {
		t.Errorf("expected max_rows 200, got %d", finance.MaxRows)
	}
	if len(finance.Masking.Rules) != 2 {
		t.Errorf("expected 2 masking rules, got %d", len(finance.Masking.Rules))
	}

	analytics := cfg.Databases[1]
	if analytics.ID != "analytics_db" {
		t.Errorf("expected id analytics_db, got %q", analytics.ID)
	}
	// analytics_db should inherit defaults
	if analytics.ReadTimeout != "10s" {
		t.Errorf("expected inherited read_timeout 10s, got %q", analytics.ReadTimeout)
	}
	if analytics.MaxRows != 500 {
		t.Errorf("expected inherited max_rows 500, got %d", analytics.MaxRows)
	}
}

func TestLoadMinimalConfig(t *testing.T) {
	cfg, err := Load("../../testdata/minimal_config.yaml")
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	// Check all defaults were applied
	if cfg.Server.Port != 3000 {
		t.Errorf("expected default port 3000, got %d", cfg.Server.Port)
	}
	if cfg.Server.LogLevel != "info" {
		t.Errorf("expected default log_level info, got %q", cfg.Server.LogLevel)
	}
	if cfg.Defaults.MaxRows != 1000 {
		t.Errorf("expected default max_rows 1000, got %d", cfg.Defaults.MaxRows)
	}
	if cfg.Defaults.ReadTimeout != "30s" {
		t.Errorf("expected default read_timeout 30s, got %q", cfg.Defaults.ReadTimeout)
	}

	db := cfg.Databases[0]
	if len(db.AllowedOperations) != 1 || db.AllowedOperations[0] != "SELECT" {
		t.Errorf("expected default allowed_operations [SELECT], got %v", db.AllowedOperations)
	}
	if db.ReadTimeout != "30s" {
		t.Errorf("expected inherited read_timeout 30s, got %q", db.ReadTimeout)
	}
	if db.MaxRows != 1000 {
		t.Errorf("expected inherited max_rows 1000, got %d", db.MaxRows)
	}
}

func TestLoadFromReader(t *testing.T) {
	yaml := `
version: "1.0"
databases:
  - id: test_db
    type: postgres
    dsn: "postgres://localhost/test"
`
	cfg, err := LoadFromReader(strings.NewReader(yaml))
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}
	if cfg.Databases[0].ID != "test_db" {
		t.Errorf("expected id test_db, got %q", cfg.Databases[0].ID)
	}
}

func TestValidationMissingVersion(t *testing.T) {
	yaml := `
databases:
  - id: test_db
    type: postgres
    dsn: "postgres://localhost/test"
`
	_, err := LoadFromReader(strings.NewReader(yaml))
	if err == nil {
		t.Fatal("expected error for missing version")
	}
	if !strings.Contains(err.Error(), "version is required") {
		t.Errorf("unexpected error: %v", err)
	}
}

func TestValidationUnsupportedVersion(t *testing.T) {
	yaml := `
version: "2.0"
databases:
  - id: test_db
    type: postgres
    dsn: "postgres://localhost/test"
`
	_, err := LoadFromReader(strings.NewReader(yaml))
	if err == nil {
		t.Fatal("expected error for unsupported version")
	}
	if !strings.Contains(err.Error(), "unsupported config version") {
		t.Errorf("unexpected error: %v", err)
	}
}

func TestValidationNoDatabases(t *testing.T) {
	yaml := `
version: "1.0"
databases: []
`
	_, err := LoadFromReader(strings.NewReader(yaml))
	if err == nil {
		t.Fatal("expected error for no databases")
	}
	if !strings.Contains(err.Error(), "at least one database") {
		t.Errorf("unexpected error: %v", err)
	}
}

func TestValidationEmptyID(t *testing.T) {
	yaml := `
version: "1.0"
databases:
  - id: ""
    type: postgres
    dsn: "postgres://localhost/test"
`
	_, err := LoadFromReader(strings.NewReader(yaml))
	if err == nil {
		t.Fatal("expected error for empty id")
	}
	if !strings.Contains(err.Error(), "id is required") {
		t.Errorf("unexpected error: %v", err)
	}
}

func TestValidationInvalidIDChars(t *testing.T) {
	yaml := `
version: "1.0"
databases:
  - id: "my-db"
    type: postgres
    dsn: "postgres://localhost/test"
`
	_, err := LoadFromReader(strings.NewReader(yaml))
	if err == nil {
		t.Fatal("expected error for invalid id characters")
	}
	if !strings.Contains(err.Error(), "alphanumeric") {
		t.Errorf("unexpected error: %v", err)
	}
}

func TestValidationDuplicateID(t *testing.T) {
	yaml := `
version: "1.0"
databases:
  - id: test_db
    type: postgres
    dsn: "postgres://localhost/test1"
  - id: test_db
    type: mysql
    dsn: "user:pass@tcp(localhost:3306)/test2"
`
	_, err := LoadFromReader(strings.NewReader(yaml))
	if err == nil {
		t.Fatal("expected error for duplicate id")
	}
	if !strings.Contains(err.Error(), "duplicate") {
		t.Errorf("unexpected error: %v", err)
	}
}

func TestValidationInvalidDBType(t *testing.T) {
	yaml := `
version: "1.0"
databases:
  - id: test_db
    type: mongodb
    dsn: "mongodb://localhost/test"
`
	_, err := LoadFromReader(strings.NewReader(yaml))
	if err == nil {
		t.Fatal("expected error for invalid db type")
	}
	if !strings.Contains(err.Error(), "unsupported database type") {
		t.Errorf("unexpected error: %v", err)
	}
}

func TestValidationEmptyDSN(t *testing.T) {
	yaml := `
version: "1.0"
databases:
  - id: test_db
    type: postgres
    dsn: ""
`
	_, err := LoadFromReader(strings.NewReader(yaml))
	if err == nil {
		t.Fatal("expected error for empty dsn")
	}
	if !strings.Contains(err.Error(), "dsn is required") {
		t.Errorf("unexpected error: %v", err)
	}
}

func TestValidationInvalidOperation(t *testing.T) {
	yaml := `
version: "1.0"
databases:
  - id: test_db
    type: postgres
    dsn: "postgres://localhost/test"
    allowed_operations:
      - SELECT
      - TRUNCATE
`
	_, err := LoadFromReader(strings.NewReader(yaml))
	if err == nil {
		t.Fatal("expected error for invalid operation")
	}
	if !strings.Contains(err.Error(), "unknown operation") {
		t.Errorf("unexpected error: %v", err)
	}
}

func TestValidationInvalidMaskingAction(t *testing.T) {
	yaml := `
version: "1.0"
databases:
  - id: test_db
    type: postgres
    dsn: "postgres://localhost/test"
    masking:
      rules:
        - table: users
          column: email
          action: encrypt
`
	_, err := LoadFromReader(strings.NewReader(yaml))
	if err == nil {
		t.Fatal("expected error for invalid masking action")
	}
	if !strings.Contains(err.Error(), "unknown masking action") {
		t.Errorf("unexpected error: %v", err)
	}
}

func TestValidationInvalidTimeout(t *testing.T) {
	yaml := `
version: "1.0"
databases:
  - id: test_db
    type: postgres
    dsn: "postgres://localhost/test"
    read_timeout: "not-a-duration"
`
	_, err := LoadFromReader(strings.NewReader(yaml))
	if err == nil {
		t.Fatal("expected error for invalid timeout")
	}
	if !strings.Contains(err.Error(), "not a valid duration") {
		t.Errorf("unexpected error: %v", err)
	}
}

func TestEnvironmentVariableExpansion(t *testing.T) {
	t.Setenv("TEST_DB_USER", "myuser")
	t.Setenv("TEST_DB_PASS", "mypass")

	yaml := `
version: "1.0"
databases:
  - id: test_db
    type: postgres
    dsn: "postgres://${TEST_DB_USER}:${TEST_DB_PASS}@localhost:5432/test"
`
	cfg, err := LoadFromReader(strings.NewReader(yaml))
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	expected := "postgres://myuser:mypass@localhost:5432/test"
	if cfg.Databases[0].DSN != expected {
		t.Errorf("expected DSN %q, got %q", expected, cfg.Databases[0].DSN)
	}
}

func TestIsReadOnly(t *testing.T) {
	tests := []struct {
		ops      []string
		readOnly bool
	}{
		{[]string{"SELECT"}, true},
		{[]string{"SELECT", "INSERT"}, false},
		{[]string{"INSERT"}, false},
		{[]string{}, false},
	}

	for _, tt := range tests {
		db := DatabaseConfig{AllowedOperations: tt.ops}
		if got := db.IsReadOnly(); got != tt.readOnly {
			t.Errorf("IsReadOnly(%v) = %v, want %v", tt.ops, got, tt.readOnly)
		}
	}
}

func TestHasOperation(t *testing.T) {
	db := DatabaseConfig{
		AllowedOperations: []string{"SELECT", "INSERT"},
	}

	if !db.HasOperation("SELECT") {
		t.Error("expected HasOperation(SELECT) to be true")
	}
	if !db.HasOperation("select") {
		t.Error("expected HasOperation(select) to be true (case insensitive)")
	}
	if !db.HasOperation("INSERT") {
		t.Error("expected HasOperation(INSERT) to be true")
	}
	if db.HasOperation("DELETE") {
		t.Error("expected HasOperation(DELETE) to be false")
	}
}

func TestGetReadTimeout(t *testing.T) {
	db := DatabaseConfig{ReadTimeout: "5s"}
	if got := db.GetReadTimeout(); got != 5*time.Second {
		t.Errorf("expected 5s, got %v", got)
	}

	db2 := DatabaseConfig{ReadTimeout: "invalid"}
	if got := db2.GetReadTimeout(); got != 30*time.Second {
		t.Errorf("expected fallback 30s, got %v", got)
	}
}

func TestGetMaskingRulesForTable(t *testing.T) {
	db := DatabaseConfig{
		Masking: MaskingConfig{
			Rules: []MaskingRule{
				{Table: "users", Column: "email", Action: "hash"},
				{Table: "users", Column: "ssn", Action: "redact"},
				{Table: "orders", Column: "total", Action: "redact"},
			},
		},
	}

	rules := db.GetMaskingRulesForTable("users")
	if len(rules) != 2 {
		t.Fatalf("expected 2 rules for users, got %d", len(rules))
	}

	rules = db.GetMaskingRulesForTable("orders")
	if len(rules) != 1 {
		t.Fatalf("expected 1 rule for orders, got %d", len(rules))
	}

	rules = db.GetMaskingRulesForTable("products")
	if len(rules) != 0 {
		t.Fatalf("expected 0 rules for products, got %d", len(rules))
	}

	// Case insensitive
	rules = db.GetMaskingRulesForTable("Users")
	if len(rules) != 2 {
		t.Fatalf("expected 2 rules for Users (case insensitive), got %d", len(rules))
	}
}

func TestLoadNonexistentFile(t *testing.T) {
	_, err := Load("/nonexistent/path/config.yaml")
	if err == nil {
		t.Fatal("expected error for nonexistent file")
	}
	if !strings.Contains(err.Error(), "opening config file") {
		t.Errorf("unexpected error: %v", err)
	}
}

func TestValidationMaskingRuleMissingTable(t *testing.T) {
	yaml := `
version: "1.0"
databases:
  - id: test_db
    type: postgres
    dsn: "postgres://localhost/test"
    masking:
      rules:
        - table: ""
          column: email
          action: redact
`
	_, err := LoadFromReader(strings.NewReader(yaml))
	if err == nil {
		t.Fatal("expected error for masking rule with empty table")
	}
	if !strings.Contains(err.Error(), "table is required") {
		t.Errorf("unexpected error: %v", err)
	}
}

func TestValidationMaskingRuleMissingColumn(t *testing.T) {
	yaml := `
version: "1.0"
databases:
  - id: test_db
    type: postgres
    dsn: "postgres://localhost/test"
    masking:
      rules:
        - table: users
          column: ""
          action: redact
`
	_, err := LoadFromReader(strings.NewReader(yaml))
	if err == nil {
		t.Fatal("expected error for masking rule with empty column")
	}
	if !strings.Contains(err.Error(), "column is required") {
		t.Errorf("unexpected error: %v", err)
	}
}

func TestApplyDefaultsDoesNotOverrideExplicitValues(t *testing.T) {
	cfg := &Config{
		Version: "1.0",
		Server: ServerConfig{
			Port:     9090,
			LogLevel: "warn",
		},
		Defaults: DefaultsConfig{
			ReadTimeout: "15s",
			MaxRows:     2000,
		},
		Databases: []DatabaseConfig{
			{
				ID:                "db1",
				Type:              "postgres",
				DSN:               "postgres://localhost/test",
				AllowedOperations: []string{"SELECT", "INSERT"},
				ReadTimeout:       "5s",
				MaxRows:           100,
			},
		},
	}

	cfg.ApplyDefaults()

	if cfg.Server.Port != 9090 {
		t.Errorf("expected port 9090 preserved, got %d", cfg.Server.Port)
	}
	if cfg.Server.LogLevel != "warn" {
		t.Errorf("expected log_level warn preserved, got %q", cfg.Server.LogLevel)
	}
	if cfg.Defaults.MaxRows != 2000 {
		t.Errorf("expected max_rows 2000 preserved, got %d", cfg.Defaults.MaxRows)
	}
	db := cfg.Databases[0]
	if len(db.AllowedOperations) != 2 {
		t.Errorf("expected 2 operations preserved, got %d", len(db.AllowedOperations))
	}
	if db.ReadTimeout != "5s" {
		t.Errorf("expected read_timeout 5s preserved, got %q", db.ReadTimeout)
	}
	if db.MaxRows != 100 {
		t.Errorf("expected max_rows 100 preserved, got %d", db.MaxRows)
	}
}

func TestInvalidYAML(t *testing.T) {
	_, err := LoadFromReader(strings.NewReader("{{invalid yaml"))
	if err == nil {
		t.Fatal("expected error for invalid YAML")
	}
	if !strings.Contains(err.Error(), "parsing config YAML") {
		t.Errorf("unexpected error: %v", err)
	}
}

func TestAllValidDBTypes(t *testing.T) {
	types := []string{"postgres", "mysql", "mssql", "oracle", "sqlite"}
	for _, dbType := range types {
		yaml := `
version: "1.0"
databases:
  - id: test_db
    type: ` + dbType + `
    dsn: "dummy://localhost/test"
`
		_, err := LoadFromReader(strings.NewReader(yaml))
		if err != nil {
			t.Errorf("expected db type %q to be valid, got error: %v", dbType, err)
		}
	}
}

func TestAllValidOperations(t *testing.T) {
	ops := []string{"SELECT", "INSERT", "UPDATE", "DELETE", "CREATE", "DROP", "ALTER"}
	for _, op := range ops {
		yaml := `
version: "1.0"
databases:
  - id: test_db
    type: postgres
    dsn: "postgres://localhost/test"
    allowed_operations:
      - ` + op + `
`
		_, err := LoadFromReader(strings.NewReader(yaml))
		if err != nil {
			t.Errorf("expected operation %q to be valid, got error: %v", op, err)
		}
	}
}

func TestEnvVarExpansionUnsetVariable(t *testing.T) {
	// Ensure the variable is not set
	os.Unsetenv("UNSET_TEST_VAR")

	yaml := `
version: "1.0"
databases:
  - id: test_db
    type: postgres
    dsn: "postgres://${UNSET_TEST_VAR}@localhost/test"
`
	cfg, err := LoadFromReader(strings.NewReader(yaml))
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	// Unset env vars expand to empty string
	expected := "postgres://@localhost/test"
	if cfg.Databases[0].DSN != expected {
		t.Errorf("expected DSN %q, got %q", expected, cfg.Databases[0].DSN)
	}
}

func TestValidationResourceConfig(t *testing.T) {
	// Valid resource config.
	yaml := `
version: "1.0"
databases:
  - id: test_db
    type: postgres
    dsn: "postgres://localhost/test"
    resources:
      - name: daily_summary
        description: "Today's summary"
        sql: "SELECT COUNT(*) FROM orders"
`
	cfg, err := LoadFromReader(strings.NewReader(yaml))
	if err != nil {
		t.Fatalf("expected no error for valid resource config, got: %v", err)
	}
	if len(cfg.Databases[0].Resources) != 1 {
		t.Fatalf("expected 1 resource, got %d", len(cfg.Databases[0].Resources))
	}
	res := cfg.Databases[0].Resources[0]
	if res.Name != "daily_summary" {
		t.Errorf("resource name = %q, want %q", res.Name, "daily_summary")
	}
}

func TestValidationResourceEmptyName(t *testing.T) {
	yaml := `
version: "1.0"
databases:
  - id: test_db
    type: postgres
    dsn: "postgres://localhost/test"
    resources:
      - name: ""
        sql: "SELECT 1"
`
	_, err := LoadFromReader(strings.NewReader(yaml))
	if err == nil {
		t.Fatal("expected error for empty resource name")
	}
	if !strings.Contains(err.Error(), "name is required") {
		t.Errorf("unexpected error: %v", err)
	}
}

func TestValidationResourceInvalidName(t *testing.T) {
	yaml := `
version: "1.0"
databases:
  - id: test_db
    type: postgres
    dsn: "postgres://localhost/test"
    resources:
      - name: "my-resource"
        sql: "SELECT 1"
`
	_, err := LoadFromReader(strings.NewReader(yaml))
	if err == nil {
		t.Fatal("expected error for invalid resource name")
	}
	if !strings.Contains(err.Error(), "alphanumeric") {
		t.Errorf("unexpected error: %v", err)
	}
}

func TestValidationResourceDuplicateName(t *testing.T) {
	yaml := `
version: "1.0"
databases:
  - id: test_db
    type: postgres
    dsn: "postgres://localhost/test"
    resources:
      - name: summary
        sql: "SELECT 1"
      - name: summary
        sql: "SELECT 2"
`
	_, err := LoadFromReader(strings.NewReader(yaml))
	if err == nil {
		t.Fatal("expected error for duplicate resource name")
	}
	if !strings.Contains(err.Error(), "duplicate resource name") {
		t.Errorf("unexpected error: %v", err)
	}
}

func TestValidationResourceEmptySQL(t *testing.T) {
	yaml := `
version: "1.0"
databases:
  - id: test_db
    type: postgres
    dsn: "postgres://localhost/test"
    resources:
      - name: summary
        sql: ""
`
	_, err := LoadFromReader(strings.NewReader(yaml))
	if err == nil {
		t.Fatal("expected error for empty resource sql")
	}
	if !strings.Contains(err.Error(), "sql is required") {
		t.Errorf("unexpected error: %v", err)
	}
}
