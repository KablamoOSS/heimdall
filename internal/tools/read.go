package tools

import (
	"context"
	"encoding/json"
	"fmt"

	gomcp "github.com/mark3labs/mcp-go/mcp"

	"github.com/kablamo/heimdall/internal/config"
	"github.com/kablamo/heimdall/internal/execution"
	heimdallmcp "github.com/kablamo/heimdall/internal/mcp"
)

// RegisterReadTool registers a read_<id> tool for the given database.
// The tool is only registered if SELECT is in allowed_operations.
func RegisterReadTool(srv *heimdallmcp.Server, dbConfig config.DatabaseConfig, engine *execution.Engine) {
	if !dbConfig.HasOperation("SELECT") {
		return
	}

	toolName := fmt.Sprintf("read_%s", dbConfig.ID)

	tool := gomcp.NewTool(toolName,
		gomcp.WithDescription(fmt.Sprintf(
			"Execute a SELECT query on database '%s'. Only SELECT statements are permitted. "+
				"Results are automatically limited to %d rows.",
			dbConfig.ID, dbConfig.MaxRows,
		)),
		gomcp.WithString("sql",
			gomcp.Required(),
			gomcp.Description("The SELECT SQL query to execute."),
		),
	)

	handler := createReadHandler(dbConfig, engine)

	srv.RegisterTool(heimdallmcp.ToolDefinition{
		Tool:    tool,
		Handler: handler,
	})
}

func createReadHandler(dbConfig config.DatabaseConfig, engine *execution.Engine) heimdallmcp.ToolHandler {
	return func(ctx context.Context, req gomcp.CallToolRequest) (*gomcp.CallToolResult, error) {
		sql := req.GetString("sql", "")
		if sql == "" {
			return gomcp.NewToolResultError("'sql' parameter is required"), nil
		}

		result, err := engine.ExecuteQuery(ctx, dbConfig.ID, sql)
		if err != nil {
			return gomcp.NewToolResultError(err.Error()), nil
		}

		response := formatReadResult(dbConfig.ID, dbConfig.MaxRows, result)
		data, _ := json.Marshal(response)
		return gomcp.NewToolResultText(string(data)), nil
	}
}

// formatReadResult converts a QueryResult into a structured JSON response for the LLM.
func formatReadResult(dbID string, maxRows int, result *execution.QueryResult) map[string]any {
	response := map[string]any{
		"success":   true,
		"database":  dbID,
		"row_count": result.RowCount,
		"columns":   formatColumns(result.Columns),
		"rows":      formatRows(result.Columns, result.Rows),
	}

	if result.Truncated {
		response["truncated"] = true
		response["message"] = fmt.Sprintf(
			"Results were limited to %d rows. Add more specific WHERE clauses to narrow results.",
			maxRows,
		)
	}

	return response
}

// formatColumns returns column metadata as a list of objects.
func formatColumns(columns []execution.ColumnInfo) []map[string]string {
	result := make([]map[string]string, len(columns))
	for i, col := range columns {
		result[i] = map[string]string{
			"name": col.Name,
			"type": col.TypeName,
		}
	}
	return result
}

// formatRows returns rows as an array of objects keyed by column name
// for LLM readability.
func formatRows(columns []execution.ColumnInfo, rows [][]any) []map[string]any {
	result := make([]map[string]any, len(rows))
	for i, row := range rows {
		obj := make(map[string]any, len(columns))
		for j, col := range columns {
			obj[col.Name] = row[j]
		}
		result[i] = obj
	}
	return result
}
