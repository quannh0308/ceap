package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/platform/athenarun"
	"github.com/quannh0308/ceap/services/internal/understand/analyst"
	"github.com/quannh0308/ceap/services/internal/understand/askceap"
	"github.com/quannh0308/ceap/services/internal/understand/cube"
	"github.com/quannh0308/ceap/services/internal/understand/timeline"
)

const (
	analystMaxTokens   = 8000
	analystCallTimeout = 3 * time.Minute
	checkWait          = 4 * time.Minute
	proposalPrefix     = "PROPOSAL#"
	warningLookback    = 30
	actionPoll         = 2 * time.Second
	actionPolls        = 120
)

// ModelAnalyst answers the understand-with-models machine's analyst, check and proposal steps.
type ModelAnalyst interface {
	RunAnalyst(ctx context.Context, b ModelBrief) (AnalystReply, error)
	CheckHypothesis(ctx context.Context, r CheckRequest) (any, error)
	ProposeActions(ctx context.Context, b ModelBrief) (Proposals, error)
}

// ModelBrief is what the machine sends to the analyst and proposal steps.
type ModelBrief struct {
	Dataset string `json:"dataset"`
	Version int    `json:"version"`
	Family  string `json:"family"`
	RunID   string `json:"runId"`
}

// CheckItem is one idea in the hypotheses record's row shape, with the cut and the shown numbers its check needs.
type CheckItem struct {
	ID      string               `json:"hypothesis_id"`
	Claim   string               `json:"claim"`
	Kind    string               `json:"kind"`
	Checks  []analyst.Check      `json:"checks"`
	ModelID string               `json:"model_id"`
	Cut     string               `json:"cut,omitempty"`
	Shown   []analyst.Shown      `json:"shown,omitempty"`
	Bands   map[string]cube.Band `json:"bands,omitempty"`
}

// AnalystReply is the analyst step's output: the ideas the Map checks, what the calls cost and the brief's size.
type AnalystReply struct {
	Checks  []CheckItem `json:"checks"`
	CostUSD float64     `json:"costUsd"`
	Tokens  int         `json:"tokens"`
	Skip    string      `json:"skip,omitempty"`
}

// CheckRequest is one check of the Map: op plan returns no query, because the checker runs its own queries.
type CheckRequest struct {
	Op      string    `json:"op"`
	Family  string    `json:"family"`
	Dataset string    `json:"dataset"`
	Version int       `json:"version"`
	RunID   string    `json:"runId"`
	Item    CheckItem `json:"item"`
}

// ReviewRequest is every verdict of one run's checks, as the Map returned them.
type ReviewRequest struct {
	Family   string           `json:"family"`
	Verdicts []map[string]any `json:"verdicts"`
}

// ReviewHypotheses runs CEAP's own review of one run's verdicts before the record is written: an idea that read
// another's numbers is a repeat, and one whose verdict contradicts its own numbers is taken back. Every other field of
// each verdict is kept as the check wrote it.
func ReviewHypotheses(verdicts []map[string]any) []map[string]any {
	items := make([]analyst.Result, len(verdicts))
	for i, v := range verdicts {
		items[i] = resultOf(v)
	}
	analyst.Review(items)
	for i, v := range verdicts {
		v["verdict"], v["reason"], v["novel"] = items[i].Verdict, items[i].Reason, items[i].Novel
	}
	return verdicts
}

func resultOf(v map[string]any) analyst.Result {
	text := func(k string) string {
		s, _ := v[k].(string)
		return s
	}
	num := func(k string) float64 {
		f, _ := v[k].(float64)
		return f
	}
	novel, _ := v["novel"].(bool)
	return analyst.Result{Claim: text("claim"), Kind: text("kind"), Verdict: text("verdict"), Text: text("text"), Reason: text("reason"),
		Effect: num("effect"), MinEffect: num("min_effect"), Novel: novel}
}

// Proposals are the model-driven actions one run proposed; every one waits for a person's Accept.
type Proposals struct {
	Peak    *cube.PeakPush      `json:"peak,omitempty"`
	Warning *cube.RiskyMerchant `json:"warning,omitempty"`
	Skip    string              `json:"skip,omitempty"`
}

