package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	gomcp "github.com/mark3labs/mcp-go/mcp"

	"github.com/kablamo/heimdall/internal/config"
	"github.com/kablamo/heimdall/internal/execution"
	heimdallmcp "github.com/kablamo/heimdall/internal/mcp"
)

// RegisterTaskTool registers a task_<id> tool for the given database.
// The tool is only registered if non-SELECT operations are in allowed_operations.
func RegisterTaskTool(srv *heimdallmcp.Server, dbConfig config.DatabaseConfig, engine *execution.Engine) {
	nonSelectOps := getNonSelectOps(dbConfig.AllowedOperations)
	if len(nonSelectOps) == 0 {
		return
	}

	toolName := fmt.Sprintf("task_%s", dbConfig.ID)

	tool := gomcp.NewTool(toolName,
		gomcp.WithDescription(fmt.Sprintf(
			"Execute a data modification query on database '%s'. "+
				"Permitted operations: %s. "+
				"SELECT queries should use read_%s instead.",
			dbConfig.ID,
			strings.Join(nonSelectOps, ", "),
			dbConfig.ID,
		)),
		gomcp.WithString("sql",
			gomcp.Required(),
			gomcp.Description(fmt.Sprintf(
				"The SQL mutation query to execute. Allowed operations: %s.",
				strings.Join(nonSelectOps, ", "),
			)),
		),
	)

	handler := createTaskHandler(dbConfig, engine)

	srv.RegisterTool(heimdallmcp.ToolDefinition{
		Tool:    tool,
		Handler: handler,
	})
}

func createTaskHandler(dbConfig config.DatabaseConfig, engine *execution.Engine) heimdallmcp.ToolHandler {
	return func(ctx context.Context, req gomcp.CallToolRequest) (*gomcp.CallToolResult, error) {
		sql := req.GetString("sql", "")
		if sql == "" {
			return gomcp.NewToolResultError("'sql' parameter is required"), nil
		}

		result, err := engine.ExecuteMutation(ctx, dbConfig.ID, sql)
		if err != nil {
			return gomcp.NewToolResultError(err.Error()), nil
		}

		response := map[string]any{
			"success":       true,
			"database":      dbConfig.ID,
			"rows_affected": result.RowsAffected,
			"message":       result.Message,
		}
		data, _ := json.Marshal(response)
		return gomcp.NewToolResultText(string(data)), nil
	}
}

// getNonSelectOps filters out SELECT from the allowed operations list.
func getNonSelectOps(ops []string) []string {
	var result []string
	for _, op := range ops {
		if strings.ToUpper(op) != "SELECT" {
			result = append(result, strings.ToUpper(op))
		}
	}
	return result
}
