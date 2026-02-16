package database

import "fmt"

func init() {
	RegisterDialect("mssql", MSSQLDialect{})
}

// MSSQLDialect implements Dialect for Microsoft SQL Server via go-mssqldb.
type MSSQLDialect struct{}

func (MSSQLDialect) DriverName() string { return "sqlserver" }

func (MSSQLDialect) NormalizeDSN(dsn string) (string, error) {
	if dsn == "" {
		return "", fmt.Errorf("mssql: DSN must not be empty")
	}
	return dsn, nil
}

// ReadOnlySessionSQL returns empty string — MSSQL does not support
// session-level read-only mode directly. The SafeGuard middleware
// is the primary enforcement mechanism.
func (MSSQLDialect) ReadOnlySessionSQL() string { return "" }

func (MSSQLDialect) PingQuery() string { return "SELECT 1" }

func (MSSQLDialect) LimitSQL(maxRows int) LimitPlacement {
	return LimitPlacement{SelectPrefix: fmt.Sprintf("TOP %d", maxRows)}
}
