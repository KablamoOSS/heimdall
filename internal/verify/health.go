package verify

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"time"

	"github.com/kablamo/heimdall/internal/config"
	"github.com/kablamo/heimdall/internal/database"
)

// HealthReport is the structured output of a health check run.
type HealthReport struct {
	Timestamp string           `json:"timestamp"`
	Results   []DatabaseHealth `json:"results"`
	AllOK     bool             `json:"all_ok"`
}

// DatabaseHealth holds the health status of a single database.
type DatabaseHealth struct {
	ID      string `json:"id"`
	Type    string `json:"type"`
	Status  string `json:"status"` // "ok" or "error"
	Latency string `json:"latency"`
	Error   string `json:"error,omitempty"`
}

// RunHealthCheck pings every configured database and returns a report.
func RunHealthCheck(ctx context.Context, manager *database.Manager, cfg *config.Config) *HealthReport {
	report := &HealthReport{
		Timestamp: time.Now().UTC().Format(time.RFC3339),
		AllOK:     true,
	}

	for _, dbCfg := range cfg.Databases {
		health := DatabaseHealth{
			ID:   dbCfg.ID,
			Type: dbCfg.Type,
		}

		pingCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		start := time.Now()
		err := manager.Ping(pingCtx, dbCfg.ID)
		health.Latency = time.Since(start).String()
		cancel()

		if err != nil {
			health.Status = "error"
			health.Error = err.Error()
			report.AllOK = false
		} else {
			health.Status = "ok"
		}

		report.Results = append(report.Results, health)
	}

	return report
}

// WriteReport writes the health report as JSON and a human-readable summary to w.
// Returns the exit code: 0 if all healthy, 1 if any failed.
func WriteReport(w io.Writer, report *HealthReport) int {
	// JSON output
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	_ = enc.Encode(report)

	// Human-readable summary
	fmt.Fprintln(w)
	fmt.Fprintln(w, "Database Health Check")
	fmt.Fprintln(w, "=====================")

	healthy := 0
	for _, r := range report.Results {
		if r.Status == "ok" {
			healthy++
			fmt.Fprintf(w, "  ok    %s (%s) — %s\n", r.ID, r.Type, r.Latency)
		} else {
			fmt.Fprintf(w, "  FAIL  %s (%s) — %s: %s\n", r.ID, r.Type, r.Latency, r.Error)
		}
	}

	fmt.Fprintf(w, "\nResult: %d/%d databases healthy\n", healthy, len(report.Results))

	if report.AllOK {
		return 0
	}
	return 1
}
