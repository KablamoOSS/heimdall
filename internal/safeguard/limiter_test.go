package safeguard

import (
	"testing"

	// Import database package to register all dialects via init().
	_ "github.com/kablamo/heimdall/internal/database"
)

func TestInjectLimit(t *testing.T) {
	analyzer := NewAnalyzer()
	limiter := NewLimiter(analyzer)

	tests := []struct {
		name    string
		sql     string
		dialect string
		maxRows int
		want    string
		wantErr bool
	}{
		// --- Postgres ---
		{
			name:    "postgres simple select",
			sql:     "SELECT * FROM t",
			dialect: "postgres",
			maxRows: 1000,
			want:    "SELECT * FROM t LIMIT 1000",
		},
		{
			name:    "postgres existing limit within bounds",
			sql:     "SELECT * FROM t LIMIT 50",
			dialect: "postgres",
			maxRows: 1000,
			want:    "SELECT * FROM t LIMIT 50",
		},
		{
			name:    "postgres existing limit exceeds max",
			sql:     "SELECT * FROM t LIMIT 5000",
			dialect: "postgres",
			maxRows: 1000,
			want:    "SELECT * FROM t LIMIT 1000",
		},

		// --- MSSQL ---
		{
			name:    "mssql simple select",
			sql:     "SELECT * FROM t",
			dialect: "mssql",
			maxRows: 1000,
			want:    "SELECT TOP 1000 * FROM t",
		},
		{
			name:    "mssql select distinct",
			sql:     "SELECT DISTINCT * FROM t",
			dialect: "mssql",
			maxRows: 100,
			want:    "SELECT DISTINCT TOP 100 * FROM t",
		},
		{
			name:    "mssql existing top within bounds",
			sql:     "SELECT TOP 50 * FROM t",
			dialect: "mssql",
			maxRows: 1000,
			want:    "SELECT TOP 50 * FROM t",
		},
		{
			name:    "mssql existing top exceeds max",
			sql:     "SELECT TOP 5000 * FROM t",
			dialect: "mssql",
			maxRows: 1000,
			want:    "SELECT TOP 1000 * FROM t",
		},

		// --- Oracle ---
		{
			name:    "oracle simple select",
			sql:     "SELECT * FROM t",
			dialect: "oracle",
			maxRows: 1000,
			want:    "SELECT * FROM t FETCH FIRST 1000 ROWS ONLY",
		},
		{
			name:    "oracle existing fetch first within bounds",
			sql:     "SELECT * FROM t FETCH FIRST 50 ROWS ONLY",
			dialect: "oracle",
			maxRows: 1000,
			want:    "SELECT * FROM t FETCH FIRST 50 ROWS ONLY",
		},
		{
			name:    "oracle existing fetch first exceeds max",
			sql:     "SELECT * FROM t FETCH FIRST 5000 ROWS ONLY",
			dialect: "oracle",
			maxRows: 1000,
			want:    "SELECT * FROM t FETCH FIRST 1000 ROWS ONLY",
		},
		{
			name:    "oracle offset fetch within bounds",
			sql:     "SELECT * FROM t ORDER BY id OFFSET 10 ROWS FETCH NEXT 50 ROWS ONLY",
			dialect: "oracle",
			maxRows: 1000,
			want:    "SELECT * FROM t ORDER BY id OFFSET 10 ROWS FETCH NEXT 50 ROWS ONLY",
		},
		{
			name:    "oracle offset fetch exceeds max",
			sql:     "SELECT * FROM t ORDER BY id OFFSET 10 ROWS FETCH NEXT 5000 ROWS ONLY",
			dialect: "oracle",
			maxRows: 1000,
			want:    "SELECT * FROM t ORDER BY id OFFSET 10 ROWS FETCH NEXT 1000 ROWS ONLY",
		},

		// --- MySQL ---
		{
			name:    "mysql simple select",
			sql:     "SELECT * FROM t",
			dialect: "mysql",
			maxRows: 1000,
			want:    "SELECT * FROM t LIMIT 1000",
		},

		// --- SQLite ---
		{
			name:    "sqlite simple select",
			sql:     "SELECT * FROM t",
			dialect: "sqlite",
			maxRows: 1000,
			want:    "SELECT * FROM t LIMIT 1000",
		},

		// --- Non-SELECT (pass through) ---
		{
			name:    "insert unchanged",
			sql:     "INSERT INTO t VALUES (1)",
			dialect: "postgres",
			maxRows: 1000,
			want:    "INSERT INTO t VALUES (1)",
		},
		{
			name:    "update unchanged",
			sql:     "UPDATE t SET col = 1",
			dialect: "postgres",
			maxRows: 1000,
			want:    "UPDATE t SET col = 1",
		},
		{
			name:    "delete unchanged",
			sql:     "DELETE FROM t WHERE id = 1",
			dialect: "postgres",
			maxRows: 1000,
			want:    "DELETE FROM t WHERE id = 1",
		},

		// --- CTE queries ---
		{
			name:    "postgres cte gets limit on outer select",
			sql:     "WITH cte AS (SELECT id FROM t) SELECT * FROM cte",
			dialect: "postgres",
			maxRows: 100,
			want:    "WITH cte AS (SELECT id FROM t) SELECT * FROM cte LIMIT 100",
		},
		{
			name:    "mssql cte gets top on outer select",
			sql:     "WITH cte AS (SELECT id FROM t) SELECT * FROM cte",
			dialect: "mssql",
			maxRows: 100,
			want:    "WITH cte AS (SELECT id FROM t) SELECT TOP 100 * FROM cte",
		},
		{
			name:    "oracle cte gets fetch first on outer select",
			sql:     "WITH cte AS (SELECT id FROM t) SELECT * FROM cte",
			dialect: "oracle",
			maxRows: 100,
			want:    "WITH cte AS (SELECT id FROM t) SELECT * FROM cte FETCH FIRST 100 ROWS ONLY",
		},

		// --- Subqueries ---
		{
			name:    "subquery limit not affected",
			sql:     "SELECT * FROM (SELECT * FROM t LIMIT 10) AS sub",
			dialect: "postgres",
			maxRows: 1000,
			want:    "SELECT * FROM (SELECT * FROM t LIMIT 10) AS sub LIMIT 1000",
		},

		// --- UNION queries ---
		{
			name:    "postgres union gets limit at end",
			sql:     "SELECT * FROM t1 UNION ALL SELECT * FROM t2",
			dialect: "postgres",
			maxRows: 100,
			want:    "SELECT * FROM t1 UNION ALL SELECT * FROM t2 LIMIT 100",
		},
		{
			name:    "mssql union gets wrapped",
			sql:     "SELECT * FROM t1 UNION ALL SELECT * FROM t2",
			dialect: "mssql",
			maxRows: 100,
			want:    "SELECT TOP 100 * FROM (SELECT * FROM t1 UNION ALL SELECT * FROM t2) __heimdall_limited",
		},

		// --- Error cases ---
		{
			name:    "empty sql returns error",
			sql:     "",
			dialect: "postgres",
			maxRows: 1000,
			wantErr: true,
		},
		{
			name:    "whitespace only returns error",
			sql:     "   ",
			dialect: "postgres",
			maxRows: 1000,
			wantErr: true,
		},
		{
			name:    "unknown dialect returns error",
			sql:     "SELECT * FROM t",
			dialect: "unknown",
			maxRows: 1000,
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := limiter.InjectLimit(tt.sql, tt.dialect, tt.maxRows)
			if (err != nil) != tt.wantErr {
				t.Errorf("InjectLimit() error = %v, wantErr %v", err, tt.wantErr)
				return
			}
			if !tt.wantErr && got != tt.want {
				t.Errorf("InjectLimit()\n  got  = %q\n  want = %q", got, tt.want)
			}
		})
	}
}

