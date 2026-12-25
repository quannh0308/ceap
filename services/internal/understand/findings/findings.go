// Package findings turns the judged outputs of the model finders into the Summary card "What the models found": at
// most four sentences with names, not ids, each with a chip and a link to its evidence.
package findings

import (
	"cmp"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/quannh0308/ceap/services/internal/understand/cube"
)

const (
	Forecast  = "forecast"
	Segments  = "segments"
	Anomalies = "anomalies"
	Changes   = "changes"
	Ideas     = "ideas"

	// MaxItems is the most the card shows.
	MaxItems = 4

	stateSkipped   = "skipped"
	stateSucceeded = "succeeded"
	// StateFailed is a run that stopped on an error; its Skip holds the raw error for the Pipeline tab.
	StateFailed = "failed"
)

// readingMeasure and readingGrain are what the forecast and the anomaly finder write for readings over time.
const (
	readingMeasure = "value"
	readingGrain   = "element_day"
	// readingCount is the changes finder's measure on weather readings: how many readings a day, which says how the
	// station kept its records, not what the weather did, so no finding reads it.
	readingCount = "readings"
)

// Order is the finder order of the picture lane and the model pages.
var Order = []string{Forecast, Segments, Anomalies, Changes, Ideas}

// Judge is a finder's own check: its value, its bar and whether it passed.
type Judge struct {
	Name   string  `json:"name"`
	Value  float64 `json:"value"`
	Bar    float64 `json:"bar"`
	Passed bool    `json:"passed"`
}

// Run is one finder run record of a dataset version, as the finder jobs write it under MODELRUN#<dataset>.
type Run struct {
	Dataset string `json:"dataset"`
	Version int    `json:"version"`
	Finder  string `json:"finder"`
	RunID   string `json:"runId"`
	Rows    int64  `json:"rows"`
	At      string `json:"at"`
	State   string `json:"state"`
	Judge   *Judge `json:"judge,omitempty"`
	Skip    string `json:"skip,omitempty"`
}

// Passed is whether the run wrote rows its judge passed; only those reach the Summary.
func (r Run) Passed() bool {
	return r.State == stateSucceeded && r.Judge != nil && r.Judge.Passed
}

// Item is one sentence of the card.
type Item struct {
	Finder string `json:"finder"`
	Text   string `json:"text"`
	Chip   string `json:"chip"`
	Link   string `json:"link"`
	Judge  *Judge `json:"judge,omitempty"`
	// Place is whether the sentence names a place, so the story's places sentence leaves the Summary.
	Place bool `json:"place,omitempty"`
}

// Skip is a finder that did not run, with its one-line reason.
type Skip struct {
	Finder string `json:"finder"`
	Reason string `json:"reason"`
}

// Findings is the card of one dataset version, stored with the home so the Summary reads no finder table.
type Findings struct {
	Dataset string `json:"dataset"`
	Version int    `json:"version"`
	Items   []Item `json:"items"`
	Skipped []Skip `json:"skipped"`
	// Runs is the newest run of each finder, so the picture's finder cards say when they last ran.
	Runs []Run `json:"runs"`
	// Unshown are the finders whose newest run passed but gave the Summary no line, each with why.
	Unshown []Skip `json:"unshown,omitempty"`
	// Regressions are the finders that passed on this data version before and fail now.
	Regressions []Regression `json:"regressions,omitempty"`
	BuiltAt     string       `json:"builtAt"`
}

// Regression is a finder whose check passed on a data version and fails on a later run of the same version: the data
// did not change, so the code or the check did.
type Regression struct {
	Finder string `json:"finder"`
	Passed Run    `json:"passed"`
	Failed Run    `json:"failed"`
}

