package safeguard

import (
	"testing"
)

func TestAnalyze_BasicStatements(t *testing.T) {
	a := NewAnalyzer()

	tests := []struct {
		name     string
		sql      string
		expected StatementType
	}{
		// SELECT variations
		{"simple select", "SELECT * FROM users", StatementSelect},
		{"lowercase select", "select id from users where id = 1", StatementSelect},
		{"mixed case select", "Select Name From Users", StatementSelect},
		{"select with join", "SELECT u.id, o.total FROM users u JOIN orders o ON u.id = o.user_id", StatementSelect},
		{"select with subquery", "SELECT * FROM (SELECT id FROM users) sub", StatementSelect},
		{"select count", "SELECT COUNT(*) FROM users", StatementSelect},
		{"select distinct", "SELECT DISTINCT name FROM users", StatementSelect},

		// INSERT variations
		{"simple insert", "INSERT INTO users (name) VALUES ('x')", StatementInsert},
		{"insert select", "INSERT INTO archive SELECT * FROM users WHERE active = 0", StatementInsert},
		{"lowercase insert", "insert into users (name) values ('test')", StatementInsert},

		// UPDATE variations
		{"simple update", "UPDATE users SET name = 'y'", StatementUpdate},
		{"update with where", "UPDATE users SET name = 'y' WHERE id = 1", StatementUpdate},
		{"lowercase update", "update users set active = 1", StatementUpdate},

		// DELETE variations
		{"simple delete", "DELETE FROM users WHERE id = 1", StatementDelete},
		{"delete all", "DELETE FROM temp_table", StatementDelete},
		{"lowercase delete", "delete from users where id = 1", StatementDelete},

		// DDL statements
		{"create table", "CREATE TABLE foo (id INT)", StatementCreate},
		{"create index", "CREATE INDEX idx_name ON users (name)", StatementCreate},
		{"drop table", "DROP TABLE foo", StatementDrop},
		{"drop index", "DROP INDEX idx_name", StatementDrop},
		{"alter table add", "ALTER TABLE foo ADD col INT", StatementAlter},
		{"alter table drop", "ALTER TABLE foo DROP COLUMN col", StatementAlter},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := a.Analyze(tt.sql)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if result != tt.expected {
				t.Errorf("Analyze(%q) = %q, want %q", tt.sql, result, tt.expected)
			}
		})
	}
}

func TestAnalyze_CTEQueries(t *testing.T) {
	a := NewAnalyzer()

	tests := []struct {
		name     string
		sql      string
		expected StatementType
	}{
		{
			"CTE select",
			"WITH cte AS (SELECT 1) SELECT * FROM cte",
			StatementSelect,
		},
		{
			"CTE with multiple parts",
			"WITH a AS (SELECT 1), b AS (SELECT 2) SELECT * FROM a JOIN b",
			StatementSelect,
		},
		{
			"CTE insert",
			"WITH cte AS (SELECT id FROM source) INSERT INTO target SELECT * FROM cte",
			StatementInsert,
		},
		{
			"CTE delete",
			"WITH cte AS (SELECT id FROM users WHERE active = 0) DELETE FROM users WHERE id IN (SELECT id FROM cte)",
			StatementDelete,
		},
		{
			"CTE update",
			"WITH cte AS (SELECT id FROM users) UPDATE users SET active = 1 WHERE id IN (SELECT id FROM cte)",
			StatementUpdate,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := a.Analyze(tt.sql)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if result != tt.expected {
				t.Errorf("Analyze(%q) = %q, want %q", tt.sql, result, tt.expected)
			}
		})
	}
}

