package writeup

import (
	"fmt"
	"math"
	"regexp"
	"strings"
	"time"
)

const (
	PartHeading   = "heading"
	PartBuilt     = "built"
	PartRuns      = "runs"
	PartCost      = "cost"
	PartVersion   = "version"
	gigabyte      = 1e9
	megabyte      = 1e6
	kilobyte      = 1e3
	minUSD        = 0.01
	moreControl   = 1
	changeControl = 1
	planControl   = 3
	pickControl   = 3
	maxListed     = 3
	maxOutside    = 5
	monthYear     = "Jan 2006"
	dayMonth      = "2 Jan"
	writtenClock  = "2 Jan 15:04"
)

// Budgets are the visible words of each part at 1280 px with every fold closed, controls and chips included.
var Budgets = map[string]int{PartHeading: 2, SectionAnalysed: 46, SectionLearnt: 63, PartBuilt: 20, PartRuns: 28, PartCost: 22,
	SectionSuggests: 64, PartVersion: 15}

var visibleWord = regexp.MustCompile(`[\p{L}\p{N}]`)

// wordCount counts words as summaryBudget.test.tsx does: runs of non-space characters with a letter or a digit.
func wordCount(text string) int {
	n := 0
	for _, w := range strings.Fields(text) {
		if visibleWord.MatchString(w) {
			n++
		}
	}
	return n
}

var stateWords = map[string]string{DataInForce: "In force", DataAgrees: "Data agrees", DataAgainst: "Data disagrees",
	DataNotChecked: "Not checked", SetterYou: "Your call", SetterNotYou: "Not your call"}

// Chip is a practice state chip in its short words, both parts; the chip's tooltip carries the long words.
func Chip(s *PracticeState) string {
	if s == nil {
		return ""
	}
	return stateWords[s.Data] + " · " + stateWords[s.Setter]
}

func learntWords(items []Item) int {
	n := wordCount("CEAP learnt")
	for _, it := range items {
		n += 1 + wordCount(it.Text) + wordCount(Chip(it.Practice))
		if it.Source != nil {
			n++
		}
	}
	return n
}

func suggestsWords(items []Suggestion, skip string) int {
	n := wordCount("CEAP suggests") + wordCount(skip)
	for _, s := range items {
		n += 1 + wordCount(s.Text) + wordCount(Chip(s.State)) + planControl
		if s.Source != nil {
			n++
		}
	}
	return n
}

func analysedWords(text, domainState string) int {
	if domainState == DomainUnrecognised || domainState == "" {
		return wordCount(text) + pickControl + moreControl
	}
	return wordCount(text) + changeControl + moreControl
}

func plural(noun string, n int64) string {
	switch {
	case n == 1 || noun == "":
		return noun
	case strings.HasSuffix(noun, "y") && !strings.ContainsAny(noun[len(noun)-2:len(noun)-1], "aeiou"):
		return noun[:len(noun)-1] + "ies"
	case strings.HasSuffix(noun, "s") || strings.HasSuffix(noun, "x") || strings.HasSuffix(noun, "ch") || strings.HasSuffix(noun, "sh"):
		return noun + "es"
	}
	return noun + "s"
}

// count writes a count with thousands commas.
func count(n int64) string {
	s := fmt.Sprintf("%d", n)
	var b strings.Builder
	for i, r := range s {
		if i > 0 && (len(s)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(r)
	}
	return b.String()
}

func size(bytes int64) string {
	switch b := float64(bytes); {
	case b >= gigabyte:
		return fmt.Sprintf("%.1f GB", b/gigabyte)
	case b >= megabyte:
		return fmt.Sprintf("%.0f MB", b/megabyte)
	case b <= 0:
		return ""
	default:
		return fmt.Sprintf("%.0f KB", math.Max(1, b/kilobyte))
	}
}

func usd(v float64) string {
	if v < minUSD {
		return "under 0.01 USD"
	}
	return fmt.Sprintf("%.2f USD", v)
}

func joinAnd(parts []string) string {
	switch len(parts) {
	case 0:
		return ""
	case 1:
		return parts[0]
	}
	return strings.Join(parts[:len(parts)-1], ", ") + " and " + parts[len(parts)-1]
}

func monthRange(from, to string) string {
	f, errF := time.Parse(time.DateOnly, from)
	t, errT := time.Parse(time.DateOnly, to)
	if errF != nil || errT != nil {
		return ""
	}
	if days := int(t.Sub(f).Hours()/24) + 1; days <= shortSpanDays {
		return dayRange(f, t, days)
	}
	if f.Format(monthYear) == t.Format(monthYear) {
		return "in " + f.Format(monthYear)
	}
	return f.Format(monthYear) + " to " + t.Format(monthYear)
}

// shortSpanDays is the longest span the brief names by its days, not its months: data of a few days must never read
// as a whole month.
const shortSpanDays = 62

// dayRange names a short span by its days, as "over 3 days, 9 to 11 Nov 2008".
func dayRange(f, t time.Time, days int) string {
	head := "over " + count(int64(days)) + " " + plural("day", int64(days)) + ", "
	switch {
	case days == 1:
		return "on " + f.Format("2 Jan 2006")
	case f.Format(monthYear) == t.Format(monthYear):
		return head + f.Format("2") + " to " + t.Format("2 Jan 2006")
	case f.Year() == t.Year():
		return head + f.Format("2 Jan") + " to " + t.Format("2 Jan 2006")
	}
	return head + f.Format("2 Jan 2006") + " to " + t.Format("2 Jan 2006")
}