// Regressions are the finders whose newest succeeded run fails its check after an earlier succeeded run of the same
// version passed it.
func Regressions(runs []Run) []Regression {
	var out []Regression
	for _, name := range Order {
		var last, passed *Run
		of := RunsOf(runs, name)
		for i := range of {
			r := &of[i]
			switch {
			case r.State != stateSucceeded || r.Judge == nil:
			case last == nil:
				last = r
			case r.Judge.Passed && r.Version == last.Version:
				passed = r
			}
			if passed != nil {
				break
			}
		}
		if last != nil && passed != nil && !last.Judge.Passed {
			out = append(out, Regression{Finder: name, Passed: *passed, Failed: *last})
		}
	}
	return out
}

// RegressionText says a regression in plain words, for the Quality page.
func RegressionText(g Regression) string {
	return fmt.Sprintf("%s passed its check on this data (%s %s, %s) and now fails it (%s, %s): the data did not change, so a change in CEAP did.",
		Titles[g.Finder], JudgeWords(g.Failed.Judge.Name), JudgeValue(g.Failed.Judge.Name, g.Passed.Judge.Value), runDay(g.Passed.At),
		JudgeValue(g.Failed.Judge.Name, g.Failed.Judge.Value), runDay(g.Failed.At))
}

func runDay(at string) string {
	t := readTime(strings.Replace(at, "T", " ", 1))
	if t.IsZero() {
		return at
	}
	return t.Format("2 Jan 15:04") + " UTC"
}

// Peak is the top forecast peak.
type Peak struct {
	Measure, Series string
	At              time.Time
	Value           float64
	Peaks           int64
	// First and Last are the first and last time the forecast covers.
	First, Last time.Time
}

// now is the clock the card reads to tell a forecast of past days from one of the days ahead.
var now = time.Now

// Group is one group of the segments finder.
type Group struct {
	Kind, Name string
	Size       int64
}

// Unusual is what the anomaly finder flagged: the entity summary and the largest unusual time.
type Unusual struct {
	EntityKind        string
	Flagged, Eligible int64
	LabelShare        float64
	HasLabels         bool
	TimeFlags         int64
	// Grain is the time series the flags count, such as day or place_hour_day.
	Grain              string
	Series             string
	At                 time.Time
	Value, Expected    float64
	HasTime, HasEntity bool
	// Falls is a reading that is zero on most days, such as rain: Expected is then its usual value on a day it falls.
	Falls bool
}

// fallsBasis is the anomaly finder's mark on a flag of a reading that is zero on most days.
const fallsBasis = "falls"

// Change is the largest change point and the part that holds most of it.
type Change struct {
	Measure, Grain string
	At             time.Time
	// Since and Until are the neighbour change points that bound the averages; zero is the start or end of the data.
	Since, Until    time.Time
	Before, After   float64
	Dimension, Part string
	PartValue       float64
	HasPart         bool
}

// Outputs is what the readers took from the finder tables of one version.
type Outputs struct {
	Peak    *Peak
	Groups  []Group
	Unusual *Unusual
	Change  *Change
	Ideas   []string
	// Label names the outcome the anomaly label share counts, such as "fraud".
	Label string
	// Meanings are the column meanings of the dataset, so a raw code value reads with what its column holds.
	Meanings map[string]string
	// Noun is what one row of the dataset is, such as order line, so a count reads in its rows' words.
	Noun string
}

