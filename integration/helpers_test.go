//go:build integration

package integration

import (
	"context"
	"database/sql"
	"fmt"
	"testing"
	"time"

	"github.com/kablamo/heimdall/internal/config"
	"github.com/kablamo/heimdall/internal/database"
	"github.com/kablamo/heimdall/internal/execution"
	"github.com/kablamo/heimdall/internal/masking"
	"github.com/kablamo/heimdall/internal/safeguard"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/wait"
)

// setupPostgres starts a Postgres container and returns the DSN.
func setupPostgres(t *testing.T) string {
	t.Helper()
	ctx := context.Background()

	container, err := testcontainers.GenericContainer(ctx, testcontainers.GenericContainerRequest{
		ContainerRequest: testcontainers.ContainerRequest{
			Image:        "postgres:16-alpine",
			ExposedPorts: []string{"5432/tcp"},
			Env: map[string]string{
				"POSTGRES_USER":     "test",
				"POSTGRES_PASSWORD": "test",
				"POSTGRES_DB":       "testdb",
			},
			WaitingFor: wait.ForLog("database system is ready to accept connections").
				WithOccurrence(2). // Postgres logs this twice during startup
				WithStartupTimeout(60 * time.Second),
		},
		Started: true,
	})
	if err != nil {
		t.Fatalf("failed to start postgres container: %v", err)
	}
	t.Cleanup(func() { container.Terminate(ctx) })

	host, err := container.Host(ctx)
	if err != nil {
		t.Fatalf("failed to get postgres host: %v", err)
	}
	port, err := container.MappedPort(ctx, "5432")
	if err != nil {
		t.Fatalf("failed to get postgres port: %v", err)
	}

	return fmt.Sprintf("postgres://test:test@%s:%s/testdb?sslmode=disable", host, port.Port())
}

// setupMySQL starts a MySQL container and returns the DSN.
func setupMySQL(t *testing.T) string {
	t.Helper()
	ctx := context.Background()

	container, err := testcontainers.GenericContainer(ctx, testcontainers.GenericContainerRequest{
		ContainerRequest: testcontainers.ContainerRequest{
			Image:        "mysql:8.0",
			ExposedPorts: []string{"3306/tcp"},
			Env: map[string]string{
				"MYSQL_ROOT_PASSWORD": "test",
				"MYSQL_DATABASE":      "testdb",
				"MYSQL_USER":          "test",
				"MYSQL_PASSWORD":      "test",
			},
			WaitingFor: wait.ForLog("ready for connections").
				WithOccurrence(2). // MySQL logs this twice
				WithStartupTimeout(120 * time.Second),
		},
		Started: true,
	})
	if err != nil {
		t.Fatalf("failed to start mysql container: %v", err)
	}
	t.Cleanup(func() { container.Terminate(ctx) })

	host, err := container.Host(ctx)
	if err != nil {
		t.Fatalf("failed to get mysql host: %v", err)
	}
	port, err := container.MappedPort(ctx, "3306")
	if err != nil {
		t.Fatalf("failed to get mysql port: %v", err)
	}

	return fmt.Sprintf("test:test@tcp(%s:%s)/testdb?parseTime=true", host, port.Port())
}

// setupMSSQL starts an MSSQL container and returns the DSN.
func setupMSSQL(t *testing.T) string {
	t.Helper()
	ctx := context.Background()

	container, err := testcontainers.GenericContainer(ctx, testcontainers.GenericContainerRequest{
		ContainerRequest: testcontainers.ContainerRequest{
			Image:        "mcr.microsoft.com/mssql/server:2022-latest",
			ExposedPorts: []string{"1433/tcp"},
			Env: map[string]string{
				"ACCEPT_EULA": "Y",
				"SA_PASSWORD": "TestPass123!",
				"MSSQL_PID":   "Developer",
			},
			WaitingFor: wait.ForLog("SQL Server is now ready for client connections").
				WithStartupTimeout(120 * time.Second),
		},
		Started: true,
	})
	if err != nil {
		t.Fatalf("failed to start mssql container: %v", err)
	}
	t.Cleanup(func() { container.Terminate(ctx) })

	host, err := container.Host(ctx)
	if err != nil {
		t.Fatalf("failed to get mssql host: %v", err)
	}
	port, err := container.MappedPort(ctx, "1433")
	if err != nil {
		t.Fatalf("failed to get mssql port: %v", err)
	}

	return fmt.Sprintf("sqlserver://sa:TestPass123!@%s:%s?database=master&encrypt=disable", host, port.Port())
}

