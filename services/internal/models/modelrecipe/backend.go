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

// PickBackend is the backend rule: one pure function of the purpose, the input kinds, the label's shape and the sizes.
// It reads no name, so a renamed table gets the same choice.
func PickBackend(in RuleInput) Choice {
	c := Choice{Rows: in.Rows, Bytes: in.Bytes, GlueFit: in.Rows <= GlueMaxRows && in.Bytes <= GlueMaxBytes, Candidates: []Candidate{}}
	if err := pinRefusal(in.Purpose, in.Kinds, in.Learner, in.Backend); err != nil {
		return refuse(c, err.Error())
	}
	if tabularOnly(in.Kinds) && in.Binary && c.GlueFit && in.Backend != BackendSageMaker && (in.Learner == "" || in.Learner == learnerOfGlue(in.Purpose)) {
		c.Rule, c.Why = RuleGlue, "Every input is tabular, the label has two values and the rows fit one Glue driver, so today's Glue flow trains it."
		return c
	}
	all := candidatesOf(in, c.GlueFit)
	picked := []Candidate{}
	for _, k := range all {
		if (in.Learner == "" || k.Learner == in.Learner) && (in.Backend == "" || k.Backend == in.Backend) {
			picked = append(picked, k)
		}
	}
	if len(picked) == 0 && in.Learner != "" && in.Backend == BackendSageMaker {
		picked = []Candidate{candidate(in.Learner, BackendSageMaker)}
	}
	if len(picked) == 0 {
		return refuse(c, pinMiss(in, c.GlueFit))
	}
	c.Rule, c.Candidates, c.Why = RuleCandidates, picked, whyOf(in, c.GlueFit, picked)
	return c
}

func refuse(c Choice, why string) Choice {
	c.Rule, c.Refused, c.Why = RuleRefused, why, why
	return c
}

func candidate(learner, backend string) Candidate {
	return Candidate{ID: learner + "-" + backend, Learner: learner, Backend: backend}
}

// learnerOfGlue is the learner today's Glue flow runs for a purpose.
func learnerOfGlue(purpose string) string {
	if purpose == PurposeSegment {
		return LearnerKMeans
	}
	return LearnerXGBoost
}

// candidatesOf are the learners the data supports, simplest first: the order the judge step compares them in.
func candidatesOf(in RuleInput, glueFit bool) []Candidate {
	tabularBackend := BackendSageMaker
	if glueFit && in.Binary {
		tabularBackend = BackendGlue
	}
	if tabularOnly(in.Kinds) {
		return []Candidate{candidate(learnerOfGlue(in.Purpose), BackendSageMaker)}
	}
	hasTabular := slices.Contains(in.Kinds, InputTabular)
	out := []Candidate{}
	switch in.Purpose {
	case PurposeSegment:
		if hasTabular {
			out = append(out, candidate(LearnerKMeans, tabularBackend))
		}
		return append(out, candidate(LearnerEmbedKMeans, BackendSageMaker))
	case PurposeForecast:
		return []Candidate{candidate(LearnerEmbedXGBoost, BackendSageMaker)}
	}
	if hasTabular {
		out = append(out, candidate(LearnerXGBoost, tabularBackend))
	}
	return append(out, candidate(LearnerEmbedXGBoost, BackendSageMaker), candidate(LearnerFinetune, BackendSageMaker))
}

func pinMiss(in RuleInput, glueFit bool) string {
	switch {
	case in.Backend == BackendGlue && !glueFit:
		return fmt.Sprintf("the Glue backend trains at most %d labelled rows and 2 GB, and this run has %d rows and %d bytes; pin sagemaker or remove the pin", GlueMaxRows, in.Rows, in.Bytes)
	case in.Backend == BackendGlue && !in.Binary:
		return "the Glue backend trains a label with two values only, and this label has more; pin sagemaker or remove the pin"
	}
	return fmt.Sprintf("no learner the data supports matches the pin (learner %q, backend %q); remove the pin", in.Learner, in.Backend)
}

func whyOf(in RuleInput, glueFit bool, picked []Candidate) string {
	names := make([]string, len(picked))
	for i, k := range picked {
		names[i] = k.Learner + " on " + k.Backend
	}
	list := strings.Join(names, ", ")
	switch {
	case in.Learner != "" || in.Backend != "":
		return "The owner's pin leaves " + list + "."
	case tabularOnly(in.Kinds) && !in.Binary:
		return "Every input is tabular and the label has more than two values, so " + list + " trains it on the full train window."
	case tabularOnly(in.Kinds):
		return fmt.Sprintf("Every input is tabular but %d labelled rows and %d bytes do not fit one Glue driver, so %s trains it on the full train window.", in.Rows, in.Bytes, list)
	}
	kinds := strings.Join(in.Kinds, ", ")
	note := ""
	if slices.Contains(in.Kinds, InputTabular) && (!glueFit || !in.Binary) && in.Purpose != PurposeForecast {
		note = " The tabular inputs alone train on SageMaker, because they do not fit today's Glue flow."
	}
	return fmt.Sprintf("The recipe reads %s inputs for a %s purpose, so %s are judged on the same test rows, simplest first.%s", kinds, in.Purpose, list, note)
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