func TestAnalyze_Comments(t *testing.T) {
	a := NewAnalyzer()

	tests := []struct {
		name     string
		sql      string
		expected StatementType
	}{
		{
			"block comment before select",
			"/* comment */ SELECT * FROM users",
			StatementSelect,
		},
		{
			"line comment before select",
			"-- this is a comment\nSELECT * FROM users",
			StatementSelect,
		},
		{
			"inline block comment",
			"SELECT /* columns */ * FROM users",
			StatementSelect,
		},
		{
			"comment obfuscation attempt",
			"SELECT/**/1;/**/DROP/**/TABLE/**/users",
			StatementSelect, // After comment strip: "SELECT 1; DROP TABLE users" — Analyze only sees the first statement
		},
		{
			"multiple comments",
			"/* first */ -- second\nSELECT 1",
			StatementSelect,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := a.Analyze(tt.sql)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if result != tt.expected {
				t.Errorf("Analyze(%q) = %q, want %q", tt.sql, result, tt.expected)
			}
		})
	}
}

func TestAnalyze_ExplainDescribe(t *testing.T) {
	a := NewAnalyzer()

	tests := []struct {
		name     string
		sql      string
		expected StatementType
	}{
		{"explain select", "EXPLAIN SELECT * FROM users", StatementSelect},
		{"describe table", "DESCRIBE users", StatementSelect},
		{"explain lowercase", "explain select 1", StatementSelect},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := a.Analyze(tt.sql)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if result != tt.expected {
				t.Errorf("Analyze(%q) = %q, want %q", tt.sql, result, tt.expected)
			}
		})
	}
}

func TestAnalyze_StoredProcedures(t *testing.T) {
	a := NewAnalyzer()

	tests := []struct {
		name     string
		sql      string
		expected StatementType
	}{
		{"exec procedure", "EXEC my_procedure", StatementExec},
		{"execute procedure", "EXECUTE my_procedure", StatementExec},
		{"call procedure", "CALL my_procedure(1, 2)", StatementExec},
		{"exec with params", "EXEC sp_who2 @loginame = 'sa'", StatementExec},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := a.Analyze(tt.sql)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if result != tt.expected {
				t.Errorf("Analyze(%q) = %q, want %q", tt.sql, result, tt.expected)
			}
		})
	}
}

func TestAnalyze_UnknownAndRejected(t *testing.T) {
	a := NewAnalyzer()

	tests := []struct {
		name     string
		sql      string
		expected StatementType
	}{
		{"set statement", "SET @variable = 1", StatementUnknown},
		{"grant statement", "GRANT SELECT ON users TO role_read", StatementUnknown},
		{"revoke statement", "REVOKE INSERT ON users FROM role_write", StatementUnknown},
		{"empty string", "", StatementUnknown},
		{"whitespace only", "   \n\t  ", StatementUnknown},
		{"gibberish", "not a sql statement at all", StatementUnknown},
		{"truncate", "TRUNCATE TABLE users", StatementUnknown},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := a.Analyze(tt.sql)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if result != tt.expected {
				t.Errorf("Analyze(%q) = %q, want %q", tt.sql, result, tt.expected)
			}
		})
	}
}

func TestAnalyze_Whitespace(t *testing.T) {
	a := NewAnalyzer()

	tests := []struct {
		name     string
		sql      string
		expected StatementType
	}{
		{"leading whitespace", "   SELECT 1", StatementSelect},
		{"trailing whitespace", "SELECT 1   ", StatementSelect},
		{"newlines", "\n\nSELECT 1\n\n", StatementSelect},
		{"tabs", "\t\tSELECT 1\t\t", StatementSelect},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := a.Analyze(tt.sql)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if result != tt.expected {
				t.Errorf("Analyze(%q) = %q, want %q", tt.sql, result, tt.expected)
			}
		})
	}
}

