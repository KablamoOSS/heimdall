package resources

import (
	"context"
	"encoding/json"
	"fmt"

	gomcp "github.com/mark3labs/mcp-go/mcp"

	"github.com/kablamo/heimdall/internal/config"
	"github.com/kablamo/heimdall/internal/database"
	"github.com/kablamo/heimdall/internal/execution"
	heimdallmcp "github.com/kablamo/heimdall/internal/mcp"
	"github.com/kablamo/heimdall/internal/tools"
)

// RegisterSchemaResource registers a schema resource for the given database.
// The resource URI is "<dbID>://schema" and returns the database schema as JSON.
func RegisterSchemaResource(srv *heimdallmcp.Server, dbConfig config.DatabaseConfig, manager *database.Manager) {
	uri := fmt.Sprintf("%s://schema", dbConfig.ID)

	resource := gomcp.NewResource(uri, fmt.Sprintf("%s schema", dbConfig.ID),
		gomcp.WithResourceDescription(fmt.Sprintf(
			"Database schema for '%s' including tables and columns", dbConfig.ID,
		)),
		gomcp.WithMIMEType("application/json"),
	)

	handler := createSchemaHandler(dbConfig, manager)

	srv.RegisterResource(heimdallmcp.ResourceDefinition{
		Resource: resource,
		Handler:  handler,
	})
}

func createSchemaHandler(dbConfig config.DatabaseConfig, manager *database.Manager) heimdallmcp.ResourceHandler {
	return func(ctx context.Context, req gomcp.ReadResourceRequest) ([]gomcp.ResourceContents, error) {
		uri := fmt.Sprintf("%s://schema", dbConfig.ID)

		schema, err := tools.GetSchema(ctx, dbConfig, manager)
		if err != nil {
			return nil, fmt.Errorf("reading schema for %s: %w", dbConfig.ID, err)
		}

		data, err := json.Marshal(schema)
		if err != nil {
			return nil, fmt.Errorf("marshaling schema: %w", err)
		}

		return []gomcp.ResourceContents{
			gomcp.TextResourceContents{
				URI:      uri,
				MIMEType: "application/json",
				Text:     string(data),
			},
		}, nil
	}
}

// RegisterQueryResource registers a custom query resource for the given database.
// The resource URI is "<dbID>://<resourceName>" and executes the pre-defined SQL.
func RegisterQueryResource(srv *heimdallmcp.Server, dbConfig config.DatabaseConfig, resCfg config.ResourceConfig, engine *execution.Engine) {
	uri := fmt.Sprintf("%s://%s", dbConfig.ID, resCfg.Name)

	desc := resCfg.Description
	if desc == "" {
		desc = fmt.Sprintf("Custom query resource '%s' for database '%s'", resCfg.Name, dbConfig.ID)
	}

	resource := gomcp.NewResource(uri, fmt.Sprintf("%s %s", dbConfig.ID, resCfg.Name),
		gomcp.WithResourceDescription(desc),
		gomcp.WithMIMEType("application/json"),
	)

	handler := createQueryHandler(dbConfig, resCfg, engine)

	srv.RegisterResource(heimdallmcp.ResourceDefinition{
		Resource: resource,
		Handler:  handler,
	})
}

func createQueryHandler(dbConfig config.DatabaseConfig, resCfg config.ResourceConfig, engine *execution.Engine) heimdallmcp.ResourceHandler {
	return func(ctx context.Context, req gomcp.ReadResourceRequest) ([]gomcp.ResourceContents, error) {
		uri := fmt.Sprintf("%s://%s", dbConfig.ID, resCfg.Name)

		result, err := engine.ExecuteQuery(ctx, dbConfig.ID, resCfg.SQL)
		if err != nil {
			return nil, fmt.Errorf("executing resource query %q on %s: %w", resCfg.Name, dbConfig.ID, err)
		}

		jsonStr, err := result.FormatAsJSON()
		if err != nil {
			return nil, fmt.Errorf("formatting resource result: %w", err)
		}

		return []gomcp.ResourceContents{
			gomcp.TextResourceContents{
				URI:      uri,
				MIMEType: "application/json",
				Text:     jsonStr,
			},
		}, nil
	}
}

// RegisterAll registers schema and custom query resources for all configured databases.
func RegisterAll(srv *heimdallmcp.Server, cfg *config.Config, manager *database.Manager, engine *execution.Engine) {
	for _, dbCfg := range cfg.Databases {
		RegisterSchemaResource(srv, dbCfg, manager)

		for _, resCfg := range dbCfg.Resources {
			RegisterQueryResource(srv, dbCfg, resCfg, engine)
		}
	}
}
