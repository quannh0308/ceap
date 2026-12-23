package askceap

import "strings"

// CodeLabels are the English words of the code values a column holds: the words of its number codes, and of each
// named code value among the values given, so a check of a title can read "card" in payment type 1.
func CodeLabels(column string, values []string) []string {
	var out []string
	for _, w := range columnCodes[strings.ToLower(column)] {
		out = append(out, w)
	}
	for _, v := range values {
		out = append(out, codeWords[strings.ToUpper(strings.TrimSpace(v))]...)
	}
	return out
}
