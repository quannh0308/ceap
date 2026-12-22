package writeup

import (
	"strings"
	"testing"
	"time"

	"github.com/quannh0308/ceap/services/internal/models/pipeline"
)

func TestTheBriefRunsLeaveOutTestFlowsAndWhatAPersonStarts(t *testing.T) {
	flows := pipeline.Flows{Live: []pipeline.Flow{
		{ID: "recipe-train:s50t-card-fraud", Kind: "recipe-train", Title: "Lane T: card fraud, train check: learn",
			Triggers: []pipeline.Trigger{{Words: "Only when you start it"}}},
		{ID: "program:s50r-reactive", Kind: "program", Title: "S50r reactive", Triggers: []pipeline.Trigger{{Words: "After each cube"}}},
		{ID: "understand", Kind: pipeline.FlowUnderstand, Title: "Understand with models", Triggers: []pipeline.Trigger{{Words: "After each cube"}}},
	}}
	r := RunsOf("card_history", flows, time.Date(2026, 12, 22, 0, 0, 0, 0, time.UTC))
	if len(r.Items) != 1 || r.Items[0].Title != "Understand with models" {
		t.Fatalf("items %+v", r.Items)
	}
	if got := RunsSentence(r); strings.Contains(got, "(") || got != "Runs on its own after each new version. Next: when you load a new version." {
		t.Fatal(got)
	}
	if !TestWork("s50m-plain", "") || !FlowTestWork("x:y", "Fixture buyers") || TestWork("retail-repeat-buyers", "Buyers who order again") {
		t.Fatal("test work misread")
	}
}
