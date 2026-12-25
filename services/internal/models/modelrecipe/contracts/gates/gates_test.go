package gates

import (
	"strings"
	"testing"
)

func TestTheTrainGatesRefuseWhatTheTrainStepRefuses(t *testing.T) {
	g := Train
	if g.MinTrainPositives != 500 || g.MinTrainNegatives != 500 || g.MinTestPositives != 100 || g.WindowCuts != [2]float64{0.6, 0.8} {
		t.Fatalf("gates %+v", g)
	}
	if why := g.Refusal(400, 4600); !strings.Contains(why, "about 240 positives and 2,760 negatives") {
		t.Fatalf("400 positives: %q", why)
	}
	if why := g.Refusal(1000, 9000); why != "" {
		t.Fatalf("1,000 positives should pass: %q", why)
	}
	if why := g.Refusal(900, 300); !strings.Contains(why, "180 negatives") {
		t.Fatalf("few negatives: %q", why)
	}
	if n := g.MinPositives(); n != 834 {
		t.Fatalf("min positives %d", n)
	}
	if g.Refusal(g.MinPositives(), 10_000) != "" || g.Refusal(g.MinPositives()-1, 10_000) == "" {
		t.Fatal("MinPositives is not the edge of Refusal")
	}
}
