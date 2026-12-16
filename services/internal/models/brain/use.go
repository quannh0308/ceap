package brain

import (
	"fmt"
	"strings"

	"github.com/quannh0308/ceap/services/internal/understand/home"
)

const (
	UseModel    = "in_use"
	UseTestOnly = "test_only"
	UseRule     = "rule_in_use"
	UseNone     = "not_used"
)

// Use is the one in-use state of a model that Models, What CEAP learned and Pipeline all show.
type Use struct {
	State string
	Text  string
}

// UsesModel says whether an action ranks by this model, any version of it, or by its rule.
func UsesModel(a *home.Action, m *Model) bool {
	return a.Model != "" && (a.Model == m.Name || strings.HasPrefix(a.Model, m.Name+"@") || a.Model == "rule: "+RuleOf(m.Name))
}

// Reaches says whether an action that runs reaches people; a blocked action or a test run reaches no one.
func Reaches(a *home.Action) bool {
	return a.State != home.StateBlocked && a.Blocked == "" && a.Note != home.TestRun
}

// UseOf words what uses a model and whether that use reaches anyone.
func UseOf(m *Model, actions []home.Action) Use {
	var users, started, live []string
	for i := range actions {
		a := &actions[i]
		if !UsesModel(a, m) {
			continue
		}
		users = append(users, a.Title)
		if a.State == home.StateRunning || a.State == home.StateDone {
			started = append(started, a.Title)
		}
		if a.State == home.StateRunning && Reaches(a) {
			live = append(live, a.Title)
		}
	}
	rule := DeciderOf(m) == DeciderRule
	switch {
	case len(users) == 0 && rule:
		return Use{UseNone, "The rule decides, and no action uses it yet."}
	case len(users) == 0:
		return Use{UseNone, "No action uses it yet."}
	case len(started) == 0 && rule:
		return Use{UseNone, fmt.Sprintf("The rule decides; %s would use it and has not started.", joinTitles(users))}
	case len(started) == 0:
		return Use{UseNone, fmt.Sprintf("Not in use yet: %s would use it and has not started.", joinTitles(users))}
	case len(live) == 0:
		return Use{UseTestOnly, fmt.Sprintf("Not in use: %s runs as a test only and reaches no one.", joinTitles(users))}
	case rule:
		return Use{UseRule, fmt.Sprintf("The rule is in use by %s; the model is not used.", joinTitles(live))}
	}
	return Use{UseModel, fmt.Sprintf("In use by %s.", joinTitles(live))}
}

func joinTitles(titles []string) string {
	if len(titles) == 1 {
		return titles[0]
	}
	return fmt.Sprintf("%d actions (%s)", len(titles), strings.Join(titles, ", "))
}
