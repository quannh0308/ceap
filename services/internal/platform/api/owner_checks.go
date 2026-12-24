package api

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/models/modelrecipe/plain"
	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
	"github.com/quannh0308/ceap/services/internal/understand/home"
)

// recordHomeChecks records CEAP's own checks on the Summary and on the Quality page, each as its own page check.
func (s *Server) recordHomeChecks(ctx context.Context, f home.Family, issues []home.Issue, out *gen.DataHome) {
	s.recordSurfaceCheck(ctx, f.ID, "summary", "Summary", homeLeaks(out))
	s.recordSurfaceCheck(ctx, f.ID, "quality", "Quality", qualityHits(f, issues, out))
}

// qualityHits are CEAP's own checks on the Quality page an owner reads: raw forms left in a data issue or a reading,
// and a column empty on many rows that no issue names.
func qualityHits(f home.Family, issues []home.Issue, out *gen.DataHome) []string {
	var hits []string
	for i := range out.Quality.Issues {
		if is := &out.Quality.Issues[i]; is.FixBy != home.FixCEAP {
			hits = append(hits, surfaceLeaks("The quality issue "+fmt.Sprintf("%q", is.Label), is.Label)...)
		}
	}
	if out.Readings != nil {
		for _, r := range *out.Readings {
			hits = append(hits, surfaceLeaks("The reading of "+r.Column, r.Reason)...)
		}
	}
	hits = append(hits, home.SpanHits(f)...)
	hits = append(hits, home.KeyHits(f, issues)...)
	hits = append(hits, splitHits(f, issueLines(out)...)...)
	return append(hits, home.UnlistedEmpty(f, issues)...)
}

// issueLines are the data issue labels and reading reasons the Quality page shows.
func issueLines(out *gen.DataHome) []string {
	var lines []string
	for i := range out.Quality.Issues {
		if out.Quality.Issues[i].FixBy != home.FixCEAP {
			lines = append(lines, out.Quality.Issues[i].Label)
		}
	}
	if out.Readings != nil {
		for _, r := range *out.Readings {
			lines = append(lines, r.Reason)
		}
	}
	return lines
}

// familyColumns are the column names of every table of the family.
func familyColumns(f home.Family) []string {
	var cols []string
	for _, m := range f.Members {
		for i := range m.Columns {
			cols = append(cols, m.Columns[i].Name)
		}
	}
	return cols
}

// splitHits are the lines that show a real column's name split into fragments.
func splitHits(f home.Family, lines ...string) []string {
	cols := familyColumns(f)
	var out []string
	for _, l := range lines {
		for _, n := range plain.SplitNames(l, cols) {
			out = append(out, fmt.Sprintf("A line shows the column name %q split into fragments: %q.", n, l))
		}
	}
	return out
}

// dataListHits are CEAP's own checks on the Data list: per family, a table whose line is about another table or the
// family, not about itself, and lines several tables share word for word.
func dataListHits(datasets []dataset.Dataset, places map[string]home.Placement, notes []string) map[string][]string {
	byFamily := map[string][]int{}
	for i := range datasets {
		if main := places[datasets[i].ID].Main; main != "" {
			byFamily[main] = append(byFamily[main], i)
		}
	}
	out := map[string][]string{}
	for main, rows := range byFamily {
		out[main] = familyListHits(datasets, rows, notes)
	}
	return out
}

// familyListHits are the Data list checks on the rows of one family.
func familyListHits(datasets []dataset.Dataset, rows []int, notes []string) []string {
	same := map[string]int{}
	for _, i := range rows {
		same[notes[i]]++
	}
	var out []string
	for _, i := range rows {
		id, note := datasets[i].ID, notes[i]
		if same[note] > 1 {
			out = append(out, fmt.Sprintf("The Data list line of %s, %q, is the same on %d tables.", tableName(id), note, same[note]))
			continue
		}
		if other, ok := otherTableIn(datasets, rows, i, note); ok {
			out = append(out, fmt.Sprintf("The Data list line of %s, %q, is about %s, not about its own table.", tableName(id), note, other))
		}
	}
	return out
}

// otherTableIn is the other family table a row's line is about, when it names one.
func otherTableIn(datasets []dataset.Dataset, rows []int, self int, note string) (string, bool) {
	for _, j := range rows {
		if other := tableName(datasets[j].ID); j != self && strings.Contains(note, other+" table") {
			return other, true
		}
	}
	return "", false
}

// recordListHits records the Data list checks on each family, so a family whose list reads well clears its old hits.
func (s *Server) recordListHits(ctx context.Context, hits map[string][]string, places map[string]home.Placement) {
	done := map[string]bool{}
	for _, p := range places {
		if p.Main != "" && !done[p.Main] {
			done[p.Main] = true
			s.recordSurfaceCheck(ctx, p.Main, "data-list", "The Data list", hits[p.Main])
		}
	}
}

