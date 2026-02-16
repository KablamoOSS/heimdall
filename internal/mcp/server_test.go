package mcp

import (
	"context"
	"io"
	"testing"

	gomcp "github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/client"
	"github.com/mark3labs/mcp-go/client/transport"
)

func TestNewServer(t *testing.T) {
	srv := NewServer("test-server", "1.0.0", nil)
	if srv == nil {
		t.Fatal("NewServer returned nil")
	}
	if srv.mcpServer == nil {
		t.Fatal("mcpServer is nil")
	}
	if srv.logger == nil {
		t.Fatal("logger is nil")
	}
}

func TestNewServerWithLogger(t *testing.T) {
	logger := NewStderrLogger("debug")
	srv := NewServer("test-server", "1.0.0", logger)
	if srv.logger != logger {
		t.Fatal("expected custom logger to be used")
	}
}

func TestRegisterTool(t *testing.T) {
	srv := NewServer("test-server", "1.0.0", nil)

	tool := gomcp.NewTool("echo",
		gomcp.WithDescription("echoes input back"),
		gomcp.WithString("message", gomcp.Required(), gomcp.Description("message to echo")),
	)

	srv.RegisterTool(ToolDefinition{
		Tool: tool,
		Handler: func(ctx context.Context, req gomcp.CallToolRequest) (*gomcp.CallToolResult, error) {
			return gomcp.NewToolResultText("echo"), nil
		},
	})

	tools := srv.MCPServer().ListTools()
	if _, ok := tools["echo"]; !ok {
		t.Fatal("tool 'echo' not found in registered tools")
	}
}

func TestRegisterResource(t *testing.T) {
	srv := NewServer("test-server", "1.0.0", nil)

	resource := gomcp.NewResource("heimdall://version", "version",
		gomcp.WithResourceDescription("server version"),
		gomcp.WithMIMEType("text/plain"),
	)

	srv.RegisterResource(ResourceDefinition{
		Resource: resource,
		Handler: func(ctx context.Context, req gomcp.ReadResourceRequest) ([]gomcp.ResourceContents, error) {
			return []gomcp.ResourceContents{
				gomcp.TextResourceContents{
					URI:      "heimdall://version",
					MIMEType: "text/plain",
					Text:     "1.0.0",
				},
			}, nil
		},
	})
}

// startTestServer sets up piped IO and runs the MCP server, returning a connected client.
func startTestServer(t *testing.T, srv *Server) *client.Client {
	t.Helper()

	// Create pipes: server reads from serverReader, writes to serverWriter
	// Client reads from clientReader, writes to clientWriter
	serverReader, clientWriter := io.Pipe()
	clientReader, serverWriter := io.Pipe()

	ctx, cancel := context.WithCancel(context.Background())

	// Start the server in a goroutine
	errCh := make(chan error, 1)
	go func() {
		errCh <- srv.ServeIO(ctx, serverReader, serverWriter)
	}()

	t.Cleanup(func() {
		cancel()
		clientWriter.Close()
		clientReader.Close()
		// Wait for server to stop
		<-errCh
	})

	// Create a client using the IO transport
	tr := transport.NewIO(clientReader, clientWriter, nil)
	if err := tr.Start(ctx); err != nil {
		t.Fatalf("failed to start transport: %v", err)
	}
	t.Cleanup(func() { tr.Close() })

	c := client.NewClient(tr)
	return c
}

func TestInitializeHandshake(t *testing.T) {
	srv := NewServer("heimdall", "1.0.0", NewStderrLogger("error"))
	c := startTestServer(t, srv)

	ctx := context.Background()

	var req gomcp.InitializeRequest
	req.Params.ProtocolVersion = gomcp.LATEST_PROTOCOL_VERSION
	req.Params.ClientInfo = gomcp.Implementation{
		Name:    "test-client",
		Version: "1.0.0",
	}

	result, err := c.Initialize(ctx, req)
	if err != nil {
		t.Fatalf("Initialize failed: %v", err)
	}

	if result.ServerInfo.Name != "heimdall" {
		t.Errorf("expected server name 'heimdall', got %q", result.ServerInfo.Name)
	}
	if result.ServerInfo.Version != "1.0.0" {
		t.Errorf("expected server version '1.0.0', got %q", result.ServerInfo.Version)
	}
	if result.Capabilities.Tools == nil {
		t.Error("expected tools capability to be set")
	}
	if result.Capabilities.Resources == nil {
		t.Error("expected resources capability to be set")
	}
}

