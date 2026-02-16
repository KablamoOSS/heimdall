package masking

import (
	"strings"
	"testing"

	"github.com/kablamo/heimdall/internal/config"
)

func TestRedact_StringValue(t *testing.T) {
	m := NewMasker("test-salt")
	got := m.redact("secret@email.com")
	if got != "[REDACTED]" {
		t.Errorf("redact(string) = %v, want [REDACTED]", got)
	}
}

func TestRedact_IntegerValue(t *testing.T) {
	m := NewMasker("test-salt")
	got := m.redact(42)
	if got != "[REDACTED]" {
		t.Errorf("redact(int) = %v, want [REDACTED]", got)
	}
}

func TestRedact_NullValue(t *testing.T) {
	m := NewMasker("test-salt")
	got := m.redact(nil)
	if got != nil {
		t.Errorf("redact(nil) = %v, want nil", got)
	}
}

func TestRedact_EmptyString(t *testing.T) {
	m := NewMasker("test-salt")
	got := m.redact("")
	if got != "[REDACTED]" {
		t.Errorf("redact(\"\") = %v, want [REDACTED]", got)
	}
}

func TestHash_Deterministic(t *testing.T) {
	m := NewMasker("test-salt")
	h1 := m.hash("hello")
	h2 := m.hash("hello")
	if h1 != h2 {
		t.Errorf("hash not deterministic: %v != %v", h1, h2)
	}
}

func TestHash_DifferentInputs(t *testing.T) {
	m := NewMasker("test-salt")
	h1 := m.hash("hello")
	h2 := m.hash("world")
	if h1 == h2 {
		t.Errorf("different inputs should produce different hashes: %v == %v", h1, h2)
	}
}

func TestHash_DifferentSalts(t *testing.T) {
	m1 := NewMasker("salt-one")
	m2 := NewMasker("salt-two")
	h1 := m1.hash("hello")
	h2 := m2.hash("hello")
	if h1 == h2 {
		t.Errorf("different salts should produce different hashes: %v == %v", h1, h2)
	}
}

func TestHash_NullValue(t *testing.T) {
	m := NewMasker("test-salt")
	got := m.hash(nil)
	if got != nil {
		t.Errorf("hash(nil) = %v, want nil", got)
	}
}

func TestHash_OutputFormat(t *testing.T) {
	m := NewMasker("test-salt")
	got := m.hash("test-value").(string)
	if !strings.HasPrefix(got, "hash:") {
		t.Errorf("hash output should start with 'hash:', got %q", got)
	}
	// "hash:" (5 chars) + 16 hex chars = 21 chars total
	if len(got) != 21 {
		t.Errorf("hash output length = %d, want 21 (5 prefix + 16 hex)", len(got))
	}
}

func TestMatchRule_ColumnMatches(t *testing.T) {
	m := NewMasker("test-salt")
	rules := []config.MaskingRule{
		{Table: "users", Column: "email", Action: "redact"},
	}
	rule := m.matchRule("email", rules)
	if rule == nil {
		t.Fatal("expected rule to match")
	}
	if rule.Action != "redact" {
		t.Errorf("matched rule action = %q, want %q", rule.Action, "redact")
	}
}

func TestMatchRule_NoMatch(t *testing.T) {
	m := NewMasker("test-salt")
	rules := []config.MaskingRule{
		{Table: "users", Column: "email", Action: "redact"},
	}
	rule := m.matchRule("id", rules)
	if rule != nil {
		t.Errorf("expected no match, got rule for %q", rule.Column)
	}
}

func TestMatchRule_CaseInsensitive(t *testing.T) {
	m := NewMasker("test-salt")
	rules := []config.MaskingRule{
		{Table: "users", Column: "email", Action: "redact"},
	}
	rule := m.matchRule("EMAIL", rules)
	if rule == nil {
		t.Fatal("expected case-insensitive match")
	}
}