// Build makes the card from the finder runs and their outputs. A finder whose judge failed shows no item; its failure
// shows on its model page.
func Build(runs []Run, out Outputs, names cube.ZoneNames) Findings {
	newest := Newest(runs)
	f := Findings{Items: []Item{}, Skipped: []Skip{}, Runs: newest}
	passed := map[string]*Judge{}
	for _, r := range newest {
		f.Dataset, f.Version = r.Dataset, r.Version
		switch {
		case r.State == stateSkipped:
			f.Skipped = append(f.Skipped, Skip{Finder: r.Finder, Reason: r.Skip})
		case r.Passed():
			passed[r.Finder] = r.Judge
		}
	}
	var ideas []Item
	for _, text := range out.Ideas {
		if passed[Ideas] != nil {
			ideas = append(ideas, Item{Finder: Ideas, Text: text, Chip: "Idea tested, held", Link: link(Ideas), Judge: passed[Ideas]})
		}
	}
	var all []Item
	if len(ideas) > 0 {
		all = append(all, ideas[0])
	}
	for _, it := range []func(Outputs, cube.ZoneNames) (Item, bool){forecastItem, segmentsItem, anomaliesItem, changesItem} {
		if item, ok := it(out, names); ok && passed[item.Finder] != nil {
			item.Judge = passed[item.Finder]
			if item.Finder == Segments {
				item.Chip = fmt.Sprintf("Groups, stable %s", strconv.FormatFloat(item.Judge.Value, 'f', 1, 64))
			}
			all = append(all, item)
		}
	}
	if len(ideas) > 1 {
		all = append(all, ideas[1:]...)
	}
	f.Items = all[:min(len(all), MaxItems)]
	f.Unshown = unshown(newest, passed, all, f.Items)
	f.Regressions = Regressions(runs)
	return f
}

// unshown says, for each passed finder with no line on the Summary, why: it found nothing to show, or the card was
// full.
func unshown(newest []Run, passed map[string]*Judge, all, shown []Item) []Skip {
	var out []Skip
	has := func(items []Item, finder string) bool {
		return slices.ContainsFunc(items, func(it Item) bool { return it.Finder == finder })
	}
	for i := range newest {
		r := &newest[i]
		switch {
		case passed[r.Finder] == nil || has(shown, r.Finder):
		case has(all, r.Finder):
			out = append(out, Skip{Finder: r.Finder, Reason: fmt.Sprintf("It passed, but the Summary shows at most %d model lines and the others ranked higher.", MaxItems)})
		case r.Rows == 0:
			out = append(out, Skip{Finder: r.Finder, Reason: "It passed and found nothing to show, so the Summary has no line for it."})
		default:
			out = append(out, Skip{Finder: r.Finder, Reason: "It passed, but what it found has no line CEAP can say in plain words yet, so it shows only on this page."})
		}
	}
	return out
}

// Newest keeps the newest run of each finder, in the lane order.
func Newest(runs []Run) []Run {
	by := map[string]Run{}
	for _, r := range runs {
		if old, ok := by[r.Finder]; !ok || r.At > old.At {
			by[r.Finder] = r
		}
	}
	out := []Run{}
	for _, name := range Order {
		if r, ok := by[name]; ok {
			out = append(out, r)
		}
	}
	return out
}

func link(finder string) string { return "models/" + finder }

func forecastItem(out Outputs, names cube.ZoneNames) (Item, bool) {
	p := out.Peak
	if p == nil || p.At.IsZero() {
		return Item{}, false
	}
	past := !p.Last.IsZero() && p.Last.Before(now())
	if p.Measure == readingMeasure {
		if !cube.ReadableSeries(p.Series) {
			return Item{}, false
		}
		text := fmt.Sprintf("The forecast's highest %s ahead: %s%s on %s.", cube.ElementName(p.Series), cube.ReadingValue(p.Series, p.Value), cube.UnitNote(p.Series), p.At.Format("Mon 2 Jan 2006"))
		if past {
			text = fmt.Sprintf("The forecast's highest %s is %s%s on %s; %s.", cube.ElementName(p.Series), cube.ReadingValue(p.Series, p.Value), cube.UnitNote(p.Series), p.At.Format("Mon 2 Jan"), pastSpan(p))
		}
		return Item{Finder: Forecast, Text: text, Chip: "Forecast, backtest", Link: link(Forecast)}, true
	}
	where, place := placeOf(p.Series, names)
	text := fmt.Sprintf("The forecast's busiest hour ahead: %s on %s at %s, with %s %s expected.", where, p.At.Format("Mon 2 Jan 2006"), p.At.Format("15:04"),
		round(p.Value), measureWord(p.Measure))
	if past {
		text = fmt.Sprintf("The forecast's busiest hour is %s on %s at %s, with %s %s expected; %s.", where, p.At.Format("Mon 2 Jan"), p.At.Format("15:04"),
			round(p.Value), measureWord(p.Measure), pastSpan(p))
	}
	return Item{Finder: Forecast, Text: text, Chip: "Forecast, backtest", Link: link(Forecast), Place: place}, true
}

