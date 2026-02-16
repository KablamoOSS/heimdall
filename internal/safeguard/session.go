package safeguard

import (
	"context"
	"database/sql"
	"log/slog"

	"github.com/kablamo/heimdall/internal/database"
)

// SessionEnforcer configures database connections for read-only mode
// as a defense-in-depth measure behind the operation enforcer.
type SessionEnforcer struct{}

// NewSessionEnforcer creates a new SessionEnforcer.
func NewSessionEnforcer() *SessionEnforcer {
	return &SessionEnforcer{}
}

// SetReadOnly configures a database connection for read-only mode
// using dialect-specific SQL. For dialects without session-level
// read-only support (MSSQL, Oracle), it logs a warning and returns nil.
//
// Note: With database/sql connection pooling, session state set on *sql.DB
// is best-effort because you don't control which pooled connection you get.
// The operation enforcer (Enforcer) is the primary gate; this is defense-in-depth.
func (s *SessionEnforcer) SetReadOnly(ctx context.Context, db *sql.DB, dialect database.Dialect) error {
	readOnlySQL := dialect.ReadOnlySessionSQL()
	if readOnlySQL == "" {
		slog.Warn("read-only session enforcement not available for dialect",
			"driver", dialect.DriverName(),
		)
		return nil
	}

	_, err := db.ExecContext(ctx, readOnlySQL)
	if err != nil {
		return err
	}
	return nil
}
