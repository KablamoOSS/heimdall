package tools

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"

	gomcp "github.com/mark3labs/mcp-go/mcp"

	"github.com/kablamo/heimdall/internal/config"
	"github.com/kablamo/heimdall/internal/database"
	heimdallmcp "github.com/kablamo/heimdall/internal/mcp"
)

const tableCountThreshold = 50

// SchemaColumn describes a single column in a table schema.
type SchemaColumn struct {
	Name     string `json:"name"`
	Type     string `json:"type"`
	Nullable bool   `json:"nullable"`
	Masked   string `json:"masked,omitempty"`
}

// SchemaTable describes a table and its columns.
type SchemaTable struct {
	Name    string         `json:"name"`
	Columns []SchemaColumn `json:"columns"`
}

// SummaryResponse is returned when there are too many tables for full detail.
type SummaryResponse struct {
	Database   string   `json:"database"`
	TableCount int      `json:"table_count"`
	Tables     []string `json:"tables"`
	Message    string   `json:"message"`
}

// DetailedResponse is returned with full column details.
type DetailedResponse struct {
	Database string        `json:"database"`
	Tables   []SchemaTable `json:"tables"`
}

// GetSchema returns the database schema as a DetailedResponse, applying
// allow-list filtering and masking annotations. This is shared between the
// inspect tool and the schema resource endpoint.
func GetSchema(ctx context.Context, dbConfig config.DatabaseConfig, manager *database.Manager) (*DetailedResponse, error) {
	mdb, err := manager.Get(dbConfig.ID)
	if err != nil {
		return nil, fmt.Errorf("database error: %w", err)
	}

	tables, err := listTables(ctx, mdb.DB, dbConfig.Type)
	if err != nil {
		return nil, fmt.Errorf("failed to list tables: %w", err)
	}

	tables = filterByAllowList(tables, dbConfig.AllowList)

	return detailedSchema(ctx, mdb.DB, dbConfig, tables)
}

// RegisterInspectTool registers an inspect_<id> tool for the given database.
func RegisterInspectTool(srv *heimdallmcp.Server, dbConfig config.DatabaseConfig, manager *database.Manager) {
	toolName := fmt.Sprintf("inspect_%s", dbConfig.ID)

	tool := gomcp.NewTool(toolName,
		gomcp.WithDescription(fmt.Sprintf(
			"Inspect the schema of database '%s'. Returns table names and column details. Use table_name_filter for large schemas.",
			dbConfig.ID,
		)),
		gomcp.WithString("table_name_filter",
			gomcp.Description("Optional filter to show schema for specific tables. Supports exact names or patterns like 'trans*'."),
		),
	)

	handler := createInspectHandler(dbConfig, manager)

	srv.RegisterTool(heimdallmcp.ToolDefinition{
		Tool:    tool,
		Handler: handler,
	})
}

func createInspectHandler(dbConfig config.DatabaseConfig, manager *database.Manager) heimdallmcp.ToolHandler {
	return func(ctx context.Context, req gomcp.CallToolRequest) (*gomcp.CallToolResult, error) {
		tableFilter := req.GetString("table_name_filter", "")

		mdb, err := manager.Get(dbConfig.ID)
		if err != nil {
			return gomcp.NewToolResultError(fmt.Sprintf("database error: %v", err)), nil
		}

		// Get list of all tables.
		tables, err := listTables(ctx, mdb.DB, dbConfig.Type)
		if err != nil {
			return gomcp.NewToolResultError(fmt.Sprintf("failed to list tables: %v", err)), nil
		}

		// Apply allow-list filter.
		tables = filterByAllowList(tables, dbConfig.AllowList)

		// If filter is provided, return detailed schema for matching tables.
		if tableFilter != "" {
			filtered := matchTables(tables, tableFilter)
			result, err := detailedSchema(ctx, mdb.DB, dbConfig, filtered)
			if err != nil {
				return gomcp.NewToolResultError(fmt.Sprintf("schema query error: %v", err)), nil
			}
			data, _ := json.Marshal(result)
			return gomcp.NewToolResultText(string(data)), nil
		}

		// If table count exceeds threshold, return summary only.
		if len(tables) > tableCountThreshold {
			summary := tableSummary(dbConfig.ID, tables)
			data, _ := json.Marshal(summary)
			return gomcp.NewToolResultText(string(data)), nil
		}

		// Otherwise return full detailed schema.
		result, err := detailedSchema(ctx, mdb.DB, dbConfig, tables)
		if err != nil {
			return gomcp.NewToolResultError(fmt.Sprintf("schema query error: %v", err)), nil
		}
		data, _ := json.Marshal(result)
		return gomcp.NewToolResultText(string(data)), nil
	}
}

