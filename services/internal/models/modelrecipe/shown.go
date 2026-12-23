package modelrecipe

import "github.com/quannh0308/ceap/services/internal/models/modelrecipe/plain"

// RunSkipped is the state a page shows for a block that ran but did nothing on this data.
const RunSkipped = "skipped"

// Shown is how a page shows one finished block of a run, for any recipe, by the shared wording layer: a step that
// checked nothing, or read and wrote no rows and left only stock text, reads as skipped with its reason, never as
// passed; a step that wrote more rows than it read says where the added rows come from.
func Shown(st BlockState, noun string) (state, line string) {
	state, line = st.State, plain.Units(plain.Text(st.Sentence), noun)
	if st.State == RunFailed {
		return state, plain.Units(plain.Failure(st.Sentence), noun)
	}
	if st.State != RunPassed && st.State != "carried" {
		return state, line
	}
	switch {
	case plain.CheckedNothing(line):
		return RunSkipped, line
	case st.In == 0 && st.Out == 0 && plain.Stock(line):
		return RunSkipped, plain.NothingDone
	}
	return state, plain.Added(line, st.In, st.Out, noun)
}
