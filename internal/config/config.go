package config

import (
	"fmt"
	"io"
	"os"
	"regexp"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// Config is the top-level configuration structure.
type Config struct {
	Version   string           `yaml:"version"`
	Server    ServerConfig     `yaml:"server"`
	Defaults  DefaultsConfig   `yaml:"defaults"`
	Databases []DatabaseConfig `yaml:"databases"`
}

// ServerConfig holds HTTP server settings.
type ServerConfig struct {
	Port     int    `yaml:"port"`
	LogLevel string `yaml:"log_level"`
}

// DefaultsConfig holds default values inherited by databases.
type DefaultsConfig struct {
	ReadTimeout string `yaml:"read_timeout"`
	MaxRows     int    `yaml:"max_rows"`
}

// DatabaseConfig describes a single database connection and its policies.
type DatabaseConfig struct {
	ID                string           `yaml:"id"`
	Type              string           `yaml:"type"`
	DSN               string           `yaml:"dsn"`
	AllowedOperations []string         `yaml:"allowed_operations"`
	AllowList         []string         `yaml:"allow_list"`
	Masking           MaskingConfig    `yaml:"masking"`
	Resources         []ResourceConfig `yaml:"resources"`
	ReadTimeout       string           `yaml:"read_timeout"`
	MaxRows           int              `yaml:"max_rows"`
}

// ResourceConfig defines a custom query resource exposed via MCP.
type ResourceConfig struct {
	Name        string `yaml:"name"`
	Description string `yaml:"description"`
	SQL         string `yaml:"sql"`
}

// MaskingConfig defines data masking settings for a database.
type MaskingConfig struct {
	Salt  string        `yaml:"salt"`
	Rules []MaskingRule `yaml:"rules"`
}

// MaskingRule specifies a column-level masking action.
type MaskingRule struct {
	Table  string `yaml:"table"`
	Column string `yaml:"column"`
	Action string `yaml:"action"` // "redact" or "hash"
}

var (
	validDBTypes       = map[string]bool{"postgres": true, "mysql": true, "mssql": true, "oracle": true, "sqlite": true}
	validOperations    = map[string]bool{"SELECT": true, "INSERT": true, "UPDATE": true, "DELETE": true, "CREATE": true, "DROP": true, "ALTER": true}
	validMaskingAction = map[string]bool{"redact": true, "hash": true}
	idPattern          = regexp.MustCompile(`^[a-zA-Z0-9_]+$`)
)

// Load reads and parses a YAML config file from disk.
func Load(path string) (*Config, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("opening config file: %w", err)
	}
	defer f.Close()
	return LoadFromReader(f)
}

// LoadFromReader parses a YAML config from an io.Reader.
func LoadFromReader(r io.Reader) (*Config, error) {
	data, err := io.ReadAll(r)
	if err != nil {
		return nil, fmt.Errorf("reading config: %w", err)
	}

	// Expand environment variables in DSN strings
	expanded := os.ExpandEnv(string(data))

	var cfg Config
	if err := yaml.Unmarshal([]byte(expanded), &cfg); err != nil {
		return nil, fmt.Errorf("parsing config YAML: %w", err)
	}

	cfg.ApplyDefaults()

	if err := cfg.Validate(); err != nil {
		return nil, fmt.Errorf("config validation: %w", err)
	}

	return &cfg, nil
}

// ApplyDefaults fills in zero-value fields with sensible defaults.
func (c *Config) ApplyDefaults() {
	if c.Server.Port == 0 {
		c.Server.Port = 3000
	}
	if c.Server.LogLevel == "" {
		c.Server.LogLevel = "info"
	}
	if c.Defaults.MaxRows == 0 {
		c.Defaults.MaxRows = 1000
	}
	if c.Defaults.ReadTimeout == "" {
		c.Defaults.ReadTimeout = "30s"
	}

	for i := range c.Databases {
		db := &c.Databases[i]
		if len(db.AllowedOperations) == 0 {
			db.AllowedOperations = []string{"SELECT"}
		}
		if db.ReadTimeout == "" {
			db.ReadTimeout = c.Defaults.ReadTimeout
		}
		if db.MaxRows == 0 {
			db.MaxRows = c.Defaults.MaxRows
		}
	}
}

