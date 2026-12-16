package personal

import "regexp"

var (
	emailInText  = regexp.MustCompile(`[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}`)
	numberInText = regexp.MustCompile(`(?:^|[^\w.])(\+?\d{2,4}(?:[ .-]?\d{2,4}){1,5})(?:$|[^\w.]|\.(?:\D|$))`)
	cardGroups   = regexp.MustCompile(`^\d{4}([ -]\d{4}){2,3}(\d{1,3})?$`)
	ibanInText   = regexp.MustCompile(`\b[A-Z]{2}\d{2}(?: ?[A-Z0-9]){11,30}\b`)
)

func FindInText(text string) (kind string, found bool) {
	if emailInText.MatchString(text) {
		return "email", true
	}
	for _, m := range ibanInText.FindAllString(text, -1) {
		if IsIBAN(m) {
			return "account_number", true
		}
	}
	for _, m := range numberInText.FindAllStringSubmatch(text, -1) {
		if kind, ok := matchNumber(m[1]); ok {
			return kind, true
		}
	}
	return "", false
}

func matchNumber(v string) (string, bool) {
	plain := keepDigits(v) == v
	switch {
	case (plain || cardGroups.MatchString(v)) && IsCard(v):
		return "card_number", true
	case IsPhone(v):
		return "phone", true
	case plain && IsCitizenID(v):
		return "citizen_id", true
	}
	return "", false
}
