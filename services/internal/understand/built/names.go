// Package built reads what CEAP built for a family: its tables in S3 Tables, landing files, knowledge entries,
// models, finders, flows and state records, and keeps one snapshot of it a day for CEAP's brief.
package built

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/quannh0308/ceap/services/internal/understand/home"
	"github.com/quannh0308/ceap/services/internal/understand/writeup"
)

const dsPrefix = "ds_"

// Kinds of table, from the name.
const (
	KindBase    = "base"
	KindPart    = "part"
	KindFinder  = "finder"
	KindFeature = "features"
	KindScore   = "scores"
	KindProgram = "program"
	KindStage   = "stage"
)

// Table is one table name read as CEAP's: whose it is and what it is for.
type Table struct {
	Name    string
	Dataset string
	Kind    string
	Model   string
	Purpose string
}

// Nouns are the words of one dataset's rows and of the groups its finders read.
type Nouns struct {
	Row, Entity string
}

var kindPrefixes = []struct{ prefix, words string }{
	{"brain_", "model run"},
	{"score_", "scores"},
	{"shadow_", "shadow scores"},
	{"rollup_", "roll-up"},
	{"risk_", "risk list"},
	{"status_", "status"},
}

var fixedSuffixes = map[string]struct{ kind, words string }{
	"sample":               {KindPart, "a sample for quick reads"},
	"sketch":               {KindPart, "a small summary for quick counts"},
	"cube":                 {KindPart, "summary cube"},
	"profiles":             {KindPart, "one row per <entity>"},
	"find_forecast":        {KindFinder, "forecast"},
	"find_forecast_replay": {KindPart, "forecast replayed from a past day"},
	"find_segments":        {KindFinder, "groups"},
	"find_anomalies":       {KindFinder, "unusual days and <entities>"},
	"find_changes":         {KindFinder, "what changed"},
	"hypotheses":           {KindPart, "ideas CEAP checked"},
}

var featureParts = map[string]bool{"features_sql": true, "fraud_check_features": true, "slotbase": true}

var stageTables = map[string]string{
	"actions":          "actions CEAP sent",
	"outcomes":         "outcomes of the actions",
	"gaps":             "gaps the programs found",
	"results":          "results of the programs",
	"personal_columns": "which columns hold personal data",
	"profiles":         "column profiles of every dataset",
}

var (
	safeName  = regexp.MustCompile(`^[a-z0-9_]{1,255}$`)
	probeName = regexp.MustCompile(`^(zgate|grant_probe)\d+$`)
)

// DatasetIDs are the dataset ids the names hold: every ds_<id> with no part after it.
func DatasetIDs(names []string) []string {
	var ids []string
	for _, n := range names {
		if id, ok := strings.CutPrefix(n, dsPrefix); ok && !strings.Contains(id, "__") {
			ids = append(ids, id)
		}
	}
	return ids
}

// Owner is the dataset a table belongs to: ds_<id> exactly or ds_<id>__..., or the longest known id after a kind
// prefix that ends at _ or at the end of the name. False for a stage table.
func Owner(name string, ids []string) (string, bool) {
	if rest, ok := strings.CutPrefix(name, dsPrefix); ok {
		id, _, _ := strings.Cut(rest, "__")
		return id, true
	}
	for _, k := range kindPrefixes {
		if rest, ok := strings.CutPrefix(name, k.prefix); ok {
			id := longestID(rest, ids)
			return id, id != ""
		}
	}
	return "", false
}

func longestID(rest string, ids []string) string {
	best := ""
	for _, id := range ids {
		if (rest == id || strings.HasPrefix(rest, id+"_")) && len(id) > len(best) {
			best = id
		}
	}
	return best
}

// Read reads a table name: its owner and its purpose in words. An unknown suffix or prefix is an error, so a new
// table kind cannot ship without a name.
func Read(name string, ids []string, nouns func(dataset string) Nouns) (Table, error) {
	if !safeName.MatchString(name) {
		return Table{}, fmt.Errorf("table name %q is not a CEAP name", name)
	}
	id, owned := Owner(name, ids)
	if !owned {
		return readStage(name)
	}
	n := nouns(id)
	if rest, ok := strings.CutPrefix(name, dsPrefix+id); ok {
		return readPart(Table{Name: name, Dataset: id}, strings.TrimPrefix(rest, "__"), n)
	}
	if m, ok := strings.CutPrefix(name, "score_"+id+recipeMark); ok && m != "" {
		model := ModelWords(m)
		return Table{Name: name, Dataset: id, Kind: KindScore, Model: model, Purpose: "scores of the " + model + " model"}, nil
	}
	for _, k := range kindPrefixes {
		if strings.HasPrefix(name, k.prefix) {
			return Table{Name: name, Dataset: id, Kind: KindProgram, Purpose: k.words}, nil
		}
	}
	return Table{}, fmt.Errorf("table %q has an unknown prefix", name)
}

const recipeMark = "_recipe_"

// testTable is a table of test work: the features, scores or recipe scores of a model whose id starts s50.
func testTable(name string) bool {
	for _, mark := range []string{"__feat_", "__score_", recipeMark} {
		if _, rest, ok := strings.Cut(name, mark); ok && writeup.TestWork(rest, "") {
			return true
		}
	}
	return false
}

func readStage(name string) (Table, error) {
	t := Table{Name: name, Kind: KindStage}
	switch program, isFeatures := strings.CutPrefix(name, "features_"); {
	case stageTables[name] != "":
		t.Purpose = stageTables[name]
	case isFeatures:
		t.Purpose = "features of the " + words(program) + " program"
	case probeName.MatchString(name):
		t.Purpose = "left from a probe"
	default:
		return Table{}, fmt.Errorf("table %q has an unknown prefix", name)
	}
	return t, nil
}

func readPart(t Table, suffix string, n Nouns) (Table, error) {
	if suffix == "" {
		t.Kind, t.Purpose = KindBase, "your "+home.Plural(n.Row)+", as loaded"
		return t, nil
	}
	if f, ok := fixedSuffixes[suffix]; ok {
		t.Kind, t.Purpose = f.kind, strings.NewReplacer("<row>", n.Row, "<entities>", home.Plural(n.Entity), "<entity>", n.Entity).Replace(f.words)
		return t, nil
	}
	if m, ok := strings.CutPrefix(suffix, "score_"); ok && m != "" {
		t.Kind, t.Model = KindScore, ModelWords(m)
		t.Purpose = "scores of the " + t.Model + " model"
		return t, nil
	}
	if rest, ok := strings.CutPrefix(suffix, "feat_"); ok && rest != "" {
		return readFeatures(t, rest)
	}
	return Table{}, fmt.Errorf("table %q has an unknown suffix %q", t.Name, suffix)
}

func readFeatures(t Table, rest string) (Table, error) {
	m, sub, _ := strings.Cut(rest, "__")
	t.Kind, t.Model = KindFeature, ModelWords(m)
	switch {
	case sub == "":
		t.Purpose = "features for the " + t.Model + " model"
	case featureParts[sub]:
		t.Purpose = "working tables of the " + t.Model + " model"
	default:
		return Table{}, fmt.Errorf("table %q has an unknown suffix %q", t.Name, sub)
	}
	return t, nil
}

// ModelWords names a model by the last word of its id: taxi_tip is the tip model, label_card_history_is_fraud the
// fraud model.
func ModelWords(id string) string {
	return id[strings.LastIndex(id, "_")+1:]
}

func words(id string) string {
	return strings.ReplaceAll(id, "_", " ")
}
