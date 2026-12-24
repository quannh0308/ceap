package modelrecipe

import (
	"github.com/quannh0308/ceap/services/internal/act/program"
	"github.com/quannh0308/ceap/services/internal/models/brain"
)

type NamedRule struct {
	Name string `json:"name"`
	Rule string `json:"rule"`
}

type DataSettings struct {
	Table      string            `json:"table,omitempty"`
	Version    int               `json:"version,omitempty"`
	Key        []string          `json:"key,omitempty"`
	Time       string            `json:"time,omitempty"`
	Population string            `json:"population,omitempty"`
	Cutoff     string            `json:"cutoff,omitempty"`
	History    map[string]string `json:"history,omitempty"`
	ZoneShare  float64           `json:"zoneShare,omitempty"`
	Joins      map[string]string `json:"joins,omitempty"`
	Gaps       string            `json:"gaps,omitempty"`
	Subject    string            `json:"subject,omitempty"`
	Filters    []NamedRule       `json:"filters,omitempty"`
	Plan       *brain.Plan       `json:"plan,omitempty"`
}

type FeatureSettings struct {
	Numbers    []string         `json:"numbers,omitempty"`
	Categories []string         `json:"categories,omitempty"`
	Amounts    []string         `json:"amounts,omitempty"`
	Distinct   []string         `json:"distinct,omitempty"`
	Leakage    []string         `json:"leakage,omitempty"`
	Lags       map[string][]int `json:"lags,omitempty"`
	Calendar   *bool            `json:"calendar,omitempty"`
	Holidays   *bool            `json:"holidays,omitempty"`
	SQL        string           `json:"sql,omitempty"`
	Hashed     bool             `json:"hashed,omitempty"`
	Inputs     []Feature        `json:"inputs,omitempty"`
}

type TargetSettings struct {
	Label       string         `json:"label,omitempty"`
	Table       string         `json:"table,omitempty"`
	Version     int            `json:"version,omitempty"`
	Key         string         `json:"key,omitempty"`
	Time        string         `json:"time,omitempty"`
	Condition   string         `json:"condition,omitempty"`
	Match       string         `json:"match,omitempty"`
	At          string         `json:"at,omitempty"`
	HorizonDays int            `json:"horizonDays,omitempty"`
	Measures    []string       `json:"measures,omitempty"`
	Column      string         `json:"column,omitempty"`
	Segments    int            `json:"segments,omitempty"`
	PlanOutcome *brain.Outcome `json:"planOutcome,omitempty"`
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
	Schedule string `json:"schedule,omitempty"`
	Model    string `json:"model,omitempty"`
	Learner  string `json:"learner,omitempty"`
	Backend  string `json:"backend,omitempty"`
	// MaxHours caps each SageMaker job of the run; its estimate is this many instance hours. Zero means 1.
	MaxHours float64 `json:"maxHours,omitempty"`
}

type JudgeSettings struct {
	Bar             string          `json:"bar,omitempty"`
	Rule            *brain.SpecRule `json:"rule,omitempty"`
	MinGainAtBudget float64         `json:"minGainAtBudget,omitempty"`
}

type ScoreSettings struct {
	Schedule string `json:"schedule,omitempty"`
	Serving  string `json:"serving,omitempty"`
	Pick     string `json:"pick,omitempty"`
}

type FilterSettings struct {
	Exclude      []string    `json:"exclude,omitempty"`
	CooldownDays int         `json:"cooldownDays,omitempty"`
	Rules        []NamedRule `json:"rules,omitempty"`
}

type SelectSettings struct {
	Rule         string             `json:"rule,omitempty"`
	N            int                `json:"n,omitempty"`
	Group        string             `json:"group,omitempty"`
	Threshold    *float64           `json:"threshold,omitempty"`
	Segments     []string           `json:"segments,omitempty"`
	Choose       string             `json:"choose,omitempty"`
	Priority     int                `json:"priority,omitempty"`
	Budget       map[string]float64 `json:"budget,omitempty"`
	BudgetPerDay int                `json:"budgetPerDay,omitempty"`
}

type SendSettings struct {
	Kind        string           `json:"kind,omitempty"`
	Route       string           `json:"route,omitempty"`
	LeadMinutes int              `json:"leadMinutes,omitempty"`
	Text        string           `json:"text,omitempty"`
	Actions     []map[string]any `json:"actions,omitempty"`
}

type MeasureSettings struct {
	Measure    string            `json:"measure,omitempty"`
	WindowDays int               `json:"windowDays,omitempty"`
	Success    string            `json:"success,omitempty"`
	Outcome    *program.Outcome  `json:"outcome,omitempty"`
	Receipts   *program.Receipts `json:"receipts,omitempty"`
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
