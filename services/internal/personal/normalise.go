package personal

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"regexp"
	"strings"
	"unicode"

	"golang.org/x/text/runes"
	"golang.org/x/text/transform"
	"golang.org/x/text/unicode/norm"
)

const Version = 1

var (
	nonDigits = regexp.MustCompile(`\D+`)
	spaces    = regexp.MustCompile(`\s+`)
)

var normalisers = map[string]func(string) string{
	"name":           normaliseName,
	"phone":          normalisePhone,
	"citizen_id":     keepDigits,
	"birth_code":     keepDigits,
	"account_number": normaliseAccount,
	"card_number":    keepDigits,
	"email":          normaliseText,
	"ip":             normaliseText,
	"birth_date":     normaliseText,
	"address":        normaliseText,
}

func NormaliserName(kind string) string {
	return fmt.Sprintf("%s@%d", kind, Version)
}

func Normalise(kind, value string) string {
	if f, ok := normalisers[kind]; ok {
		return f(value)
	}
	return normaliseText(value)
}

func Hash(key []byte, kind, value string) string {
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(Normalise(kind, value)))
	return hex.EncodeToString(mac.Sum(nil))
}

func keepDigits(v string) string {
	return nonDigits.ReplaceAllString(v, "")
}

func normalisePhone(v string) string {
	d := keepDigits(v)
	if strings.HasPrefix(d, "0") {
		return "84" + d[1:]
	}
	return d
}

func normaliseName(v string) string {
	text := strings.ReplaceAll(strings.ToLower(strings.TrimSpace(v)), "đ", "d")
	strip := transform.Chain(norm.NFD, runes.Remove(runes.In(unicode.Mn)), norm.NFC)
	out, _, err := transform.String(strip, text)
	if err != nil {
		out = text
	}
	return spaces.ReplaceAllString(out, " ")
}

func normaliseAccount(v string) string {
	return strings.ToUpper(spaces.ReplaceAllString(v, ""))
}

func normaliseText(v string) string {
	return spaces.ReplaceAllString(strings.ToLower(strings.TrimSpace(v)), " ")
}
