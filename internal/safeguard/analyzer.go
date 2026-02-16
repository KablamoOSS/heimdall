package safeguard

import (
	"regexp"
	"sort"
	"strings"

	"github.com/xwb1989/sqlparser"
)

// StatementType represents the type of a SQL statement.
type StatementType string

const (
	StatementSelect  StatementType = "SELECT"
	StatementInsert  StatementType = "INSERT"
	StatementUpdate  StatementType = "UPDATE"
	StatementDelete  StatementType = "DELETE"
	StatementCreate  StatementType = "CREATE"
	StatementDrop    StatementType = "DROP"
	StatementAlter   StatementType = "ALTER"
	StatementExec    StatementType = "EXEC"
	StatementUnknown StatementType = "UNKNOWN"
)

// Analyzer parses SQL strings and determines the statement type using AST
// parsing with a keyword-based fallback for statements the parser cannot handle.
type Analyzer struct{}

// NewAnalyzer creates a new SQL statement analyzer.
func NewAnalyzer() *Analyzer {
	return &Analyzer{}
}

// Analyze parses the SQL and returns the detected statement type.
// Returns StatementUnknown if the SQL cannot be parsed or identified.
func (a *Analyzer) Analyze(sql string) (StatementType, error) {
	cleaned := stripComments(sql)
	cleaned = strings.TrimSpace(cleaned)
	if cleaned == "" {
		return StatementUnknown, nil
	}

	// Try AST parsing first.
	if stmtType, ok := a.analyzeAST(cleaned); ok {
		return stmtType, nil
	}

	// Fall back to keyword detection.
	return a.analyzeKeyword(cleaned), nil
}

// AnalyzeMulti handles SQL strings with multiple statements separated by
// semicolons. Returns all detected statement types.
func (a *Analyzer) AnalyzeMulti(sql string) ([]StatementType, error) {
	stmts := splitStatements(sql)
	if len(stmts) == 0 {
		return nil, nil
	}

	var types []StatementType
	for _, stmt := range stmts {
		t, err := a.Analyze(stmt)
		if err != nil {
			return nil, err
		}
		types = append(types, t)
	}
	return types, nil
}

// IsSingleStatement returns true if the SQL contains exactly one statement.
func (a *Analyzer) IsSingleStatement(sql string) bool {
	stmts := splitStatements(sql)
	return len(stmts) == 1
}

// analyzeAST attempts to parse the SQL using the vitess-based parser and
// determine the statement type from the AST node.
func (a *Analyzer) analyzeAST(sql string) (StatementType, bool) {
	stmt, err := sqlparser.Parse(sql)
	if err != nil {
		return StatementUnknown, false
	}

	switch stmt.(type) {
	case *sqlparser.Select, *sqlparser.Union, *sqlparser.ParenSelect:
		return StatementSelect, true
	case *sqlparser.Insert:
		return StatementInsert, true
	case *sqlparser.Update:
		return StatementUpdate, true
	case *sqlparser.Delete:
		return StatementDelete, true
	case *sqlparser.DDL:
		return a.classifyDDL(stmt.(*sqlparser.DDL), sql), true
	default:
		return StatementUnknown, false
	}
}

// classifyDDL determines the specific DDL statement type (CREATE, DROP, ALTER).
// The original SQL is used as a tiebreaker because the parser may reclassify
// some statements (e.g., CREATE INDEX is parsed as ALTER in the vitess parser).
func (a *Analyzer) classifyDDL(ddl *sqlparser.DDL, originalSQL string) StatementType {
	switch ddl.Action {
	case sqlparser.CreateStr:
		return StatementCreate
	case sqlparser.DropStr:
		return StatementDrop
	case sqlparser.AlterStr:
		// The vitess parser treats CREATE INDEX as ALTER. Check the original
		// SQL keyword to return the correct classification.
		keyword := strings.ToUpper(firstWord(strings.TrimSpace(originalSQL)))
		switch keyword {
		case "CREATE":
			return StatementCreate
		case "DROP":
			return StatementDrop
		default:
			return StatementAlter
		}
	default:
		return StatementUnknown
	}
}