func TestOuterSQL(t *testing.T) {
	tests := []struct {
		input string
		want  string
	}{
		{
			input: "SELECT * FROM t",
			want:  "SELECT * FROM t",
		},
		{
			input: "SELECT * FROM (SELECT * FROM t) AS sub",
			want:  "SELECT * FROM  AS sub",
		},
		{
			input: "SELECT * FROM (SELECT * FROM (SELECT 1) AS x) AS sub",
			want:  "SELECT * FROM  AS sub",
		},
		{
			input: "WITH cte AS (SELECT 1) SELECT * FROM cte",
			want:  "WITH cte AS  SELECT * FROM cte",
		},
	}

	for _, tt := range tests {
		t.Run(tt.input, func(t *testing.T) {
			got := outerSQL(tt.input)
			if got != tt.want {
				t.Errorf("outerSQL()\n  got  = %q\n  want = %q", got, tt.want)
			}
		})
	}
}

func TestFindOuterLimit(t *testing.T) {
	tests := []struct {
		name      string
		sql       string
		dialect   string
		wantFound bool
		wantValue int
	}{
		{
			name:      "no limit",
			sql:       "SELECT * FROM t",
			dialect:   "postgres",
			wantFound: false,
		},
		{
			name:      "outer limit",
			sql:       "SELECT * FROM t LIMIT 50",
			dialect:   "postgres",
			wantFound: true,
			wantValue: 50,
		},
		{
			name:      "subquery limit only",
			sql:       "SELECT * FROM (SELECT * FROM t LIMIT 10) AS sub",
			dialect:   "postgres",
			wantFound: false,
		},
		{
			name:      "mssql top",
			sql:       "SELECT TOP 100 * FROM t",
			dialect:   "mssql",
			wantFound: true,
			wantValue: 100,
		},
		{
			name:      "mssql top in subquery only",
			sql:       "SELECT * FROM (SELECT TOP 10 * FROM t) AS sub",
			dialect:   "mssql",
			wantFound: false,
		},
		{
			name:      "oracle fetch first",
			sql:       "SELECT * FROM t FETCH FIRST 50 ROWS ONLY",
			dialect:   "oracle",
			wantFound: true,
			wantValue: 50,
		},
		{
			name:      "oracle offset fetch",
			sql:       "SELECT * FROM t ORDER BY id OFFSET 10 ROWS FETCH NEXT 50 ROWS ONLY",
			dialect:   "oracle",
			wantFound: true,
			wantValue: 50,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			found, value := findOuterLimit(tt.sql, tt.dialect)
			if found != tt.wantFound {
				t.Errorf("findOuterLimit() found = %v, want %v", found, tt.wantFound)
			}
			if found && value != tt.wantValue {
				t.Errorf("findOuterLimit() value = %d, want %d", value, tt.wantValue)
			}
		})
	}
}

func TestHasOuterUnion(t *testing.T) {
	tests := []struct {
		sql  string
		want bool
	}{
		{"SELECT * FROM t", false},
		{"SELECT * FROM t1 UNION SELECT * FROM t2", true},
		{"SELECT * FROM t1 UNION ALL SELECT * FROM t2", true},
		{"SELECT * FROM (SELECT * FROM t1 UNION SELECT * FROM t2) AS sub", false},
	}

	for _, tt := range tests {
		t.Run(tt.sql, func(t *testing.T) {
			got := hasOuterUnion(tt.sql)
			if got != tt.want {
				t.Errorf("hasOuterUnion() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestHasCTE(t *testing.T) {
	tests := []struct {
		sql  string
		want bool
	}{
		{"SELECT * FROM t", false},
		{"WITH cte AS (SELECT 1) SELECT * FROM cte", true},
		{"  WITH cte AS (SELECT 1) SELECT * FROM cte", true},
	}

	for _, tt := range tests {
		t.Run(tt.sql, func(t *testing.T) {
			got := hasCTE(tt.sql)
			if got != tt.want {
				t.Errorf("hasCTE() = %v, want %v", got, tt.want)
			}
		})
	}
}
