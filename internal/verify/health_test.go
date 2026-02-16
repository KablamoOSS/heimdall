package verify

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/kablamo/heimdall/internal/config"
	"github.com/kablamo/heimdall/internal/database"
)

func sqliteConfig(id, path string) *config.Config {
	return &config.Config{
		Version: "1.0",
		Server:  config.ServerConfig{Port: 3000, LogLevel: "info"},
		Defaults: config.DefaultsConfig{
			ReadTimeout: "30s",
			MaxRows:     1000,
		},
		Databases: []config.DatabaseConfig{
			{
				ID:                id,
				Type:              "sqlite",
				DSN:               path,
				AllowedOperations: []string{"SELECT"},
				ReadTimeout:       "30s",
				MaxRows:           1000,
			},
		},
	}
}

func TestRunHealthCheck_SQLiteOK(t *testing.T) {
	cfg := sqliteConfig("test_db", ":memory:")
	manager, err := database.NewManager(cfg)
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	defer manager.Close()

	report := RunHealthCheck(context.Background(), manager, cfg)

	if !report.AllOK {
		t.Error("expected AllOK to be true")
	}
	if len(report.Results) != 1 {
		t.Fatalf("expected 1 result, got %d", len(report.Results))
	}
	r := report.Results[0]
	if r.ID != "test_db" {
		t.Errorf("expected ID %q, got %q", "test_db", r.ID)
	}
	if r.Type != "sqlite" {
		t.Errorf("expected Type %q, got %q", "sqlite", r.Type)
	}
	if r.Status != "ok" {
		t.Errorf("expected Status %q, got %q", "ok", r.Status)
	}
	if r.Error != "" {
		t.Errorf("expected no error, got %q", r.Error)
	}
	if r.Latency == "" {
		t.Error("expected non-empty latency")
	}
	if report.Timestamp == "" {
		t.Error("expected non-empty timestamp")
	}
}

func TestRunHealthCheck_UnreachableDB(t *testing.T) {
	cfg := &config.Config{
		Version: "1.0",
		Server:  config.ServerConfig{Port: 3000, LogLevel: "info"},
		Defaults: config.DefaultsConfig{
			ReadTimeout: "30s",
			MaxRows:     1000,
		},
		Databases: []config.DatabaseConfig{
			{
				ID:                "ok_db",
				Type:              "sqlite",
				DSN:               ":memory:",
				AllowedOperations: []string{"SELECT"},
				ReadTimeout:       "30s",
				MaxRows:           1000,
			},
			{
				ID:                "bad_db",
				Type:              "sqlite",
				DSN:               "/nonexistent/path/to/db.sqlite",
				AllowedOperations: []string{"SELECT"},
				ReadTimeout:       "30s",
				MaxRows:           1000,
			},
		},
	}

	manager, err := database.NewManager(cfg)
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	defer manager.Close()

	report := RunHealthCheck(context.Background(), manager, cfg)

	if report.AllOK {
		t.Error("expected AllOK to be false")
	}
	if len(report.Results) != 2 {
		t.Fatalf("expected 2 results, got %d", len(report.Results))
	}

	if report.Results[0].Status != "ok" {
		t.Errorf("expected first db to be ok, got %q", report.Results[0].Status)
	}
	if report.Results[1].Status != "error" {
		t.Errorf("expected second db to be error, got %q", report.Results[1].Status)
	}
	if report.Results[1].Error == "" {
		t.Error("expected error message for bad_db")
	}
}

func TestRunHealthCheck_CancelledContext(t *testing.T) {
	cfg := sqliteConfig("test_db", ":memory:")
	manager, err := database.NewManager(cfg)
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	defer manager.Close()

	ctx, cancel := context.WithCancel(context.Background())
	cancel() // cancel immediately

	report := RunHealthCheck(ctx, manager, cfg)

	if report.AllOK {
		t.Error("expected AllOK to be false with cancelled context")
	}
	if report.Results[0].Status != "error" {
		t.Errorf("expected error status, got %q", report.Results[0].Status)
	}
}

func TestWriteReport_JSONFormat(t *testing.T) {
	report := &HealthReport{
		Timestamp: "2025-01-15T10:30:00Z",
		AllOK:     true,
		Results: []DatabaseHealth{
			{
				ID:      "test_db",
				Type:    "sqlite",
				Status:  "ok",
				Latency: "1ms",
			},
		},
	}

	var buf bytes.Buffer
	exitCode := WriteReport(&buf, report)

	if exitCode != 0 {
		t.Errorf("expected exit code 0, got %d", exitCode)
	}

	output := buf.String()

	// JSON and human-readable are separated by a blank line
	parts := strings.SplitN(output, "\n\n", 2)
	if len(parts) < 2 {
		t.Fatalf("expected JSON and summary separated by blank line:\n%s", output)
	}
	jsonStr := strings.TrimSpace(parts[0])

	var parsed HealthReport
	if err := json.Unmarshal([]byte(jsonStr), &parsed); err != nil {
		t.Fatalf("failed to parse JSON: %v\njson: %s", err, jsonStr)
	}
	if parsed.Timestamp != "2025-01-15T10:30:00Z" {
		t.Errorf("unexpected timestamp: %q", parsed.Timestamp)
	}
	if !parsed.AllOK {
		t.Error("expected AllOK true in parsed JSON")
	}
	if len(parsed.Results) != 1 {
		t.Fatalf("expected 1 result, got %d", len(parsed.Results))
	}

	// Check human-readable section
	if !strings.Contains(output, "Database Health Check") {
		t.Error("missing human-readable header")
	}
	if !strings.Contains(output, "1/1 databases healthy") {
		t.Errorf("missing summary line in output:\n%s", output)
	}
}

func TestWriteReport_ExitCodeOnFailure(t *testing.T) {
	report := &HealthReport{
		Timestamp: "2025-01-15T10:30:00Z",
		AllOK:     false,
		Results: []DatabaseHealth{
			{ID: "good_db", Type: "sqlite", Status: "ok", Latency: "1ms"},
			{ID: "bad_db", Type: "postgres", Status: "error", Latency: "5001ms", Error: "connection refused"},
		},
	}

	var buf bytes.Buffer
	exitCode := WriteReport(&buf, report)

	if exitCode != 1 {
		t.Errorf("expected exit code 1, got %d", exitCode)
	}

	output := buf.String()
	if !strings.Contains(output, "FAIL") {
		t.Error("expected FAIL in output for bad database")
	}
	if !strings.Contains(output, "connection refused") {
		t.Error("expected error message in output")
	}
	if !strings.Contains(output, "1/2 databases healthy") {
		t.Errorf("missing summary line in output:\n%s", output)
	}
}

func TestWriteReport_EmptyResults(t *testing.T) {
	report := &HealthReport{
		Timestamp: "2025-01-15T10:30:00Z",
		AllOK:     true,
		Results:   []DatabaseHealth{},
	}

	var buf bytes.Buffer
	exitCode := WriteReport(&buf, report)

	if exitCode != 0 {
		t.Errorf("expected exit code 0, got %d", exitCode)
	}
	if !strings.Contains(buf.String(), "0/0 databases healthy") {
		t.Errorf("unexpected output:\n%s", buf.String())
	}
}