// setupOracle starts an Oracle container and returns the DSN.
// Uses gvenzl/oracle-free with extended wait strategy.
func setupOracle(t *testing.T) string {
	t.Helper()
	ctx := context.Background()

	container, err := testcontainers.GenericContainer(ctx, testcontainers.GenericContainerRequest{
		ContainerRequest: testcontainers.ContainerRequest{
			Image:        "gvenzl/oracle-free:slim",
			ExposedPorts: []string{"1521/tcp"},
			Env: map[string]string{
				"ORACLE_PASSWORD": "testpass",
			},
			WaitingFor: wait.ForLog("DATABASE IS READY TO USE!").
				WithStartupTimeout(5 * time.Minute), // Oracle is SLOW to start
		},
		Started: true,
	})
	if err != nil {
		t.Fatalf("failed to start oracle container: %v", err)
	}
	t.Cleanup(func() { container.Terminate(ctx) })

	host, err := container.Host(ctx)
	if err != nil {
		t.Fatalf("failed to get oracle host: %v", err)
	}
	port, err := container.MappedPort(ctx, "1521")
	if err != nil {
		t.Fatalf("failed to get oracle port: %v", err)
	}

	return fmt.Sprintf("oracle://system:testpass@%s:%s/FREEPDB1", host, port.Port())
}

// buildTestConfig creates a config.Config for integration testing.
func buildTestConfig(dsn, dbType string, allowedOps []string, opts ...configOption) *config.Config {
	dbCfg := config.DatabaseConfig{
		ID:                "test_db",
		Type:              dbType,
		DSN:               dsn,
		AllowedOperations: allowedOps,
		MaxRows:           1000,
		ReadTimeout:       "30s",
	}

	for _, opt := range opts {
		opt(&dbCfg)
	}

	return &config.Config{
		Version: "1.0",
		Defaults: config.DefaultsConfig{
			MaxRows:     1000,
			ReadTimeout: "30s",
		},
		Databases: []config.DatabaseConfig{dbCfg},
	}
}

// configOption is a function that modifies a DatabaseConfig for testing.
type configOption func(*config.DatabaseConfig)

// withMaxRows sets the max_rows config option.
func withMaxRows(n int) configOption {
	return func(cfg *config.DatabaseConfig) {
		cfg.MaxRows = n
	}
}

// withMasking sets masking rules on the config.
func withMasking(salt string, rules []config.MaskingRule) configOption {
	return func(cfg *config.DatabaseConfig) {
		cfg.Masking = config.MaskingConfig{
			Salt:  salt,
			Rules: rules,
		}
	}
}

// withAllowList sets the table allow list.
func withAllowList(tables []string) configOption {
	return func(cfg *config.DatabaseConfig) {
		cfg.AllowList = tables
	}
}

// buildEngine creates a full execution engine from config.
func buildEngine(t *testing.T, cfg *config.Config) (*execution.Engine, *database.Manager) {
	t.Helper()

	manager, err := database.NewManager(cfg)
	if err != nil {
		t.Fatalf("failed to create database manager: %v", err)
	}
	t.Cleanup(func() { manager.Close() })

	analyzer := safeguard.NewAnalyzer()
	enforcer := safeguard.NewEnforcer(analyzer)
	limiter := safeguard.NewLimiter(analyzer)

	// Pick masking salt from config.
	var salt string
	for _, db := range cfg.Databases {
		if db.Masking.Salt != "" {
			salt = db.Masking.Salt
			break
		}
	}
	masker := masking.NewMasker(salt)

	engine := execution.NewEngine(manager, enforcer, limiter, masker)
	return engine, manager
}

