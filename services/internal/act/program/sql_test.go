package program

import (
	"slices"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"pgregory.net/rapid"
)

func checkSQL(text string) []Problem {
	var r report
	checkGapsSQL(&r, text, nil)
	return r.problems
}

func TestCheckGapsSQL(t *testing.T) {
	gaps := func(messages ...string) []Problem {
		out := []Problem{}
		for _, m := range messages {
			out = append(out, Problem{"gaps", m})
		}
		return out
	}
	tests := []struct {
		name, sql string
		want      []Problem
	}{
		{"select", validGapsSQL, gaps()},
		{"with and trailing semicolon", "WITH g AS (SELECT * FROM {{dataset}}) SELECT * FROM g;\n", gaps()},
		{"run day", "select * from {{dataset}} where day = date '{{run_day}}' and x = {{run_day}}", gaps()},
		{"keyword in literal and comment", "SELECT 'drop table' AS d -- delete me\nFROM {{dataset}} /* insert */", gaps()},
		{"keyword in quoted name", `SELECT "update" FROM {{dataset}}`, gaps()},
		{"escaped quote", "SELECT 'it''s; DROP' FROM {{dataset}}", gaps()},
		{"empty", "  -- nothing\n", gaps("must be one SELECT or WITH statement", "must read the dataset through {{dataset}}")},
		{"not a select", "VALUES (1) {{dataset}}", gaps("must be one SELECT or WITH statement")},
		{"second statement", "SELECT 1 FROM {{dataset}}; SELECT 2", gaps("must hold one statement, found 2")},
		{"second statement in parens", "SELECT 1 FROM {{dataset}};(SELECT 2)", gaps("must hold one statement, found 2")},
		{"banned", "SELECT 1 FROM {{dataset}}; delete FROM t", gaps("must hold one statement, found 2", "must not use DELETE")},
		{"banned word inside", "WITH x AS (SELECT 1) MERGE INTO t USING {{dataset}}", gaps("must not use MERGE")},
		{"no placeholder", "SELECT * FROM ceap.ds_online_retail", gaps("must read the dataset through {{dataset}}")},
		{"unknown placeholder", "SELECT {{subject}}, {{subject}} FROM {{dataset}}", gaps("has the unknown placeholder {{subject}}; use {{dataset}}, {{run_day}} or {{dataset:<join>}} for a name in joins")},
		{"open literal", "SELECT 'x FROM {{dataset}}", gaps("must read the dataset through {{dataset}}")},
		{"open comment", "SELECT 1 FROM {{dataset}} /* x", gaps()},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if diff := cmp.Diff(tt.want, append([]Problem{}, checkSQL(tt.sql)...)); diff != "" {
				t.Fatalf("problems mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

func TestValidateRulesChecksExcludeNamesAndSQL(t *testing.T) {
	b := validBundle(t)
	b.Spec.Eligibility.Exclude = []string{"discontinued", "Bad Name", "1x"}
	b.GapsSQL = "SELECT 1 FROM {{dataset}}; DROP TABLE x"
	problems, _ := ValidateRules(b)
	want := []Problem{
		{"eligibility.exclude[1]", "must be a SQL identifier that matches " + IdentifierRule},
		{"eligibility.exclude[2]", "must be a SQL identifier that matches " + IdentifierRule},
		{"gaps", "must hold one statement, found 2"},
		{"gaps", "must not use DROP"},
	}
	if diff := cmp.Diff(want, problems); diff != "" {
		t.Fatalf("problems mismatch (-want +got):\n%s", diff)
	}
}

func drawHiddenText(t *rapid.T, label string) string {
	words := rapid.SliceOfN(rapid.SampledFrom(append([]string{"a", "b;c", "x"}, BannedSQLKeywords...)), 0, 4).Draw(t, label)
	text := strings.Join(words, " ")
	switch rapid.IntRange(0, 3).Draw(t, label+"Kind") {
	case 0:
		return "-- " + text + "\n"
	case 1:
		return "/* " + text + " */"
	case 2:
		return "'" + strings.ReplaceAll(text, "'", "''") + "'"
	default:
		return `"` + text + `"`
	}
}

func drawSQL(t *rapid.T, keyword string) string {
	parts := []string{"SELECT subject, field FROM {{dataset}}"}
	for i := range rapid.IntRange(0, 4).Draw(t, "hidden") {
		parts = append(parts, drawHiddenText(t, "text"+string(rune('a'+i))))
	}
	if keyword != "" {
		at := rapid.IntRange(1, len(parts)).Draw(t, "at")
		casing := rapid.SampledFrom([]func(string) string{strings.ToLower, strings.ToUpper}).Draw(t, "case")
		parts = slices.Insert(parts, at, casing(keyword))
	}
	return strings.Join(parts, " ")
}

func TestBannedKeywordOutsideCommentsIsAlwaysReported(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		kw := rapid.SampledFrom(BannedSQLKeywords).Draw(t, "keyword")
		problems := checkSQL(drawSQL(t, kw))
		if !slices.Contains(problems, Problem{"gaps", "must not use " + kw}) {
			t.Fatalf("no problem for %s: %v", kw, problems)
		}
	})
}

func TestBannedKeywordInsideCommentsIsIgnored(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		if problems := checkSQL(drawSQL(t, "")); len(problems) > 0 {
			t.Fatalf("problems = %v", problems)
		}
	})
}

func TestProgramSQLMustNotReadShadowScores(t *testing.T) {
	got := checkSQL("SELECT * FROM {{dataset}} d JOIN ceap.shadow_olist_orders_full_low_score_risk s ON s.entity_key = d.id")
	if len(got) != 1 || !strings.Contains(got[0].Message, "shadow_") {
		t.Fatalf("problems %+v", got)
	}
}