// badgeHits is CEAP's own check on the side menu's Pipeline badge: it must never name, as waiting on a person, a start
// step that CEAP starts itself and has not run yet.
func badgeHits(p *gen.Pipeline, badge *string) []string {
	if p == nil || badge == nil {
		return nil
	}
	var out []string
	for i := range p.ColdStart {
		c := &p.ColdStart[i]
		ownWork := c.Runs != nil && c.Runs.Last == nil && c.Runs.Starts != gen.StepRunsStartsPerson && c.Runs.Starts != gen.StepRunsStartsNotRun
		if ownWork && (c.State == "attention" || c.State == "blocked") && strings.Contains(*badge, c.Name) {
			out = append(out, fmt.Sprintf("The Pipeline badge %q names %s as waiting on a person, but CEAP starts it itself.", *badge, c.Name))
		}
	}
	return out
}

var (
	monthOnly  = regexp.MustCompile(`\bin (?:Jan|Feb|Mar|Apr|May|Jun|Jul|Aug|Sep|Oct|Nov|Dec) \d{4}\b`)
	hourLine   = regexp.MustCompile(`(?i)\bhours? of the day\b|\bout of 24 hours\b|\bat \d{1,2}:00\b`)
	domainWord = regexp.MustCompile(`\b(?:It looks like|It reads this as)\b`)
)

// briefHits are CEAP's own checks on its brief, as an owner reads it: a learnt line too dense to read, a family whose
// largest table the opening line does not count, labels known to be injected that the opening does not name, a lookup
// read as a kind of business, a span of days named as a month, a pattern by hour on too few days and raw forms left.
func briefHits(f home.Family, b *gen.WrittenBrief) []string {
	var out []string
	lines := []string{b.Analysed.Text}
	for _, l := range b.Learnt {
		lines = append(lines, l.Text)
		if n := plain.Quantities(l.Text); n > plain.OwnerQuantities {
			out = append(out, fmt.Sprintf("The learnt line %q gives %d quantities, over the %d an owner reads at a glance.", l.Text, n, plain.OwnerQuantities))
		}
	}
	for _, sg := range b.Suggests {
		lines = append(lines, sg.Text)
	}
	out = append(out, openingHits(f, b.Analysed.Text)...)
	n := home.FamilyNumbers(f)
	days := spanDays(n.From, n.To)
	for _, line := range lines[1:] {
		if days > 0 && days < 14 && hourLine.MatchString(line) {
			out = append(out, fmt.Sprintf("The line %q tells an hour-of-day pattern from %d days of data.", line, days))
		}
	}
	out = append(out, splitHits(f, lines...)...)
	return append(out, surfaceLeaks("The brief", lines...)...)
}

// openingHits are the checks on the brief's opening line: the table that holds most of the data, injected labels, a
// lookup read as a business, and a span of days named as a month.
func openingHits(f home.Family, text string) []string {
	var out []string
	n := home.FamilyNumbers(f)
	if big := n.Table(n.Largest); 2*big.Rows > n.Rows && len(n.Tables) > 1 {
		count := home.FormatCount(big.Rows)
		if !strings.Contains(text, ": "+count) && !strings.Contains(text, "from its "+count) {
			out = append(out, fmt.Sprintf("The brief neither leads with the %s %s, the table that holds most of the data, nor says its findings come from it.",
				count, home.Plural(big.Noun)))
		}
	}
	if line, _, ok := home.Injected(f); ok && !strings.Contains(text, "partly") {
		out = append(out, "The brief does not say first what CEAP knows: "+line)
	}
	if home.IsLookup(f) && domainWord.MatchString(text) {
		out = append(out, "The brief reads a lookup table as a kind of business data.")
	}
	if days := spanDays(n.From, n.To); days > 0 && days < home.ShortSpanDays && monthOnly.MatchString(text) {
		out = append(out, fmt.Sprintf("The brief names %d days of data as a whole month.", days))
	}
	return out
}

func spanDays(from, to string) int {
	a, errA := time.Parse(time.DateOnly, from)
	z, errB := time.Parse(time.DateOnly, to)
	if errA != nil || errB != nil {
		return 0
	}
	return int(z.Sub(a).Hours()/24) + 1
}

// estimatedCounts are the distinct counts of a table's columns that its profile estimates, not counts.
func estimatedCounts(cols []dataset.ColumnProfile) []int64 {
	var out []int64
	for i := range cols {
		if cols[i].DistinctCount > plain.ExactDistinct {
			out = append(out, cols[i].DistinctCount)
		}
	}
	return out
}

// bareEstimateHits is CEAP's own check that the lines saying what the data is give an estimated count as "about".
func bareEstimateHits(lines []string, estimates []int64) []string {
	var out []string
	for _, l := range lines {
		for _, n := range plain.BareEstimates(l, estimates) {
			out = append(out, fmt.Sprintf("The line %q gives the estimated count %s as exact.", l, n))
		}
	}
	return out
}

// findingHits are CEAP's own checks on the fixes the Quality page lists from a table's checks: raw forms, such as a
// column name split into fragments, left in their sentences and reasons.
func findingHits(findings []gen.Finding, columns []string) []string {
	var out []string
	for i := range findings {
		f := &findings[i]
		lines := []string{derefText(f.Sentence)}
		if f.Fit != nil {
			lines = append(lines, f.Fit.Reason)
		}
		out = append(out, surfaceLeaks("The fix for "+f.CheckId, lines...)...)
		for _, l := range lines {
			for _, n := range plain.SplitNames(l, columns) {
				out = append(out, fmt.Sprintf("The fix for %s shows the column name %q split into fragments.", f.CheckId, n))
			}
		}
	}
	return out
}
