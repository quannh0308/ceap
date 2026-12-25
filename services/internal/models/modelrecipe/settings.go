package modelrecipe

import (
	"github.com/quannh0308/ceap/services/internal/act/program"
	"github.com/quannh0308/ceap/services/internal/models/brain"
)

type NamedRule struct {
	Name string `json:"name" col:"need"`
	Rule string `json:"rule" col:"rule,need"`
}

type DataSettings struct {
	Table      string            `json:"table,omitempty" col:"-"`
	Version    int               `json:"version,omitempty" col:"-" min:"-"`
	Key        []string          `json:"key,omitempty" col:"key"`
	Time       string            `json:"time,omitempty" col:"time"`
	Population string            `json:"population,omitempty" col:"rule"`
	Cutoff     string            `json:"cutoff,omitempty" col:"-"`
	History    map[string]string `json:"history,omitempty" col:"any"`
	ZoneShare  float64           `json:"zoneShare,omitempty" col:"-" min:"0" max:"1"`
	Joins      map[string]string `json:"joins,omitempty" col:"-"`
	Gaps       string            `json:"gaps,omitempty" col:"-"`
	Subject    string            `json:"subject,omitempty" col:"-"`
	Filters    []NamedRule       `json:"filters,omitempty" col:"nested"`
	Plan       *brain.Plan       `json:"plan,omitempty" col:"-"`
}

type FeatureSettings struct {
	Numbers    []string         `json:"numbers,omitempty" col:"number"`
	Categories []string         `json:"categories,omitempty" col:"any"`
	Amounts    []string         `json:"amounts,omitempty" col:"number"`
	Distinct   []string         `json:"distinct,omitempty" col:"any"`
	Leakage    []string         `json:"leakage,omitempty" col:"-"`
	Lags       map[string][]int `json:"lags,omitempty" col:"-"`
	Calendar   *bool            `json:"calendar,omitempty" col:"-"`
	Holidays   *bool            `json:"holidays,omitempty" col:"-"`
	SQL        string           `json:"sql,omitempty" col:"-"`
	Hashed     bool             `json:"hashed,omitempty" col:"-"`
	Inputs     []Feature        `json:"inputs,omitempty" col:"nested"`
}

type TargetSettings struct {
	Label       string         `json:"label,omitempty" col:"-"`
	Table       string         `json:"table,omitempty" col:"-"`
	Version     int            `json:"version,omitempty" col:"-" min:"-"`
	Key         string         `json:"key,omitempty" col:"key"`
	Time        string         `json:"time,omitempty" col:"time"`
	Condition   string         `json:"condition,omitempty" col:"rule"`
	Match       string         `json:"match,omitempty" col:"-"`
	At          string         `json:"at,omitempty" col:"-"`
	HorizonDays int            `json:"horizonDays,omitempty" col:"-" min:"1" max:"3650"`
	Measures    []string       `json:"measures,omitempty" col:"-"`
	Column      string         `json:"column,omitempty" col:"number"`
	Segments    int            `json:"segments,omitempty" col:"-" min:"2" max:"1000"`
	PlanOutcome *brain.Outcome `json:"planOutcome,omitempty" col:"-"`
}

const (
	LabelColumn     = "column"
	LabelRepurchase = "repurchase"
	LabelCustom     = "custom"
	LabelPlan       = "plan"
	PickLatestOrder = "latest_order"
)

func (t TargetSettings) MainMeasure() string {
	if len(t.Measures) == 0 {
		return ""
	}
	return t.Measures[0]
}

type TrainSettings struct {
	Schedule string `json:"schedule,omitempty" col:"-"`
	Model    string `json:"model,omitempty" col:"-"`
	Learner  string `json:"learner,omitempty" col:"-"`
	Backend  string `json:"backend,omitempty" col:"-"`
	// MaxHours caps each SageMaker job of the run; its estimate is this many instance hours. Zero means 1.
	MaxHours float64 `json:"maxHours,omitempty" col:"-" min:"0" max:"72"`
}

type JudgeSettings struct {
	Bar             string          `json:"bar,omitempty" col:"-"`
	Rule            *brain.SpecRule `json:"rule,omitempty" col:"rulespec"`
	MinGainAtBudget float64         `json:"minGainAtBudget,omitempty" col:"-" min:"-1" max:"1"`
}

type ScoreSettings struct {
	Schedule string `json:"schedule,omitempty" col:"-"`
	Serving  string `json:"serving,omitempty" col:"-"`
	Pick     string `json:"pick,omitempty" col:"-"`
}

type FilterSettings struct {
	Exclude      []string    `json:"exclude,omitempty" col:"-"`
	CooldownDays int         `json:"cooldownDays,omitempty" col:"-" min:"0" max:"3650"`
	Rules        []NamedRule `json:"rules,omitempty" col:"nested"`
}

type SelectSettings struct {
	Rule         string             `json:"rule,omitempty" col:"-"`
	N            int                `json:"n,omitempty" col:"-" min:"1" max:"100000"`
	Group        string             `json:"group,omitempty" col:"group"`
	Threshold    *float64           `json:"threshold,omitempty" col:"-" min:"-"`
	Segments     []string           `json:"segments,omitempty" col:"-"`
	Choose       string             `json:"choose,omitempty" col:"-"`
	Priority     int                `json:"priority,omitempty" col:"-" min:"-"`
	Budget       map[string]float64 `json:"budget,omitempty" col:"-"`
	BudgetPerDay int                `json:"budgetPerDay,omitempty" col:"-" min:"0"`
}

type SendSettings struct {
	Kind        string           `json:"kind,omitempty" col:"-"`
	Route       string           `json:"route,omitempty" col:"-"`
	LeadMinutes int              `json:"leadMinutes,omitempty" col:"-" min:"0" max:"10080"`
	Text        string           `json:"text,omitempty" col:"-"`
	Actions     []map[string]any `json:"actions,omitempty" col:"-"`
}

type MeasureSettings struct {
	Measure    string            `json:"measure,omitempty" col:"-"`
	WindowDays int               `json:"windowDays,omitempty" col:"-" min:"1" max:"3650"`
	Success    string            `json:"success,omitempty" col:"-"`
	Outcome    *program.Outcome  `json:"outcome,omitempty" col:"-"`
	Receipts   *program.Receipts `json:"receipts,omitempty" col:"-"`
}

const (
	SelectTopN         = "top_n"
	SelectTopNPerGroup = "top_n_per_group"
	SelectBottomN      = "bottom_n"
	SelectBottomNGroup = "bottom_n_per_group"
	SelectAtLeast      = "score_at_least"
	SelectAtMost       = "score_at_most"
	SelectPeak         = "peak"
	SelectSegmentIn    = "segment_in"
	SelectProgram      = "program"
)

const (
	SendRoute    = "route"
	SendHandoff  = "handoff"
	SendListOnly = "list_only"
)

var (
	SelectRules = []string{SelectTopN, SelectTopNPerGroup, SelectBottomN, SelectBottomNGroup, SelectAtLeast, SelectAtMost, SelectPeak, SelectSegmentIn, SelectProgram}
	SendKinds   = []string{SendRoute, SendHandoff, SendListOnly}
	defaultOnly = []string{BlockTrain, BlockJudge, BlockAccept, BlockStore, BlockMonitor, BlockArm, BlockSetup, BlockTrial, BlockCompare, BlockPromote}
	codeAllowed = []string{BlockFeatures, BlockScore, BlockSelect, BlockSend}
)
