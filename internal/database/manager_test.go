package database

import (
	"context"
	"testing"

	"github.com/kablamo/heimdall/internal/config"
)

func TestGetDialect(t *testing.T) {
	tests := []struct {
		name    string
		wantErr bool
	}{
		{"postgres", false},
		{"mysql", false},
		{"mssql", false},
		{"oracle", false},
		{"sqlite", false},
		{"unknown", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d, err := GetDialect(tt.name)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("expected error for dialect %q, got nil", tt.name)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if d == nil {
				t.Fatal("dialect is nil")
			}
		})
	}
}

func TestDialectDriverNames(t *testing.T) {
	tests := []struct {
		dialect    string
		wantDriver string
	}{
		{"postgres", "pgx"},
		{"mysql", "mysql"},
		{"mssql", "sqlserver"},
		{"oracle", "oracle"},
		{"sqlite", "sqlite"},
	}
	for _, tt := range tests {
		t.Run(tt.dialect, func(t *testing.T) {
			d, err := GetDialect(tt.dialect)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got := d.DriverName(); got != tt.wantDriver {
				t.Errorf("DriverName() = %q, want %q", got, tt.wantDriver)
			}
		})
	}
}

func TestDialectNormalizeDSN(t *testing.T) {
	dialects := []string{"postgres", "mysql", "mssql", "oracle", "sqlite"}
	for _, name := range dialects {
		t.Run(name+"_empty", func(t *testing.T) {
			d, _ := GetDialect(name)
			_, err := d.NormalizeDSN("")
			if err == nil {
				t.Fatal("expected error for empty DSN")
			}
		})
		t.Run(name+"_valid", func(t *testing.T) {
			d, _ := GetDialect(name)
			dsn, err := d.NormalizeDSN("some-dsn")
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if dsn != "some-dsn" {
				t.Errorf("NormalizeDSN() = %q, want %q", dsn, "some-dsn")
			}
		})
	}
}

