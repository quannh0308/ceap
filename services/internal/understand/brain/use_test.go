package brain

import (
	"strings"
	"testing"

	"github.com/quannh0308/ceap/services/internal/understand/home"
)

func TestUseOfGivesOneStatePerModel(t *testing.T) {
	writer := Model{Name: "review-writer", Version: 23, State: "champion", Decider: DeciderModel, Scores: &Scores{}}
	rule := Model{Name: "repurchase", Version: 4, State: "rejected", Decider: DeciderRule, Scores: &Scores{}}
	test := []home.Action{{Title: "Review campaign", State: home.StateRunning, Note: home.TestRun, Model: "review-writer@23"}}
	if u := UseOf(&writer, test); u.State != UseTestOnly || !strings.Contains(u.Text, "runs as a test only") {
		t.Fatalf("%+v", u)
	}
	live := []home.Action{{Title: "Win-back", State: home.StateRunning, Model: "rule: " + RuleOf("repurchase")}, {Title: "Dormant", State: home.StateRunning, Model: "rule: " + RuleOf("repurchase")}}
	if u := UseOf(&rule, live); u.State != UseRule || u.Text != "The rule is in use by 2 actions (Win-back, Dormant); the model is not used." {
		t.Fatalf("%+v", u)
	}
	if u := UseOf(&writer, []home.Action{{Title: "Campaign", State: home.StateRunning, Model: "review-writer@21"}}); u.State != UseModel {
		t.Fatalf("%+v", u)
	}
	if u := UseOf(&writer, []home.Action{{Title: "Campaign", State: home.StateSuggested, Model: "review-writer@23"}}); u.State != UseNone {
		t.Fatalf("%+v", u)
	}
	if u := UseOf(&rule, nil); u.Text != "The rule decides, and no action uses it yet." {
		t.Fatalf("%+v", u)
	}
}
