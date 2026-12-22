package askceap

import (
	"regexp"
	"strings"
)

// everydayWords are the words people use for stored values that name a contact channel or a place of sale: a
// complaint "by phone" is one in the call channel.
var everydayWords = map[string][]string{
	"call":   {"phone", "phones", "phoned", "telephone", "phone call", "phone calls", "calls", "called", "hotline"},
	"phone":  {"call", "calls", "called", "telephone", "phoned"},
	"email":  {"e-mail", "e-mails", "mail", "mails", "emails", "emailed"},
	"app":    {"mobile app", "application", "apps"},
	"shop":   {"store", "stores", "in store", "in person", "shops", "retail store"},
	"store":  {"shop", "shops", "in store", "in person", "stores"},
	"web":    {"website", "online", "internet", "site"},
	"online": {"website", "web", "internet"},
	"chat":   {"live chat", "chats", "messenger"},
	"sms":    {"text", "texts", "text message", "text messages"},
	"letter": {"post", "mail"},
	"tmax":   {"maximum temperature", "max temperature", "highest temperature", "high temperature", "daily high"},
	"tmin":   {"minimum temperature", "min temperature", "lowest temperature", "low temperature", "daily low"},
	"prcp":   {"precipitation", "rain", "rainfall"},
	"snow":   {"snowfall"},
	"snwd":   {"snow depth"},
}

// everydayValue is the known value an everyday word means, such as call for phone.
func everydayValue(values []string, s string) (string, bool) {
	low := strings.ToLower(strings.TrimSpace(s))
	for _, v := range values {
		for _, w := range everydayWords[strings.ToLower(v)] {
			if w == low {
				return v, true
			}
		}
	}
	return "", false
}

// everydayExtremes are the side words that name a daily high or low next to a temperature word, as in "30 degrees
// max", and the words that name one alone, as in "how cold did it get".
var everydayExtremes = map[string]struct{ side, alone []string }{
	"tmax": {side: []string{"max", "maximum", "highest", "high", "peak"}, alone: []string{"hottest", "warmest", "how hot", "how warm"}},
	"tmin": {side: []string{"min", "minimum", "lowest", "low"}, alone: []string{"coldest", "coolest", "how cold", "how cool"}},
}

var temperatureWord = regexp.MustCompile(`(^|[^\pL])(temperatures?|degrees?|celsius|fahrenheit)($|[^\pL])|°`)

// namesEveryday says whether a question names a value by one of its everyday words.
func namesEveryday(low, v string) bool {
	_, ok := everydayWordIn(low, v)
	return ok
}

// everydayWordIn is the everyday word by which a question names a value, such as phone for call or "max" next to
// "degrees" for TMAX.
func everydayWordIn(low, v string) (string, bool) {
	for _, w := range everydayWords[strings.ToLower(v)] {
		if namesWord(low, w) {
			return w, true
		}
	}
	e := everydayExtremes[strings.ToLower(v)]
	for _, w := range e.alone {
		if namesWord(low, w) {
			return w, true
		}
	}
	if !temperatureWord.MatchString(low) {
		return "", false
	}
	for _, w := range e.side {
		if regexp.MustCompile(`(^|[^\pL])` + w + `($|[^\pL])`).MatchString(low) {
			return w, true
		}
	}
	return "", false
}

// namesWord says whether a text holds a word or one of its plain English forms: rain in "rainy days", "rains" or
// "raining", call in "calls".
func namesWord(low, w string) bool {
	return regexp.MustCompile(`(^|[^\pL])` + regexp.QuoteMeta(w) + `(s|es|y|ed|ing)?($|[^\pL])`).MatchString(low)
}

// everydayNotes say how CEAP read the question's everyday words, such as phone as the channel call.
func (c *Checked) everydayNotes(text string) []string {
	low := strings.ToLower(text)
	var out []string
	for _, f := range c.Plan.Filters {
		for _, v := range filterValues(f) {
			if namesValue(low, v) {
				continue
			}
			if w, ok := everydayWordIn(low, v); ok {
				out = append(out, "CEAP read "+w+" in the question as "+c.columnWords(f.Column)+" "+v+".")
			}
		}
	}
	return out
}