type analystEvent struct {
	Analyst          *ModelBrief    `json:"analyst"`
	ReviewHypotheses *ReviewRequest `json:"reviewHypotheses"`
	CheckHypothesis  *CheckRequest  `json:"checkHypothesis"`
	ProposeActions   *ModelBrief    `json:"proposeActions"`
}

func routeAnalyst(ctx context.Context, raw json.RawMessage, runs ScheduledRunner) (result any, handled bool, err error) {
	var e analystEvent
	a, ok := runs.(ModelAnalyst)
	if !ok || json.Unmarshal(raw, &e) != nil {
		return nil, false, nil
	}
	switch {
	case e.ReviewHypotheses != nil:
		return ReviewHypotheses(e.ReviewHypotheses.Verdicts), true, nil
	case e.Analyst != nil:
		out, err := a.RunAnalyst(ctx, *e.Analyst)
		return out, true, err
	case e.CheckHypothesis != nil:
		out, err := a.CheckHypothesis(ctx, *e.CheckHypothesis)
		return out, true, err
	case e.ProposeActions != nil:
		out, err := a.ProposeActions(ctx, *e.ProposeActions)
		return out, true, err
	}
	return nil, false, nil
}

func longModel(m askceap.Model) askceap.Model {
	if b, ok := m.(BedrockModel); ok {
		b.MaxTokens, b.CallTimeout = analystMaxTokens, analystCallTimeout
		return b
	}
	return m
}

func modelID(m askceap.Model) string {
	if b, ok := m.(BedrockModel); ok {
		return b.ModelID
	}
	return ""
}

func (s *Server) analystChecker(ctx context.Context, family string) (*analyst.Checker, error) {
	if err := dataset.ValidateDatasetID(family); err != nil {
		return nil, err
	}
	if s.deps.FreeAsk.Model == nil || s.deps.FreeAsk.Athena.Client == nil {
		return nil, errors.New("this stage has no ask model or Athena")
	}
	c, err := s.freeAskCall(ctx, family, askceap.Request{})
	if err != nil {
		return nil, err
	}
	d := &s.deps.FreeAsk
	return &analyst.Checker{Scope: c.Scope, Runner: freeAskRunner{d: d, blobs: s.deps.Home.Blobs, newID: s.deps.NewID},
		Budget: freeAskBudget{limits: s.deps.Limits, now: s.deps.Now}, Sleep: dataset.SleepContext, Now: s.deps.Now, Wait: checkWait}, nil
}

// RunAnalyst gathers the brief of one version, asks the analyst once with up to two repairs and returns its ideas.
func (s *Server) RunAnalyst(ctx context.Context, b ModelBrief) (AnalystReply, error) {
	defer s.timeStep(ctx, b.Family, timeline.StepAnalyst)()
	k, err := s.analystChecker(ctx, b.Family)
	if err != nil {
		return AnalystReply{}, err
	}
	in := &analyst.Inputs{Family: b.Family, Dataset: b.Dataset, Version: b.Version, Scope: k.Scope, Shown: s.shownNumbers(ctx, b.Family),
		Curated: curatedAnswers{s}.names(ctx, b.Family)}
	if err := k.Gather(ctx, in); err != nil {
		slog.InfoContext(ctx, "no analyst brief", "dataset", b.Dataset, "version", b.Version, "error", err)
		return AnalystReply{Checks: []CheckItem{}, Skip: err.Error()}, nil
	}
	brief := analyst.Build(in)
	bands := analyst.Bands(in.Cells, brief.Cut)
	d := &s.deps.FreeAsk
	a := &analyst.Analyst{Main: longModel(d.Model), Repair: longModel(d.Words), MainID: modelID(d.Model), RepairID: modelID(d.Words), Budget: k.Budget}
	p, err := a.Propose(ctx, k.Scope.Unit, &brief)
	if err != nil {
		return AnalystReply{}, err
	}
	out := AnalystReply{Checks: make([]CheckItem, 0, len(p.Ideas)), CostUSD: p.CostUSD, Tokens: brief.Tokens()}
	for i, idea := range p.Ideas {
		out.Checks = append(out.Checks, CheckItem{ID: fmt.Sprintf("h%d", i+1), Claim: idea.Claim, Kind: idea.Kind, Checks: idea.Checks,
			ModelID: p.ModelID, Cut: brief.Cut, Shown: in.Shown, Bands: bands})
	}
	return out, nil
}

