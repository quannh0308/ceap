package main

import (
	"encoding/json"
	"fmt"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"

	"github.com/quannh0308/ceap/services/internal/act/program"
	"github.com/quannh0308/ceap/services/internal/models/brain"
	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
)

const (
	ShapeColumn  = "brain column outcome"
	ShapePlan    = "shop plan outcome"
	ShapeProgram = "program"
	ShapeFinder  = "finder"

	PurposeAnomaly = "anomaly"
	PurposeChanges = "changes"
	UnitDataset    = "dataset"

	MadeHow = "migration"
	By      = "migration"
)

var (
	finderPurposes = map[string]string{"forecast": mr.PurposeForecast, "segments": mr.PurposeSegment, "anomalies": PurposeAnomaly, "changes": PurposeChanges}
	zoneTables     = []string{"nyc_yellow", "tlc_yellow", "tlc_slice", "tlc_2024_01", "fhv_trips"}
)

// Entry is one existing model and the recipe, model version and live pointer the migration writes for it.
type Entry struct {
	Shape    string                          `json:"shape"`
	RecipeID string                          `json:"recipeId"`
	Family   string                          `json:"family"`
	From     string                          `json:"from"`
	Recipe   mr.Recipe                       `json:"-"`
	Model    *mr.Model                       `json:"model,omitempty"`
	Champion bool                            `json:"champion"`
	OldItem  map[string]types.AttributeValue `json:"-"`
	Program  string                          `json:"program,omitempty"`
	source   any
}

// Champion is the champion an old path holds today: its version, the files, and the item that points at it.
type Champion struct {
	Ref       string
	Version   int
	URI       string
	At        time.Time
	Passed    bool
	Champion  bool
	PointerAt map[string]types.AttributeValue
}

func modelDir(uri string) string {
	if uri == "" || strings.HasSuffix(uri, "/") {
		return uri
	}
	return path.Dir(uri) + "/"
}

func qualifiedID(name, family string) string {
	if strings.Contains(name, family) {
		return mr.Slug(name)
	}
	return mr.Slug(name + "-" + family)
}

func newModel(c *Champion) *mr.Model {
	if c == nil || c.Version == 0 {
		return nil
	}
	return &mr.Model{Version: c.Version, RecipeVersion: 1, Ref: c.Ref, Path: modelDir(c.URI), Passed: c.Passed, TrainedAt: c.At}
}

// ColumnEntry migrates a brain column outcome: the spec its last learn ran with and the champion its outcome item holds.
func ColumnEntry(s brain.Spec, c *Champion, first bool) Entry {
	r := mr.FromBrainSpec(s)
	r.RecipeID, r.Title = qualifiedID(s.Name, s.Dataset), s.Name
	if first {
		setTrainSchedule(&r, "none")
	}
	e := Entry{Shape: ShapeColumn, RecipeID: r.RecipeID, Family: s.Dataset, From: "BRAIN#" + s.Dataset + "/OUTCOME#" + s.Name, Recipe: r, source: s}
	e.Model, e.Champion = newModel(c), c != nil && c.Champion
	return e
}

// PlanEntry migrates one outcome of a shop plan; the champion item MODEL#<outcome>@<family> becomes the recipe's read copy.
func PlanEntry(p brain.Plan, o brain.Outcome, c *Champion) Entry {
	r := mr.FromPlanOutcome(p, o)
	ref := o.Name + "@" + p.Dataset
	r.RecipeID, r.Title = qualifiedID(o.Name, p.Dataset), o.Label
	setTrainModel(&r, ref)
	if o.Pack != nil {
		r.Title = o.Label + " (learned by its pack)"
	}
	one := p
	one.Outcomes = []brain.Outcome{o}
	e := Entry{Shape: ShapePlan, RecipeID: r.RecipeID, Family: p.Dataset, From: "MODEL#" + ref, Recipe: r, source: one}
	e.Model, e.Champion = newModel(c), c != nil && c.Champion
	if e.Model != nil {
		e.Model.Ref = ref
	}
	return e
}

// ProgramEntry migrates a program; a rank program's champion item MODEL#<model> becomes the recipe's read copy.
func ProgramEntry(s program.Spec, c *Champion) Entry {
	r := mr.FromProgram(s)
	e := Entry{Shape: ShapeProgram, RecipeID: r.RecipeID, Family: s.Dataset, From: "PROGRAM#" + s.Program, Recipe: r, Program: s.Program, source: s}
	e.Model, e.Champion = newModel(c), c != nil && c.Champion
	return e
}

// FinderRun is the newest run of one finder on one family, as MODELRUN# holds it.
type FinderRun struct {
	Dataset string    `json:"dataset"`
	Finder  string    `json:"finder"`
	Version int       `json:"version"`
	RunID   string    `json:"runId"`
	State   string    `json:"state"`
	Passed  *bool     `json:"passed,omitempty"`
	At      time.Time `json:"at"`
	SK      string    `json:"-"`
}

// FinderSpec is what a finder recipe compiles back to: the finder, its family and when it runs.
type FinderSpec struct {
	Finder   string `json:"finder"`
	Dataset  string `json:"dataset"`
	Schedule string `json:"schedule"`
}

