package writeup

import (
	"fmt"
	"slices"
	"strings"
	"time"
)

const (
	storeTables = "S3 Tables"
	staleSize   = 48 * time.Hour
	maxTriggers = 3
)

var serviceNames = map[string]string{"glue": "Glue", "stepfunctions": "Step Functions", "step_functions": "Step Functions", "sfn": "Step Functions",
	"bedrock": "Bedrock", "lambda": "Lambda", "s3vectors": "S3 Vectors", "s3_vectors": "S3 Vectors", "athena": "Athena"}

// builtPart says what CEAP built in one sentence, with fewer counts until it fits its budget.
func builtPart(b Built, found bool, now time.Time) BuiltPart {
	if !found {
		return BuiltPart{Text: "Built: CEAP has not read its stores yet.", Items: []BuiltLine{}}
	}
	counts := slices.DeleteFunc(slices.Clone(b.Counts), func(c Count) bool { return c.History })
	text := builtText(b, counts)
	for len(counts) > 0 && wordCount(text)+moreControl > Budgets[PartBuilt] {
		counts = counts[:len(counts)-1]
		text = builtText(b, counts)
	}
	part := BuiltPart{Text: text, ReadAt: stamp(b.ReadAt), Items: builtLines(b)}
	if !b.ReadAt.IsZero() && now.Sub(b.ReadAt) > staleSize {
		part.Fold = "Size from " + b.ReadAt.UTC().Format(dayMonth) + "."
	}
	return part
}

func builtText(b Built, counts []Count) string {
	var tables, bytes int64
	for _, it := range b.Items {
		if it.Store == storeTables {
			tables++
			bytes += it.Bytes
		}
	}
	head := count(tables) + " " + plural("table", tables) + " in S3 Tables"
	if sized := size(bytes); sized != "" {
		head += " (" + sized + ")"
	}
	parts := []string{head}
	for _, c := range counts {
		parts = append(parts, count(c.N)+" "+countWords(c))
	}
	return "Built " + joinAnd(parts) + "."
}

// countWords are a count's words, which name the plural, with the first plural word made singular for one.
func countWords(c Count) string {
	if c.N != 1 {
		return c.Words
	}
	ws := strings.Fields(c.Words)
	for i, w := range ws {
		if s, ok := strings.CutSuffix(w, "ies"); ok {
			ws[i] = s + "y"
			break
		}
		if s, ok := strings.CutSuffix(w, "s"); ok {
			ws[i] = s
			break
		}
	}
	return strings.Join(ws, " ")
}

func builtLines(b Built) []BuiltLine {
	out := []BuiltLine{}
	for _, it := range b.Items {
		out = append(out, BuiltLine{Purpose: it.Purpose, Store: it.Store, Size: size(it.Bytes), Engineer: it.Engineer})
	}
	for _, c := range b.Counts {
		n := c.N
		out = append(out, BuiltLine{Purpose: c.Words, Store: "DynamoDB", Count: &n})
	}
	return out
}

// runsPart says up to 3 triggers with their services and the next run, with fewer triggers until it fits.
func runsPart(r Runs, found bool) RunsPart {
	if !found || len(r.Items) == 0 {
		return RunsPart{Text: "Runs nothing on its own yet.", Items: []RunLine{}}
	}
	n := min(maxTriggers, len(r.Items))
	text := runsText(r.Items, n)
	for n > 1 && wordCount(text)+moreControl > Budgets[PartRuns] {
		n--
		text = runsText(r.Items, n)
	}
	return RunsPart{Text: text, ReadAt: stamp(r.ReadAt), Items: runLines(r.Items), Fold: runsFold(r.Items)}
}

// runsText joins triggers that use the same services, as "daily at 04:00 UTC and Mondays at 03:00 UTC (Glue)".
func runsText(items []RunItem, n int) string {
	var groups []string
	for i := 0; i < n; {
		j, triggers := i, []string{}
		for j < n && slices.Equal(items[j].Services, items[i].Services) {
			triggers = append(triggers, items[j].Trigger)
			j++
		}
		groups = append(groups, joinAnd(triggers)+servicesPhrase(items[i].Services))
		i = j
	}
	return "Runs on its own " + strings.Join(groups, ", ") + ". Next: " + nextRun(items) + "."
}

func servicesPhrase(services []string) string {
	if len(services) == 0 {
		return ""
	}
	var words []string
	for _, s := range services {
		words = append(words, orText(serviceNames[strings.ToLower(s)], s))
	}
	return " (" + strings.Join(words, ", ") + ")"
}

func nextRun(items []RunItem) string {
	var next time.Time
	for i := range items {
		it := &items[i]
		if !it.Next.IsZero() && (next.IsZero() || it.Next.Before(next)) {
			next = it.Next
		}
	}
	if next.IsZero() {
		return "when you load a new version"
	}
	return next.UTC().Format(dayMonth)
}

func runLines(items []RunItem) []RunLine {
	out := []RunLine{}
	for i := range items {
		it := &items[i]
		l := RunLine{Trigger: it.Trigger, Services: it.Services, Title: it.Title, Last: stamp(it.Last), Next: stamp(it.Next)}
		if it.PerRunUSD > 0 {
			v := it.PerRunUSD
			l.PerRunUSD = &v
		}
		out = append(out, l)
	}
	return out
}

func runsFold(items []RunItem) string {
	var parts []string
	for i := range items {
		it := &items[i]
		s := orText(it.Title, it.Trigger) + ": " + it.Trigger
		if !it.Last.IsZero() {
			s += ", last " + it.Last.UTC().Format(dayMonth) + " (" + orText(it.LastState, "done") + ")"
		}
		if it.PerRunUSD > 0 {
			s += ", " + usd(it.PerRunUSD) + " a run"
		}
		parts = append(parts, s+".")
	}
	return strings.Join(parts, " ")
}

// costPart says the quiet-day cost and the 14-day average, both estimates.
func costPart(c Cost, err error) CostPart {
	if err != nil {
		return CostPart{Text: "Costs: CEAP could not read its cost records.", NotCounted: []string{}, Source: SourceLedger}
	}
	text := "Costs " + aboutUSD(c.QuietDayUSD) + " a quiet day and " + usd(c.Avg14USD) + " a day over 14 days (estimates"
	if c.Source == SourceJobRuns {
		text += "; Glue only so far"
	}
	quiet, avg := c.QuietDayUSD, c.Avg14USD
	return CostPart{Text: text + ").", QuietDayUSD: &quiet, Avg14USD: &avg, ByService: c.ByService, Accuracy: c.Accuracy,
		NotCounted: orList(c.NotCounted), Source: c.Source, Fold: costFold(c)}
}

func aboutUSD(v float64) string {
	if v < minUSD {
		return usd(v)
	}
	return "about " + usd(v)
}

func costFold(c Cost) string {
	var parts []string
	for _, s := range sortedKeys(c.ByService) {
		parts = append(parts, fmt.Sprintf("%s %s (%s)", serviceName(s), usd(c.ByService[s]), orText(c.Accuracy[s], AccuracyRough)))
	}
	if len(c.NotCounted) > 0 {
		parts = append(parts, "Not counted: "+joinAnd(c.NotCounted))
	}
	return strings.Join(parts, "; ")
}

func serviceName(s string) string { return orText(serviceNames[strings.ToLower(s)], s) }

func sortedKeys(m map[string]float64) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

func orList(l []string) []string {
	if l == nil {
		return []string{}
	}
	return l
}

func stamp(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}
