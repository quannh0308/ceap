package check

import (
	"regexp"
	"strings"
)

var genericRowKey = regexp.MustCompile(`^(?:pk|id|key|rowid|index|uuid|recordid|lineid)$`)

// NamesItsRow says a key column names one row of its table: a generic row key such as id or pk, or an id named for
// the table's own row, as transaction_id where one row is one transaction. Only such a column is meant to be unique;
// a person, account or time column repeats by design, so its repeats are no quality issue.
func NamesItsRow(column, table, noun string) bool {
	name := squash(column)
	if genericRowKey.MatchString(name) {
		return true
	}
	words := strings.Split(strings.ToLower(table), "_")
	for _, stem := range []string{squash(noun), singularWord(words[len(words)-1])} {
		if stem != "" && stem != "row" && (name == stem+"id" || name == stem+"key" || name == stem+"no" || name == stem+"number") {
			return true
		}
	}
	return false
}

func squash(s string) string {
	return strings.NewReplacer("_", "", " ", "", "-", "").Replace(strings.ToLower(s))
}

func singularWord(w string) string {
	switch {
	case strings.HasSuffix(w, "ies") && len(w) > 4:
		return w[:len(w)-3] + "y"
	case strings.HasSuffix(w, "s") && !strings.HasSuffix(w, "ss") && len(w) > 3:
		return w[:len(w)-1]
	}
	return w
}