func TestMaskRows_MixedRules(t *testing.T) {
	m := NewMasker("test-salt")
	columns := []string{"id", "email", "ssn", "name"}
	rows := [][]any{
		{int64(1), "alice@example.com", "123-45-6789", "Alice"},
		{int64(2), "bob@example.com", "987-65-4321", "Bob"},
	}

	rules := []config.MaskingRule{
		{Table: "users", Column: "email", Action: "hash"},
		{Table: "users", Column: "ssn", Action: "redact"},
	}

	if err := m.MaskRows(columns, rows, rules); err != nil {
		t.Fatalf("MaskRows() error: %v", err)
	}

	// id should be untouched.
	if rows[0][0] != int64(1) {
		t.Errorf("id should be untouched, got %v", rows[0][0])
	}

	// email should be hashed.
	emailHash, ok := rows[0][1].(string)
	if !ok || !strings.HasPrefix(emailHash, "hash:") {
		t.Errorf("email should be hashed, got %v", rows[0][1])
	}

	// ssn should be redacted.
	if rows[0][2] != "[REDACTED]" {
		t.Errorf("ssn should be [REDACTED], got %v", rows[0][2])
	}

	// name should be untouched.
	if rows[0][3] != "Alice" {
		t.Errorf("name should be untouched, got %v", rows[0][3])
	}

	// Check second row too.
	if rows[1][2] != "[REDACTED]" {
		t.Errorf("row 2 ssn should be [REDACTED], got %v", rows[1][2])
	}

	// Same column, different values should produce different hashes.
	row1Hash := rows[0][1].(string)
	row2Hash := rows[1][1].(string)
	if row1Hash == row2Hash {
		t.Error("different email values should produce different hashes")
	}
}

func TestMaskRows_NoRules(t *testing.T) {
	m := NewMasker("test-salt")
	columns := []string{"id"}
	rows := [][]any{{int64(1)}}

	if err := m.MaskRows(columns, rows, nil); err != nil {
		t.Fatalf("MaskRows() error: %v", err)
	}

	if rows[0][0] != int64(1) {
		t.Errorf("value should be untouched when no rules, got %v", rows[0][0])
	}
}

func TestMaskRows_EmptyRows(t *testing.T) {
	m := NewMasker("test-salt")
	columns := []string{"email"}

	rules := []config.MaskingRule{
		{Column: "email", Action: "redact"},
	}

	if err := m.MaskRows(columns, nil, rules); err != nil {
		t.Fatalf("MaskRows() error: %v", err)
	}
}

func TestMaskRows_NullValuesPassThrough(t *testing.T) {
	m := NewMasker("test-salt")
	columns := []string{"email", "ssn"}
	rows := [][]any{{nil, nil}}

	rules := []config.MaskingRule{
		{Column: "email", Action: "hash"},
		{Column: "ssn", Action: "redact"},
	}

	if err := m.MaskRows(columns, rows, rules); err != nil {
		t.Fatalf("MaskRows() error: %v", err)
	}

	if rows[0][0] != nil {
		t.Errorf("hashed NULL should remain nil, got %v", rows[0][0])
	}
	if rows[0][1] != nil {
		t.Errorf("redacted NULL should remain nil, got %v", rows[0][1])
	}
}

func TestMaskRows_UnknownAction(t *testing.T) {
	m := NewMasker("test-salt")
	columns := []string{"email"}
	rows := [][]any{{"test@example.com"}}

	rules := []config.MaskingRule{
		{Column: "email", Action: "encrypt"},
	}

	err := m.MaskRows(columns, rows, rules)
	if err == nil {
		t.Fatal("expected error for unknown action")
	}
	if !strings.Contains(err.Error(), "encrypt") {
		t.Errorf("error should mention unknown action, got: %v", err)
	}
}

func TestNewMasker_EmptySalt(t *testing.T) {
	m := NewMasker("")
	if m.salt == "" {
		t.Error("empty salt should be replaced with random salt")
	}
}

func TestNewMasker_ProvidedSalt(t *testing.T) {
	m := NewMasker("my-salt")
	if m.salt != "my-salt" {
		t.Errorf("salt = %q, want %q", m.salt, "my-salt")
	}
}