// seedDatabase creates test tables and inserts sample data.
func seedDatabase(t *testing.T, db *sql.DB, dialect string) {
	t.Helper()
	ctx := context.Background()

	var statements []string
	switch dialect {
	case "postgres":
		statements = []string{
			`CREATE TABLE IF NOT EXISTS users (
				id SERIAL PRIMARY KEY,
				name TEXT NOT NULL,
				email TEXT NOT NULL,
				active BOOLEAN DEFAULT true
			)`,
			`CREATE TABLE IF NOT EXISTS transactions (
				id SERIAL PRIMARY KEY,
				user_id INTEGER NOT NULL,
				amount DECIMAL(10,2) NOT NULL,
				description TEXT
			)`,
			`INSERT INTO users (name, email, active) VALUES ('Alice', 'alice@example.com', true)`,
			`INSERT INTO users (name, email, active) VALUES ('Bob', 'bob@example.com', false)`,
			`INSERT INTO users (name, email, active) VALUES ('Charlie', 'charlie@example.com', true)`,
			`INSERT INTO transactions (user_id, amount, description) VALUES (1, 100.50, 'Payment A')`,
			`INSERT INTO transactions (user_id, amount, description) VALUES (2, 200.75, 'Payment B')`,
		}
	case "mysql":
		statements = []string{
			`CREATE TABLE IF NOT EXISTS users (
				id INT AUTO_INCREMENT PRIMARY KEY,
				name VARCHAR(255) NOT NULL,
				email VARCHAR(255) NOT NULL,
				active BOOLEAN DEFAULT true
			)`,
			`CREATE TABLE IF NOT EXISTS transactions (
				id INT AUTO_INCREMENT PRIMARY KEY,
				user_id INT NOT NULL,
				amount DECIMAL(10,2) NOT NULL,
				description VARCHAR(255)
			)`,
			`INSERT INTO users (name, email, active) VALUES ('Alice', 'alice@example.com', true)`,
			`INSERT INTO users (name, email, active) VALUES ('Bob', 'bob@example.com', false)`,
			`INSERT INTO users (name, email, active) VALUES ('Charlie', 'charlie@example.com', true)`,
			`INSERT INTO transactions (user_id, amount, description) VALUES (1, 100.50, 'Payment A')`,
			`INSERT INTO transactions (user_id, amount, description) VALUES (2, 200.75, 'Payment B')`,
		}
	case "mssql":
		statements = []string{
			`IF NOT EXISTS (SELECT * FROM sysobjects WHERE name='users' AND xtype='U')
			CREATE TABLE users (
				id INT IDENTITY(1,1) PRIMARY KEY,
				name NVARCHAR(255) NOT NULL,
				email NVARCHAR(255) NOT NULL,
				active BIT DEFAULT 1
			)`,
			`IF NOT EXISTS (SELECT * FROM sysobjects WHERE name='transactions' AND xtype='U')
			CREATE TABLE transactions (
				id INT IDENTITY(1,1) PRIMARY KEY,
				user_id INT NOT NULL,
				amount DECIMAL(10,2) NOT NULL,
				description NVARCHAR(255)
			)`,
			`INSERT INTO users (name, email, active) VALUES ('Alice', 'alice@example.com', 1)`,
			`INSERT INTO users (name, email, active) VALUES ('Bob', 'bob@example.com', 0)`,
			`INSERT INTO users (name, email, active) VALUES ('Charlie', 'charlie@example.com', 1)`,
			`INSERT INTO transactions (user_id, amount, description) VALUES (1, 100.50, 'Payment A')`,
			`INSERT INTO transactions (user_id, amount, description) VALUES (2, 200.75, 'Payment B')`,
		}
	case "oracle":
		statements = []string{
			`CREATE TABLE users (
				id NUMBER GENERATED BY DEFAULT AS IDENTITY PRIMARY KEY,
				name VARCHAR2(255) NOT NULL,
				email VARCHAR2(255) NOT NULL,
				active NUMBER(1) DEFAULT 1
			)`,
			`CREATE TABLE transactions (
				id NUMBER GENERATED BY DEFAULT AS IDENTITY PRIMARY KEY,
				user_id NUMBER NOT NULL,
				amount NUMBER(10,2) NOT NULL,
				description VARCHAR2(255)
			)`,
			`INSERT INTO users (name, email, active) VALUES ('Alice', 'alice@example.com', 1)`,
			`INSERT INTO users (name, email, active) VALUES ('Bob', 'bob@example.com', 0)`,
			`INSERT INTO users (name, email, active) VALUES ('Charlie', 'charlie@example.com', 1)`,
			`INSERT INTO transactions (user_id, amount, description) VALUES (1, 100.50, 'Payment A')`,
			`INSERT INTO transactions (user_id, amount, description) VALUES (2, 200.75, 'Payment B')`,
		}
	case "sqlite":
		statements = []string{
			`CREATE TABLE IF NOT EXISTS users (
				id INTEGER PRIMARY KEY AUTOINCREMENT,
				name TEXT NOT NULL,
				email TEXT NOT NULL,
				active BOOLEAN DEFAULT 1
			)`,
			`CREATE TABLE IF NOT EXISTS transactions (
				id INTEGER PRIMARY KEY AUTOINCREMENT,
				user_id INTEGER NOT NULL,
				amount REAL NOT NULL,
				description TEXT
			)`,
			`INSERT INTO users (name, email, active) VALUES ('Alice', 'alice@example.com', 1)`,
			`INSERT INTO users (name, email, active) VALUES ('Bob', 'bob@example.com', 0)`,
			`INSERT INTO users (name, email, active) VALUES ('Charlie', 'charlie@example.com', 1)`,
			`INSERT INTO transactions (user_id, amount, description) VALUES (1, 100.50, 'Payment A')`,
			`INSERT INTO transactions (user_id, amount, description) VALUES (2, 200.75, 'Payment B')`,
		}
	default:
		t.Fatalf("unsupported dialect for seeding: %s", dialect)
	}

	for _, stmt := range statements {
		if _, err := db.ExecContext(ctx, stmt); err != nil {
			t.Fatalf("seed statement failed: %s\nerror: %v", stmt, err)
		}
	}
}

