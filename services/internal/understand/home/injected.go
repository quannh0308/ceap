package home

import (
	"fmt"
	"regexp"
	"strings"
)

var (
	originColumn = regexp.MustCompile(`(?i)(?:^|_)(?:origin|source|scenario|split|synthetic|injected|generated|provenance)(?:_|$)`)
	addedValue   = regexp.MustCompile(`(?i)^(?:added|injected|synthetic|simulated|generated|fake|augmented)$`)
)

// Injected says, with the label's word, when an outcome the family learns from was partly added to the data, which and how many rows: a
// column of the label's table whose name says where a row came from holds a value such as added or synthetic. Findings
// on such a label describe the test data, not the world, and the brief says so first.
func Injected(f Family) (line, word string, ok bool) {
	for il := range f.Labels {
		l := &f.Labels[il]
		m := f.member(l.Dataset)
		for i := range m.Columns {
			c := &m.Columns[i]
			if !originColumn.MatchString(c.Name) {
				continue
			}
			for iv := range c.TopValues {
				if v := &c.TopValues[iv]; addedValue.MatchString(strings.TrimSpace(v.Value)) && v.Count > 0 {
					word = strings.TrimPrefix(strings.TrimPrefix(words(l.Column), "is "), "has ")
					return fmt.Sprintf("Its %s labels are partly %s (%s of %s rows, by its %s column).", word, strings.ToLower(v.Value),
						formatCount(v.Count), formatCount(m.Rows), words(c.Name)), word, true
				}
			}
		}
	}
	return "", "", false
}