// CheckHypothesis checks one idea on data the brief did not hold and returns its row with one verdict.
func (s *Server) CheckHypothesis(ctx context.Context, r CheckRequest) (any, error) {
	if r.Op == "plan" {
		return map[string]any{}, nil
	}
	k, err := s.analystChecker(ctx, r.Family)
	if err != nil {
		return nil, err
	}
	k.Cut, k.Shown, k.Bands, k.Curated = r.Item.Cut, r.Item.Shown, r.Item.Bands, curatedAnswers{s}
	return k.CheckIdea(ctx, r.Item.ID, r.Item.ModelID, analyst.Idea{Claim: r.Item.Claim, Kind: r.Item.Kind, Checks: r.Item.Checks})
}

// shownMeasures are the plan measures of the story statements a check can repeat; the rest are shown as text only.
var shownMeasures = map[string]string{"volume": "rows", "payment": "share:card/rows"}

// shownNumbers are the story's statements as the numbers the page already shows: a share or a change as a fraction,
// with its plan measure when a check can read it. An unread story leaves the list empty.
func (s *Server) shownNumbers(ctx context.Context, family string) []analyst.Shown {
	f, _, err := s.loadFamily(ctx, family)
	if err != nil {
		return nil
	}
	_, story, err := s.familyStory(ctx, f)
	if err != nil || story == nil {
		return nil
	}
	out := make([]analyst.Shown, 0, len(story.Statements))
	for i := range story.Statements {
		st := &story.Statements[i]
		v := st.Value
		if st.Unit == "share" || st.Unit == "change" {
			v /= 100
		}
		out = append(out, analyst.Shown{Measure: shownMeasures[st.ID], Grain: analyst.GrainMonth, Value: v, Text: st.Text})
	}
	return out
}

func (s *Server) athenaRows(ctx context.Context, sqlText string) ([][]string, error) {
	d := &s.deps.FreeAsk
	runner := d.Athena
	runner.Poll, runner.Polls = actionPoll, actionPolls
	res, err := runner.Run(ctx, athenarun.Query{SQL: sqlText, Workgroup: d.Workgroup, Catalog: d.Catalog, Database: "ceap"})
	if err != nil {
		return nil, err
	}
	return athenarun.Strings(res.Rows), nil
}

// ProposeActions builds the model-driven proposal of a trip or card family and stores it for a person's Accept.
func (s *Server) ProposeActions(ctx context.Context, b ModelBrief) (Proposals, error) {
	defer s.timeStep(ctx, b.Family, timeline.StepActions)()
	if s.deps.Home.Blobs == nil || s.deps.FreeAsk.Athena.Client == nil {
		return Proposals{Skip: "this stage keeps no blobs or has no Athena"}, nil
	}
	f, _, err := s.loadFamily(ctx, b.Family)
	if err != nil {
		return Proposals{}, err
	}
	p, ok, err := s.storyMember(ctx, f)
	if err != nil || !ok {
		return Proposals{Skip: "no story member"}, err
	}
	var out Proposals
	switch p.Shape {
	case cube.ShapeTrip:
		out.Peak, err = s.proposePeak(ctx, f.ID, p)
		if errors.Is(err, cube.ErrNoPeaks) {
			out.Skip, err = err.Error(), nil
		}
	case cube.ShapeTransaction:
		out.Warning, err = s.proposeWarning(ctx, p)
		if errors.Is(err, cube.ErrNoRiskyMerchant) {
			out.Skip, err = err.Error(), nil
		}
	default:
		out.Skip = "no model-driven action for " + p.Shape + " data"
	}
	if err != nil {
		return Proposals{}, err
	}
	body, err := json.Marshal(out)
	if err != nil {
		return Proposals{}, err
	}
	return out, s.deps.Home.Blobs.PutBlob(ctx, proposalPrefix+f.ID, fmt.Sprintf("VERSION#%06d", p.Version), body, s.deps.Now())
}

