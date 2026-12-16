package api

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"go.yaml.in/yaml/v4"

	"github.com/quannh0308/ceap/services/internal/understand/business"
)

// dataRowLists finds every list of data rows in the API: an array whose items are arrays of cells.
func dataRowLists(node any, path string, found map[string]any) {
	switch n := node.(type) {
	case map[string]any:
		if items, ok := n["items"].(map[string]any); ok && n["type"] == "array" && items["type"] == "array" {
			found[path] = n["maxItems"]
		}
		for k, v := range n {
			dataRowLists(v, path+"/"+k, found)
		}
	case []any:
		for i, v := range n {
			dataRowLists(v, fmt.Sprintf("%s[%d]", path, i), found)
		}
	}
}

func TestAPinOrDrillAnswerHoldsTheFirst100Rows(t *testing.T) {
	rows := make([][]string, 150)
	if got := firstRows(rows); len(got) != 100 {
		t.Fatalf("%d rows", len(got))
	}
	if got := firstRows(nil); got == nil || len(got) != 0 {
		t.Fatalf("no rows is an empty list: %v", got)
	}
	if got := convertDrill(&business.Drill{Rows: rows}); len(got.Rows) != 100 {
		t.Fatalf("drill %d rows", len(got.Rows))
	}
}

func TestEveryListOfDataRowsHoldsAtMost100Rows(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "..", "..", "api", "openapi.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	found := map[string]any{}
	dataRowLists(doc, "", found)
	if len(found) == 0 {
		t.Fatal("the API has no list of data rows; the walk is broken")
	}
	for path, most := range found {
		if n, ok := most.(int); !ok || n > 100 {
			t.Errorf("%s has maxItems %v; a list of data rows holds at most 100", path, most)
		}
	}
}
