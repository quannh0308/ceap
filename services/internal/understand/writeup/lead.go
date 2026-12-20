package writeup

import (
	"cmp"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	// leadScore puts a fact that changes how every other number reads, or that names a group far off the rest, ahead
	// of the practice checks (practiceScore) and the story's ranked statements.
	leadScore    = 3.0
	minLeadTimes = 10
	storyRepeats = "repeats"
	KindChore    = "chore"
	choreCopies  = "remove-copies"
)

var (
	weekOf      = regexp.MustCompile(`from the week of (\d{1,2} [A-Z][a-z]{2} \d{4})`)
	copiesCount = regexp.MustCompile(`(\d+) copies of`)
)

// warningFacts are the business actions that rest on a group far off the rest, such as the card sellers with 39.73%
// fraud against 0.42% overall, as Learnt facts.
func warningFacts(in *Inputs) []Fact {
	var out []Fact
	for i := range in.Actions {
		w := in.Actions[i].Warning
		if w == nil || w.Rows == 0 || w.Times < minLeadTimes {
			continue
		}
		text := fmt.Sprintf("At %s, %s%% of payments were fraud (%s of %s), %sx the overall %s%%.", w.Type,
			strconv.FormatFloat(w.Share, 'f', 2, 64), count(w.Fraud), count(w.Rows), strconv.FormatFloat(w.Times, 'f', 1, 64),
			strconv.FormatFloat(w.Overall, 'f', 2, 64))
		f := newFact("warning:"+in.Actions[i].ID, "warning", SectionLearnt, text)
		f.Metric, f.Strength, f.Link, f.Score = "warning:"+w.Type, StrengthObserved, "#actions", leadScore
		out = append(out, f)
	}
	return out
}

// leadStory gives the story statement that says the data repeats the lead, and says what that does to every count.
func leadStory(f *Fact, s Statement) {
	if s.ID != storyRepeats {
		return
	}
	if m := copiesCount.FindStringSubmatch(s.Text); m != nil {
		first, _, _ := strings.Cut(s.Text, ". ")
		f.Text = strings.TrimSuffix(first, ".") + ". Every count here is " + m[1] + " times one copy."
	}
	f.Score = leadScore
}

// copiesSuggestion is the owner's first step when the data repeats: remove the extra copies before reading a count.
func copiesSuggestion(in *Inputs) (Fact, bool) {
	for _, s := range in.Story {
		m := copiesCount.FindStringSubmatch(s.Text)
		if s.ID != storyRepeats || m == nil {
			continue
		}
		n, err := strconv.Atoi(m[1])
		if err != nil || n < 2 {
			return Fact{}, false
		}
		a := Action{ID: choreCopies, Kind: KindChore, Who: "you, the " + orText(strings.ReplaceAll(in.Role, "_", " "), "owner"),
			Title: fmt.Sprintf("Remove the %d extra copies before you read any count", n-1)}
		f := newFact("chore:"+choreCopies, "action", SectionSuggests, a.Title+".")
		f.Strength, f.Action = StrengthObserved, &a
		return f, true
	}
	return Fact{}, false
}

// holidayWeek is a change that starts in a week holding a holiday: a one-week dip, not a change in level.
func holidayWeek(text string) bool {
	m := weekOf.FindStringSubmatch(text)
	if m == nil {
		return false
	}
	start, err := time.Parse("2 Jan 2006", m[1])
	if err != nil {
		return false
	}
	for d := 0; d < 7; d++ {
		if isHoliday(start.AddDate(0, 0, d)) {
			return true
		}
	}
	return false
}

// isHoliday is New Year, Memorial Day, Independence Day, Labor Day, Thanksgiving or Christmas.
// shortcut: US federal holidays only, read from the calendar; use the family's holiday table when one is joined.
func isHoliday(d time.Time) bool {
	switch {
	case d.Month() == time.January && d.Day() == 1, d.Month() == time.July && d.Day() == 4, d.Month() == time.December && d.Day() == 25:
		return true
	case d.Month() == time.May && d.Weekday() == time.Monday && d.Day() > 24:
		return true
	case d.Month() == time.September && d.Weekday() == time.Monday && d.Day() <= 7:
		return true
	case d.Month() == time.November && d.Weekday() == time.Thursday && d.Day() > 21 && d.Day() <= 28:
		return true
	}
	return false
}

// plainTerms puts the playbook's plain name for a raw column word, such as "Extra", in a fact text.
// The longest raw word goes first, so "Use chip Swipe Transaction" wins over "Swipe Transaction".
// One pass replaces every raw word, so a plain name that holds a raw word is never replaced again.
func plainTerms(text string, terms map[string]string) string {
	if len(terms) == 0 {
		return text
	}
	raws := slices.SortedFunc(maps.Keys(terms), func(a, b string) int { return cmp.Or(len(b)-len(a), strings.Compare(a, b)) })
	quoted := make([]string, len(raws))
	for i, raw := range raws {
		quoted[i] = regexp.QuoteMeta(raw)
	}
	return regexp.MustCompile(`\b(?:`+strings.Join(quoted, "|")+`)\b`).ReplaceAllStringFunc(text, func(raw string) string { return terms[raw] })
}

// addColumnTerms names each raw column of the family in words, with or without its table: nyc_yellow.store_and_fwd_flag
// and store_and_fwd_flag both read "store and fwd flag". A domain's own term wins.
func addColumnTerms(in *Inputs) {
	for i := range in.Tables {
		for _, c := range in.Tables[i].Columns {
			if !strings.Contains(c.Name, "_") {
				continue
			}
			in.Terms[in.Tables[i].Name+"."+c.Name] = strings.ReplaceAll(c.Name, "_", " ")
			if _, own := in.Terms[c.Name]; !own {
				in.Terms[c.Name] = strings.ReplaceAll(c.Name, "_", " ")
			}
		}
	}
}

// usePlainTerms writes the playbook's plain names into every text a fact is built from, before its keep words are read.
func usePlainTerms(in *Inputs) {
	in.Terms = withSourceCodes(in.Terms)
	addColumnTerms(in)
	for i := range in.Story {
		in.Story[i].Text = plainTerms(in.Story[i].Text, in.Terms)
	}
	for i := range in.Asked {
		in.Asked[i].Text = plainTerms(in.Asked[i].Text, in.Terms)
	}
	for i := range in.Findings {
		in.Findings[i].Text = plainTerms(in.Findings[i].Text, in.Terms)
	}
	for i := range in.Practices {
		for j := range in.Practices[i].Checks {
			in.Practices[i].Checks[j].Text = plainTerms(in.Practices[i].Checks[j].Text, in.Terms)
		}
	}
	for i := range in.Actions {
		in.Actions[i].Title = plainTerms(in.Actions[i].Title, in.Terms)
	}
}
