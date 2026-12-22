package api

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// TestTheTestPredicateMatchesTheWebOnTheSharedCases reads the cases the web's isTestWork is tested against, so the
// server's and the web's one test predicate cannot drift apart.
func TestTheTestPredicateMatchesTheWebOnTheSharedCases(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "..", "..", "web", "src", "lib", "testWork.cases.json"))
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		ID    string `json:"id"`
		Title string `json:"title"`
		Test  bool   `json:"test"`
	}
	if err := json.Unmarshal(raw, &cases); err != nil || len(cases) == 0 {
		t.Fatalf("%v %d", err, len(cases))
	}
	for _, c := range cases {
		if got := isTestRecipe(c.ID, c.Title); got != c.Test {
			t.Errorf("%q %q: %v, want %v", c.ID, c.Title, got, c.Test)
		}
	}
}
