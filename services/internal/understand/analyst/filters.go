package analyst

import (
	"regexp"
	"strings"
)

var (
	whereClause = regexp.MustCompile(`([^;,.]*?) where ((?:[a-z][a-z_]*(?: [a-z][a-z_]*){0,2} (?:(?:=|!=|<>|>=|<=|>|<) [\w.:-]+|between \[[\d.]+ [\d.]+\])(?: and )?)+)`)
	filterPart  = regexp.MustCompile(`^([a-z][a-z_]*(?: [a-z][a-z_]*){0,2}) (=|!=|<>|>=|<=|>|<) ([\w.:-]+)$`)
	betweenPart = regexp.MustCompile(`^([a-z][a-z_]*(?: [a-z][a-z_]*){0,2}) between \[([\d.]+) ([\d.]+)\]$`)
	opWords     = map[string]string{"=": "is", "!=": "is not", "<>": "is not", ">=": "is at least", "<=": "is at most", ">": "is above", "<": "is below"}
)

// SayFilters words the filters an idea's sentence names as clauses: "rows where band = t1" reads "rows where band is
// t1", and a filter whose value the subject already says is dropped, so "night rides where extra = night" reads
// "night rides". It reads any table's columns by their shape, so a stored sentence reads the same as a new one.
func SayFilters(text string) string {
	return whereClause.ReplaceAllStringFunc(text, func(m string) string {
		p := whereClause.FindStringSubmatch(m)
		head := strings.ToLower(p[1])
		var kept []string
		for _, f := range strings.Split(strings.TrimSuffix(p[2], " and "), " and ") {
			if b := betweenPart.FindStringSubmatch(strings.TrimSpace(f)); b != nil {
				kept = append(kept, strings.ReplaceAll(b[1], "_", " ")+" is "+b[2]+" to "+b[3])
				continue
			}
			q := filterPart.FindStringSubmatch(strings.TrimSpace(f))
			if q == nil {
				kept = append(kept, f)
				continue
			}
			value := strings.ToLower(strings.ReplaceAll(q[3], "_", " "))
			if q[2] == "=" && strings.Contains(" "+head+" ", " "+value+" ") {
				continue
			}
			kept = append(kept, strings.ReplaceAll(q[1], "_", " ")+" "+opWords[q[2]]+" "+strings.ReplaceAll(q[3], "_", " "))
		}
		if len(kept) == 0 {
			return p[1]
		}
		return p[1] + " where " + strings.Join(kept, " and ")
	})
}
