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
	ErrLabelShape = errors.New("the label fits neither shape: a column label, or an event label (repurchase or custom)")
	slugBad       = regexp.MustCompile(`[^a-z0-9-]+`)
)

func Compile(r Recipe) (Compiled, error) {
	out := Compiled{Purpose: r.Purpose}
	var err error
	switch r.Purpose {
	case PurposeForecast:
		var f ForecastSettings
		f, err = CompileForecast(r)
		out.Forecast = &f
	case PurposeSegment:
		var s SegmentSettings
		s, err = CompileSegment(r)
		out.Segment = &s
	case PurposeClassify:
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
	switch t.Label {
	case LabelColumn:
		s, err := CompileBrainSpec(r)
		out.Brain = &s
		return err
	case LabelRepurchase, LabelCustom, LabelPlan:
		p, err := CompilePlan(r, nil)
		out.Plan = &p
		return err
	}
	return fmt.Errorf("compile %s: %w", r.RecipeID, ErrLabelShape)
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
	r.Blocks[BlockTarget] = defaultBlock(TargetSettings{Label: LabelColumn, Table: label.Table, Version: label.Version, Condition: label.Condition,
		Match: label.Match, At: label.At, HorizonDays: s.HorizonDays})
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
	if t.Label != LabelColumn {
		return brain.Spec{}, fmt.Errorf("compile %s: the target names no column label", r.RecipeID)
	}
	label := brain.SpecLabel{Kind: brain.KindColumn, Table: t.Table, Version: t.Version, Condition: t.Condition, Match: t.Match, At: t.At}
	s := brain.Spec{Name: modelName(r, tr), Dataset: r.Family, Label: label, Entity: brain.SpecEntity{Table: r.Table, Key: d.Key, Time: d.Time},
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
	r.Blocks[BlockTarget] = defaultBlock(TargetSettings{Label: planLabel(o), PlanOutcome: &outcome})
	r.Blocks[BlockTrain] = defaultBlock(TrainSettings{Schedule: "weekly MON 03:00", Model: o.Name})
	return r
}

func planLabel(o brain.Outcome) string {
	switch {
	case o.Name == brain.Repurchase:
		return LabelRepurchase
	case o.Custom != nil:
		return LabelCustom
	}
	return LabelPlan
}

func CompilePlan(r Recipe, fresh *brain.Plan) (brain.Plan, error) {
	d, errD := Settings[DataSettings](r.Block(BlockData))
	t, errT := Settings[TargetSettings](r.Block(BlockTarget))
	if err := errors.Join(errD, errT); err != nil {
		return brain.Plan{}, fmt.Errorf("compile %s: %w", r.RecipeID, err)
	}
	base := fresh
	if base == nil {
		base = d.Plan
	}
	if base == nil {
		return brain.Plan{}, fmt.Errorf("compile %s: an event label needs the family's plan, and the recipe names none", r.RecipeID)
	}
	p := *base
	o, err := eventOutcome(r, t, p, fresh != nil)
	if err != nil {
		return brain.Plan{}, fmt.Errorf("compile %s: %w", r.RecipeID, err)
	}
	p.Outcomes = []brain.Outcome{o}
	return p, nil
}

func eventOutcome(r Recipe, t TargetSettings, p brain.Plan, fresh bool) (brain.Outcome, error) {
	if t.PlanOutcome != nil && !fresh {
		return *t.PlanOutcome, nil
	}
	if p.Orders == nil {
		return brain.Outcome{}, errors.New("an event label needs the plan's orders table with an order time, and this data has none")
	}
	switch t.Label {
	case LabelRepurchase:
		days := t.HorizonDays
		if days == 0 {
			days = brain.RepeatDays
		}
		if missing := p.MissingFor(brain.Repurchase, days); missing != "" {
			return brain.Outcome{}, fmt.Errorf("a repurchase label needs %s", missing)
		}
		return brain.Outcome{Name: brain.Repurchase, Label: fmt.Sprintf("The buyer orders again within %d days", days), Entity: brain.EntityBuyer,
			Rule: "Most recent buyers first, then most frequent", Noun: "repeat orders", HorizonDays: days}, nil
	case LabelCustom:
		if t.Condition == "" || t.HorizonDays <= 0 {
			return brain.Outcome{}, errors.New("a custom event label needs a condition and a horizon above 0 days")
		}
		return brain.Outcome{Name: r.RecipeID, Label: r.Title, Entity: brain.EntityBuyer, Rule: brain.GoalRule,
			Custom: &brain.Custom{Table: t.Table, Version: t.Version, Key: t.Key, Time: t.Time, Condition: t.Condition, HorizonDays: t.HorizonDays}}, nil
	}
	return brain.Outcome{}, ErrLabelShape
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
		return unitOf([]string{o.Custom.Key}), []string{o.Custom.Key}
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

// keyWords are the words a key column carries for each entity CEAP knows, in the order they are tried.
var keyWords = []struct{ word, unit string }{
	{"zone", UnitZoneHour}, {"place", UnitZoneHour}, {"subscriber", UnitSubscriber}, {"card", UnitCard},
	{"account", UnitAccount}, {"nameorig", UnitAccount}, {"order", UnitOrder}, {"invoice", UnitOrder}, {"pickup", UnitTrip},
	{"dropoff", UnitTrip}, {"trip", UnitTrip}, {"customer", UnitCustomer}, {"client", UnitCustomer}, {"buyer", UnitCustomer},
	{"shopper", UnitCustomer}, {"user", UnitCustomer},
}

// unitOf is the entity a key names, by the words its columns carry; a key that names no known entity is the rows of
// the recipe's own table.
func unitOf(key []string) string {
	joined := strings.ToLower(strings.Join(key, " "))
	for _, m := range keyWords {
		if strings.Contains(joined, m.word) {
			return m.unit
		}
	}
	return UnitRow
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