// pastSpan says that a forecast covers days that are past, the days just after the data ends, not the days ahead. It
// follows the forecast's value, so a line cut at its first clause still says the value.
func pastSpan(p *Peak) string {
	return fmt.Sprintf("it covers %s to %s, the days just after the data ends, not the days ahead", p.First.Format("2 Jan 2006"), p.Last.Format("2 Jan 2006"))
}

func segmentsItem(out Outputs, _ cube.ZoneNames) (Item, bool) {
	if len(out.Groups) < 2 {
		return Item{}, false
	}
	groups := slices.Clone(out.Groups)
	slices.SortStableFunc(groups, func(a, b Group) int { return int(b.Size - a.Size) })
	kind := plural(groups[0].Kind)
	var named []string
	for _, g := range groups {
		if g.Name != "" {
			named = append(named, g.Name)
		}
	}
	text := fmt.Sprintf("%s kinds of %s, the largest with %s.", spell(len(groups)), kind, plural2(groups[0].Size, groups[0].Kind))
	if len(named) == len(groups) {
		text = fmt.Sprintf("%s kinds of %s: %s.", spell(len(groups)), kind, joinNames(named))
	}
	if len(named) == len(groups) && strings.Contains(GroupName(named[0]), ",") {
		largest := strings.ReplaceAll(GroupName(named[0]), ", ", " and ")
		text = fmt.Sprintf("Of %s kinds of %s, the largest, %s, have %s.", strings.ToLower(spell(len(groups))), kind, plural2(groups[0].Size, groups[0].Kind),
			strings.ToLower(largest[:1])+largest[1:])
	}
	return Item{Finder: Segments, Text: text, Link: link(Segments)}, true
}

func anomaliesItem(out Outputs, names cube.ZoneNames) (Item, bool) {
	u := out.Unusual
	switch {
	case u == nil:
		return Item{}, false
	case u.HasEntity && u.Flagged > 0:
		text := fmt.Sprintf("%s of %s %s unusual.", number(float64(u.Flagged)), plural2(u.Eligible, u.EntityKind), looks(u.Flagged))
		if u.HasLabels && out.Label != "" {
			held := int64(math.Round(u.LabelShare * float64(u.Flagged)))
			text = fmt.Sprintf("%s of %s %s unusual; %s of them have %s rows.", number(float64(u.Flagged)), plural2(u.Eligible, u.EntityKind), looks(u.Flagged), number(float64(held)), LabelWord(out.Label))
		}
		return Item{Finder: Anomalies, Text: text, Chip: "Unusual " + plural(u.EntityKind), Link: link(Anomalies)}, true
	case u.HasTime && u.TimeFlags > 0 && u.Grain == readingGrain:
		return Item{Finder: Anomalies, Text: readingFlags(u), Chip: "Unusual days", Link: link(Anomalies)}, true
	case u.HasTime && u.TimeFlags > 0:
		where, place := placeOf(u.Series, names)
		unit := flagUnit(cmp.Or(u.Grain, "hour"), u.TimeFlags)
		when, chip := u.At.Format("2 Jan 2006")+" at "+u.At.Format("15:04"), "Unusual hours"
		if !strings.Contains(cmp.Or(u.Grain, "hour"), "hour") {
			when, chip = u.At.Format("2 Jan 2006"), "Unusual days"
		}
		if strings.TrimSpace(u.Series) != "" && u.Series != "all" {
			when = where + " on " + when
		}
		value := number(u.Value)
		if out.Noun != "" {
			value += " " + plural(out.Noun)
		}
		text := fmt.Sprintf("%s unusual %s; the largest: %s, %s against %s expected.", number(float64(u.TimeFlags)), unit, when, value, number(u.Expected))
		return Item{Finder: Anomalies, Text: text, Chip: chip, Link: link(Anomalies), Place: place}, true
	}
	return Item{}, false
}

