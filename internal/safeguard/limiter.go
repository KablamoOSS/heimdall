package safeguard

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/kablamo/heimdall/internal/database"
)

// Limiter automatically injects row limits into SELECT queries using
// dialect-specific syntax, preventing unbounded result sets from consuming
// resources or overwhelming the LLM's context window.
type Limiter struct {
	analyzer *Analyzer
}

// NewLimiter creates a new Limiter with the given Analyzer.
func NewLimiter(analyzer *Analyzer) *Limiter {
	return &Limiter{analyzer: analyzer}
}

// InjectLimit adds a row limit to the SQL if one is not already present.
// Returns the modified SQL string. Only applies to SELECT statements —
// mutations are passed through unchanged.
func (l *Limiter) InjectLimit(sql string, dialect string, maxRows int) (string, error) {
	trimmed := strings.TrimSpace(sql)
	if trimmed == "" {
		return "", errors.New("empty SQL statement")
	}

	stmtType, err := l.analyzer.Analyze(trimmed)
	if err != nil {
		return "", fmt.Errorf("analyzing SQL: %w", err)
	}

	// Only limit SELECT statements.
	if stmtType != StatementSelect {
		return sql, nil
	}

	d, err := database.GetDialect(dialect)
	if err != nil {
		return "", err
	}

	placement := d.LimitSQL(maxRows)

	// Strip comments to avoid false matches on LIMIT inside comments.
	cleaned := strings.TrimSpace(stripComments(trimmed))

	// Check for existing limit at the outermost level.
	if found, value := findOuterLimit(cleaned, dialect); found {
		if value <= maxRows {
			return cleaned, nil
		}
		return replaceOuterLimit(cleaned, dialect, maxRows), nil
	}

	// MSSQL UNION queries need wrapping since TOP only applies to one SELECT.
	if hasOuterUnion(cleaned) && placement.SelectPrefix != "" && !hasCTE(cleaned) {
		return wrapQuery(cleaned, placement), nil
	}

	return injectLimit(cleaned, placement), nil
}

// --- Regex patterns ---

var (
	// Detection patterns.
	limitRe       = regexp.MustCompile(`(?i)\bLIMIT\s+(\d+)\s*$`)
	topDetectRe   = regexp.MustCompile(`(?i)\bSELECT(?:\s+DISTINCT)?\s+TOP\s+(\d+)`)
	fetchFirstRe  = regexp.MustCompile(`(?i)\bFETCH\s+FIRST\s+(\d+)\s+ROWS?\s+ONLY\s*$`)
	offsetFetchRe = regexp.MustCompile(`(?i)\bOFFSET\s+\d+\s+ROWS?\s+FETCH\s+(?:NEXT|FIRST)\s+(\d+)\s+ROWS?\s+ONLY\s*$`)

	// Replacement patterns.
	limitReplaceRe    = regexp.MustCompile(`(?i)\bLIMIT\s+\d+(\s*)$`)
	topReplaceRe      = regexp.MustCompile(`(?i)(SELECT(?:\s+DISTINCT)?\s+TOP\s+)\d+`)
	fetchReplaceRe    = regexp.MustCompile(`(?i)(\bFETCH\s+FIRST\s+)\d+(\s+ROWS?\s+ONLY\s*)$`)
	offsetFetchReplRe = regexp.MustCompile(`(?i)(\bOFFSET\s+\d+\s+ROWS?\s+FETCH\s+(?:NEXT|FIRST)\s+)\d+(\s+ROWS?\s+ONLY\s*)$`)

	// Keyword patterns.
	selectKeywordRe  = regexp.MustCompile(`(?i)\bSELECT\b`)
	distinctPrefixRe = regexp.MustCompile(`(?i)^DISTINCT\b`)
)

// --- Limit detection ---

// outerSQL returns the SQL with parenthesized content removed,
// preserving only text at paren depth 0 for safe pattern matching.
func outerSQL(sql string) string {
	var b strings.Builder
	depth := 0
	for _, ch := range sql {
		switch ch {
		case '(':
			depth++
		case ')':
			if depth > 0 {
				depth--
			}
		default:
			if depth == 0 {
				b.WriteRune(ch)
			}
		}
	}
	return b.String()
}

// findOuterLimit checks if the outermost query already has a row limit.
// Returns whether a limit exists and its numeric value.
func findOuterLimit(sql string, dialect string) (bool, int) {
	outer := outerSQL(sql)

	switch dialect {
	case "mssql":
		if m := topDetectRe.FindStringSubmatch(outer); m != nil {
			v, _ := strconv.Atoi(m[1])
			return true, v
		}
	case "oracle":
		if m := offsetFetchRe.FindStringSubmatch(outer); m != nil {
			v, _ := strconv.Atoi(m[1])
			return true, v
		}
		if m := fetchFirstRe.FindStringSubmatch(outer); m != nil {
			v, _ := strconv.Atoi(m[1])
			return true, v
		}
	default: // postgres, mysql, sqlite
		if m := limitRe.FindStringSubmatch(outer); m != nil {
			v, _ := strconv.Atoi(m[1])
			return true, v
		}
	}

	return false, 0
}