// FinderEntry migrates a finder that ran on a family: it runs on each new data version, has no score schedule and no select.
func FinderEntry(f FinderRun) Entry {
	unit := mr.Unit{Kind: UnitDataset, Key: []string{}}
	if slices.Contains(zoneTables, f.Dataset) {
		unit = mr.Unit{Kind: mr.UnitZoneHour, Key: []string{"place", "day", "hour"}}
	}
	id := mr.Slug(f.Finder + "-" + f.Dataset)
	r := mr.Recipe{Schema: mr.Schema, RecipeID: id, Title: fmt.Sprintf("The %s finder on %s", f.Finder, f.Dataset), Family: f.Dataset, Table: f.Dataset,
		Purpose: finderPurposes[f.Finder], Unit: unit, Approve: mr.ApproveAcceptedVersion, RateLimit: mr.RateLimit{PerSecond: 5, Burst: 10},
		Arms: mr.Arms{Kind: mr.ArmsSalted, Holdout: 0.1}, Blocks: map[string]mr.Block{}}
	if unit.Kind == mr.UnitZoneHour {
		r.Arms = mr.Arms{Kind: mr.ArmsPairs, Holdout: 0.5}
	}
	r.Blocks[mr.BlockData] = block(mr.DataSettings{Table: f.Dataset})
	r.Blocks[mr.BlockTrain] = block(mr.TrainSettings{Schedule: mr.ScheduleOnNewVersion, Model: f.Finder + "@" + f.Dataset})
	r.Blocks[mr.BlockSend] = block(mr.SendSettings{Kind: mr.SendListOnly})
	passed := f.Passed == nil || *f.Passed
	m := &mr.Model{Version: 1, RecipeVersion: 1, Path: "MODELRUN#" + f.Dataset + "/" + f.SK, Passed: passed, TrainedAt: f.At}
	spec := FinderSpec{Finder: f.Finder, Dataset: f.Dataset, Schedule: mr.ScheduleOnNewVersion}
	return Entry{Shape: ShapeFinder, RecipeID: id, Family: f.Dataset, From: m.Path, Recipe: r, Model: m, Champion: true, source: spec}
}

// FinderOf compiles a finder recipe back to its finder spec.
func FinderOf(r mr.Recipe) (FinderSpec, error) {
	t, err := mr.Settings[mr.TrainSettings](r.Block(mr.BlockTrain))
	if err != nil {
		return FinderSpec{}, err
	}
	finder, dataset, ok := strings.Cut(t.Model, "@")
	if !ok || finderPurposes[finder] != r.Purpose {
		return FinderSpec{}, fmt.Errorf("%s names no finder", r.RecipeID)
	}
	return FinderSpec{Finder: finder, Dataset: dataset, Schedule: t.Schedule}, nil
}

func block(settings any) mr.Block {
	raw, err := json.Marshal(settings)
	if err != nil {
		panic(fmt.Sprintf("encode settings: %v", err))
	}
	return mr.Block{Source: mr.SourceDefault, Version: 1, Settings: raw}
}

func setTrainSchedule(r *mr.Recipe, schedule string) {
	t, _ := mr.Settings[mr.TrainSettings](r.Block(mr.BlockTrain))
	t.Schedule = schedule
	r.Blocks[mr.BlockTrain] = block(t)
}

func setTrainModel(r *mr.Recipe, model string) {
	t, _ := mr.Settings[mr.TrainSettings](r.Block(mr.BlockTrain))
	t.Model = model
	r.Blocks[mr.BlockTrain] = block(t)
}

// CompileBack compiles the entry's recipe and says whether it gives back the spec, plan or program it came from.
func CompileBack(e *Entry) error {
	var got any
	var err error
	switch e.Shape {
	case ShapeColumn:
		got, err = mr.CompileBrainSpec(e.Recipe)
	case ShapePlan:
		got, err = mr.CompilePlan(e.Recipe, nil)
	case ShapeProgram:
		got = mr.CompileProgram(e.Recipe)
	case ShapeFinder:
		got, err = FinderOf(e.Recipe)
	}
	if err != nil {
		return fmt.Errorf("compile %s: %w", e.RecipeID, err)
	}
	want, have := normal(e.source), normal(got)
	if want != have {
		return fmt.Errorf("compile %s gives back a different %s:\nwant %s\nhave %s", e.RecipeID, e.Shape, want, have)
	}
	return nil
}

func normal(v any) string {
	raw, err := json.Marshal(v)
	if err != nil {
		return err.Error()
	}
	var m any
	if err := json.Unmarshal(raw, &m); err != nil {
		return err.Error()
	}
	out, _ := json.Marshal(dropEmpty(m))
	return string(out)
}

func dropEmpty(v any) any {
	switch t := v.(type) {
	case map[string]any:
		return dropEmptyMap(t)
	case []any:
		return dropEmptyList(t)
	}
	if isZero(v) {
		return nil
	}
	return v
}

func dropEmptyMap(m map[string]any) any {
	out := map[string]any{}
	for k, x := range m {
		if x = dropEmpty(x); x != nil {
			out[k] = x
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func dropEmptyList(list []any) any {
	if len(list) == 0 {
		return nil
	}
	out := make([]any, len(list))
	for i, x := range list {
		out[i] = dropEmpty(x)
	}
	return out
}

func isZero(v any) bool {
	switch t := v.(type) {
	case string:
		return t == ""
	case float64:
		return t == 0
	case bool:
		return !t
	}
	return v == nil
}