// readingFlags says the unusual days of a reading series; a reading that is zero on most days reads against its usual
// value on a day it is not.
func readingFlags(u *Unusual) string {
	head := fmt.Sprintf("%s unusual %s; the largest: %s on %s, %s%s", number(float64(u.TimeFlags)), flagUnit("day", u.TimeFlags),
		cube.ElementName(u.Series), u.At.Format("2 Jan 2006"), cube.ReadingValue(u.Series, u.Value), cube.UnitNote(u.Series))
	if u.Falls {
		return fmt.Sprintf("%s, where a day with %s usually has %s.", head, cube.ElementName(u.Series), cube.ReadingValue(u.Series, u.Expected))
	}
	return fmt.Sprintf("%s against %s expected.", head, cube.ReadingValue(u.Series, u.Expected))
}

func changesItem(out Outputs, names cube.ZoneNames) (Item, bool) {
	c := out.Change
	if c == nil || c.Before == 0 || c.At.IsZero() || c.Measure == readingCount {
		return Item{}, false
	}
	measure := nounMeasure(c.Measure, out.Noun)
	text := changeSentence(measure, c.Grain, out.Label, c.At, c.Since, c.Until, c.Before, c.After) + "."
	place := false
	if c.HasPart && c.After != c.Before && strings.TrimSpace(c.Part) != "" {
		share := c.PartValue / (c.After - c.Before)
		part := codeValue(c.Dimension, c.Part, out.Meanings)
		if strings.Contains(c.Part, " to ") {
			part = bandPart(c.Dimension, c.Part)
		}
		if c.Dimension == "place" {
			part, place = placeOf(c.Part, names)
		}
		text = changeSentence(measure, c.Grain, out.Label, c.At, c.Since, c.Until, c.Before, c.After) + fmt.Sprintf("; %s holds %s of the change.", part, pct(share))
	}
	chip := "What changed"
	if c.HasPart && strings.TrimSpace(c.Part) != "" {
		chip = "What changed, parts sum"
	}
	return Item{Finder: Changes, Text: text, Chip: chip, Link: link(Changes), Place: place}, true
}

var rawCode = regexp.MustCompile(`^[A-Z0-9_]{2,}$`)

// codeValue reads a raw code value such as VYDAJ with what its column holds: "the type of transaction VYDAJ".
func codeValue(column, value string, meanings map[string]string) string {
	if !rawCode.MatchString(value) || column == "" {
		return value
	}
	words := strings.ReplaceAll(column, "_", " ")
	if m := meaningNoun(meanings[column]); m != "" {
		words = m
	}
	return "the " + words + " " + value
}

// meaningNoun is the noun phrase that opens a column meaning: "Type of transaction (income, ...)." reads "type of
// transaction".
func meaningNoun(meaning string) string {
	m := strings.TrimSpace(meaning)
	if i := strings.IndexAny(m, "(,.;:"); i >= 0 {
		m = strings.TrimSpace(m[:i])
	}
	m = strings.TrimPrefix(strings.TrimPrefix(m, "The "), "the ")
	if m == "" || len(strings.Fields(m)) > 5 {
		return ""
	}
	return strings.ToLower(m[:1]) + m[1:]
}

// placeOf names a series that starts with a place id by the zone lookup; the id stays in the engineer view.
func placeOf(series string, names cube.ZoneNames) (string, bool) {
	head, _, _ := strings.Cut(strings.TrimSpace(series), " ")
	if z, ok := names[head]; ok && z.Name != "" {
		return z.Label(), true
	}
	if _, err := strconv.Atoi(head); err == nil && head != "" {
		return "zone " + head, true
	}
	if level, _, ok := strings.Cut(strings.TrimSpace(series), " at "); ok && level != "" {
		return level + " lines", false
	}
	return series, false
}

