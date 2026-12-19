package chooser

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/quannh0308/ceap/services/internal/act/program"
)

const (
	MaxEligibleGaps  = 100_000
	KindNone         = "none"
	NoteNoExecutor   = "executor_missing"
	ReasonNoApply    = "does_not_apply"
	ReasonBelowScore = "score_below_threshold"
	ReasonNotWorth   = "not_worth_cost"
	ReasonLower      = "lower_value"
	ReasonNoChannel  = "channel_not_connected"
	kindAsk          = "ask"
	kindAutoFill     = "auto_fill"
	kindHold         = "hold"
	kindFix          = "fix"
	kindRoute        = "route"
	kindGuidance     = "guidance"
	kindHandOff      = "hand_off"
	kindEnrich       = "enrich"
	kindPriceTest    = program.KindPriceTest
	valueOfSuccess   = 1.0
)

var (
	ErrEstimateFailed = errors.New("estimate_failed")
)

type RunRef struct {
	RunID, ProgramID, Mode, RunDay string
	DatasetID, SubjectColumn       string
	ProgramVersion, DatasetVersion int
}

type Gap struct {
	GapID, Subject, Field, Detail string
	Eligible                      bool
	Score                         *float64
}

type Estimate struct {
	Applies             bool
	Confidence          float64
	Cost                float64
	Note, Value, Source string
}

type Estimator interface {
	EstimateGaps(ctx context.Context, run RunRef, a program.Action, gaps []Gap) (map[string]Estimate, error)
}

// ExecutorSet reports whether an action's executor is connected and enabled, with the reason when it is not.
type ExecutorSet interface {
	CheckEnabled(a program.Action) (bool, string)
}

type Connected struct {
	AskChannels map[string]bool
}

func (c Connected) CheckEnabled(a program.Action) (ok bool, reason string) {
	switch {
	case !program.HasExecutor(a.Kind):
		return false, NoteNoExecutor
	case a.Kind == kindAutoFill, a.Kind == kindHold, a.Kind == kindFix, a.Kind == kindRoute, a.Kind == kindGuidance, a.Kind == kindHandOff, a.Kind == kindEnrich:
		return true, ""
	case a.Kind == kindPriceTest, program.IsPlaceAsk(a), a.Kind == kindAsk && c.AskChannels[a.Channel]:
		return true, ""
	}
	return false, ReasonNoChannel
}

type Option struct {
	Kind      string  `json:"kind" dynamodbav:"kind"`
	PSuccess  float64 `json:"pSuccess" dynamodbav:"pSuccess"`
	Cost      float64 `json:"cost" dynamodbav:"cost"`
	EV        float64 `json:"ev" dynamodbav:"ev"`
	Available bool    `json:"available" dynamodbav:"available"`
	Reason    string  `json:"reason,omitempty" dynamodbav:"reason,omitempty"`
}

type Choice struct {
	Index      int      `json:"index"`
	Chosen     Option   `json:"chosen"`
	Considered []Option `json:"considered"`
}

type Proposal struct {
	GapID, Subject, Field, Kind, Note, Value, Source string
	Confidence                                       *float64
	Choice                                           *Choice
	Arm                                              Arm
}

func successChance(g Gap, a program.Action, est Estimate, estimated bool) float64 {
	switch {
	case g.Score != nil && (a.Kind == kindAsk || a.Kind == kindHold):
		return *g.Score
	case estimated:
		return est.Confidence
	}
	return program.ExpectedResponseOf(a)
}

func expectedValue(g Gap, a program.Action, est Estimate, estimated bool) (pSuccess, ev float64) {
	p := successChance(g, a, est, estimated)
	return p, p*valueOfSuccess - program.CostOf(a)
}

func buildOption(g Gap, a program.Action, est Estimate, estimated bool, enabled ExecutorSet) Option {
	opt := Option{Kind: a.Kind, Cost: program.CostOf(a)}
	if ok, reason := enabled.CheckEnabled(a); !ok {
		opt.Reason = reason
		return opt
	}
	if a.Kind == kindHold && !scoreReaches(g, a) {
		opt.Reason = ReasonBelowScore
		return opt
	}
	if estimated && !est.Applies {
		opt.Reason = est.Note
		if opt.Reason == "" {
			opt.Reason = ReasonNoApply
		}
		return opt
	}
	opt.PSuccess, opt.EV = expectedValue(g, a, est, estimated)
	opt.Available = true
	return opt
}

