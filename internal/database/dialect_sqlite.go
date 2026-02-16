package database

import "fmt"

func init() {
	RegisterDialect("sqlite", SQLiteDialect{})
}

// SQLiteDialect implements Dialect for SQLite via modernc.org/sqlite.
type SQLiteDialect struct{}

func (SQLiteDialect) DriverName() string { return "sqlite" }

func (SQLiteDialect) NormalizeDSN(dsn string) (string, error) {
	if dsn == "" {
		return "", fmt.Errorf("sqlite: DSN must not be empty")
	}
	return dsn, nil
}

func (SQLiteDialect) ReadOnlySessionSQL() string {
	return "PRAGMA query_only = ON"
}

func (SQLiteDialect) PingQuery() string { return "SELECT 1" }

func (SQLiteDialect) LimitSQL(maxRows int) LimitPlacement {
	return LimitPlacement{Suffix: fmt.Sprintf("LIMIT %d", maxRows)}
}
