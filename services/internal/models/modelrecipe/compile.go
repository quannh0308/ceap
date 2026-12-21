package modelrecipe

import (
	"errors"
	"fmt"
	"regexp"
	"strings"

	"go.yaml.in/yaml/v4"

	"github.com/quannh0308/ceap/services/internal/act/program"
	"github.com/quannh0308/ceap/services/internal/models/brain"
)

type ForecastSettings struct {
	Table       string           `json:"table"`
	ZoneShare   float64          `json:"zoneShare"`
	Lags        map[string][]int `json:"lags"`
	Calendar    bool             `json:"calendar"`
	Holidays    bool             `json:"holidays"`
	Measures    []string         `json:"measures"`
	HorizonDays int              `json:"horizonDays"`
}

type SegmentSettings struct {
	Table    string   `json:"table"`
	Key      []string `json:"key"`
	Segments int      `json:"segments,omitempty"`
}

type Compiled struct {
	Purpose  string            `json:"purpose"`
	Brain    *brain.Spec       `json:"brain,omitempty"`
	Plan     *brain.Plan       `json:"plan,omitempty"`
	Program  *program.Spec     `json:"program,omitempty"`
	Forecast *ForecastSettings `json:"forecast,omitempty"`
	Segment  *SegmentSettings  `json:"segment,omitempty"`
}

var (
	ErrNoShape = errors.New("the recipe names no shape CEAP runs")
	slugBad    = regexp.MustCompile(`[^a-z0-9-]+`)
)

func Compile(r Recipe) (Compiled, error) {
	out := Compiled{Purpose: r.Purpose}
	var err error
	switch {
	case r.Purpose == PurposeForecast:
		var f ForecastSettings
		f, err = CompileForecast(r)
		out.Forecast = &f
	case r.Purpose == PurposeSegment:
		var s SegmentSettings
		s, err = CompileSegment(r)
		out.Segment = &s
	case r.Purpose == PurposeClassify:
		err = compileClassify(r, &out)
	}
	if err != nil {
		return Compiled{}, err
	}
	p := CompileProgram(r)
	out.Program = &p
	return out, nil
}

func compileClassify(r Recipe, out *Compiled) error {
	t, err := Settings[TargetSettings](r.Block(BlockTarget))
	if err != nil {
		return err
	}
	if t.Label != nil {
		s, err := CompileBrainSpec(r)
		out.Brain = &s
		return err
	}
	if t.PlanOutcome != nil {
		p, err := CompilePlan(r)
		out.Plan = &p
		return err
	}
	return ErrNoShape
}

func Slug(name string) string {
	s := strings.Trim(slugBad.ReplaceAllString(strings.ToLower(strings.ReplaceAll(name, "_", "-")), "-"), "-")
	if len(s) > 80 {
		s = s[:80]
	}
	if len(s) < 3 || s[0] < 'a' || s[0] > 'z' {
		s = "m-" + s
	}
	return s
}

func FromBrainSpec(s brain.Spec) Recipe {
	label := s.Label
	r := baseRecipe(s.Name, s.Dataset, s.Entity.Table, PurposeClassify, unitOf(s.Entity.Key), s.Entity.Key)
	r.Blocks[BlockData] = defaultBlock(DataSettings{Key: s.Entity.Key, Time: s.Entity.Time, Population: s.Population, Cutoff: s.Cutoff, History: s.History})
	r.Blocks[BlockFeatures] = defaultBlock(FeatureSettings{Numbers: s.Numbers, Categories: s.Categories, Amounts: s.Amounts, Distinct: s.Distinct, Leakage: s.Leakage})
	r.Blocks[BlockTarget] = defaultBlock(TargetSettings{Label: &label, HorizonDays: s.HorizonDays})
	r.Blocks[BlockTrain] = defaultBlock(TrainSettings{Schedule: "weekly MON 03:00", Model: s.Name})
	rule := s.Rule
	r.Blocks[BlockJudge] = defaultBlock(JudgeSettings{Rule: &rule})
	return r
}

func CompileBrainSpec(r Recipe) (brain.Spec, error) {
	d, errD := Settings[DataSettings](r.Block(BlockData))
	f, errF := Settings[FeatureSettings](r.Block(BlockFeatures))
	t, errT := Settings[TargetSettings](r.Block(BlockTarget))
	tr, errR := Settings[TrainSettings](r.Block(BlockTrain))
	j, errJ := Settings[JudgeSettings](r.Block(BlockJudge))
	if err := errors.Join(errD, errF, errT, errR, errJ); err != nil {
		return brain.Spec{}, fmt.Errorf("compile %s: %w", r.RecipeID, err)
	}
	if t.Label == nil {
		return brain.Spec{}, fmt.Errorf("compile %s: the target names no column label", r.RecipeID)
	}
	s := brain.Spec{Name: modelName(r, tr), Dataset: r.Family, Label: *t.Label, Entity: brain.SpecEntity{Table: r.Table, Key: d.Key, Time: d.Time},
		History: d.History, Population: d.Population, Leakage: f.Leakage, Numbers: f.Numbers, Categories: f.Categories, Amounts: f.Amounts,
		Distinct: f.Distinct, HorizonDays: t.HorizonDays, Cutoff: d.Cutoff}
	if s.Leakage == nil {
		s.Leakage = []string{}
	}
	if j.Rule != nil {
		s.Rule = *j.Rule
	}
	return s, nil
}

