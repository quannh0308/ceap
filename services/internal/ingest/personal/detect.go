package personal

import (
	"fmt"
	"math/big"
	"net/netip"
	"regexp"
	"strconv"
	"strings"
	"unicode"
)

const (
	MinShare        = 0.8
	minNameDistinct = 0.5
	Sample          = 10_000
)

var (
	emailPattern = regexp.MustCompile(`^[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}$`)
	phoneVN      = regexp.MustCompile(`^(0|\+?84)\d{9}$`)
	phoneE164    = regexp.MustCompile(`^\+\d{8,15}$`)
	phoneStrip   = regexp.MustCompile(`[\s().-]`)
	ibanPattern  = regexp.MustCompile(`^[A-Z]{2}\d{2}[A-Z0-9]{11,30}$`)
	cardPattern  = regexp.MustCompile(`^[\d -]{13,23}$`)
	nameWord     = regexp.MustCompile(`^\pL+(['-]\pL+)*$`)
)

var (
	nameHints    = tokenSet("name", "fullname", "surname", "firstname", "lastname", "ho", "ten")
	notAPerson   = tokenSet("product", "category", "file", "brand", "city", "state", "street", "item", "dest", "orig")
	birthHints   = tokenSet("birth", "dob", "born", "sinh")
	accountHints = tokenSet("iban", "stk")
	columnHints  = []struct {
		kind  string
		words map[string]bool
	}{
		{"email", tokenSet("email", "mail")},
		{"phone", tokenSet("phone", "mobile", "tel", "sdt")},
		{"address", tokenSet("address", "addr", "street", "chi")},
		{"birth_date", tokenSet("dob", "birthday", "birthdate")},
		{"citizen_id", tokenSet("cccd", "cmnd", "citizen", "national")},
	}
)

type Finding struct {
	Column     string `json:"column"`
	Kind       string `json:"kind"`
	Reason     string `json:"reason"`
	Normaliser string `json:"normaliser"`
}

type check struct {
	kind  string
	pass  func(string) bool
	words string
}

var valueChecks = []check{
	{"email", IsEmail, "email addresses"},
	{"card_number", IsCard, "card numbers with a valid Luhn check"},
	{"account_number", IsIBAN, "IBANs with a valid mod-97 check"},
	{"phone", IsPhone, "phone numbers"},
	{"citizen_id", IsCitizenID, "12-digit citizen ids"},
	{"ip", IsIP, "IP addresses"},
}

func Detect(column string, raw []string, hint string) (Finding, bool) {
	values := cleanValues(raw)
	tokens := splitName(column)
	kind, reason := "", ""
	if len(values) > 0 {
		kind, reason = matchValues(values, tokens)
	}
	if kind == "" && (hint != "" || PersonLevel(column, countDistinct(values), int64(len(values)))) {
		kind, reason = matchName(tokens, hint)
	}
	if kind == "" {
		return Finding{}, false
	}
	return Finding{Column: column, Kind: kind, Reason: reason, Normaliser: NormaliserName(kind)}, true
}

func cleanValues(raw []string) []string {
	var out []string
	for _, v := range raw[:min(len(raw), Sample)] {
		if t := strings.TrimSpace(v); t != "" {
			out = append(out, t)
		}
	}
	return out
}

func matchValues(values []string, tokens map[string]bool) (kind, reason string) {
	for _, c := range valueChecks {
		if share(values, c.pass) >= MinShare {
			return c.kind, describe(values, c)
		}
	}
	birth := check{"birth_code", IsBirthCode, "birth date codes"}
	if overlaps(tokens, birthHints) && share(values, birth.pass) >= MinShare {
		return birth.kind, describe(values, birth)
	}
	if looksLikeNames(values, tokens) {
		return "name", describe(values, check{"name", isName, "words like a person's name"})
	}
	return "", ""
}

func looksLikeNames(values []string, tokens map[string]bool) bool {
	if !overlaps(tokens, nameHints) || overlaps(tokens, notAPerson) {
		return false
	}
	distinct := map[string]bool{}
	for _, v := range values {
		distinct[v] = true
	}
	return float64(len(distinct))/float64(len(values)) >= minNameDistinct && share(values, isName) >= MinShare
}

func matchName(tokens map[string]bool, hint string) (kind, reason string) {
	if hint != "" {
		return hint, "the active pack marks this column as " + hint
	}
	if overlaps(tokens, birthHints) && (tokens["date"] || tokens["day"]) {
		return "birth_date", "the column name says birth date"
	}
	if overlaps(tokens, accountHints) || (tokens["account"] && tokens["number"]) {
		return "account_number", "the column name says account number"
	}
	for _, h := range columnHints {
		if overlaps(tokens, h.words) {
			return h.kind, "the column name says " + strings.ReplaceAll(h.kind, "_", " ")
		}
	}
	return "", ""
}

