package analyst

import (
	"cmp"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
)

// still is a change too small to read as a rise or a fall: under 0.05%, which rounds to 0.0%.
const still = 0.0005

var (
	upWords   = regexp.MustCompile(`(?i)\b(grow|grows|grew|growing|growth|rise|rises|rose|rising|increase|increases|increased|increasing|climb|climbs|climbed|gain|gains|gained)\b`)
	downWords = regexp.MustCompile(`(?i)\b(fall|falls|fell|falling|decline|declines|declined|declining|drop|drops|dropped|decrease|decreases|decreased|decreasing|shrink|shrinks|shrank|shrinking)\b`)
)

// claimDirection is the way the claim's own words say its subject moves, read from the first direction word it holds:
// "grows faster" is up, "fell less" is down. "" when the claim holds none.
func claimDirection(claim string) string {
	up, down := upWords.FindStringIndex(claim), downWords.FindStringIndex(claim)
	switch {
	case len(up) == 2 && (len(down) != 2 || up[0] < down[0]):
		return ExpectUp
	case len(down) == 2:
		return ExpectDown
	}
	return ""
}

// moved says how a value changed in words, from the same rounded percent the sentence shows.
func moved(change float64) string {
	switch {
	case math.Abs(change) < still:
		return "it did not change (0.0%)"
	case change > 0:
		return "it rose " + pct(change)
	}
	return "it fell " + pct(-change)
}

func wanted(dir string) string {
	if dir == ExpectUp {
		return "rise"
	}
	return "fall"
}

// goes says whether a change moves the way dir names, past the still band.
func goes(change float64, dir string) bool {
	if math.Abs(change) < still {
		return false
	}
	return (change > 0) == (dir == ExpectUp)
}

// verdictOf is the one rule that sets an outcome's verdict and writes its reason, from the same numbers the sentence
// shows: the subject's own change, the change it is compared against, and the bar for the window it read.
func verdictOf(claim string, c *Check, o *Outcome, bar barRead) (verdict, reason string) {
	own := (o.Last - o.First) / math.Abs(o.First)
	dir := cmp.Or(claimDirection(claim), c.Expect)
	if o.Against == nil {
		if !goes(own, dir) {
			return VerdictDidNotHold, fmt.Sprintf("%s, so it did not %s", moved(own), wanted(dir))
		}
		if math.Abs(own) < bar.value {
			return VerdictDidNotHold, bar.under(own)
		}
		return VerdictHeld, ""
	}
	other := cmp.Or(o.AgainstWords, "all places")
	effect := o.Change()
	if words := claimDirection(claim); words != "" && !goes(own, words) {
		return VerdictDidNotHold, fmt.Sprintf("%s, so it did not %s, whatever %s did (%s)", moved(own), wanted(words), other, signedPct(*o.Against))
	}
	if !goes(effect, c.Expect) {
		return VerdictDidNotHold, fmt.Sprintf("%s, against %s for %s, so its change was %s, not %s", moved(own), signedPct(*o.Against), other,
			map[bool]string{true: "higher", false: "lower"}[effect > 0], map[bool]string{true: "higher", false: "lower"}[c.Expect == ExpectUp])
	}
	if math.Abs(effect) < bar.value {
		return VerdictDidNotHold, bar.under(effect)
	}
	return VerdictHeld, ""
}

func signedPct(v float64) string {
	if v > 0 {
		return "+" + pct(v)
	}
	return pct(v)
}

// barRead is the minimum effect for one outcome, scaled to the span it read, and how to say it.
type barRead struct {
	value  float64
	months float64
	scaled bool
}

func (b barRead) under(change float64) string {
	s := fmt.Sprintf("the change of %s is under the %s bar", signedPct(change), pct(b.value))
	if b.scaled {
		s += fmt.Sprintf(", the usual year-on-year range scaled to %s", monthWords(b.months))
	}
	return s
}

func monthWords(m float64) string {
	if m < 1 {
		return fmt.Sprintf("%.0f days", m*daysPerMonth)
	}
	n := strconv.FormatFloat(math.Round(m*10)/10, 'f', -1, 64)
	if n == "1" {
		return "1 month"
	}
	return n + " months"
}

const daysPerMonth = 30.44

// scaleBar turns a year-on-year noise band into a bar for the span an outcome read: a band of 12-month changes is
// compounded down to a shorter span, so a 3-month change is never held to a 12-month range. A bar never falls under
// the default minimum, and a span CEAP cannot read keeps the band as it is.
func scaleBar(band float64, banded bool, o *Outcome) barRead {
	if !banded {
		return barRead{value: DefaultMinEffect}
	}
	m, ok := spanMonths(o.FirstAt, o.LastAt)
	if !ok || m >= 12 || m <= 0 || band <= -1 {
		return barRead{value: math.Max(band, DefaultMinEffect)}
	}
	return barRead{value: math.Max(math.Pow(1+band, m/12)-1, DefaultMinEffect), months: m, scaled: true}
}

// spanMonths is the months between two time keys of one kind: years, months, days or whole-year averages.
func spanMonths(first, last string) (float64, bool) {
	a, ok1 := keyMonths(first)
	b, ok2 := keyMonths(last)
	if !ok1 || !ok2 {
		return 0, false
	}
	return b - a, true
}

var yearAverage = regexp.MustCompile(`^the (\d{4}) monthly average$`)

func keyMonths(k string) (float64, bool) {
	if m := yearAverage.FindStringSubmatch(k); m != nil {
		k = m[1]
	}
	parts := strings.Split(k, "-")
	nums := make([]float64, len(parts))
	for i, p := range parts {
		v, err := strconv.Atoi(p)
		if err != nil {
			return 0, false
		}
		nums[i] = float64(v)
	}
	switch {
	case len(nums) == 1 && len(parts[0]) == 4:
		return nums[0] * 12, true
	case len(nums) == 2:
		return nums[0]*12 + nums[1] - 1, true
	case len(nums) == 3:
		return nums[0]*12 + nums[1] - 1 + (nums[2]-1)/daysPerMonth, true
	}
	return 0, false
}

// keyWords writes a time key with its unit when the key is a bare number, so "0" reads "day 0".
func keyWords(group, key string) string {
	if _, err := strconv.Atoi(key); err != nil || len(key) == 4 || group == "" {
		return key
	}
	name, _, _ := strings.Cut(group, ":")
	return strings.ReplaceAll(name, "_", " ") + " " + key
}
