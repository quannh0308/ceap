package modelrecipe

import (
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
)

const Schema = 1

const (
	PurposeForecast = "forecast"
	PurposeRank     = "rank"
	PurposeClassify = "classify"
	PurposeSegment  = "segment"
	PurposeAnomaly  = "anomaly"
	PurposeChanges  = "changes"
)

const (
	UnitZoneHour   = "zone_hour"
	UnitCustomer   = "customer"
	UnitSubscriber = "subscriber"
	UnitCard       = "card"
	UnitAccount    = "account"
	UnitOrder      = "order"
	UnitDataset    = "dataset"
	UnitTrip       = "trip"
	// UnitRow is a recipe whose key names no known entity: it picks the rows of its own table, named by the table's
	// own row noun, such as card payments.
	UnitRow = "row"
)

const (
	SourceDefault = "default"
	SourcePrompt  = "prompt"
	SourceCode    = "code"
)

const (
	ArmsPairs   = "pairs"
	ArmsSalted  = "salted"
	ArmsProgram = "program"
)

const (
	ApproveFirstRun        = "first_run"
	ApproveEveryRun        = "every_run"
	ApproveAcceptedVersion = "accepted_version"
)

const (
	RemedyOff     = "off"
	RemedyPropose = "propose"
	RemedyAuto    = "auto"
)

const (
	BlockData     = "data"
	BlockFeatures = "features"
	BlockTarget   = "target"
	BlockTrain    = "train"
	BlockJudge    = "judge"
	BlockAccept   = "accept"
	BlockScore    = "score"
	BlockStore    = "store"
	BlockMonitor  = "monitor"
	BlockFilter   = "filter"
	BlockSelect   = "select"
	BlockArm      = "arm"
	BlockSend     = "send"
	BlockMeasure  = "measure"
	BlockSetup    = "setup"
	BlockTrial    = "trial"
	BlockCompare  = "compare"
	BlockPromote  = "promote"
)

const (
	FlowTrain      = "train"
	FlowScore      = "score"
	FlowExperiment = "experiment"
)

const MaxSelectN = 100_000

var (
	Purposes = []string{PurposeForecast, PurposeRank, PurposeClassify, PurposeSegment}
	Units    = []string{UnitZoneHour, UnitCustomer, UnitSubscriber, UnitCard, UnitAccount, UnitOrder, UnitTrip, UnitRow, UnitDataset}
	Finders  = []string{PurposeAnomaly, PurposeChanges}
	Persons  = []string{UnitCustomer, UnitSubscriber, UnitCard, UnitAccount}
	Flows    = map[string][]string{
		FlowTrain:      {BlockData, BlockFeatures, BlockTarget, BlockTrain, BlockJudge, BlockAccept},
		FlowScore:      {BlockScore, BlockStore, BlockMonitor, BlockFilter, BlockSelect, BlockArm, BlockSend, BlockMeasure},
		FlowExperiment: {BlockSetup, BlockTrial, BlockCompare, BlockPromote},
	}
	recipeIDPattern = regexp.MustCompile(`^[a-z][a-z0-9-]{2,79}$`)
)

type Recipe struct {
	Schema    int              `json:"schema"`
	RecipeID  string           `json:"recipeId"`
	Title     string           `json:"title"`
	Family    string           `json:"family"`
	Table     string           `json:"table"`
	Purpose   string           `json:"purpose"`
	Unit      Unit             `json:"unit"`
	Blocks    map[string]Block `json:"blocks"`
	Arms      Arms             `json:"arms"`
	Approve   string           `json:"approve"`
	RateLimit RateLimit        `json:"rateLimit"`
	Remedy    string           `json:"remedy,omitempty"`
}

type Unit struct {
	Kind string   `json:"kind"`
	Key  []string `json:"key"`
}

type Block struct {
	Source   string          `json:"source"`
	Version  int             `json:"version"`
	Settings json.RawMessage `json:"settings,omitempty"`
	App      *AppRef         `json:"app,omitempty"`
}

type AppRef struct {
	App    string `json:"app"`
	SHA256 string `json:"sha256"`
}

type Arms struct {
	Kind    string  `json:"kind"`
	Holdout float64 `json:"holdout"`
	Program string  `json:"program,omitempty"`
}