func TestDialectPingQuery(t *testing.T) {
	tests := []struct {
		dialect string
		want    string
	}{
		{"postgres", "SELECT 1"},
		{"mysql", "SELECT 1"},
		{"mssql", "SELECT 1"},
		{"oracle", "SELECT 1 FROM DUAL"},
		{"sqlite", "SELECT 1"},
	}
	for _, tt := range tests {
		t.Run(tt.dialect, func(t *testing.T) {
			d, _ := GetDialect(tt.dialect)
			if got := d.PingQuery(); got != tt.want {
				t.Errorf("PingQuery() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestDialectReadOnlySessionSQL(t *testing.T) {
	tests := []struct {
		dialect string
		want    string
	}{
		{"postgres", "SET SESSION CHARACTERISTICS AS TRANSACTION READ ONLY"},
		{"mysql", "SET SESSION TRANSACTION READ ONLY"},
		{"mssql", ""},
		{"oracle", ""},
		{"sqlite", "PRAGMA query_only = ON"},
	}
	for _, tt := range tests {
		t.Run(tt.dialect, func(t *testing.T) {
			d, _ := GetDialect(tt.dialect)
			if got := d.ReadOnlySessionSQL(); got != tt.want {
				t.Errorf("ReadOnlySessionSQL() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestDialectLimitSQL(t *testing.T) {
	tests := []struct {
		dialect      string
		maxRows      int
		wantPrefix   string
		wantSuffix   string
		wantFetch    string
	}{
		{"postgres", 100, "", "LIMIT 100", ""},
		{"mysql", 50, "", "LIMIT 50", ""},
		{"mssql", 200, "TOP 200", "", ""},
		{"oracle", 75, "", "", "FETCH FIRST 75 ROWS ONLY"},
		{"sqlite", 10, "", "LIMIT 10", ""},
	}
	for _, tt := range tests {
		t.Run(tt.dialect, func(t *testing.T) {
			d, _ := GetDialect(tt.dialect)
			lp := d.LimitSQL(tt.maxRows)
			if lp.SelectPrefix != tt.wantPrefix {
				t.Errorf("SelectPrefix = %q, want %q", lp.SelectPrefix, tt.wantPrefix)
			}
			if lp.Suffix != tt.wantSuffix {
				t.Errorf("Suffix = %q, want %q", lp.Suffix, tt.wantSuffix)
			}
			if lp.FetchClause != tt.wantFetch {
				t.Errorf("FetchClause = %q, want %q", lp.FetchClause, tt.wantFetch)
			}
		})
	}
}

func TestNewManagerWithSQLite(t *testing.T) {
	cfg := &config.Config{
		Databases: []config.DatabaseConfig{
			{
				ID:   "test_db",
				Type: "sqlite",
				DSN:  ":memory:",
			},
		},
	}

	mgr, err := NewManager(cfg)
	if err != nil {
		t.Fatalf("NewManager() error: %v", err)
	}
	defer mgr.Close()

	mdb, err := mgr.Get("test_db")
	if err != nil {
		t.Fatalf("Get() error: %v", err)
	}
	if mdb.DB == nil {
		t.Fatal("DB is nil")
	}
	if mdb.Config.ID != "test_db" {
		t.Errorf("Config.ID = %q, want %q", mdb.Config.ID, "test_db")
	}
}

func TestManagerPingSQLite(t *testing.T) {
	cfg := &config.Config{
		Databases: []config.DatabaseConfig{
			{
				ID:   "ping_db",
				Type: "sqlite",
				DSN:  ":memory:",
			},
		},
	}

	mgr, err := NewManager(cfg)
	if err != nil {
		t.Fatalf("NewManager() error: %v", err)
	}
	defer mgr.Close()

	if err := mgr.Ping(context.Background(), "ping_db"); err != nil {
		t.Fatalf("Ping() error: %v", err)
	}
}

func TestManagerGetUnknown(t *testing.T) {
	cfg := &config.Config{
		Databases: []config.DatabaseConfig{
			{
				ID:   "existing",
				Type: "sqlite",
				DSN:  ":memory:",
			},
		},
	}

	mgr, err := NewManager(cfg)
	if err != nil {
		t.Fatalf("NewManager() error: %v", err)
	}
	defer mgr.Close()

	_, err = mgr.Get("nonexistent")
	if err == nil {
		t.Fatal("expected error for unknown database ID")
	}
}

func TestManagerAll(t *testing.T) {
	cfg := &config.Config{
		Databases: []config.DatabaseConfig{
			{ID: "db1", Type: "sqlite", DSN: ":memory:"},
			{ID: "db2", Type: "sqlite", DSN: ":memory:"},
		},
	}

	mgr, err := NewManager(cfg)
	if err != nil {
		t.Fatalf("NewManager() error: %v", err)
	}
	defer mgr.Close()

	all := mgr.All()
	if len(all) != 2 {
		t.Fatalf("All() returned %d databases, want 2", len(all))
	}
	if _, ok := all["db1"]; !ok {
		t.Error("All() missing db1")
	}
	if _, ok := all["db2"]; !ok {
		t.Error("All() missing db2")
	}
}

func TestManagerClose(t *testing.T) {
	cfg := &config.Config{
		Databases: []config.DatabaseConfig{
			{ID: "close_db", Type: "sqlite", DSN: ":memory:"},
		},
	}

	mgr, err := NewManager(cfg)
	if err != nil {
		t.Fatalf("NewManager() error: %v", err)
	}

	if err := mgr.Close(); err != nil {
		t.Fatalf("Close() error: %v", err)
	}

	// After close, ping should fail.
	if err := mgr.Ping(context.Background(), "close_db"); err == nil {
		t.Fatal("expected error after Close()")
	}
}

func TestNewManagerUnknownDialect(t *testing.T) {
	cfg := &config.Config{
		Databases: []config.DatabaseConfig{
			{ID: "bad_db", Type: "nosql_fantasy", DSN: "x"},
		},
	}

	_, err := NewManager(cfg)
	if err == nil {
		t.Fatal("expected error for unknown dialect")
	}
}

func TestNewManagerEmptyDSN(t *testing.T) {
	cfg := &config.Config{
		Databases: []config.DatabaseConfig{
			{ID: "empty_dsn", Type: "sqlite", DSN: ""},
		},
	}

	_, err := NewManager(cfg)
	if err == nil {
		t.Fatal("expected error for empty DSN")
	}
}
