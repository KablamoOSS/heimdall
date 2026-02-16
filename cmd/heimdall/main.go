package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/kablamo/heimdall/internal/config"
	"github.com/kablamo/heimdall/internal/database"
	"github.com/kablamo/heimdall/internal/execution"
	"github.com/kablamo/heimdall/internal/masking"
	heimdallmcp "github.com/kablamo/heimdall/internal/mcp"
	"github.com/kablamo/heimdall/internal/resources"
	"github.com/kablamo/heimdall/internal/safeguard"
	"github.com/kablamo/heimdall/internal/tools"
	"github.com/kablamo/heimdall/internal/verify"
)

var version = "dev"

func main() {
	showVersion := flag.Bool("version", false, "print version and exit")
	configPath := flag.String("config", "", "path to YAML config file")
	verifyFlag := flag.Bool("verify", false, "verify database connectivity and exit")
	flag.Parse()

	if *showVersion {
		fmt.Fprintln(os.Stderr, "heimdall "+version)
		os.Exit(0)
	}

	if *configPath == "" {
		fmt.Fprintln(os.Stderr, "heimdall "+version+" — no config provided, exiting")
		fmt.Fprintln(os.Stderr, "usage: heimdall -config <path>")
		os.Exit(1)
	}

	cfg, err := config.Load(*configPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}

	logger := heimdallmcp.NewStderrLogger(cfg.Server.LogLevel)

	// Create context that cancels on SIGINT/SIGTERM
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	// Create database manager
	manager, err := database.NewManager(cfg)
	if err != nil {
		logger.Error("failed to create database manager", "error", err)
		os.Exit(1)
	}
	defer manager.Close()

	// --verify mode: ping all databases and report health
	if *verifyFlag {
		report := verify.RunHealthCheck(ctx, manager, cfg)
		os.Exit(verify.WriteReport(os.Stderr, report))
	}

	logger.Info("starting heimdall", "version", version, "databases", len(cfg.Databases))

	// Set read-only session mode where supported (defense-in-depth)
	manager.InitReadOnly(ctx)

	// Create safeguard pipeline
	analyzer := safeguard.NewAnalyzer()
	enforcer := safeguard.NewEnforcer(analyzer)
	limiter := safeguard.NewLimiter(analyzer)

	// Create masker — pick the first non-empty masking salt from databases
	salt := maskingSalt(cfg)
	masker := masking.NewMasker(salt)

	// Create execution engine
	engine := execution.NewEngine(manager, enforcer, limiter, masker)

	// Create MCP server
	srv := heimdallmcp.NewServer("heimdall", version, logger)

	// Register tools for each database
	for _, dbCfg := range cfg.Databases {
		tools.RegisterInspectTool(srv, dbCfg, manager)
		tools.RegisterReadTool(srv, dbCfg, engine)
		tools.RegisterTaskTool(srv, dbCfg, engine)
	}

	// Register resources
	resources.RegisterAll(srv, cfg, manager, engine)

	// Start MCP server (blocks on stdio)
	if err := srv.Serve(ctx); err != nil {
		logger.Error("server error", "error", err)
		os.Exit(1)
	}

	logger.Info("heimdall shut down")
}

// maskingSalt returns the first non-empty masking salt from the database configs.
// If none is configured, returns empty string (the masker will generate a random one).
func maskingSalt(cfg *config.Config) string {
	for _, db := range cfg.Databases {
		if db.Masking.Salt != "" {
			return db.Masking.Salt
		}
	}
	return ""
}