// listTables returns all user tables from the database using dialect-specific queries.
func listTables(ctx context.Context, db *sql.DB, dbType string) ([]string, error) {
	var query string
	switch dbType {
	case "postgres":
		query = `SELECT table_name FROM information_schema.tables
			WHERE table_schema = 'public' AND table_type = 'BASE TABLE'
			ORDER BY table_name`
	case "mysql":
		query = `SELECT table_name FROM information_schema.tables
			WHERE table_schema = DATABASE() AND table_type = 'BASE TABLE'
			ORDER BY table_name`
	case "mssql":
		query = `SELECT TABLE_NAME FROM INFORMATION_SCHEMA.TABLES
			WHERE TABLE_TYPE = 'BASE TABLE'
			ORDER BY TABLE_NAME`
	case "oracle":
		query = `SELECT table_name FROM user_tables ORDER BY table_name`
	case "sqlite":
		query = `SELECT name FROM sqlite_master WHERE type='table' AND name NOT LIKE 'sqlite_%' ORDER BY name`
	default:
		return nil, fmt.Errorf("unsupported database type: %s", dbType)
	}

	rows, err := db.QueryContext(ctx, query)
	if err != nil {
		return nil, fmt.Errorf("querying tables: %w", err)
	}
	defer rows.Close()

	var tables []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, fmt.Errorf("scanning table name: %w", err)
		}
		// Oracle returns uppercase names; normalize to lowercase for consistency.
		if dbType == "oracle" {
			name = strings.ToLower(name)
		}
		tables = append(tables, name)
	}
	return tables, rows.Err()
}

// listColumns returns column information for a specific table.
func listColumns(ctx context.Context, db *sql.DB, dbType string, tableName string) ([]SchemaColumn, error) {
	switch dbType {
	case "sqlite":
		return listColumnsSQLite(ctx, db, tableName)
	case "oracle":
		return listColumnsOracle(ctx, db, tableName)
	default:
		return listColumnsInfoSchema(ctx, db, dbType, tableName)
	}
}

// listColumnsInfoSchema queries information_schema.columns (postgres, mysql, mssql).
func listColumnsInfoSchema(ctx context.Context, db *sql.DB, dbType string, tableName string) ([]SchemaColumn, error) {
	var query string
	switch dbType {
	case "postgres":
		query = `SELECT column_name, data_type, is_nullable, column_default
			FROM information_schema.columns
			WHERE table_schema = 'public' AND table_name = $1
			ORDER BY ordinal_position`
	case "mysql":
		query = `SELECT column_name, data_type, is_nullable, column_default
			FROM information_schema.columns
			WHERE table_schema = DATABASE() AND table_name = ?
			ORDER BY ordinal_position`
	case "mssql":
		query = `SELECT COLUMN_NAME, DATA_TYPE, IS_NULLABLE, COLUMN_DEFAULT
			FROM INFORMATION_SCHEMA.COLUMNS WHERE TABLE_NAME = @p1
			ORDER BY ORDINAL_POSITION`
	default:
		return nil, fmt.Errorf("unsupported database type for info_schema: %s", dbType)
	}

	rows, err := db.QueryContext(ctx, query, tableName)
	if err != nil {
		return nil, fmt.Errorf("querying columns for %s: %w", tableName, err)
	}
	defer rows.Close()

	var columns []SchemaColumn
	for rows.Next() {
		var name, dataType, isNullable string
		var colDefault sql.NullString
		if err := rows.Scan(&name, &dataType, &isNullable, &colDefault); err != nil {
			return nil, fmt.Errorf("scanning column info: %w", err)
		}
		columns = append(columns, SchemaColumn{
			Name:     name,
			Type:     dataType,
			Nullable: strings.EqualFold(isNullable, "YES"),
		})
	}
	return columns, rows.Err()
}

// listColumnsOracle queries user_tab_columns for Oracle.
func listColumnsOracle(ctx context.Context, db *sql.DB, tableName string) ([]SchemaColumn, error) {
	query := `SELECT column_name, data_type, nullable, data_default
		FROM user_tab_columns WHERE table_name = :1 ORDER BY column_id`

	// Oracle stores table names in uppercase.
	rows, err := db.QueryContext(ctx, query, strings.ToUpper(tableName))
	if err != nil {
		return nil, fmt.Errorf("querying columns for %s: %w", tableName, err)
	}
	defer rows.Close()

	var columns []SchemaColumn
	for rows.Next() {
		var name, dataType, nullable string
		var colDefault sql.NullString
		if err := rows.Scan(&name, &dataType, &nullable, &colDefault); err != nil {
			return nil, fmt.Errorf("scanning column info: %w", err)
		}
		columns = append(columns, SchemaColumn{
			Name:     strings.ToLower(name),
			Type:     strings.ToLower(dataType),
			Nullable: nullable == "Y",
		})
	}
	return columns, rows.Err()
}

