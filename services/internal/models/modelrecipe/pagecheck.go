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
	for _, b := range blocks {
		st := r.Blocks[b]
		if st.State != RunPassed && st.State != "carried" {
			continue
		}
		line := plain.Text(st.Sentence)
		if strings.TrimSpace(line) == "" {
			hits = append(hits, fmt.Sprintf("The %s block passed with no result, so its page shows stock text.", b))
			continue
		}
		for _, l := range plain.Leaks(line) {
			hits = append(hits, fmt.Sprintf("The %s block's line shows a %s, %q.", b, l.Kind, l.Text))
		}
		if st.Verdict == "lost" && !strings.Contains(strings.ToLower(line), "worse") {
			hits = append(hits, fmt.Sprintf("The %s block lost to its baseline, but its line does not say so.", b))
		}
	}
	return hits
}
