package database

import "fmt"

func init() {
	RegisterDialect("postgres", PostgresDialect{})
}

// PostgresDialect implements Dialect for PostgreSQL via pgx/stdlib.
type PostgresDialect struct{}

func (PostgresDialect) DriverName() string { return "pgx" }

func (PostgresDialect) NormalizeDSN(dsn string) (string, error) {
	if dsn == "" {
		return "", fmt.Errorf("postgres: DSN must not be empty")
	}
	return dsn, nil
}

func (PostgresDialect) ReadOnlySessionSQL() string {
	return "SET SESSION CHARACTERISTICS AS TRANSACTION READ ONLY"
}

func (PostgresDialect) PingQuery() string { return "SELECT 1" }

func (PostgresDialect) LimitSQL(maxRows int) LimitPlacement {
	return LimitPlacement{Suffix: fmt.Sprintf("LIMIT %d", maxRows)}
}