// analyzeKeyword falls back to identifying the statement type from the first
// meaningful token when AST parsing fails.
func (a *Analyzer) analyzeKeyword(sql string) StatementType {
	// Normalize: collapse whitespace and uppercase.
	normalized := strings.ToUpper(strings.TrimSpace(sql))

	// Extract the first token.
	firstToken := firstWord(normalized)

	switch firstToken {
	case "SELECT":
		return StatementSelect
	case "INSERT":
		return StatementInsert
	case "UPDATE":
		return StatementUpdate
	case "DELETE":
		return StatementDelete
	case "CREATE":
		return StatementCreate
	case "DROP":
		return StatementDrop
	case "ALTER":
		return StatementAlter
	case "EXEC", "EXECUTE", "CALL":
		return StatementExec
	case "WITH":
		// CTE — determine actual statement type from the body after the CTE.
		return a.analyzeCTE(sql)
	case "EXPLAIN", "DESCRIBE":
		// Read-only introspection operations.
		return StatementSelect
	default:
		return StatementUnknown
	}
}

// analyzeCTE handles WITH ... <statement> by finding the actual statement
// after the CTE definition.
func (a *Analyzer) analyzeCTE(sql string) StatementType {
	upper := strings.ToUpper(sql)

	// Find the main statement keyword after the CTE. Walk backwards from the
	// end isn't reliable, so we scan for the last occurrence of key DML
	// keywords that aren't inside parentheses.
	depth := 0
	tokens := tokenize(upper)
	for _, tok := range tokens {
		switch tok {
		case "(":
			depth++
		case ")":
			depth--
		default:
			if depth == 0 {
				switch tok {
				case "SELECT":
					return StatementSelect
				case "INSERT":
					return StatementInsert
				case "UPDATE":
					return StatementUpdate
				case "DELETE":
					return StatementDelete
				}
			}
		}
	}
	// If we can't determine, skip the WITH keyword and look at later tokens.
	return StatementUnknown
}

// tokenize splits SQL into rough tokens for CTE analysis.
func tokenize(sql string) []string {
	var tokens []string
	var current strings.Builder
	for _, ch := range sql {
		switch {
		case ch == '(' || ch == ')':
			if current.Len() > 0 {
				tokens = append(tokens, current.String())
				current.Reset()
			}
			tokens = append(tokens, string(ch))
		case ch == ' ' || ch == '\t' || ch == '\n' || ch == '\r' || ch == ',':
			if current.Len() > 0 {
				tokens = append(tokens, current.String())
				current.Reset()
			}
		default:
			current.WriteRune(ch)
		}
	}
	if current.Len() > 0 {
		tokens = append(tokens, current.String())
	}
	return tokens
}

// firstWord returns the first whitespace-delimited token from s.
func firstWord(s string) string {
	fields := strings.Fields(s)
	if len(fields) == 0 {
		return ""
	}
	return fields[0]
}

// splitStatements splits a SQL string on semicolons, filtering out empty
// statements. Comments are stripped before splitting to avoid splitting on
// semicolons inside comments.
func splitStatements(sql string) []string {
	cleaned := stripComments(sql)
	parts := strings.Split(cleaned, ";")
	var result []string
	for _, p := range parts {
		trimmed := strings.TrimSpace(p)
		if trimmed != "" {
			result = append(result, trimmed)
		}
	}
	return result
}

// commentPatterns matches SQL comments.
var (
	lineCommentRe  = regexp.MustCompile(`--[^\n]*`)
	blockCommentRe = regexp.MustCompile(`/\*[\s\S]*?\*/`)
)

// ExtractTables attempts to extract table names from the parsed SQL.
// Returns the list of tables referenced in the query. This is best-effort:
// if the parser cannot handle the SQL, an empty list is returned (not an error).
func (a *Analyzer) ExtractTables(sql string) ([]string, error) {
	cleaned := stripComments(sql)
	cleaned = strings.TrimSpace(cleaned)
	if cleaned == "" {
		return nil, nil
	}

	stmt, err := sqlparser.Parse(cleaned)
	if err != nil {
		// Best-effort: if we can't parse, return empty list.
		return nil, nil
	}

	seen := make(map[string]bool)
	_ = sqlparser.Walk(func(node sqlparser.SQLNode) (bool, error) {
		switch n := node.(type) {
		case sqlparser.TableName:
			name := n.Name.String()
			if name != "" {
				seen[strings.ToLower(name)] = true
			}
		}
		return true, nil
	}, stmt)

	tables := make([]string, 0, len(seen))
	for t := range seen {
		tables = append(tables, t)
	}
	sort.Strings(tables)
	return tables, nil
}

// stripComments removes both line (--) and block (/* */) comments from SQL.
// This is critical for security — comments can be used to obfuscate malicious SQL.
func stripComments(sql string) string {
	result := blockCommentRe.ReplaceAllString(sql, " ")
	result = lineCommentRe.ReplaceAllString(result, " ")
	return result
}