func TestToolListAfterRegistration(t *testing.T) {
	srv := NewServer("heimdall", "1.0.0", NewStderrLogger("error"))

	tool := gomcp.NewTool("dummy_tool",
		gomcp.WithDescription("a dummy tool for testing"),
		gomcp.WithString("input", gomcp.Required(), gomcp.Description("test input")),
	)

	srv.RegisterTool(ToolDefinition{
		Tool: tool,
		Handler: func(ctx context.Context, req gomcp.CallToolRequest) (*gomcp.CallToolResult, error) {
			return gomcp.NewToolResultText("dummy result"), nil
		},
	})

	c := startTestServer(t, srv)
	ctx := context.Background()

	// Initialize the client first
	var initReq gomcp.InitializeRequest
	initReq.Params.ProtocolVersion = gomcp.LATEST_PROTOCOL_VERSION
	initReq.Params.ClientInfo = gomcp.Implementation{Name: "test", Version: "1.0.0"}
	if _, err := c.Initialize(ctx, initReq); err != nil {
		t.Fatalf("Initialize failed: %v", err)
	}

	// List tools
	toolsResult, err := c.ListTools(ctx, gomcp.ListToolsRequest{})
	if err != nil {
		t.Fatalf("ListTools failed: %v", err)
	}

	found := false
	for _, tt := range toolsResult.Tools {
		if tt.Name == "dummy_tool" {
			found = true
			if tt.Description != "a dummy tool for testing" {
				t.Errorf("unexpected description: %q", tt.Description)
			}
			break
		}
	}
	if !found {
		t.Error("registered tool 'dummy_tool' not found in tools/list response")
	}
}

func TestToolCall(t *testing.T) {
	srv := NewServer("heimdall", "1.0.0", NewStderrLogger("error"))

	tool := gomcp.NewTool("echo",
		gomcp.WithDescription("echoes input"),
		gomcp.WithString("message", gomcp.Required(), gomcp.Description("message")),
	)

	srv.RegisterTool(ToolDefinition{
		Tool: tool,
		Handler: func(ctx context.Context, req gomcp.CallToolRequest) (*gomcp.CallToolResult, error) {
			msg, _ := req.RequireString("message")
			return gomcp.NewToolResultText(msg), nil
		},
	})

	c := startTestServer(t, srv)
	ctx := context.Background()

	var initReq gomcp.InitializeRequest
	initReq.Params.ProtocolVersion = gomcp.LATEST_PROTOCOL_VERSION
	initReq.Params.ClientInfo = gomcp.Implementation{Name: "test", Version: "1.0.0"}
	if _, err := c.Initialize(ctx, initReq); err != nil {
		t.Fatalf("Initialize failed: %v", err)
	}

	callReq := gomcp.CallToolRequest{}
	callReq.Params.Name = "echo"
	callReq.Params.Arguments = map[string]any{"message": "hello world"}

	result, err := c.CallTool(ctx, callReq)
	if err != nil {
		t.Fatalf("CallTool failed: %v", err)
	}

	if len(result.Content) == 0 {
		t.Fatal("expected content in tool result")
	}

	tc, ok := gomcp.AsTextContent(result.Content[0])
	if !ok {
		t.Fatal("expected TextContent")
	}
	if tc.Text != "hello world" {
		t.Errorf("expected 'hello world', got %q", tc.Text)
	}
}

func TestNewStderrLogger(t *testing.T) {
	for _, level := range []string{"debug", "info", "warn", "error", "unknown"} {
		logger := NewStderrLogger(level)
		if logger == nil {
			t.Errorf("NewStderrLogger(%q) returned nil", level)
		}
	}
}
