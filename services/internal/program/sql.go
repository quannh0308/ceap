package program

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
)

const (
	DatasetPlaceholder = "dataset"
	RunDayPlaceholder  = "run_day"
	OnlinePlaceholder  = "online_decisions"
	IdentifierRule     = "^[a-z_][a-z0-9_]{0,62}$"
)

var (
	BannedSQLKeywords  = []string{"INSERT", "UPDATE", "DELETE", "MERGE", "CREATE", "DROP", "ALTER"}
	identifierPattern  = regexp.MustCompile(IdentifierRule)
	knownPlaceholders  = []string{DatasetPlaceholder, RunDayPlaceholder, OnlinePlaceholder}
	statementKeywords  = []string{"SELECT", "WITH"}
	placeholderPattern = regexp.MustCompile(`^\{\{([a-z_]+(?::[a-z0-9_]+)?)\}\}`)
)

type sqlScan struct {
	words        []string
	placeholders []string
	statements   int
}

func scanSQL(text string) sqlScan {
	var scan sqlScan
	open := false
	for i := 0; i < len(text); {
		c := text[i]
		switch {
		case strings.HasPrefix(text[i:], "--"):
			i = skipPast(text, i, "\n")
		case strings.HasPrefix(text[i:], "/*"):
			i = skipPast(text, i+2, "*/")
		case c == '\'' || c == '"':
			i, open = skipQuoted(text, i), scan.countStatement(open)
		case c == ';':
			i, open = i+1, false
		case placeholderPattern.MatchString(text[i:]):
			match := placeholderPattern.FindStringSubmatch(text[i:])
			scan.placeholders = append(scan.placeholders, match[1])
			i, open = i+len(match[0]), scan.countStatement(open)
		case isWordByte(c):
			end := i
			for end < len(text) && isWordByte(text[end]) {
				end++
			}
			scan.words = append(scan.words, strings.ToUpper(text[i:end]))
			i, open = end, scan.countStatement(open)
		default:
			if c > ' ' {
				open = scan.countStatement(open)
			}
			i++
		}
	}
	return scan
}

func (s *sqlScan) countStatement(open bool) bool {
	if !open {
		s.statements++
	}
	return true
}

func skipPast(text string, from int, end string) int {
	if j := strings.Index(text[from:], end); j >= 0 {
		return from + j + len(end)
	}
	return len(text)
}

func skipQuoted(text string, from int) int {
	quote := text[from]
	for i := from + 1; i < len(text); i++ {
		if text[i] != quote {
			continue
		}
		if i+1 < len(text) && text[i+1] == quote {
			i++
			continue
		}
		return i + 1
	}
	return len(text)
}

func isWordByte(c byte) bool {
	return c == '_' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')
}

func checkGapsSQL(r *report, text string, joins map[string]string) {
	scan := scanSQL(text)
	if len(scan.words) == 0 || !slices.Contains(statementKeywords, scan.words[0]) {
		r.addProblem(gapsPath, "must be one SELECT or WITH statement")
	}
	if scan.statements > 1 {
		r.addProblem(gapsPath, "must hold one statement, found %d", scan.statements)
	}
	for _, kw := range BannedSQLKeywords {
		if slices.Contains(scan.words, kw) {
			r.addProblem(gapsPath, "must not use %s", kw)
		}
	}
	if !slices.Contains(scan.placeholders, DatasetPlaceholder) {
		r.addProblem(gapsPath, "must read the dataset through {{%s}}", DatasetPlaceholder)
	}
	for i, name := range scan.placeholders {
		if !isKnownPlaceholder(name, joins) && slices.Index(scan.placeholders, name) == i {
			r.addProblem(gapsPath, "has the unknown placeholder {{%s}}; use {{dataset}}, {{run_day}} or {{dataset:<join>}} for a name in joins", name)
		}
	}
	if slices.ContainsFunc(scan.words, isShadowTable) {
		r.addProblem(gapsPath, "must not read a shadow_ table: only the monitor reads challenger scores")
	}
	checkJoinsUsed(r, scan.placeholders, joins)
}

func isShadowTable(word string) bool {
	return strings.HasPrefix(word, "SHADOW_")
}

func checkExclude(r *report, names []string) {
	for i, name := range names {
		if !identifierPattern.MatchString(name) {
			r.addProblem(fmt.Sprintf("eligibility.exclude[%d]", i), "must be a SQL identifier that matches %s", IdentifierRule)
		}
	}
}
