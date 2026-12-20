package writeup

import "maps"

// sourceCodes are plain words for the raw codes of a public source whose values are not in English, the same first
// words the Ask box gives them, so a brief never shows "type VYDAJ" alone. The code stays in brackets, so the reader
// can still find it in the data.
// shortcut: the codes of the Czech bank data (PKDD'99 financial data set) only; move them to a playbook domain's terms
// when a bank domain is added.
var sourceCodes = map[string]string{
	"PRIJEM":             "money in (PRIJEM)",
	"VYDAJ":              "money out (VYDAJ)",
	"VYBER":              "cash withdrawal (VYBER)",
	"VYBER KARTOU":       "card withdrawal (VYBER KARTOU)",
	"VKLAD":              "cash deposit (VKLAD)",
	"PREVOD Z UCTU":      "transfer in from another bank (PREVOD Z UCTU)",
	"PREVOD NA UCET":     "transfer out to another bank (PREVOD NA UCET)",
	"POJISTNE":           "insurance payment (POJISTNE)",
	"SLUZBY":             "statement fee (SLUZBY)",
	"UROK":               "interest (UROK)",
	"SANKC. UROK":        "penalty interest (SANKC. UROK)",
	"SIPO":               "household bill (SIPO)",
	"DUCHOD":             "pension (DUCHOD)",
	"UVER":               "loan payment (UVER)",
	"POPLATEK MESICNE":   "monthly statement (POPLATEK MESICNE)",
	"POPLATEK TYDNE":     "weekly statement (POPLATEK TYDNE)",
	"POPLATEK PO OBRATU": "statement after each transaction (POPLATEK PO OBRATU)",
}

// withSourceCodes adds the plain words of raw source codes to a domain's terms; a domain's own term wins.
func withSourceCodes(terms map[string]string) map[string]string {
	out := maps.Clone(sourceCodes)
	maps.Copy(out, terms)
	return out
}
