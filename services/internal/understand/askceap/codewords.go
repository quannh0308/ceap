package askceap

import (
	"cmp"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// codeWords are the English words of the code values of known public datasets: the Czech bank (Berka) codes, as the
// web pages name them. A question that says "withdrawals" names the code VYBER, as merchants.go reads "book sellers"
// as merchant code 5192.
var codeWords = map[string][]string{
	"PRIJEM":             {"money in", "credit", "income", "incoming"},
	"VYDAJ":              {"money out", "debit", "outgoing", "spending"},
	"VYBER":              {"cash withdrawal", "withdrawal"},
	"VYBER KARTOU":       {"card withdrawal"},
	"VKLAD":              {"cash deposit", "deposit"},
	"PREVOD Z UCTU":      {"transfer in from another bank", "collection", "transfer"},
	"PREVOD NA UCET":     {"transfer out to another bank", "remittance", "transfer"},
	"POJISTNE":           {"insurance payment", "insurance"},
	"SLUZBY":             {"statement fee"},
	"UROK":               {"interest"},
	"SANKC. UROK":        {"penalty interest", "sanction interest"},
	"SIPO":               {"household bill", "household"},
	"DUCHOD":             {"pension"},
	"UVER":               {"loan payment", "loan"},
	"POPLATEK MESICNE":   {"monthly statement", "monthly"},
	"POPLATEK TYDNE":     {"weekly statement", "weekly"},
	"POPLATEK PO OBRATU": {"statement after each transaction"},
}

// codeHomes are the columns whose code values the English words mean: in the Czech bank data a withdrawal is the
// operation VYBER, and the type VYBER holds only a few of them.
var codeHomes = map[string]string{"VYBER": "operation"}

// columnCodes are the words of number codes of known public columns: the TLC payment types.
var columnCodes = map[string]map[string]string{
	"payment_type": {"1": "card", "2": "cash", "3": "no charge", "4": "dispute", "5": "unknown", "6": "voided trip"},
}

// columnCodeName writes a number code with its words: "1 (card)" for the payment type; any other value as it is.
func columnCodeName(column, value string) string {
	if w, ok := columnCodes[column][strings.TrimSuffix(value, ".0")]; ok {
		return value + " (" + w + ")"
	}
	if offHome(column, value) {
		return value
	}
	return codeName(value)
}

// offHome says whether a code value stands on a column other than the one its English words mean.
func offHome(column, value string) bool {
	home, ok := codeHomes[strings.ToUpper(strings.TrimSpace(value))]
	return ok && column != home
}

// codeNamed says whether the question names a code value by one of its English words.
func codeNamed(text, value string) bool {
	asked := wordSet(text)
	for _, phrase := range codeWords[strings.ToUpper(strings.TrimSpace(value))] {
		if allIn(wordSet(phrase), asked) {
			return true
		}
	}
	return false
}

func allIn(words, set map[string]bool) bool {
	for w := range words {
		if !set[w] {
			return false
		}
	}
	return len(words) > 0
}

// codeName writes a code value with its English words: "VYBER (cash withdrawal)"; any other value as it is.
func codeName(value string) string {
	if w, ok := codeWords[strings.ToUpper(strings.TrimSpace(value))]; ok {
		return value + " (" + w[0] + ")"
	}
	return value
}

// scopeCodeWords are the English words of every code value the family's columns hold, for the plan prompt.
func scopeCodeWords(s *Scope) map[string]string {
	out := map[string]string{}
	for _, values := range scopeValueColumns(s) {
		for _, v := range values {
			if w, ok := codeWords[strings.ToUpper(v)]; ok {
				out[v] = strings.Join(w, ", ")
				if home := codeHomes[strings.ToUpper(v)]; home != "" {
					out[v] += fmt.Sprintf("; a question that says these words, not %s itself, means %s on the %s column: on a cube the %s grain with kind = %s and band = %s, on a base table %s = %s. A question that names %s itself means the column that holds it as a type", v, v, home, GrainByValue, home, v, home, v, v)
				}
			}
		}
	}
	return out
}

// PlainCodes writes each known code value in a text by its English words: "VYBER (cash withdrawal) transactions" and
// "VYBER transactions" both read "cash withdrawal transactions".
func PlainCodes(text string) string {
	codes := make([]string, 0, len(codeWords))
	for c := range codeWords {
		codes = append(codes, c)
	}
	slices.SortFunc(codes, func(a, b string) int { return cmp.Compare(len(b), len(a)) })
	for _, c := range codes {
		re := regexp.MustCompile(`\b` + regexp.QuoteMeta(c) + `\b( \([^)]*\))?`)
		text = re.ReplaceAllString(text, codeWords[c][0])
	}
	return text
}
