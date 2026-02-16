# CLAUDE.md

This file provides guidance to Claude Code when working with this repository.

## Project Overview

Heimdall is a Universal Multi-Database MCP (Model Context Protocol) Server written in Go. It acts as a governed middleware layer between AI models and databases, enforcing granular permissions, data masking, and query safety via AST analysis.

## Key Constraints

- **Zero-CGO:** Statically linked binary with no C dependencies. Only pure Go database drivers (pgx, go-sql-driver/mysql, go-mssqldb, go-ora, modernc.org/sqlite).
- **stdio protocol:** `stdout` is exclusively reserved for JSON-RPC (MCP) communication. All logging goes to `stderr`.
- **Cross-platform:** Cross-compiles for Mac, Windows, and Linux from a single build.

## Build & Development Commands

```bash
go build -o heimdall ./cmd/heimdall       # Build the binary
go test ./...                              # Run all unit tests
go test ./internal/safeguard/...           # Run tests for a specific package
go test -run TestName ./internal/...       # Run a single test
go vet ./...                               # Static analysis
go test -tags integration ./integration/...                          # All integration tests (requires Docker)
go test -tags integration -run TestPostgres ./integration/...        # Single-dialect integration tests
```

## Architecture

### Package Map

| Package | Responsibility |
|---------|---------------|
| `cmd/heimdall` | Entry point, CLI flags (`-config`, `-verify`, `-version`), server bootstrap |
| `internal/config` | YAML parsing, validation, default inheritance, env var expansion |
| `internal/database` | `Dialect` interface, driver registry, `Manager` (connection pooling), read-only session enforcement |
| `internal/safeguard` | `Analyzer` (SQL AST), `Enforcer` (operation/table whitelist), `Limiter` (auto-limit injection), timeout wrapping |
| `internal/execution` | `Engine` orchestrates the full middleware pipeline: enforce → limit → timeout → execute → mask |
| `internal/masking` | `Masker` applies redaction (`[REDACTED]`) or salted SHA-256 hashing to result columns |
| `internal/mcp` | Wraps `mcp-go` library, registers tools/resources, serves JSON-RPC over stdio |
| `internal/tools` | Dynamic tool registration: `inspect_<id>`, `read_<id>`, `task_<id>` |
| `internal/resources` | MCP resource endpoints: `<id>://schema`, `<id>://<resource_name>` |
| `internal/verify` | `--verify` health check: pings all databases, reports JSON + summary to stderr |

### MCP Library

Uses `github.com/mark3labs/mcp-go` (v0.44.0). The `internal/mcp.Server` wraps `mcp-go`'s `MCPServer` to add logging and resource capabilities.

### SQL Parser

Uses `github.com/xwb1989/sqlparser` (vitess-based). The `safeguard.Analyzer` parses SQL into AST to determine statement type and extract table names. Falls back to keyword detection for SQL the parser can't handle.

### Dynamic Tool Generation

For each configured database (`id`), the server registers:
- `inspect_<id>` — schema introspection; if >50 tables, returns table-name list only with filter hint (token economy)
- `read_<id>` — SELECT-only queries (only if SELECT in `allowed_operations`)
- `task_<id>` — mutation queries (only if non-SELECT operations allowed)

### Execution Pipeline (read path)

1. Enforce operation + table allow-list (`safeguard.Enforcer`)
2. Inject row limit (`safeguard.Limiter` — dialect-aware: `LIMIT`, `TOP`, `FETCH FIRST`)
3. Wrap with context timeout (`safeguard.WrapWithTimeout`)
4. Execute query on managed connection
5. Scan rows
6. Apply data masking (`masking.Masker`)
7. Return result with truncation flag

### Database Dialect Registry

The `database` package uses a registry pattern. Each dialect implements:
- `DriverName()` — Go SQL driver name
- `NormalizeDSN()` — DSN transformation
- `ReadOnlySessionSQL()` — SQL to set connection read-only (empty if unsupported)
- `PingQuery()` — health check query
- `LimitSQL(n)` — dialect-specific limit clause

Connection pool defaults: MaxOpenConns=5, MaxIdleConns=2, MaxLifetime=5min.

## Key Patterns

- **Error types:** `safeguard` defines `PermissionDeniedError`, `MultiStatementError`, `TableNotAllowedError`, `QueryTimeoutError`. Use `errors.As()` to match.
- **Config flow:** `config.Load()` → `ApplyDefaults()` → `Validate()` → passed to `database.NewManager()` → per-database config passed to tool/resource registration.
- **Tool registration:** Each `Register*Tool()` function takes the MCP server, database config, and engine/manager. Tools are registered in a loop over `cfg.Databases` in `main.go`.
- **Masking salt:** First non-empty `masking.salt` from any database config is used globally. If none configured, a random salt is generated (with a warning log).
- **Testing:** Unit tests use table-driven patterns alongside implementation. Integration tests (`//go:build integration`) use `testcontainers-go` with real Postgres, MySQL, MSSQL, Oracle, and SQLite. Helper functions in `integration/helpers_test.go` provide container setup, seeding, and config builders.

## Gotchas

- **stdout is sacred:** Any `fmt.Println` or log output to stdout will corrupt the MCP JSON-RPC stream. Always use `slog` (configured for stderr) or `fmt.Fprint(os.Stderr, ...)`.
- **Multi-statement rejection:** The enforcer rejects queries containing multiple statements (semicolon-separated). This is a security measure, not a bug.
- **MSSQL read-only:** MSSQL and Oracle don't support connection-level read-only mode. The `ReadOnlySessionSQL()` returns empty string for these dialects — enforcement relies solely on the AST-based enforcer.
- **Limit injection edge cases:** The limiter handles subquery parentheses depth tracking and UNION queries (MSSQL wraps in a subquery with TOP). Existing LIMIT/TOP/FETCH clauses above `max_rows` are replaced.
- **Comment stripping:** The analyzer strips SQL comments (`--` and `/* */`) before parsing as a security measure against comment-based injection tricks.
- **Version output goes to stderr:** `heimdall -version` prints to stderr (not stdout) to maintain the stdout-is-MCP-only contract.
