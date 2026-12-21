package dataset

import (
	"net/netip"
	"regexp"
	"strings"
)

var piiNameParts = []string{"email", "phone", "name", "address", "zip", "postcode", "customer", "user", "account", "birth", "ip"}

var (
	emailPattern = regexp.MustCompile(`^[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}$`)
	phonePattern = regexp.MustCompile(`^\+?[0-9 ().-]+$`)
	cardPattern  = regexp.MustCompile(`^[0-9 -]+$`)
)

type Sample struct {
	Columns []string
	Rows    [][]string
}

// reasonName is the reason of a hit read from the column name, not its values.
const reasonName = "name"

type PIIHit struct {
	Column string
	Reason string
}

func DetectPIIColumns(cols []ColumnProfile, s Sample) []PIIHit {
	var hits []PIIHit
	for n := range cols {
		c := &cols[n]
		if hasNamePart(c.Name, piiNameParts) {
			hits = append(hits, PIIHit{Column: c.Name, Reason: reasonName})
			continue
		}
		for _, v := range collectValues(*c, s) {
			if reason := matchPIIValue(v, c.Type); reason != "" {
				hits = append(hits, PIIHit{Column: c.Name, Reason: reason})
				break
			}
		}
	}
	return hits
}

func collectValues(c ColumnProfile, s Sample) []string {
	var values []string
	for _, t := range c.TopValues {
		values = append(values, t.Value)
	}
	for i, name := range s.Columns {
		if name != c.Name {
			continue
		}
		for _, row := range s.Rows {
			if i < len(row) {
				values = append(values, row[i])
			}
		}
	}
	return values
}

func matchPIIValue(raw, kind string) string {
	v := strings.TrimSpace(raw)
	switch {
	case kind == "bigint" && isCardNumber(v):
		return "card"
	case kind != "string":
		return ""
	case emailPattern.MatchString(v):
		return "email"
	case isCardNumber(v):
		return "card"
	case isIPv4(v):
		return "ipv4"
	case phonePattern.MatchString(v) && countDigits(v) >= 9 && countDigits(v) <= 15:
		return "phone"
	}
	return ""
}

func isCardNumber(v string) bool {
	if !cardPattern.MatchString(v) {
		return false
	}
	digits := strings.NewReplacer(" ", "", "-", "").Replace(v)
	return len(digits) >= 13 && len(digits) <= 19 && passesLuhn(digits)
}

func passesLuhn(digits string) bool {
	sum := 0
	for i := range len(digits) {
		d := int(digits[len(digits)-1-i] - '0')
		if i%2 == 1 {
			d *= 2
			if d > 9 {
				d -= 9
			}
		}
		sum += d
	}
	return sum%10 == 0
}

func isIPv4(v string) bool {
	addr, err := netip.ParseAddr(v)
	return err == nil && addr.Is4()
}

func countDigits(v string) int {
	n := 0
	for _, r := range v {
		if r >= '0' && r <= '9' {
			n++
		}
	}
	return n
}
