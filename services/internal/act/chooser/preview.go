package chooser

import (
	"fmt"
	"maps"
	"math"
	"slices"
	"sort"
	"strings"

	"github.com/quannh0308/ceap/services/internal/act/program"
	"github.com/quannh0308/ceap/services/internal/platform/prices"
)

const (
	MaxSampleGaps      = 20
	ReasonCooldown     = "cooldown"
	ExcludePrefix      = "exclude:"
	GlueUSDPerDPUHour  = prices.GlueDPUHour
	AthenaUSDPerTB     = prices.AthenaTB
	bytesPerTB         = float64(1 << 40)
	secondsPerHour     = 3600
	personBudgetSuffix = "_per_person_per_day"
)

var budgetKinds = map[string]string{
	"asks_per_owner_per_day":  "ask",
	"asks_per_person_per_day": "ask",
	"holds_per_day":           "hold",
	"job_reruns_per_day":      "fix",
}

type Counts struct {
	DatasetRows, Gaps, Subjects int
	NotEligible                 map[string]int
}

type Cost struct {
	GlueDPUSeconds float64
	AthenaBytes    int64
	PaidAPICalls   int
	ModelUSD       float64
}

type PreviewCost struct {
	USD    float64
	Online *OnlineCost
	Cost
}

type BudgetUse struct {
	Key                  string
	Proposed, DaysNeeded int
	Cap                  float64
}

type SampleGap struct {
	GapID, Subject, Field, Proposed string
	Value, Question                 string
	Citations                       []string
	Eligible                        bool
}

type Preview struct {
	DatasetRows, GapsFound, Subjects, EligibleGaps, EligibleSubjects, HoldoutEstimate int
	NotEligible, Proposed, Notes                                                      map[string]int
	Budget                                                                            []BudgetUse
	Cost                                                                              PreviewCost
	Sample                                                                            []SampleGap
	Autofill                                                                          *AutofillSummary
	Enrich                                                                            *EnrichSummary
}

type MaskedCheck struct {
	Field                           string
	Masked, Filled, Correct         int
	Accuracy, Coverage              float64
	SmallSample, BlockedLowAccuracy bool
}

type AutofillSummary struct {
	MinConfidence, MeanConfidence float64
	Fills                         map[string]int
	FellThrough                   int
	Masked                        []MaskedCheck
}

// EnrichSummary is what grounded enrich did in a run, or in a dry run would cost.
type EnrichSummary struct {
	MinConfidence, CostPerCallUSD, CapUSD float64
	Calls, Fills, OverBudget              int
	NoFill                                map[string]int
	TokensIn, TokensOut                   int
	SpentUSD, EstimatedUSD                float64
	Masked                                []MaskedCheck
}

type PreviewInput struct {
	Spec      program.Spec
	Counts    Counts
	Eligible  []Gap
	Proposals []Proposal
	Sample    []Gap
	Cost      Cost
	Autofill  *AutofillSummary
	Enrich    *EnrichSummary
}

func SummarizePreview(in PreviewInput) Preview {
	subjects := map[string]bool{}
	for _, g := range in.Eligible {
		subjects[g.Subject] = true
	}
	p := Preview{
		DatasetRows: in.Counts.DatasetRows, GapsFound: in.Counts.Gaps, Subjects: in.Counts.Subjects,
		EligibleGaps: len(in.Eligible), EligibleSubjects: len(subjects),
		HoldoutEstimate: int(math.Round(float64(len(subjects)) * in.Spec.Holdout)),
		NotEligible:     countReasons(in.Spec, in.Counts.NotEligible),
		Proposed:        map[string]int{KindNone: 0}, Notes: map[string]int{},
		Cost: PreviewCost{USD: estimateUSD(in.Cost), Online: estimateOnline(in.Spec, in.Counts.DatasetRows), Cost: in.Cost},
	}
	for i := range in.Spec.Actions {
		a := &in.Spec.Actions[i]
		p.Proposed[a.Kind] = 0
	}
	for i := range in.Proposals {
		prop := &in.Proposals[i]
		p.Proposed[prop.Kind]++
		if prop.Note != "" {
			p.Notes[prop.Note]++
		}
	}
	p.Budget = summarizeBudget(in.Spec, in.Proposals)
	p.Sample = buildSample(in.Sample, in.Proposals)
	p.Autofill, p.Enrich = in.Autofill, in.Enrich
	return p
}

func countReasons(spec program.Spec, got map[string]int) map[string]int {
	out := map[string]int{ReasonCooldown: 0}
	for _, name := range spec.Eligibility.Exclude {
		out[ExcludePrefix+name] = 0
	}
	maps.Copy(out, got)
	return out
}

func estimateUSD(c Cost) float64 {
	glue := c.GlueDPUSeconds / secondsPerHour * GlueUSDPerDPUHour
	athena := float64(c.AthenaBytes) / bytesPerTB * AthenaUSDPerTB
	return math.Round((glue+athena)*100)/100 + math.Round(c.ModelUSD*10000)/10000
}

func summarizeBudget(spec program.Spec, props []Proposal) []BudgetUse {
	var out []BudgetUse
	for _, key := range slices.Sorted(maps.Keys(spec.Arbitration.Budget)) {
		kind, ok := budgetKinds[key]
		if !ok || !slices.ContainsFunc(spec.Actions, func(a program.Action) bool { return a.Kind == kind }) {
			continue
		}
		out = append(out, countBudgetUse(key, kind, spec.Arbitration.Budget[key], props))
	}
	return out
}

func countBudgetUse(key, kind string, budgetCap float64, props []Proposal) BudgetUse {
	use := BudgetUse{Key: key, Cap: budgetCap}
	perSubject := map[string]int{}
	for i := range props {
		p := &props[i]
		if p.Kind == kind {
			use.Proposed++
			perSubject[p.Subject]++
		}
	}
	need := use.Proposed
	if strings.HasSuffix(key, personBudgetSuffix) {
		need = slices.Max(append(slices.Collect(maps.Values(perSubject)), 0))
	}
	use.DaysNeeded = int(math.Ceil(float64(need) / budgetCap))
	return use
}

func buildSample(gaps []Gap, props []Proposal) []SampleGap {
	byGap := make(map[string]*Proposal, len(props))
	for i := range props {
		byGap[props[i].GapID] = &props[i]
	}
	sorted := slices.Clone(gaps)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].GapID < sorted[j].GapID })
	out := make([]SampleGap, 0, min(len(sorted), MaxSampleGaps))
	for _, g := range sorted[:min(len(sorted), MaxSampleGaps)] {
		out = append(out, describeSample(g, byGap[g.GapID]))
	}
	return out
}

func describeSample(g Gap, p *Proposal) SampleGap {
	s := SampleGap{GapID: g.GapID, Subject: g.Subject, Field: g.Field, Eligible: g.Eligible}
	if p == nil {
		return s
	}
	s.Proposed = p.Kind
	switch p.Kind {
	case kindAutoFill:
		s.Value = p.Value
	case kindEnrich:
		s.Value, s.Citations = p.Value, readCitations(p.Source)
	case kindAsk:
		s.Question = fmt.Sprintf("Could you tell us the %s for %s?", strings.ReplaceAll(g.Field, "_", " "), g.Subject)
	}
	return s
}

func readCitations(source string) []string {
	lines := strings.Split(source, "\n")
	if len(lines) < 2 || !strings.HasPrefix(lines[0], "grounded in") {
		return nil
	}
	return lines[1:]
}
