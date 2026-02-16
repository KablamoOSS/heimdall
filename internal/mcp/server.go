package mcp

import (
	"context"
	"io"
	"log"
	"log/slog"
	"os"

	gomcp "github.com/mark3labs/mcp-go/mcp"
	mcpserver "github.com/mark3labs/mcp-go/server"
)

// ToolHandler is the function signature for handling MCP tool calls.
type ToolHandler func(ctx context.Context, request gomcp.CallToolRequest) (*gomcp.CallToolResult, error)

// ResourceHandler is the function signature for handling MCP resource reads.
type ResourceHandler func(ctx context.Context, request gomcp.ReadResourceRequest) ([]gomcp.ResourceContents, error)

// ToolDefinition describes a tool to register with the MCP server.
type ToolDefinition struct {
	Tool    gomcp.Tool
	Handler ToolHandler
}

// ResourceDefinition describes a resource to register with the MCP server.
type ResourceDefinition struct {
	Resource gomcp.Resource
	Handler  ResourceHandler
}

// Server wraps the mcp-go MCPServer and stdio transport.
type Server struct {
	mcpServer *mcpserver.MCPServer
	logger    *slog.Logger
}

// NewServer creates a new MCP server configured with tool and resource capabilities.
func NewServer(name, version string, logger *slog.Logger) *Server {
	if logger == nil {
		logger = NewStderrLogger("info")
	}

	srv := mcpserver.NewMCPServer(name, version,
		mcpserver.WithToolCapabilities(true),
		mcpserver.WithResourceCapabilities(false, true),
		mcpserver.WithLogging(),
	)

	return &Server{
		mcpServer: srv,
		logger:    logger,
	}
}

// RegisterTool adds a tool to the MCP server.
func (s *Server) RegisterTool(def ToolDefinition) {
	s.mcpServer.AddTool(def.Tool, mcpserver.ToolHandlerFunc(def.Handler))
	s.logger.Info("registered tool", "name", def.Tool.Name)
}

// RegisterResource adds a resource to the MCP server.
func (s *Server) RegisterResource(def ResourceDefinition) {
	s.mcpServer.AddResource(def.Resource, mcpserver.ResourceHandlerFunc(def.Handler))
	s.logger.Info("registered resource", "uri", def.Resource.URI)
}

// Serve starts the MCP server on stdin/stdout and blocks until ctx is cancelled
// or the client disconnects. All log output goes to stderr.
func (s *Server) Serve(ctx context.Context) error {
	return s.ServeIO(ctx, os.Stdin, os.Stdout)
}

// ServeIO starts the MCP server on the provided reader/writer and blocks until
// ctx is cancelled or the client disconnects. This is useful for testing.
func (s *Server) ServeIO(ctx context.Context, stdin io.Reader, stdout io.Writer) error {
	stdio := mcpserver.NewStdioServer(s.mcpServer)
	stdio.SetErrorLogger(log.New(os.Stderr, "", 0))

	s.logger.Info("MCP server listening on stdio")
	return stdio.Listen(ctx, stdin, stdout)
}

// MCPServer returns the underlying mcp-go server for advanced usage.
func (s *Server) MCPServer() *mcpserver.MCPServer {
	return s.mcpServer
}

// NewStderrLogger creates an slog.Logger that writes to stderr at the given level.
func NewStderrLogger(level string) *slog.Logger {
	var lvl slog.Level
	switch level {
	case "debug":
		lvl = slog.LevelDebug
	case "warn":
		lvl = slog.LevelWarn
	case "error":
		lvl = slog.LevelError
	default:
		lvl = slog.LevelInfo
	}

	handler := slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{
		Level: lvl,
	})
	return slog.New(handler)
}