// Validate checks the config for errors that should be caught at startup.
func (c *Config) Validate() error {
	if c.Version == "" {
		return fmt.Errorf("version is required")
	}
	if c.Version != "1.0" {
		return fmt.Errorf("unsupported config version %q (expected \"1.0\")", c.Version)
	}

	if len(c.Databases) == 0 {
		return fmt.Errorf("at least one database must be defined")
	}

	if _, err := time.ParseDuration(c.Defaults.ReadTimeout); err != nil {
		return fmt.Errorf("defaults.read_timeout %q is not a valid duration: %w", c.Defaults.ReadTimeout, err)
	}

	if c.Defaults.MaxRows < 0 {
		return fmt.Errorf("defaults.max_rows must be positive, got %d", c.Defaults.MaxRows)
	}

	seenIDs := make(map[string]bool)
	for i, db := range c.Databases {
		prefix := fmt.Sprintf("databases[%d]", i)

		if db.ID == "" {
			return fmt.Errorf("%s: id is required", prefix)
		}
		if !idPattern.MatchString(db.ID) {
			return fmt.Errorf("%s: id %q must be alphanumeric with underscores only", prefix, db.ID)
		}
		if seenIDs[db.ID] {
			return fmt.Errorf("%s: duplicate database id %q", prefix, db.ID)
		}
		seenIDs[db.ID] = true

		if !validDBTypes[db.Type] {
			return fmt.Errorf("%s: unsupported database type %q", prefix, db.Type)
		}

		if db.DSN == "" {
			return fmt.Errorf("%s: dsn is required", prefix)
		}

		for _, op := range db.AllowedOperations {
			if !validOperations[strings.ToUpper(op)] {
				return fmt.Errorf("%s: unknown operation %q", prefix, op)
			}
		}

		if _, err := time.ParseDuration(db.ReadTimeout); err != nil {
			return fmt.Errorf("%s: read_timeout %q is not a valid duration: %w", prefix, db.ReadTimeout, err)
		}

		if db.MaxRows < 0 {
			return fmt.Errorf("%s: max_rows must be positive, got %d", prefix, db.MaxRows)
		}

		for j, rule := range db.Masking.Rules {
			rulePrefix := fmt.Sprintf("%s.masking.rules[%d]", prefix, j)
			if rule.Table == "" {
				return fmt.Errorf("%s: table is required", rulePrefix)
			}
			if rule.Column == "" {
				return fmt.Errorf("%s: column is required", rulePrefix)
			}
			if !validMaskingAction[rule.Action] {
				return fmt.Errorf("%s: unknown masking action %q (expected \"redact\" or \"hash\")", rulePrefix, rule.Action)
			}
		}

		// Validate resources.
		seenResNames := make(map[string]bool)
		for j, res := range db.Resources {
			resPrefix := fmt.Sprintf("%s.resources[%d]", prefix, j)
			if res.Name == "" {
				return fmt.Errorf("%s: name is required", resPrefix)
			}
			if !idPattern.MatchString(res.Name) {
				return fmt.Errorf("%s: name %q must be alphanumeric with underscores only", resPrefix, res.Name)
			}
			if seenResNames[res.Name] {
				return fmt.Errorf("%s: duplicate resource name %q", resPrefix, res.Name)
			}
			seenResNames[res.Name] = true
			if res.SQL == "" {
				return fmt.Errorf("%s: sql is required", resPrefix)
			}
		}

		// If any rule uses "hash", warn if salt is missing (but don't fail)
		// The caller can check this and generate a random salt if needed.
	}

	return nil
}

// IsReadOnly returns true if the database only allows SELECT operations.
func (d DatabaseConfig) IsReadOnly() bool {
	if len(d.AllowedOperations) != 1 {
		return false
	}
	return strings.ToUpper(d.AllowedOperations[0]) == "SELECT"
}

// HasOperation checks if the given SQL operation is in the allowed list.
func (d DatabaseConfig) HasOperation(op string) bool {
	upper := strings.ToUpper(op)
	for _, allowed := range d.AllowedOperations {
		if strings.ToUpper(allowed) == upper {
			return true
		}
	}
	return false
}

// GetReadTimeout parses and returns the read timeout as a time.Duration.
func (d DatabaseConfig) GetReadTimeout() time.Duration {
	dur, err := time.ParseDuration(d.ReadTimeout)
	if err != nil {
		return 30 * time.Second // fallback
	}
	return dur
}

// GetMaskingRulesForTable returns masking rules that apply to the given table.
func (d DatabaseConfig) GetMaskingRulesForTable(table string) []MaskingRule {
	var rules []MaskingRule
	lower := strings.ToLower(table)
	for _, r := range d.Masking.Rules {
		if strings.ToLower(r.Table) == lower {
			rules = append(rules, r)
		}
	}
	return rules
}