// seedBulkRows inserts many rows into a table for limit testing.
func seedBulkRows(t *testing.T, db *sql.DB, dialect string, count int) {
	t.Helper()
	ctx := context.Background()

	switch dialect {
	case "oracle":
		if _, err := db.ExecContext(ctx, `CREATE TABLE large_table (
			id NUMBER GENERATED BY DEFAULT AS IDENTITY PRIMARY KEY,
			value VARCHAR2(255)
		)`); err != nil {
			t.Fatalf("create large_table: %v", err)
		}
	case "mssql":
		if _, err := db.ExecContext(ctx, `IF NOT EXISTS (SELECT * FROM sysobjects WHERE name='large_table' AND xtype='U')
			CREATE TABLE large_table (
				id INT IDENTITY(1,1) PRIMARY KEY,
				value NVARCHAR(255)
			)`); err != nil {
			t.Fatalf("create large_table: %v", err)
		}
	default:
		if _, err := db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS large_table (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			value TEXT
		)`); err != nil {
			// Try without AUTOINCREMENT for postgres
			if _, err := db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS large_table (
				id SERIAL PRIMARY KEY,
				value TEXT
			)`); err != nil {
				t.Fatalf("create large_table: %v", err)
			}
		}
	}

	for i := 0; i < count; i++ {
		if _, err := db.ExecContext(ctx, fmt.Sprintf("INSERT INTO large_table (value) VALUES ('row_%d')", i)); err != nil {
			t.Fatalf("insert row %d: %v", i, err)
		}
	}
}

// waitForDB polls the database until it's ready or the timeout expires.
func waitForDB(t *testing.T, db *sql.DB, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if err := db.PingContext(context.Background()); err == nil {
			return
		}
		time.Sleep(500 * time.Millisecond)
	}
	t.Fatal("database did not become ready within timeout")
}

// getDBAndWait gets the managed DB and waits for it to be ready.
func getDBAndWait(t *testing.T, manager *database.Manager, dbID string) *sql.DB {
	t.Helper()
	mdb, err := manager.Get(dbID)
	if err != nil {
		t.Fatalf("Get(%q): %v", dbID, err)
	}
	waitForDB(t, mdb.DB, 30*time.Second)
	return mdb.DB
}
