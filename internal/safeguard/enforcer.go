package safeguard

import (
	"fmt"
	"strings"

	"github.com/kablamo/heimdall/internal/config"
)

// PermissionDeniedError is returned when a SQL operation is not in the
// database's allowed_operations whitelist.
type PermissionDeniedError struct {
	DatabaseID string
	Operation  StatementType
	AllowedOps []string
}

func (e *PermissionDeniedError) Error() string {
	return fmt.Sprintf(
		"operation %s is not permitted on database %q (allowed: %v)",
		e.Operation, e.DatabaseID, e.AllowedOps,
	)
}

// MultiStatementError is returned when a query contains more than one
// SQL statement separated by semicolons.
type MultiStatementError struct {
	DatabaseID string
}

func (e *MultiStatementError) Error() string {
	return fmt.Sprintf(
		"multi-statement queries are not permitted on database %q",
		e.DatabaseID,
	)
}

// TableNotAllowedError is returned when a query references a table that
// is not in the database's allow_list.
type TableNotAllowedError struct {
	DatabaseID string
	Table      string
}

func (e *TableNotAllowedError) Error() string {
	return fmt.Sprintf(
		"table %q is not in the allow list for database %q",
		e.Table, e.DatabaseID,
	)
}

// Enforcer checks whether SQL statements are permitted for a given database
// configuration. It is stateless — it takes a DatabaseConfig per call.
type Enforcer struct {
	analyzer *Analyzer
}

// NewEnforcer creates a new Enforcer with the given Analyzer.
func NewEnforcer(analyzer *Analyzer) *Enforcer {
	return &Enforcer{analyzer: analyzer}
}

// Enforce checks whether the SQL is permitted for the given database config.
// Returns nil if allowed, or a typed error if denied.
func (e *Enforcer) Enforce(dbConfig config.DatabaseConfig, sql string) error {
	types, err := e.analyzer.AnalyzeMulti(sql)
	if err != nil {
		return err
	}

	if len(types) > 1 {
		return &MultiStatementError{DatabaseID: dbConfig.ID}
	}

	if len(types) == 0 {
		return &PermissionDeniedError{
			DatabaseID: dbConfig.ID,
			Operation:  StatementUnknown,
			AllowedOps: dbConfig.AllowedOperations,
		}
	}

	stmtType := types[0]

	if stmtType == StatementUnknown {
		return &PermissionDeniedError{
			DatabaseID: dbConfig.ID,
			Operation:  StatementUnknown,
			AllowedOps: dbConfig.AllowedOperations,
		}
	}

	if !dbConfig.HasOperation(string(stmtType)) {
		return &PermissionDeniedError{
			DatabaseID: dbConfig.ID,
			Operation:  stmtType,
			AllowedOps: dbConfig.AllowedOperations,
		}
	}

	// Table allow-list enforcement.
	if len(dbConfig.AllowList) > 0 {
		tables, err := e.analyzer.ExtractTables(sql)
		if err != nil || len(tables) == 0 {
			// Best-effort: if we can't extract tables, allow the query
			// since the operation type check already passed.
			return nil
		}

		allowSet := make(map[string]bool, len(dbConfig.AllowList))
		for _, t := range dbConfig.AllowList {
			allowSet[strings.ToLower(t)] = true
		}

		for _, table := range tables {
			if !allowSet[strings.ToLower(table)] {
				return &TableNotAllowedError{
					DatabaseID: dbConfig.ID,
					Table:      table,
				}
			}
		}
	}

	return nil
}

// EnforceAndDescribe returns a human-friendly description of why a query
// was denied, suitable for returning to the LLM via MCP. Returns an empty
// string and nil error if the query is permitted.
func (e *Enforcer) EnforceAndDescribe(dbConfig config.DatabaseConfig, sql string) (string, error) {
	err := e.Enforce(dbConfig, sql)
	if err == nil {
		return "", nil
	}

	switch typedErr := err.(type) {
	case *PermissionDeniedError:
		return fmt.Sprintf(
			"Permission denied: %s operations are not allowed on database %q. Allowed operations: %s.",
			typedErr.Operation, typedErr.DatabaseID, strings.Join(typedErr.AllowedOps, ", "),
		), err
	case *MultiStatementError:
		return fmt.Sprintf(
			"Permission denied: multi-statement queries are not allowed on database %q. Please send one statement at a time.",
			typedErr.DatabaseID,
		), err
	case *TableNotAllowedError:
		return fmt.Sprintf(
			"Permission denied: table %q is not in the allow list for database %q.",
			typedErr.Table, typedErr.DatabaseID,
		), err
	default:
		return err.Error(), err
	}
}
