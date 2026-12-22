// Package dynexpr checks DynamoDB expressions the way DynamoDB does: an attribute name that is a reserved word must be
// named through ExpressionAttributeNames (#name), or the call fails at run time with a ValidationException.
package dynexpr

import (
	_ "embed"
	"fmt"
	"regexp"
	"strings"
)

//go:embed words.txt
var wordList string

var reserved = func() map[string]bool {
	out := map[string]bool{}
	for _, w := range strings.Fields(wordList) {
		out[w] = true
	}
	return out
}()

var (
	quoted   = regexp.MustCompile(`'[^']*'|"[^"]*"`)
	nameLike = regexp.MustCompile(`[#:]?[A-Za-z_][A-Za-z0-9_]*`)
	keywords = map[string]bool{"SET": true, "REMOVE": true, "ADD": true, "DELETE": true, "AND": true, "OR": true, "NOT": true,
		"BETWEEN": true, "IN": true}
	functions = map[string]bool{"attribute_exists": true, "attribute_not_exists": true, "attribute_type": true, "begins_with": true,
		"contains": true, "size": true, "if_not_exists": true, "list_append": true}
)

// Reserved lists the attribute names in an expression that DynamoDB refuses because they are reserved words and are not
// named through #names. Placeholders (#n, :v), the expression's own keywords and its functions are not names.
func Reserved(expr string) []string {
	var out []string
	for _, tok := range nameLike.FindAllString(quoted.ReplaceAllString(expr, " "), -1) {
		if strings.HasPrefix(tok, "#") || strings.HasPrefix(tok, ":") || keywords[tok] || functions[tok] {
			continue
		}
		if reserved[strings.ToUpper(tok)] {
			out = append(out, tok)
		}
	}
	return out
}

// IsReserved says whether DynamoDB reserves a word as an attribute name in expressions.
func IsReserved(word string) bool { return reserved[strings.ToUpper(word)] }

// Validate fails the way DynamoDB does when an expression names a reserved word without a #name, so a fake table in a
// unit test refuses what the real table refuses.
func Validate(exprs ...*string) error {
	for _, e := range exprs {
		if e == nil {
			continue
		}
		if words := Reserved(*e); len(words) > 0 {
			return fmt.Errorf("ValidationException: Invalid expression: Attribute name is a reserved keyword; reserved keyword: %s", words[0])
		}
	}
	return nil
}
