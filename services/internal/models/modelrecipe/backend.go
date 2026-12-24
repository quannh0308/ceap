package modelrecipe

import (
	"fmt"
	"slices"
	"strings"
)

const (
	RuleGlue       = "glue"
	RuleCandidates = "candidates"
	RuleRefused    = "refused"
)

// RuleInput is what the backend rule reads: never a name, only the purpose, the kinds and the sizes.
type RuleInput struct {
	Purpose string   `json:"purpose"`
	Kinds   []string `json:"kinds"`
	Rows    int64    `json:"rows"`
	Bytes   int64    `json:"bytes"`
	Binary  bool     `json:"binary"`
	Learner string   `json:"learner,omitempty"`
	Backend string   `json:"backend,omitempty"`
}

// Candidate is one learner on one backend that a train run fits and the judge step compares.
type Candidate struct {
	ID      string `json:"id"`
	Learner string `json:"learner"`
	Backend string `json:"backend"`
}

// Choice is the backend rule's answer, written into the train output as backend.json.
type Choice struct {
	Rule       string      `json:"rule"`
	GlueFit    bool        `json:"glueFit"`
	Rows       int64       `json:"rows"`
	Bytes      int64       `json:"bytes"`
	Candidates []Candidate `json:"candidates"`
	Refused    string      `json:"refused,omitempty"`
	Why        string      `json:"why"`
}

const (
	GlueMaxRows  = 5_000_000
	GlueMaxBytes = 2 << 30
)

// PickBackend is the backend rule. Lane J fills the rule by purpose; until then a pin on SageMaker is the only way to
// a candidate and everything else runs today's Glue flow.
func PickBackend(in RuleInput) Choice {
	c := Choice{Rows: in.Rows, Bytes: in.Bytes, GlueFit: in.Rows <= GlueMaxRows && in.Bytes <= GlueMaxBytes, Candidates: []Candidate{}}
	if err := pinRefusal(in.Purpose, in.Kinds, in.Learner, in.Backend); err != nil {
		c.Rule, c.Refused, c.Why = RuleRefused, err.Error(), err.Error()
		return c
	}
	if in.Backend == BackendSageMaker {
		learner := in.Learner
		if learner == "" {
			learner = LearnerXGBoost
		}
		c.Rule = RuleCandidates
		c.Candidates = []Candidate{{ID: learner + "-" + BackendSageMaker, Learner: learner, Backend: BackendSageMaker}}
		c.Why = "The owner pinned " + learner + " on SageMaker."
		return c
	}
	c.Rule, c.Why = RuleGlue, "Every input is tabular, so today's Glue flow trains it; the rule by purpose is not built yet."
	return c
}

func tabularOnly(kinds []string) bool {
	return len(kinds) == 0 || (len(kinds) == 1 && kinds[0] == InputTabular)
}

func media(kinds []string) bool {
	return slices.Contains(kinds, InputImage) || slices.Contains(kinds, InputVideo)
}

// pinRefusal says why a pinned learner or backend cannot learn from these inputs; nil when it can or nothing is pinned.
func pinRefusal(purpose string, kinds []string, learner, backend string) error {
	read := strings.Join(kinds, ", ")
	switch {
	case purpose == PurposeForecast && media(kinds):
		return fmt.Errorf("a forecast learns from numbers and text only, and this recipe reads %s inputs", read)
	case learner == LearnerXGBoost && !tabularOnly(kinds):
		return fmt.Errorf("the xgboost learner reads tabular columns only, and this recipe reads %s inputs; pin embed_xgboost or finetune, or remove the pin", read)
	case (learner == LearnerFinetune || learner == LearnerEmbedXGBoost || learner == LearnerEmbedKMeans) && tabularOnly(kinds):
		return fmt.Errorf("the %s learner needs a text, image or video input, and every input of this recipe is tabular", learner)
	case (learner == LearnerKMeans || learner == LearnerEmbedKMeans) && purpose != PurposeSegment:
		return fmt.Errorf("the %s learner finds groups, so it fits a segment recipe only", learner)
	case backend == BackendGlue && !tabularOnly(kinds):
		return fmt.Errorf("the Glue backend trains tabular inputs only, and this recipe reads %s inputs; pin sagemaker or remove the pin", read)
	case backend == BackendGlue && learner != "" && learner != LearnerXGBoost && learner != LearnerKMeans:
		return fmt.Errorf("the Glue backend runs xgboost and kmeans only, not %s", learner)
	}
	return nil
}
