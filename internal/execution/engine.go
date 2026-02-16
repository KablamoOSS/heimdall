package execution

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/kablamo/heimdall/internal/database"
	"github.com/kablamo/heimdall/internal/masking"
	"github.com/kablamo/heimdall/internal/safeguard"
)

// ColumnInfo holds metadata about a single result column.
type ColumnInfo struct {
	Name     string
	TypeName string // Database-reported type name
}

// QueryResult holds the structured output of a SELECT query execution.
type QueryResult struct {
	Columns   []ColumnInfo // Column metadata
	Rows      [][]any      // Row data
	RowCount  int          // Number of rows returned
	Truncated bool         // True if rows were capped by limit
}

// MutationResult holds the output of a non-SELECT execution.
type MutationResult struct {
	RowsAffected int64
	Message      string // Human-readable summary, e.g., "Inserted 3 rows"
}

// ExecutionError wraps errors with context about which database and SQL was attempted.
type ExecutionError struct {
	DatabaseID string
	SQL        string // First 200 chars, for debugging
	Cause      error
}

func (e *ExecutionError) Error() string {
	return fmt.Sprintf("execution error on database %q (sql: %s): %s", e.DatabaseID, e.SQL, e.Cause)
}

func (e *ExecutionError) Unwrap() error {
	return e.Cause
}

// truncateSQL returns the first 200 characters of a SQL string for safe error reporting.
func truncateSQL(sql string) string {
	if len(sql) > 200 {
		return sql[:200] + "..."
	}
	return sql
}

// Engine orchestrates the full middleware pipeline for query execution:
// enforce → limit → timeout → execute → scan → mask.
type Engine struct {
	manager  *database.Manager
	enforcer *safeguard.Enforcer
	limiter  *safeguard.Limiter
	masker   *masking.Masker
}

// NewEngine creates a new execution engine.
func NewEngine(
	manager *database.Manager,
	enforcer *safeguard.Enforcer,
	limiter *safeguard.Limiter,
	masker *masking.Masker,
) *Engine {
	return &Engine{
		manager:  manager,
		enforcer: enforcer,
		limiter:  limiter,
		masker:   masker,
	}
}

// ExecuteQuery runs a SELECT query through the full middleware pipeline.
func (e *Engine) ExecuteQuery(ctx context.Context, dbID string, sql string) (*QueryResult, error) {
	// 1. Get managed DB.
	managed, err := e.manager.Get(dbID)
	if err != nil {
		return nil, err
	}

	// 2. Enforce operation permissions.
	if err := e.enforcer.Enforce(managed.Config, sql); err != nil {
		return nil, err
	}

	// 3. Inject limit.
	limitedSQL, err := e.limiter.InjectLimit(sql, managed.Config.Type, managed.Config.MaxRows)
	if err != nil {
		return nil, &ExecutionError{
			DatabaseID: dbID,
			SQL:        truncateSQL(sql),
			Cause:      fmt.Errorf("injecting limit: %w", err),
		}
	}

	// 4. Wrap with timeout.
	timeout := managed.Config.GetReadTimeout()
	ctx, cancel := safeguard.WrapWithTimeout(ctx, timeout)
	defer cancel()

	// 5. Execute query.
	rows, err := managed.DB.QueryContext(ctx, limitedSQL)
	if err != nil {
		return nil, &ExecutionError{
			DatabaseID: dbID,
			SQL:        truncateSQL(sql),
			Cause:      safeguard.IsTimeoutError(err, dbID, timeout),
		}
	}
	defer rows.Close()

	// 6. Scan results.
	result, err := scanRows(rows)
	if err != nil {
		return nil, &ExecutionError{
			DatabaseID: dbID,
			SQL:        truncateSQL(sql),
			Cause:      err,
		}
	}

	// 7. Apply data masking.
	if e.masker != nil && len(managed.Config.Masking.Rules) > 0 {
		colNames := make([]string, len(result.Columns))
		for i, c := range result.Columns {
			colNames[i] = c.Name
		}
		if err := e.masker.MaskRows(colNames, result.Rows, managed.Config.Masking.Rules); err != nil {
			return nil, &ExecutionError{
				DatabaseID: dbID,
				SQL:        truncateSQL(sql),
				Cause:      fmt.Errorf("masking results: %w", err),
			}
		}
	}

	// 8. Check if truncated.
	if managed.Config.MaxRows > 0 && result.RowCount >= managed.Config.MaxRows {
		result.Truncated = true
	}

	return result, nil
}

