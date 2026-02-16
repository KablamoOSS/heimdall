package database

import "fmt"

func init() {
	RegisterDialect("oracle", OracleDialect{})
}

// OracleDialect implements Dialect for Oracle via go-ora/v2.
type OracleDialect struct{}

func (OracleDialect) DriverName() string { return "oracle" }

func (OracleDialect) NormalizeDSN(dsn string) (string, error) {
	if dsn == "" {
		return "", fmt.Errorf("oracle: DSN must not be empty")
	}
	return dsn, nil
}

// ReadOnlySessionSQL returns empty string — Oracle's SET TRANSACTION READ ONLY
// applies per-transaction, not per-session. The SafeGuard middleware is the
// primary enforcement mechanism.
func (OracleDialect) ReadOnlySessionSQL() string { return "" }

func (OracleDialect) PingQuery() string { return "SELECT 1 FROM DUAL" }

func (OracleDialect) LimitSQL(maxRows int) LimitPlacement {
	return LimitPlacement{FetchClause: fmt.Sprintf("FETCH FIRST %d ROWS ONLY", maxRows)}
}