// --- Limit replacement ---

// replaceOuterLimit replaces an existing limit that exceeds maxRows.
func replaceOuterLimit(sql string, dialect string, maxRows int) string {
	switch dialect {
	case "mssql":
		return replaceLastAtDepthZero(sql, topReplaceRe, func(match string) string {
			sub := topReplaceRe.FindStringSubmatch(match)
			return sub[1] + strconv.Itoa(maxRows)
		})
	case "oracle":
		outer := outerSQL(sql)
		if offsetFetchRe.MatchString(outer) {
			return offsetFetchReplRe.ReplaceAllStringFunc(sql, func(match string) string {
				sub := offsetFetchReplRe.FindStringSubmatch(match)
				return sub[1] + strconv.Itoa(maxRows) + sub[2]
			})
		}
		return fetchReplaceRe.ReplaceAllStringFunc(sql, func(match string) string {
			sub := fetchReplaceRe.FindStringSubmatch(match)
			return sub[1] + strconv.Itoa(maxRows) + sub[2]
		})
	default:
		return limitReplaceRe.ReplaceAllStringFunc(sql, func(match string) string {
			sub := limitReplaceRe.FindStringSubmatch(match)
			return "LIMIT " + strconv.Itoa(maxRows) + sub[1]
		})
	}
}

// replaceLastAtDepthZero finds the last match of re at paren depth 0
// and applies replaceFn to produce the replacement string.
func replaceLastAtDepthZero(sql string, re *regexp.Regexp, replaceFn func(string) string) string {
	matches := re.FindAllStringIndex(sql, -1)
	if len(matches) == 0 {
		return sql
	}

	for i := len(matches) - 1; i >= 0; i-- {
		start := matches[i][0]
		end := matches[i][1]

		depth := 0
		for j := 0; j < start; j++ {
			if sql[j] == '(' {
				depth++
			} else if sql[j] == ')' {
				depth--
			}
		}

		if depth == 0 {
			matched := sql[start:end]
			replacement := replaceFn(matched)
			return sql[:start] + replacement + sql[end:]
		}
	}

	return sql
}

// --- Limit injection ---

// injectLimit adds a new limit clause to the SQL using the dialect's placement.
func injectLimit(sql string, placement database.LimitPlacement) string {
	if placement.SelectPrefix != "" {
		return injectSelectPrefix(sql, placement.SelectPrefix)
	}
	if placement.Suffix != "" {
		return sql + " " + placement.Suffix
	}
	if placement.FetchClause != "" {
		return sql + " " + placement.FetchClause
	}
	return sql
}

// injectSelectPrefix injects a prefix (e.g., "TOP 1000") after the last
// outermost SELECT keyword, respecting DISTINCT if present.
func injectSelectPrefix(sql string, prefix string) string {
	matches := selectKeywordRe.FindAllStringIndex(sql, -1)
	if len(matches) == 0 {
		return sql
	}

	// Find the last SELECT at paren depth 0.
	for i := len(matches) - 1; i >= 0; i-- {
		start := matches[i][0]
		end := matches[i][1]

		depth := 0
		for j := 0; j < start; j++ {
			if sql[j] == '(' {
				depth++
			} else if sql[j] == ')' {
				depth--
			}
		}

		if depth == 0 {
			// Check for DISTINCT after SELECT.
			afterSelect := sql[end:]
			trimmedAfter := strings.TrimLeft(afterSelect, " \t\n\r")
			if distinctPrefixRe.MatchString(trimmedAfter) {
				whitespace := len(afterSelect) - len(trimmedAfter)
				insertPos := end + whitespace + len("DISTINCT")
				return sql[:insertPos] + " " + prefix + sql[insertPos:]
			}
			return sql[:end] + " " + prefix + sql[end:]
		}
	}

	return sql
}

// --- Query wrapping ---

// wrapQuery wraps a complex query in a subquery with a limit.
func wrapQuery(sql string, placement database.LimitPlacement) string {
	if placement.SelectPrefix != "" {
		return fmt.Sprintf("SELECT %s * FROM (%s) __heimdall_limited", placement.SelectPrefix, sql)
	}
	if placement.FetchClause != "" {
		return fmt.Sprintf("SELECT * FROM (%s) __heimdall_limited %s", sql, placement.FetchClause)
	}
	return fmt.Sprintf("SELECT * FROM (%s) __heimdall_limited %s", sql, placement.Suffix)
}

// --- Query classification helpers ---

// hasOuterUnion checks if the SQL contains a UNION keyword at paren depth 0.
func hasOuterUnion(sql string) bool {
	outer := outerSQL(sql)
	upper := strings.ToUpper(outer)
	// Simple word-boundary check for UNION.
	for _, sep := range []string{" UNION ", " UNION\t", " UNION\n"} {
		if strings.Contains(upper, sep) {
			return true
		}
	}
	return false
}

// hasCTE checks if the SQL starts with a WITH keyword (Common Table Expression).
func hasCTE(sql string) bool {
	upper := strings.ToUpper(strings.TrimSpace(sql))
	return strings.HasPrefix(upper, "WITH ")
}