func scoreReaches(g Gap, a program.Action) bool {
	return g.Score != nil && a.MinScore != nil && *g.Score >= *a.MinScore
}

func ChooseAction(options []Option) Choice {
	best := -1
	for i, o := range options {
		if o.Available && o.EV > 0 && (best < 0 || o.EV > options[best].EV) {
			best = i
		}
	}
	c := Choice{Index: best, Chosen: Option{Kind: KindNone}, Considered: make([]Option, len(options))}
	for i, o := range options {
		switch {
		case i == best:
			c.Chosen = o
		case o.Available && o.EV <= 0:
			o.Reason = ReasonNotWorth
		case o.Available:
			o.Reason = ReasonLower
		}
		c.Considered[i] = o
	}
	return c
}

func ProposeActions(ctx context.Context, run RunRef, spec program.Spec, gaps []Gap, est map[string]Estimator, enabled ExecutorSet) ([]Proposal, error) {
	open := rankGaps(gaps)
	open = open[:min(len(open), MaxEligibleGaps)]
	estimates := make([]map[string]Estimate, len(spec.Actions))
	for i := range spec.Actions {
		a := &spec.Actions[i]
		e := est[a.Kind]
		if e == nil || len(open) == 0 {
			continue
		}
		got, err := e.EstimateGaps(ctx, run, *a, open)
		if err != nil {
			return nil, fmt.Errorf("estimate %s for run %s: %w: %w", a.Kind, run.RunID, err, ErrEstimateFailed)
		}
		estimates[i] = got
	}
	out := make([]Proposal, len(open))
	for i, g := range open {
		options := make([]Option, len(spec.Actions))
		for j := range spec.Actions {
			a := &spec.Actions[j]
			options[j] = buildOption(g, *a, estimates[j][g.GapID], est[a.Kind] != nil, enabled)
		}
		out[i] = buildProposal(g, ChooseAction(options), estimates, spec.Actions)
	}
	return out, nil
}

func HoldOut(gaps []Gap) []Proposal {
	out := make([]Proposal, len(gaps))
	for i, g := range gaps {
		out[i] = Proposal{GapID: g.GapID, Subject: g.Subject, Field: g.Field, Kind: KindNone, Arm: ArmHoldout}
	}
	return out
}

func rankGaps(gaps []Gap) []Gap {
	var open []Gap
	for _, g := range gaps {
		if g.Eligible {
			open = append(open, g)
		}
	}
	slices.SortStableFunc(open, func(x, y Gap) int { return cmp.Compare(scoreOf(y), scoreOf(x)) })
	return open
}

func scoreOf(g Gap) float64 {
	if g.Score == nil {
		return -1
	}
	return *g.Score
}

// buildProposal turns a gap's choice into a proposal; an action that sends the gap's own row, such as a route or an ask
// by place and hour, carries the gap detail as its value.
func buildProposal(g Gap, c Choice, estimates []map[string]Estimate, actions []program.Action) Proposal {
	p := Proposal{GapID: g.GapID, Subject: g.Subject, Field: g.Field, Kind: c.Chosen.Kind, Choice: &c}
	if c.Chosen.Kind == KindNone {
		for _, o := range c.Considered {
			if o.Reason != "" {
				p.Note = o.Reason
				break
			}
		}
		return p
	}
	if sendsDetail(actions[c.Index]) {
		p.Value = g.Detail
	}
	if estimates[c.Index] != nil {
		est := estimates[c.Index][g.GapID]
		confidence := est.Confidence
		p.Note, p.Value, p.Source, p.Confidence = est.Note, est.Value, est.Source, &confidence
	}
	return p
}

func sendsDetail(a program.Action) bool {
	switch a.Kind {
	case kindRoute, kindGuidance, kindHandOff, kindPriceTest:
		return true
	}
	return program.IsPlaceAsk(a)
}
