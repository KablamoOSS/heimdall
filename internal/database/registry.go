package database

import (
	"fmt"
	"sync"
)

// Dialect abstracts database-specific SQL behavior.
type Dialect interface {
	// DriverName returns the name registered with database/sql.
	DriverName() string

	// NormalizeDSN converts the user-provided DSN into the format
	// expected by the driver.
	NormalizeDSN(dsn string) (string, error)

	// ReadOnlySessionSQL returns the SQL statement(s) to set a connection
	// to read-only mode, or empty string if not supported.
	ReadOnlySessionSQL() string

	// PingQuery returns a simple query to verify connectivity.
	PingQuery() string

	// LimitSQL returns dialect-specific SQL for limiting rows.
	LimitSQL(maxRows int) LimitPlacement
}

// LimitPlacement describes where to inject a row limit in a query.
type LimitPlacement struct {
	// SelectPrefix is injected after the SELECT keyword (e.g., "TOP 100" for MSSQL).
	SelectPrefix string
	// Suffix is appended to the end of the query (e.g., "LIMIT 100").
	Suffix string
	// FetchClause is appended after ORDER BY (e.g., "FETCH FIRST 100 ROWS ONLY").
	FetchClause string
}

var (
	mu       sync.RWMutex
	dialects = map[string]Dialect{}
)

// RegisterDialect registers a Dialect implementation under the given name.
func RegisterDialect(name string, d Dialect) {
	mu.Lock()
	defer mu.Unlock()
	dialects[name] = d
}

// GetDialect returns the Dialect registered under name, or an error if not found.
func GetDialect(name string) (Dialect, error) {
	mu.RLock()
	defer mu.RUnlock()
	d, ok := dialects[name]
	if !ok {
		return nil, fmt.Errorf("unknown database dialect: %q", name)
	}
	return d, nil
}