// LabelWord is how a label column reads in a sentence: "is fraud" reads "fraud".
func LabelWord(column string) string {
	w := strings.TrimSpace(strings.ReplaceAll(column, "_", " "))
	return strings.TrimPrefix(w, "is ")
}

func measureWord(m string) string {
	w := strings.ReplaceAll(strings.TrimSpace(m), "_", " ")
	if w == "" || w == "rows" {
		return "rows"
	}
	return w
}

func plural(kind string) string {
	k := strings.ReplaceAll(kind, "_", " ")
	switch {
	case k == "":
		return "rows"
	case strings.HasSuffix(k, "s"):
		return k
	}
	return k + "s"
}

func plural2(n int64, kind string) string {
	if n == 1 {
		return "1 " + strings.ReplaceAll(kind, "_", " ")
	}
	return number(float64(n)) + " " + plural(kind)
}

func spell(n int) string {
	if n >= 2 && n <= 9 {
		return []string{"", "", "Two", "Three", "Four", "Five", "Six", "Seven", "Eight", "Nine"}[n]
	}
	return strconv.Itoa(n)
}

func joinWords(items []string) string {
	if len(items) <= 1 {
		return strings.Join(items, "")
	}
	return strings.Join(items[:len(items)-1], ", ") + " and " + items[len(items)-1]
}

// joinNames lists group names that may hold commas themselves, so they part with semicolons.
func joinNames(names []string) string {
	out := make([]string, len(names))
	for i, n := range names {
		out[i] = GroupName(n)
	}
	if !slices.ContainsFunc(out, func(n string) bool { return strings.Contains(n, ",") }) {
		return joinWords(out)
	}
	for i := 1; i < len(out); i++ {
		if out[i] != "" {
			out[i] = strings.ToLower(out[i][:1]) + out[i][1:]
		}
	}
	return strings.Join(out[:len(out)-1], "; ") + "; and " + out[len(out)-1]
}

var hourMeasure = regexp.MustCompile(`\brides (weekday|weekend) h(\d{2})\b`)

// GroupName reads a group's name in plain words: the zone profile measure "rides weekday h06" reads "weekday rides at
// 06:00".
func GroupName(name string) string {
	name = hourMeasure.ReplaceAllString(name, "$1 rides at $2:00")
	return shareMeasure.ReplaceAllStringFunc(name, func(m string) string {
		p := shareMeasure.FindStringSubmatch(m)
		more := map[string]string{"high": "more", "low": "fewer", "High": "More", "Low": "Fewer"}[p[1]]
		switch {
		case p[2] == "amount" && p[3] == "zero":
			return more + " zero-amount payments"
		case p[2] == "amount" && p[3] == "neg":
			return more + " negative payments"
		case p[2] == "amount":
			exp, _ := strconv.Atoi(strings.TrimPrefix(p[3], "e"))
			return fmt.Sprintf("%s payments of %s to %s", more, number(math.Pow(10, float64(exp))), number(math.Pow(10, float64(exp+1))))
		}
		return more + " " + strings.ToUpper(p[3]) + " payments"
	})
}

// shareMeasure is a card profile's share measure in a group name: "high amount e3" is a high share of payments of
// 1,000 to 10,000, "low code vydaj" a low share of VYDAJ payments.
var shareMeasure = regexp.MustCompile(`\b(high|low|High|Low) (amount|code) (e-?\d|zero|neg|[A-Za-z0-9]+)\b`)

func sentence(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

func pct(v float64) string { return strconv.FormatFloat(100*v, 'f', 1, 64) + "%" }

// number writes a count with thousands separators, or one decimal for a fraction.
func number(v float64) string {
	if v != math.Trunc(v) {
		return strconv.FormatFloat(v, 'f', 1, 64)
	}
	s := strconv.FormatInt(int64(math.Abs(v)), 10)
	var b strings.Builder
	if v < 0 {
		b.WriteByte('-')
	}
	for i, c := range s {
		if i > 0 && (len(s)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(c)
	}
	return b.String()
}

func looks(n int64) string {
	if n == 1 {
		return "looks"
	}
	return "look"
}
