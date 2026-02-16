package masking

import (
	"crypto/rand"
	"crypto/sha256"
	"fmt"
	"log"
	"strings"

	"github.com/kablamo/heimdall/internal/config"
)

// Masker applies data masking (redaction or hashing) to query results
// based on configured masking rules.
type Masker struct {
	salt string
}

// NewMasker creates a new Masker with the given salt. If salt is empty,
// a random salt is generated and a warning is logged to stderr.
func NewMasker(salt string) *Masker {
	if salt == "" {
		salt = generateRandomSalt()
		log.Println("WARNING: no masking salt configured, using randomly generated salt (hashes will not be stable across restarts)")
	}
	return &Masker{salt: salt}
}

// MaskRows applies masking rules to result rows in place.
// columnNames provides the name of each column (by index).
// Columns are matched case-insensitively against the masking rules.
func (m *Masker) MaskRows(columnNames []string, rows [][]any, rules []config.MaskingRule) error {
	if len(rules) == 0 || len(columnNames) == 0 {
		return nil
	}

	// Build a map of column index → masking action for columns that match rules.
	actions := make(map[int]string)
	for i, name := range columnNames {
		if rule := m.matchRule(name, rules); rule != nil {
			actions[i] = rule.Action
		}
	}

	if len(actions) == 0 {
		return nil
	}

	// Apply masking to each row.
	for _, row := range rows {
		for colIdx, action := range actions {
			switch action {
			case "redact":
				row[colIdx] = m.redact(row[colIdx])
			case "hash":
				row[colIdx] = m.hash(row[colIdx])
			default:
				return fmt.Errorf("unknown masking action %q", action)
			}
		}
	}

	return nil
}

// redact replaces a value with "[REDACTED]". NULL values pass through as nil.
func (m *Masker) redact(value any) any {
	if value == nil {
		return nil
	}
	return "[REDACTED]"
}

// hash replaces a value with a deterministic salted SHA-256 hash (truncated).
// The same input + salt always produces the same hash. NULL values pass through as nil.
func (m *Masker) hash(value any) any {
	if value == nil {
		return nil
	}
	str := fmt.Sprintf("%v", value)
	h := sha256.Sum256([]byte(m.salt + str))
	return fmt.Sprintf("hash:%x", h[:8])
}

// matchRule finds the masking rule that applies to a given column name.
// Matching is case-insensitive.
func (m *Masker) matchRule(columnName string, rules []config.MaskingRule) *config.MaskingRule {
	lower := strings.ToLower(columnName)
	for i := range rules {
		if strings.ToLower(rules[i].Column) == lower {
			return &rules[i]
		}
	}
	return nil
}

// generateRandomSalt produces a random 16-byte hex string for use as a salt.
func generateRandomSalt() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "heimdall-default-salt"
	}
	return fmt.Sprintf("%x", b)
}
