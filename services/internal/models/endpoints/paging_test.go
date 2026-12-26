package endpoints

import (
	"context"
	"fmt"
	"slices"
	"testing"
)

// TestEveryListOfAClearReadsEveryPage pages every list two items at a time, so the 5 configs, 5 models and 5 alarms of
// the fixture take three pages each. A clear must still leave nothing, read each list more than once, and find every
// tagged leftover.
func TestEveryListOfAClearReadsEveryPage(t *testing.T) {
	g := leftRig()
	g.aws.pageSize = 2
	for i := range 3 {
		n := fmt.Sprintf("ceap-dev-gone-tagged-%d", i)
		g.aws.configs[n], g.aws.models[n], g.aws.alarms[n] = "v1", true, true
		g.aws.tags[n] = "gone"
	}
	found, err := g.s.Leftovers(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if got := len(found["gone"]); got != 9 {
		t.Fatalf("leftovers found %d of the 9 tagged resources on later pages: %v", got, found["gone"])
	}
	tagged := append(slices.Clone(leftTagged), found["gone"]...)
	if _, err := g.s.Clear(context.Background(), "gone", tagged); err != nil {
		t.Fatal(err)
	}
	for kind, names := range leftNow(g) {
		if len(names) != 0 {
			t.Fatalf("a clear over pages of 2 left %s %v: a page was skipped", kind, names)
		}
	}
	reads := map[string]int{}
	for _, c := range g.aws.calls {
		reads[c]++
	}
	for _, op := range []string{"ListEndpointConfigs", "ListModels", "DescribeAlarms"} {
		if reads[op] < 6 {
			t.Fatalf("%s was read %d times; three pages for Leftovers and three for the clear's own list", op, reads[op])
		}
	}
}

func TestTheClearTableHoldsOnPages(t *testing.T) {
	for _, r := range clearRows() {
		t.Run(r.name(), func(t *testing.T) {
			g := leftRig()
			g.aws.pageSize = 1
			want, _ := failRows(g, []clearRow{r})
			_, _ = g.s.Clear(context.Background(), "gone", leftTagged)
			for kind, got := range leftNow(g) {
				if len(got) != len(want[kind]) {
					t.Fatalf("on pages of 1, %s left %v, want %v", kind, got, want[kind])
				}
			}
		})
	}
}