func FromPlanOutcome(p brain.Plan, o brain.Outcome) Recipe {
	tables := p
	tables.Outcomes = nil
	kind, key := planUnit(p, o)
	r := baseRecipe(o.Name, p.Dataset, mainPlanTable(p), PurposeClassify, kind, key)
	outcome := o
	r.Blocks[BlockData] = defaultBlock(DataSettings{Plan: &tables})
	r.Blocks[BlockTarget] = defaultBlock(TargetSettings{PlanOutcome: &outcome})
	r.Blocks[BlockTrain] = defaultBlock(TrainSettings{Schedule: "weekly MON 03:00", Model: o.Name})
	return r
}

func CompilePlan(r Recipe) (brain.Plan, error) {
	d, errD := Settings[DataSettings](r.Block(BlockData))
	t, errT := Settings[TargetSettings](r.Block(BlockTarget))
	if err := errors.Join(errD, errT); err != nil {
		return brain.Plan{}, fmt.Errorf("compile %s: %w", r.RecipeID, err)
	}
	if d.Plan == nil || t.PlanOutcome == nil {
		return brain.Plan{}, fmt.Errorf("compile %s: the recipe names no plan outcome", r.RecipeID)
	}
	p := *d.Plan
	p.Outcomes = []brain.Outcome{*t.PlanOutcome}
	return p, nil
}

func mainPlanTable(p brain.Plan) string {
	for _, t := range []*brain.Table{p.Orders, p.Lines, p.People, p.Reviews, p.Products} {
		if t != nil {
			return t.Dataset
		}
	}
	return p.Dataset
}

func planUnit(p brain.Plan, o brain.Outcome) (kind string, key []string) {
	if o.Entity == brain.EntityOrder && p.Orders != nil {
		return UnitOrder, []string{p.Orders.Key}
	}
	if p.Orders != nil && p.Orders.Person != "" {
		return UnitCustomer, []string{p.Orders.Person}
	}
	if o.Custom != nil && o.Custom.Key != "" {
		return UnitCustomer, []string{o.Custom.Key}
	}
	return UnitCustomer, []string{"customer"}
}

func CompileForecast(r Recipe) (ForecastSettings, error) {
	d, errD := Settings[DataSettings](r.Block(BlockData))
	f, errF := Settings[FeatureSettings](r.Block(BlockFeatures))
	t, errT := Settings[TargetSettings](r.Block(BlockTarget))
	if err := errors.Join(errD, errF, errT); err != nil {
		return ForecastSettings{}, fmt.Errorf("compile %s: %w", r.RecipeID, err)
	}
	out := ForecastSettings{Table: r.Table, ZoneShare: d.ZoneShare, Lags: f.Lags, Calendar: f.Calendar == nil || *f.Calendar,
		Holidays: f.Holidays == nil || *f.Holidays, Measures: t.Measures, HorizonDays: t.HorizonDays}
	if out.ZoneShare == 0 {
		out.ZoneShare = 0.95
	}
	if out.HorizonDays == 0 {
		out.HorizonDays = 14
	}
	if len(out.Measures) == 0 {
		out.Measures = []string{"rides"}
	}
	if out.Lags == nil {
		out.Lags = map[string][]int{"1-7": {7, 14, 28}, "8-14": {14, 21, 28}}
	}
	return out, nil
}

func CompileSegment(r Recipe) (SegmentSettings, error) {
	t, err := Settings[TargetSettings](r.Block(BlockTarget))
	if err != nil {
		return SegmentSettings{}, fmt.Errorf("compile %s: %w", r.RecipeID, err)
	}
	return SegmentSettings{Table: r.Table, Key: r.Unit.Key, Segments: t.Segments}, nil
}

func modelName(r Recipe, tr TrainSettings) string {
	if tr.Model != "" {
		return tr.Model
	}
	return r.RecipeID
}

func baseRecipe(name, family, table, purpose, unit string, key []string) Recipe {
	r := Recipe{Schema: Schema, RecipeID: Slug(name), Title: name, Family: family, Table: table, Purpose: purpose,
		Unit: Unit{Kind: unit, Key: key}, Blocks: map[string]Block{}, Approve: ApproveAcceptedVersion,
		RateLimit: RateLimit{PerSecond: 5, Burst: 10}, Remedy: RemedyPropose}
	r.Arms = Arms{Kind: ArmsSalted, Holdout: 0.1}
	if unit == UnitZoneHour {
		r.Arms = Arms{Kind: ArmsPairs, Holdout: 0.5}
	}
	r.Blocks[BlockSend] = defaultBlock(SendSettings{Kind: SendListOnly})
	return r
}

func unitOf(key []string) string {
	joined := strings.ToLower(strings.Join(key, " "))
	for _, m := range []struct{ word, unit string }{
		{"zone", UnitZoneHour}, {"place", UnitZoneHour}, {"subscriber", UnitSubscriber}, {"card", UnitCard},
		{"account", UnitAccount}, {"order", UnitOrder}, {"invoice", UnitOrder},
	} {
		if strings.Contains(joined, m.word) {
			return m.unit
		}
	}
	return UnitCustomer
}

func actionsToMaps(actions []program.Action) []map[string]any {
	if len(actions) == 0 {
		return nil
	}
	raw, err := yaml.Marshal(actions)
	if err != nil {
		panic(fmt.Sprintf("encode actions: %v", err))
	}
	var out []map[string]any
	if err := yaml.Unmarshal(raw, &out); err != nil {
		panic(fmt.Sprintf("decode actions: %v", err))
	}
	return out
}

func mapsToActions(maps []map[string]any) ([]program.Action, error) {
	if len(maps) == 0 {
		return nil, nil
	}
	raw, err := yaml.Marshal(maps)
	if err != nil {
		return nil, fmt.Errorf("encode actions: %w", err)
	}
	var out []program.Action
	if err := yaml.Unmarshal(raw, &out); err != nil {
		return nil, fmt.Errorf("decode actions: %w", err)
	}
	return out, nil
}