// listColumnsSQLite uses PRAGMA table_info to get column details.
func listColumnsSQLite(ctx context.Context, db *sql.DB, tableName string) ([]SchemaColumn, error) {
	// PRAGMA table_info returns: cid, name, type, notnull, dflt_value, pk
	query := fmt.Sprintf("PRAGMA table_info('%s')", tableName)
	rows, err := db.QueryContext(ctx, query)
	if err != nil {
		return nil, fmt.Errorf("querying PRAGMA table_info for %s: %w", tableName, err)
	}
	defer rows.Close()

	var columns []SchemaColumn
	for rows.Next() {
		var cid int
		var name, colType string
		var notNull int
		var dfltValue sql.NullString
		var pk int
		if err := rows.Scan(&cid, &name, &colType, &notNull, &dfltValue, &pk); err != nil {
			return nil, fmt.Errorf("scanning PRAGMA table_info: %w", err)
		}
		columns = append(columns, SchemaColumn{
			Name:     name,
			Type:     strings.ToLower(colType),
			Nullable: notNull == 0,
		})
	}
	return columns, rows.Err()
}

// filterByAllowList filters tables to only those in the allow list.
// If the allow list is empty, all tables are returned.
func filterByAllowList(tables []string, allowList []string) []string {
	if len(allowList) == 0 {
		return tables
	}

	allowed := make(map[string]bool, len(allowList))
	for _, a := range allowList {
		allowed[strings.ToLower(a)] = true
	}

	var filtered []string
	for _, t := range tables {
		if allowed[strings.ToLower(t)] {
			filtered = append(filtered, t)
		}
	}
	return filtered
}

// matchTables filters tables by a pattern.
// Supports exact match, prefix match ("trans*"), suffix match ("*log"),
// and substring match ("*account*").
func matchTables(tables []string, filter string) []string {
	lower := strings.ToLower(filter)

	var matched []string
	for _, t := range tables {
		tLower := strings.ToLower(t)
		if matchPattern(tLower, lower) {
			matched = append(matched, t)
		}
	}
	return matched
}

// matchPattern performs simple glob matching with * wildcards.
func matchPattern(name, pattern string) bool {
	// Exact match.
	if pattern == name {
		return true
	}

	// Handle prefix*suffix pattern.
	if strings.Contains(pattern, "*") {
		parts := strings.SplitN(pattern, "*", 2)
		prefix := parts[0]
		suffix := parts[1]

		// "*suffix" or "*middle*" patterns.
		if prefix == "" && suffix == "" {
			return true
		}
		if prefix == "" {
			// *suffix — could also be *middle* if suffix contains another *.
			if strings.Contains(suffix, "*") {
				innerParts := strings.SplitN(suffix, "*", 2)
				return strings.Contains(name, innerParts[0]) && strings.HasSuffix(name, innerParts[1])
			}
			return strings.HasSuffix(name, suffix) || strings.Contains(name, suffix)
		}
		if suffix == "" {
			return strings.HasPrefix(name, prefix)
		}
		return strings.HasPrefix(name, prefix) && strings.HasSuffix(name, suffix)
	}

	return false
}

// tableSummary creates a summary response when there are too many tables.
func tableSummary(dbID string, tables []string) SummaryResponse {
	return SummaryResponse{
		Database:   dbID,
		TableCount: len(tables),
		Tables:     tables,
		Message: fmt.Sprintf(
			"This database has %d tables. To see column details, call inspect_%s with table_name_filter set to a table name or pattern (e.g., 'accounts' or 'trans*').",
			len(tables), dbID,
		),
	}
}

// detailedSchema builds a full schema response with column info and masking annotations.
func detailedSchema(ctx context.Context, db *sql.DB, dbConfig config.DatabaseConfig, tables []string) (*DetailedResponse, error) {
	resp := &DetailedResponse{
		Database: dbConfig.ID,
		Tables:   make([]SchemaTable, 0, len(tables)),
	}

	for _, tableName := range tables {
		columns, err := listColumns(ctx, db, dbConfig.Type, tableName)
		if err != nil {
			return nil, err
		}

		// Annotate columns with masking info.
		maskingRules := dbConfig.GetMaskingRulesForTable(tableName)
		if len(maskingRules) > 0 {
			for i := range columns {
				for _, rule := range maskingRules {
					if strings.EqualFold(columns[i].Name, rule.Column) {
						columns[i].Masked = rule.Action
						break
					}
				}
			}
		}

		resp.Tables = append(resp.Tables, SchemaTable{
			Name:    tableName,
			Columns: columns,
		})
	}

	return resp, nil
}