// notPersonLevel are name words of a thing, a place wider than a street or a measure: a column so named holds no
// person-level identifier or contact field, whatever else its name says. A log parameter is hashed by the log job.
var notPersonLevel = tokenSet("product", "category", "item", "brand", "merchant", "store", "shop", "seller", "vendor", "state", "city",
	"country", "region", "type", "status", "service", "plan", "segment", "length", "lenght", "count", "qty", "quantity", "flag", "param") //nolint:misspell // the public dataset spells its columns this way

// timeWords name a date or a time: such a column says when something happened, never who someone is, unless it is a
// birth date.
var timeWords = tokenSet("date", "time", "timestamp", "at", "day", "month", "year")

const (
	// MaxCategory is the most distinct values a flag or a category holds.
	MaxCategory = 12
	// minCategoryRows is the fewest values that tell a category from a short sample.
	minCategoryRows = 20
)

// PersonLevel says whether a column named so, with distinct values among rows, can be person-level data: its name
// names no thing, place or measure, and it holds more values than a flag or a category. A count of 0 is unknown.
func PersonLevel(column string, distinct, rows int64) bool {
	tokens := splitName(column)
	if overlaps(tokens, notPersonLevel) || overlaps(tokens, timeWords) && !overlaps(tokens, birthHints) {
		return false
	}
	return !IsCategory(distinct, rows)
}

// IsCategory says whether distinct values among rows are a flag's or a category's few values.
func IsCategory(distinct, rows int64) bool {
	return distinct > 0 && distinct <= MaxCategory && rows >= minCategoryRows
}

func countDistinct(values []string) int64 {
	seen := map[string]bool{}
	for _, v := range values {
		seen[v] = true
	}
	return int64(len(seen))
}

func describe(values []string, c check) string {
	return fmt.Sprintf("%d%% of %d sampled values are %s", int(share(values, c.pass)*100+0.5), len(values), c.words)
}

func share(values []string, pass func(string) bool) float64 {
	n := 0
	for _, v := range values {
		if pass(v) {
			n++
		}
	}
	return float64(n) / float64(len(values))
}

func IsEmail(v string) bool { return emailPattern.MatchString(v) }

func IsPhone(v string) bool {
	t := phoneStrip.ReplaceAllString(v, "")
	return phoneVN.MatchString(t) || phoneE164.MatchString(t)
}

func IsCitizenID(v string) bool {
	return len(v) == 12 && isDigits(v) && v[:3] <= "096"
}

func IsBirthCode(v string) bool {
	d := strings.ReplaceAll(v, "/", "")
	if !isDigits(d) || (len(d) != 6 && len(d) != 10) {
		return false
	}
	month, _ := strconv.Atoi(d[2:4])
	day, _ := strconv.Atoi(d[4:6])
	if month > 50 {
		month -= 50
	}
	if month < 1 || month > 12 || day < 1 || day > 31 {
		return false
	}
	n, _ := strconv.ParseInt(d, 10, 64)
	return len(d) == 6 || n%11 == 0
}

func IsIBAN(v string) bool {
	t := strings.ToUpper(strings.ReplaceAll(v, " ", ""))
	if !ibanPattern.MatchString(t) {
		return false
	}
	var digits strings.Builder
	for _, r := range t[4:] + t[:4] {
		n, _ := strconv.ParseInt(string(r), 36, 64)
		digits.WriteString(strconv.FormatInt(n, 10))
	}
	n, _ := new(big.Int).SetString(digits.String(), 10)
	return new(big.Int).Mod(n, big.NewInt(97)).Int64() == 1
}

func IsCard(v string) bool {
	d := keepDigits(v)
	return cardPattern.MatchString(v) && len(d) >= 13 && len(d) <= 19 && PassesLuhn(d)
}

func PassesLuhn(digits string) bool {
	sum := 0
	for i := range len(digits) {
		d := int(digits[len(digits)-1-i] - '0')
		if i%2 == 1 {
			d *= 2
		}
		if d > 9 {
			d -= 9
		}
		sum += d
	}
	return sum%10 == 0
}

func IsIP(v string) bool {
	_, err := netip.ParseAddr(v)
	return err == nil
}

func isName(v string) bool {
	words := strings.Fields(v)
	if len(words) < 1 || len(words) > 4 {
		return false
	}
	for _, w := range words {
		if !nameWord.MatchString(w) {
			return false
		}
	}
	return true
}

func isDigits(v string) bool {
	return v != "" && strings.IndexFunc(v, func(r rune) bool { return !unicode.IsDigit(r) }) < 0
}

func splitName(column string) map[string]bool {
	return tokenSet(strings.Split(strings.ToLower(column), "_")...)
}

func tokenSet(words ...string) map[string]bool {
	s := make(map[string]bool, len(words))
	for _, w := range words {
		s[w] = true
	}
	return s
}

func overlaps(a, b map[string]bool) bool {
	for k := range a {
		if b[k] {
			return true
		}
	}
	return false
}
