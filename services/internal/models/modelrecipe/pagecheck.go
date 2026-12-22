package modelrecipe

import (
	"fmt"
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
	for _, l := range plain.PageLeaks(line) {
		hits = append(hits, fmt.Sprintf("The %s block's line shows a %s, %q.", b, l.Kind, l.Text))
	}
	if st.Verdict == "lost" && !strings.Contains(strings.ToLower(line), "worse") {
		hits = append(hits, fmt.Sprintf("The %s block lost to its baseline, but its line does not say so.", b))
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