// ExecuteMutation runs a mutation (INSERT/UPDATE/DELETE) through the enforcement pipeline.
func (e *Engine) ExecuteMutation(ctx context.Context, dbID string, sql string) (*MutationResult, error) {
	// 1. Get managed DB.
	managed, err := e.manager.Get(dbID)
	if err != nil {
		return nil, err
	}

	// 2. Enforce operation permissions.
	if err := e.enforcer.Enforce(managed.Config, sql); err != nil {
		return nil, err
	}

	// 3. Wrap with timeout.
	timeout := managed.Config.GetReadTimeout()
	ctx, cancel := safeguard.WrapWithTimeout(ctx, timeout)
	defer cancel()

	// 4. Execute.
	result, err := managed.DB.ExecContext(ctx, sql)
	if err != nil {
		return nil, &ExecutionError{
			DatabaseID: dbID,
			SQL:        truncateSQL(sql),
			Cause:      safeguard.IsTimeoutError(err, dbID, timeout),
		}
	}

	// 5. Get rows affected.
	affected, err := result.RowsAffected()
	if err != nil {
		return nil, &ExecutionError{
			DatabaseID: dbID,
			SQL:        truncateSQL(sql),
			Cause:      fmt.Errorf("getting rows affected: %w", err),
		}
	}

	return &MutationResult{
		RowsAffected: affected,
		Message:      fmt.Sprintf("%d row(s) affected", affected),
	}, nil
}

// scanRows scans all rows from a sql.Rows into a QueryResult.
func scanRows(rows *sql.Rows) (*QueryResult, error) {
	columns, err := rows.ColumnTypes()
	if err != nil {
		return nil, fmt.Errorf("getting column types: %w", err)
	}

	colInfos := make([]ColumnInfo, len(columns))
	for i, col := range columns {
		colInfos[i] = ColumnInfo{
			Name:     col.Name(),
			TypeName: col.DatabaseTypeName(),
		}
	}

	var resultRows [][]any
	scanDest := make([]any, len(columns))
	for rows.Next() {
		row := make([]any, len(columns))
		for i := range row {
			scanDest[i] = &row[i]
		}
		if err := rows.Scan(scanDest...); err != nil {
			return nil, fmt.Errorf("scanning row: %w", err)
		}
		// Normalize values for consistent output.
		for i, v := range row {
			row[i] = normalizeValue(v)
		}
		resultRows = append(resultRows, row)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterating rows: %w", err)
	}

	return &QueryResult{
		Columns:  colInfos,
		Rows:     resultRows,
		RowCount: len(resultRows),
	}, nil
}

// normalizeValue converts driver-specific types to consistent Go types
// for uniform JSON output.
func normalizeValue(v any) any {
	if v == nil {
		return nil
	}
	switch val := v.(type) {
	case []byte:
		return string(val)
	case time.Time:
		return val.Format(time.RFC3339)
	default:
		return val
	}
}

// FormatAsText returns the result as a human-readable text table.
func (r *QueryResult) FormatAsText() string {
	if len(r.Columns) == 0 {
		return "(no columns)"
	}

	// Calculate column widths.
	widths := make([]int, len(r.Columns))
	for i, col := range r.Columns {
		widths[i] = len(col.Name)
	}
	for _, row := range r.Rows {
		for i, val := range row {
			s := formatValue(val)
			if len(s) > widths[i] {
				widths[i] = len(s)
			}
		}
	}

	var b strings.Builder

	// Header row.
	for i, col := range r.Columns {
		if i > 0 {
			b.WriteString(" | ")
		}
		b.WriteString(padRight(col.Name, widths[i]))
	}
	b.WriteString("\n")

	// Separator.
	for i, w := range widths {
		if i > 0 {
			b.WriteString("-+-")
		}
		b.WriteString(strings.Repeat("-", w))
	}
	b.WriteString("\n")

	// Data rows.
	for _, row := range r.Rows {
		for i, val := range row {
			if i > 0 {
				b.WriteString(" | ")
			}
			b.WriteString(padRight(formatValue(val), widths[i]))
		}
		b.WriteString("\n")
	}

	// Footer.
	b.WriteString(fmt.Sprintf("(%d row(s))", r.RowCount))
	if r.Truncated {
		b.WriteString(" [truncated]")
	}

	return b.String()
}

// FormatAsJSON returns the result as a JSON array of objects.
func (r *QueryResult) FormatAsJSON() (string, error) {
	objects := make([]map[string]any, 0, len(r.Rows))
	for _, row := range r.Rows {
		obj := make(map[string]any, len(r.Columns))
		for i, col := range r.Columns {
			obj[col.Name] = row[i]
		}
		objects = append(objects, obj)
	}

	data, err := json.Marshal(objects)
	if err != nil {
		return "", fmt.Errorf("marshaling result to JSON: %w", err)
	}
	return string(data), nil
}

// formatValue converts a value to its string representation for text output.
func formatValue(v any) string {
	if v == nil {
		return "NULL"
	}
	return fmt.Sprintf("%v", v)
}

// padRight pads a string with spaces to the given width.
func padRight(s string, width int) string {
	if len(s) >= width {
		return s
	}
	return s + strings.Repeat(" ", width-len(s))
}