func (s *Server) proposePeak(ctx context.Context, family string, p cube.Plan) (*cube.PeakPush, error) {
	f, _, err := s.loadFamily(ctx, family)
	if err != nil {
		return nil, err
	}
	qs, _, reason, err := s.familyAsked(ctx, f)
	if err != nil {
		return nil, err
	}
	if reason != "" || qs.Guidance == nil || len(qs.Guidance.Pairs) == 0 {
		return nil, cube.ErrNoPeaks
	}
	sqlText := cube.PeakSQL(p.Dataset, p.Version)
	rows, err := s.athenaRows(ctx, sqlText)
	if err != nil {
		return nil, err
	}
	points := cube.ReadForecast(rows)
	names := map[string]string{}
	for _, pr := range qs.Guidance.Pairs {
		names[pr.Treated], names[pr.Held] = pr.TreatedName, pr.HeldName
	}
	fee, err := s.peakFee(ctx, family)
	if err != nil {
		return nil, err
	}
	replay := len(points) == 0 || points[0].Origin.Before(s.deps.Now().AddDate(0, 0, -2))
	return cube.ProposePeakPush(cube.PeakInput{Dataset: p.Dataset, Version: p.Version, Points: points, Pairs: qs.Guidance.Pairs, Fee: fee,
		Names: names, Replay: replay, SQL: sqlText})
}

func (s *Server) proposeWarning(ctx context.Context, p cube.Plan) (*cube.RiskyMerchant, error) {
	pick, err := s.PickFinders(ctx, CubePlanEvent{ID: p.Dataset, Version: p.Version})
	if err != nil {
		return nil, err
	}
	if pick.Code == "" || p.Outcome == "" {
		return nil, cube.ErrNoRiskyMerchant
	}
	passed, err := s.athenaRows(ctx, fmt.Sprintf(`SELECT CAST(coalesce(bool_or(judge_passed), false) AS varchar) FROM %q WHERE _dataset_version = %d`,
		"ds_"+p.Dataset+"__find_anomalies", p.Version))
	if err != nil {
		return nil, err
	}
	sqlText := cube.MerchantSQL(p.Dataset, p.Version, pick.Code, p.Outcome)
	rows, err := s.athenaRows(ctx, sqlText)
	if err != nil {
		return nil, err
	}
	m, overall, err := cube.PickRiskyMerchant(cube.ReadMerchants(rows), len(passed) > 0 && len(passed[0]) > 0 && passed[0][0] == "true")
	if err != nil {
		return nil, err
	}
	return cube.ProposeRiskyMerchant(p.Dataset, p.Version, m, overall, s.cardsAt(ctx, p, pick.Entity, pick.Code, m.MCC), true, sqlText)
}

// cardsAt counts the cards seen at one merchant code in the last warningLookback days of the version; 0 when the
// count cannot run.
func (s *Server) cardsAt(ctx context.Context, p cube.Plan, card, code, mcc string) int64 {
	if card == "" || p.Time == "" || p.TimeKind != cube.TimeCalendar {
		return 0
	}
	t, table := fmt.Sprintf("CAST(%q AS timestamp)", p.Time), "ds_"+p.Dataset
	n, err := s.athenaRows(ctx, fmt.Sprintf(`SELECT count(DISTINCT %q) FROM %q WHERE _dataset_version = %d AND CAST(%q AS varchar) = '%s' `+
		`AND %s >= (SELECT max(%s) - INTERVAL '%d' DAY FROM %q WHERE _dataset_version = %d)`,
		card, table, p.Version, code, strings.ReplaceAll(mcc, "'", "''"), t, t, warningLookback, table, p.Version))
	var cards int64
	if err != nil || len(n) == 0 || len(n[0]) == 0 {
		slog.WarnContext(ctx, "count the cards at the merchant code", "dataset", p.Dataset, "error", err)
		return 0
	}
	_, _ = fmt.Sscan(n[0][0], &cards)
	return cards
}