type RateLimit struct {
	PerSecond float64 `json:"perSecond"`
	Burst     int     `json:"burst"`
}

func Parse(raw []byte) (Recipe, error) {
	var r Recipe
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&r); err != nil {
		return Recipe{}, fmt.Errorf("read the recipe: %w", err)
	}
	if dec.More() {
		return Recipe{}, fmt.Errorf("read the recipe: it must hold exactly one JSON object")
	}
	return r, nil
}

func (r Recipe) IsPersonUnit() bool { return slices.Contains(Persons, r.Unit.Kind) }

// NamesPeople says a recipe's list may name people: a list of people, of orders, or of the rows of a table, whose
// rows can belong to a person even when the recipe's key names none. Such a list shows counts only and takes no code
// send.
func (r Recipe) NamesPeople() bool {
	return r.IsPersonUnit() || r.Unit.Kind == UnitOrder || r.Unit.Kind == UnitRow
}

func (r Recipe) Block(name string) Block { return r.Blocks[name] }

func (r Recipe) Encode() ([]byte, error) {
	out, err := json.Marshal(r)
	if err != nil {
		return nil, fmt.Errorf("encode recipe %s: %w", r.RecipeID, err)
	}
	return out, nil
}

func Settings[T any](b Block) (T, error) {
	var v T
	if len(b.Settings) == 0 || string(b.Settings) == "null" {
		return v, nil
	}
	dec := json.NewDecoder(bytes.NewReader(b.Settings))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&v); err != nil {
		return v, err
	}
	return v, nil
}

func rawSettings(v any) json.RawMessage {
	out, err := json.Marshal(v)
	if err != nil {
		panic(fmt.Sprintf("encode settings: %v", err))
	}
	if string(out) == "{}" {
		return nil
	}
	return out
}

func defaultBlock(settings any) Block {
	return Block{Source: SourceDefault, Version: 1, Settings: rawSettings(settings)}
}

const (
	InputTabular = "tabular"
	InputText    = "text"
	InputImage   = "image"
	InputVideo   = "video"
	InputMixed   = "mixed"
)

const (
	LearnerXGBoost      = "xgboost"
	LearnerEmbedXGBoost = "embed_xgboost"
	LearnerFinetune     = "finetune"
	LearnerKMeans       = "kmeans"
	LearnerEmbedKMeans  = "embed_kmeans"
	LearnerApp          = "app"
)

const (
	BackendGlue      = "glue"
	BackendSageMaker = "sagemaker"
)

const NotRecorded = "not recorded"

// EmbeddingDims is the width of one embedded text, image or video value, which the backend rule counts as columns.
const EmbeddingDims = 1024

var (
	InputKinds = []string{InputTabular, InputText, InputImage, InputVideo}
	Learners   = []string{LearnerXGBoost, LearnerEmbedXGBoost, LearnerFinetune, LearnerKMeans, LearnerEmbedKMeans, LearnerApp}
	Backends   = []string{BackendGlue, BackendSageMaker}
)

// Feature is one model input of a recipe: its column and the kind of value it holds, read from the profile.
type Feature struct {
	Column    string `json:"column" col:"any,need"`
	InputKind string `json:"inputKind" col:"-"`
}

// Features are the recipe's declared inputs; a recipe that declares none has tabular inputs only.
func (r Recipe) Features() []Feature {
	s, _ := Settings[FeatureSettings](r.Block(BlockFeatures))
	return s.Inputs
}

// InputKindsOf are the distinct input kinds of a recipe, tabular when it declares none.
func (r Recipe) InputKindsOf() []string {
	out := []string{}
	for _, f := range r.Features() {
		if !slices.Contains(out, f.InputKind) {
			out = append(out, f.InputKind)
		}
	}
	if len(out) == 0 {
		return []string{InputTabular}
	}
	slices.Sort(out)
	return out
}

// Pins are the learner and backend an owner pinned on the train block; empty means the backend rule picks.
func (r Recipe) Pins() (learner, backend string) {
	s, _ := Settings[TrainSettings](r.Block(BlockTrain))
	return s.Learner, s.Backend
}

// RefusePin says why the recipe's pinned learner or backend cannot learn from its data, nil when it can.
func RefusePin(r Recipe) error {
	learner, backend := r.Pins()
	return pinRefusal(r.Purpose, r.InputKindsOf(), learner, backend)
}
