package modelrecipe

import (
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/quannh0308/ceap/services/internal/models/modelrecipe/plain"
)

// CheckRun is CEAP's own check of the lines its pages show for one run, after the shared wording layer worded them: a
// block that passed with no result says only stock text, a line that still reads a raw id, key or ISO time leaks, and
// a result that lost to its baseline must say so.
func CheckRun(r Run) []string {
	var hits []string
	blocks := make([]string, 0, len(r.Blocks))
	for b := range r.Blocks {
		blocks = append(blocks, b)
	}
	slices.Sort(blocks)
	if r.State == RunFailed {
		hits = append(hits, failureHits("run", r.Error)...)
	}
	for _, b := range blocks {
		hits = append(hits, blockHits(r, b)...)
	}
	return hits
}

// blockHits are the page check's hits on one block of a run.
func blockHits(r Run, b string) []string {
	st := r.Blocks[b]
	if st.State == RunFailed {
		return failureHits(b, st.Sentence)
	}
	if st.State != RunPassed && st.State != "carried" {
		return nil
	}
	var hits []string
	if (b == BlockScore || b == BlockStore) && st.Out == 0 && r.Input.ModelVersion > 0 {
		hits = append(hits, fmt.Sprintf("The %s block read 0 rows from model %d and still passed, so the run picks from nothing.", b, r.Input.ModelVersion))
	}
	line := plain.Text(st.Sentence)
	if strings.TrimSpace(line) == "" {
		return append(hits, fmt.Sprintf("The %s block passed with no result, so its page shows stock text.", b))
	}
	hits = append(hits, LineHits(b, st.State, st.In, st.Out, line)...)
	if h := ChipHit(b, Chip(st.State, st.Verdict), line); h != "" {
		hits = append(hits, h)
	}
	if st.Verdict == "lost" && !strings.Contains(strings.ToLower(line), "worse") {
		hits = append(hits, fmt.Sprintf("The %s block lost to its baseline, but its line does not say so.", b))
	}
	return hits
}

var namesAdded = regexp.MustCompile(`(?i)\badd(?:s|ed)?\b`)

// LineHits are the page check's hits on the line one finished block shows, after the wording layer worded it, for any
// recipe: a raw form, a step that checked nothing and still reads as passed, a step that wrote more rows than it read
// with no word on the added rows, and stock text where the step's own result should be.
func LineHits(block, state string, in, out int64, line string) []string {
	var hits []string
	for _, l := range plain.PageLeaks(line) {
		hits = append(hits, fmt.Sprintf("The %s block's line shows a %s, %q.", block, l.Kind, l.Text))
	}
	if state != RunPassed && state != "carried" {
		return hits
	}
	if plain.CheckedNothing(line) {
		hits = append(hits, fmt.Sprintf("The %s block checked nothing (%q), but it reads as passed.", block, line))
	}
	if in > 0 && out > in && !namesAdded.MatchString(line) {
		hits = append(hits, fmt.Sprintf("The %s block wrote %d rows from the %d it read, and its line does not say where the %d added rows come from.", block, out, in, out-in))
	}
	if plain.Stock(line) {
		hits = append(hits, fmt.Sprintf("The %s block's line is stock text, %q, not what it did with this data.", block, line))
	}
	return hits
}

// failureHits checks the words a failed run or block shows: they go through the same wording layer, and must name what
// they speak of, with no raw form and no blank where a name should be.
func failureHits(where, text string) []string {
	if strings.TrimSpace(text) == "" {
		return nil
	}
	line := plain.Failure(text)
	var hits []string
	if plain.BlankName(text) {
		hits = append(hits, fmt.Sprintf("The %s failure was written with a blank where a name should be.", where))
	}
	for _, l := range plain.PageLeaks(line) {
		hits = append(hits, fmt.Sprintf("The %s failure shows a %s, %q.", where, l.Kind, l.Text))
	}
	return hits
}

// ChipHit is the page check's hit on a block whose chip says the opposite of its own line, or "" when they agree.
func ChipHit(block, chip, line string) string {
	why := ChipDisagrees(chip, line)
	if why == "" {
		return ""
	}
	return fmt.Sprintf("The %s block's chip reads %s, but %s.", block, chip, why)
}
