package pipeline

import (
	"fmt"
	"strings"

	"github.com/quannh0308/ceap/services/internal/brain"
	"github.com/quannh0308/ceap/services/internal/home"
)

const (
	NodeSource   = "source"
	NodeFeatures = "features"
	NodeModel    = "model"
	NodeAction   = "action"
)

// Node is one link of a lineage chain, with the page that holds it.
type Node struct {
	Kind  string
	ID    string
	Label string
	Note  string
	Link  string
}

// Lineage is the chain from source table versions to the model and the actions that use it.
type Lineage struct {
	Model string
	Nodes []Node
}

// TraceModel follows one model of a family back to its recipe's tables and forward to the actions that use it.
func TraceModel(family string, m *brain.Model, actions []home.Action) Lineage {
	ref := fmt.Sprintf("%s@%d", m.Name, m.Version)
	out := Lineage{Model: m.Name + "@" + family}
	rec, ok := readRecipe(m.Recipe)
	if !ok || len(rec.Data) == 0 {
		out.Nodes = append(out.Nodes, Node{Kind: NodeSource, ID: family, Label: "source not recorded", Note: "this version has no recipe", Link: "/data/" + family + "/details/tables"})
	}
	for _, d := range rec.Data {
		out.Nodes = append(out.Nodes, Node{Kind: NodeSource, ID: fmt.Sprintf("%s@%d", d.Dataset, d.Version), Label: fmt.Sprintf("%s, version %d", d.Dataset, d.Version),
			Note: "snapshot " + d.Snapshot, Link: "/data/" + family + "/details/tables?table=" + d.Dataset})
	}
	if len(rec.Features) > 0 {
		out.Nodes = append(out.Nodes, Node{Kind: NodeFeatures, ID: ref + "#features", Label: plural(len(rec.Features), "feature", "features"),
			Note: strings.Join(rec.Features, ", "), Link: "/data/" + family + "/brain"})
	}
	out.Nodes = append(out.Nodes, Node{Kind: NodeModel, ID: ref, Label: fmt.Sprintf("%s, version %d (%s)", m.Name, m.Version, describeModel(m)), Link: "/data/" + family + "/brain?model=" + m.Name})
	for i := range actions {
		if a := &actions[i]; usesModel(a, m, ref) {
			out.Nodes = append(out.Nodes, Node{Kind: NodeAction, ID: a.ID, Label: a.Title, Note: describeAction(a), Link: "/data/" + family + "/actions?open=" + a.ID})
		}
	}
	return out
}

// TraceChampion is the lineage of the first model that decides an outcome, for the strip on the pipeline page.
func TraceChampion(family string, s brain.State, actions []home.Action) (Lineage, bool) {
	for i := range s.Models {
		if m := &s.Models[i]; m.State == stateChampion {
			return TraceModel(family, m, actions), true
		}
	}
	return Lineage{}, false
}

// TraceChampions is one lineage per champion model of a family.
func TraceChampions(family string, s brain.State, actions []home.Action) []Lineage {
	var out []Lineage
	for i := range s.Models {
		if m := &s.Models[i]; m.State == stateChampion {
			out = append(out, TraceModel(family, m, actions))
		}
	}
	return out
}

// FindModel finds a model by its ref, such as "review-writer@olist_orders_full".
func FindModel(s brain.State, ref string) (*brain.Model, bool) {
	name, _, _ := strings.Cut(ref, "@")
	for i := range s.Models {
		if s.Models[i].Name == name {
			return &s.Models[i], true
		}
	}
	return nil, false
}

func usesModel(a *home.Action, m *brain.Model, ref string) bool {
	return a.Model == ref || a.Model == m.Name || strings.HasPrefix(a.Model, m.Name+"@")
}

func describeModel(m *brain.Model) string {
	if brain.DeciderOf(m) == brain.DeciderRule {
		return "the rule decides"
	}
	return strings.ReplaceAll(m.State, "_", " ")
}

func describeAction(a *home.Action) string {
	if a.State == home.StateBlocked && a.Blocked != "" {
		return "blocked: " + a.Blocked
	}
	return strings.ReplaceAll(a.State, "_", " ")
}
