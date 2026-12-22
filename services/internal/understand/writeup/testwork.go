package writeup

import "strings"

var testTitles = []string{"Lane ", "Fixture ", "S50"}

// TestWork is whether a build made a recipe, program or model to test a lane or as a fixture: its id starts s50 or
// its title names a lane or a fixture. The brief leaves such work out, as the recipe list folds it.
func TestWork(id, title string) bool {
	if strings.HasPrefix(strings.ToLower(id), "s50") {
		return true
	}
	for _, t := range testTitles {
		if strings.HasPrefix(title, t) {
			return true
		}
	}
	return false
}

// FlowTestWork is TestWork for a flow, whose id is its kind and its recipe or program id, as recipe-train:s50t-card.
func FlowTestWork(id, title string) bool {
	_, own, _ := strings.Cut(id, ":")
	return TestWork(own, title)
}
