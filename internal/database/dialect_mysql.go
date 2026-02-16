package database

import "fmt"

func init() {
	RegisterDialect("mysql", MySQLDialect{})
}

// MySQLDialect implements Dialect for MySQL via go-sql-driver/mysql.
type MySQLDialect struct{}

func (MySQLDialect) DriverName() string { return "mysql" }

func (MySQLDialect) NormalizeDSN(dsn string) (string, error) {
	if dsn == "" {
		return "", fmt.Errorf("mysql: DSN must not be empty")
	}
	return dsn, nil
}

func (MySQLDialect) ReadOnlySessionSQL() string {
	return "SET SESSION TRANSACTION READ ONLY"
}

func (MySQLDialect) PingQuery() string { return "SELECT 1" }

func (MySQLDialect) LimitSQL(maxRows int) LimitPlacement {
	return LimitPlacement{Suffix: fmt.Sprintf("LIMIT %d", maxRows)}
}
