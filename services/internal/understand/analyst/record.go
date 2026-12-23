package analyst

import (
	"context"
	"encoding/json"
	"fmt"
)

const (
	// JudgeName is the run's judge: novel held ideas, at least JudgeBar of them, as design 48f's risk names; a family
	// under the bar shows only the finder findings.
	JudgeName = "novel_held"
	JudgeBar  = 3
)

// Record is the hypotheses document the ceap-<stage>-hypotheses Glue job loads into ds_<id>__hypotheses.
type Record struct {
	Judge RecordJudge `json:"judge"`
	Items []Result    `json:"items"`
	// Refused are the ideas CEAP's own fit check sent back and the model did not fix: never checked, never counted.
	Refused []Refused `json:"refused,omitempty"`
	Line    string    `json:"line"`
	// TakenBack counts the ideas CEAP's own consistency check took back before the record was written.
	TakenBack int     `json:"takenBack,omitempty"`
	CostUSD   float64 `json:"costUsd"`
}

// RecordJudge is the judge of one analyst run.
type RecordJudge struct {
	Name   string  `json:"name"`
	Value  float64 `json:"value"`
	Bar    float64 `json:"bar"`
	Passed bool    `json:"passed"`
}

// Key is where a run's record lives under the artifacts bucket.
func Key(dataset string, version int, runID string) string {
	return fmt.Sprintf("hypotheses/%s/%06d/%s.json", dataset, version, runID)
}

// Store writes one object to the artifacts bucket.
type Store interface {
	Put(ctx context.Context, key string, body []byte) error
}

// Run is one analyst run on one dataset version: the brief, the proposal, every check and the record.
type Run struct {
	Analyst *Analyst
	Checker *Checker
	Store   Store
	RunID   string
}

// Do builds the brief, asks the analyst, checks every idea and writes the record, rejected ideas included.
func (r *Run) Do(ctx context.Context, in *Inputs) (Record, error) {
	brief := Build(in)
	p, err := r.Analyst.Propose(ctx, r.Checker.Scope.Unit, &brief)
	if err != nil {
		return Record{}, err
	}
	r.Checker.Cut, r.Checker.Shown = brief.Cut, in.Shown
	rec := Record{Items: make([]Result, 0, len(p.Ideas)), Refused: p.Refused, CostUSD: p.CostUSD}
	for i, idea := range p.Ideas {
		res, err := r.Checker.CheckIdea(ctx, fmt.Sprintf("h%d", i+1), p.ModelID, idea)
		if err != nil {
			return Record{}, err
		}
		rec.Items = append(rec.Items, res)
	}
	rec.TakenBack = Review(rec.Items)
	c := Count(rec.Items)
	c.Cannot += len(rec.Refused)
	rec.Line = c.Line()
	rec.Judge = RecordJudge{Name: JudgeName, Value: float64(c.NovelHeld), Bar: JudgeBar, Passed: c.NovelHeld >= JudgeBar}
	body, err := json.Marshal(rec)
	if err != nil {
		return Record{}, fmt.Errorf("write the record: %w", err)
	}
	if err := r.Store.Put(ctx, Key(in.Dataset, in.Version, r.RunID), body); err != nil {
		return Record{}, fmt.Errorf("store the record: %w", err)
	}
	return rec, nil
}