func TestAnalyzeMulti(t *testing.T) {
	a := NewAnalyzer()

	tests := []struct {
		name     string
		sql      string
		expected []StatementType
	}{
		{
			"single statement",
			"SELECT 1",
			[]StatementType{StatementSelect},
		},
		{
			"two selects",
			"SELECT 1; SELECT 2",
			[]StatementType{StatementSelect, StatementSelect},
		},
		{
			"select and drop",
			"SELECT 1; DROP TABLE users",
			[]StatementType{StatementSelect, StatementDrop},
		},
		{
			"insert and update",
			"INSERT INTO foo VALUES (1); UPDATE foo SET x = 2",
			[]StatementType{StatementInsert, StatementUpdate},
		},
		{
			"trailing semicolon",
			"SELECT 1;",
			[]StatementType{StatementSelect},
		},
		{
			"multiple semicolons",
			"SELECT 1;;; SELECT 2",
			[]StatementType{StatementSelect, StatementSelect},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := a.AnalyzeMulti(tt.sql)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if len(result) != len(tt.expected) {
				t.Fatalf("AnalyzeMulti(%q) returned %d types, want %d: %v", tt.sql, len(result), len(tt.expected), result)
			}
			for i, r := range result {
				if r != tt.expected[i] {
					t.Errorf("AnalyzeMulti(%q)[%d] = %q, want %q", tt.sql, i, r, tt.expected[i])
				}
			}
		})
	}
}

func TestAnalyzeMulti_Empty(t *testing.T) {
	a := NewAnalyzer()

	result, err := a.AnalyzeMulti("")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result != nil {
		t.Errorf("AnalyzeMulti(\"\") = %v, want nil", result)
	}
}

func TestIsSingleStatement(t *testing.T) {
	a := NewAnalyzer()

	tests := []struct {
		name     string
		sql      string
		expected bool
	}{
		{"single select", "SELECT 1", true},
		{"single with trailing semicolon", "SELECT 1;", true},
		{"two statements", "SELECT 1; DROP TABLE users", false},
		{"empty", "", false},
		{"only semicolons", ";;;", false},
		{"comment hiding multi", "SELECT/**/1;/**/DROP/**/TABLE/**/users", false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := a.IsSingleStatement(tt.sql)
			if result != tt.expected {
				t.Errorf("IsSingleStatement(%q) = %v, want %v", tt.sql, result, tt.expected)
			}
		})
	}
}

func TestStripComments(t *testing.T) {
	tests := []struct {
		name     string
		input    string
		expected string
	}{
		{
			"line comment",
			"SELECT 1 -- comment",
			"SELECT 1  ",
		},
		{
			"block comment",
			"SELECT /* comment */ 1",
			"SELECT   1",
		},
		{
			"nested-looking block comment",
			"SELECT /* a /* b */ 1",
			"SELECT   1",
		},
		{
			"multi-line block comment",
			"SELECT /*\nmulti\nline\n*/ 1",
			"SELECT   1",
		},
		{
			"no comments",
			"SELECT 1",
			"SELECT 1",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := stripComments(tt.input)
			if result != tt.expected {
				t.Errorf("stripComments(%q) = %q, want %q", tt.input, result, tt.expected)
			}
		})
	}
}

func TestAnalyze_UnionQueries(t *testing.T) {
	a := NewAnalyzer()

	tests := []struct {
		name     string
		sql      string
		expected StatementType
	}{
		{
			"union",
			"SELECT 1 UNION SELECT 2",
			StatementSelect,
		},
		{
			"union all",
			"SELECT id FROM a UNION ALL SELECT id FROM b",
			StatementSelect,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := a.Analyze(tt.sql)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if result != tt.expected {
				t.Errorf("Analyze(%q) = %q, want %q", tt.sql, result, tt.expected)
			}
		})
	}
}

func TestAnalyze_NeverPanics(t *testing.T) {
	a := NewAnalyzer()

	// Various edge cases that should never cause a panic.
	edgeCases := []string{
		"",
		";",
		";;;",
		"   ",
		"\n\t\r",
		"'unclosed string",
		"SELECT 'it''s'",
		"()",
		"((()))",
		"DROP",
		"SELECT",
		"-- only a comment",
		"/* only a block comment */",
		string(make([]byte, 10000)), // null bytes
	}

	for _, sql := range edgeCases {
		// Should not panic.
		_, _ = a.Analyze(sql)
		_, _ = a.AnalyzeMulti(sql)
		_ = a.IsSingleStatement(sql)
	}
}
