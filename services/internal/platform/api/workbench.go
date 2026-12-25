package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/quannh0308/ceap/services/internal/act/program"
	"github.com/quannh0308/ceap/services/internal/models/brain"
	"github.com/quannh0308/ceap/services/internal/models/modelrecipe/plain"
	"github.com/quannh0308/ceap/services/internal/models/registry"
	"github.com/quannh0308/ceap/services/internal/platform/access"
	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
	"github.com/quannh0308/ceap/services/internal/prove/audit"
	"github.com/quannh0308/ceap/services/internal/prove/memo"
	"github.com/quannh0308/ceap/services/internal/prove/pin"
	"github.com/quannh0308/ceap/services/internal/prove/portfolio"
	"github.com/quannh0308/ceap/services/internal/understand/home"
)

func (s *Server) trail() audit.Trail {
	return audit.Trail{Store: s.deps.Trail, Account: s.cfg.Stage, Now: s.deps.Now}
}

// record writes one audit entry for the person behind the request; a stage without a trail writes none.
func (s *Server) record(ctx context.Context, e audit.Entry) error {
	if s.deps.Trail == nil {
		return nil
	}
	if e.Actor == "" {
		e.Actor, e.ActorKind = s.deps.Person(ctx), audit.ActorPerson
	}
	if e.Actor == "" {
		e.Actor, e.ActorKind = s.deps.Actor(ctx), audit.ActorAgent
	}
	if e.Unit == "" {
		e.Unit = s.objectUnit(ctx, e.Object.Kind, e.Object.ID, e.Object.Program)
	}
	_, err := s.trail().Record(ctx, e)
	return err
}

func (s *Server) ListModels(ctx context.Context, req gen.ListModelsRequestObject) (gen.ListModelsResponseObject, error) {
	reach, err := readReach(ctx, req.Params.Unit)
	if err != nil {
		return nil, err
	}
	t := newStageTimer()
	shown, folded, live, err := s.modelListRows(ctx, reach, t)
	if err != nil {
		return nil, err
	}
	internal, _ := ctx.Value(internalModels{}).(bool)
	if internal {
		folded = nil
	}
	skip, _ := ctx.Value(skipViewChecks{}).(bool)
	out := gen.ModelList{Items: nameApart(s.convertModelRows(ctx, shown))}
	if !skip {
		out.Items = s.sourceModelRows(ctx, out.Items)
		t.mark("convert and sources")
	}
	foldedItems := s.foldedRows(ctx, folded, live)
	if req.Params.Unit == nil {
		s.checkModelsSurface(ctx, live, append(slices.Clone(out.Items), foldedItems...))
		if !skip && !internal {
			s.checkModelViews(ctx, out.Items)
			t.mark("model views")
		}
	}
	t.log(ctx, "the Models list")
	if req.Params.GroupBy != nil {
		groups, err := s.groupModels(ctx, out.Items)
		if err != nil {
			return nil, err
		}
		out.Groups = &groups
	}
	out.Items = append(out.Items, foldedItems...)
	if req.Params.Unit == nil && !skip && !internal {
		s.keepListed(ctx, out.Items)
	}
	return gen.ListModels200JSONResponse(out), nil
}

// foldedRows are the Models rows a list folds away, each with why.
func (s *Server) foldedRows(ctx context.Context, folded []portfolio.Row, live map[string][]liveRecipe) []gen.ModelRow {
	out := s.convertModelRows(ctx, folded)
	for i := range out {
		out[i].Folded, out[i].FoldReason = ptrOf(true), optional(foldReason(&folded[i], live))
	}
	return out
}

// modelListRows are every row the Models list holds, shown and folded, and the live recipe pointers behind them.
func (s *Server) modelListRows(ctx context.Context, reach access.Reach, t *stageTimer) (shown, folded []portfolio.Row, live map[string][]liveRecipe, err error) {
	rows, programRows, err := s.readPortfolioRows(ctx, reach)
	if err != nil {
		return nil, nil, nil, err
	}
	t.mark("portfolio")
	datasetRows, err := s.listDatasetModelRows(ctx, reach, listedFamilies(rows))
	if err != nil {
		return nil, nil, nil, err
	}
	t.mark("datasets")
	rows = append(rows, programRows...)
	rows = append(rows, datasetRows...)
	live = s.liveRecipes(ctx, reach, rows)
	t.mark("live recipes")
	shown, folded = splitFolded(append(rows, s.recipeModelRows(ctx, live, rows)...), live)
	t.mark("recipe rows")
	return shown, folded, live, nil
}

// internalModels marks a list read inside CEAP, such as a badge count, which leaves out folded models and page checks.
type internalModels struct{}

func (s *Server) convertModelRows(ctx context.Context, rows []portfolio.Row) []gen.ModelRow {
	return inOrder(len(rows), func(i int) gen.ModelRow {
		row := convertModelRow(&rows[i])
		if !strings.HasPrefix(rows[i].Ref, "recipe:") {
			row.Health = s.healthLine(ctx, rows[i].Ref, row.Health)
		}
		row.Unit = optional(s.modelUnit(ctx, rows[i].Family, rows[i].Program, rows[i].Ref))
		return row
	})
}

// splitFolded sorts the rows a list shows and folds away test work and the models of hidden or test recipes, which a
// list shows apart.
func splitFolded(rows []portfolio.Row, live map[string][]liveRecipe) (shown, folded []portfolio.Row) {
	for i := range rows {
		if isTestRecipe(rows[i].Program, rows[i].Name) || foldReason(&rows[i], live) != "" {
			folded = append(folded, rows[i])
			continue
		}
		shown = append(shown, rows[i])
	}
	portfolio.Sort(shown)
	portfolio.Sort(folded)
	return shown, folded
}

// foldReason says why a row is folded away, "" for a row the list shows.
func foldReason(r *portfolio.Row, live map[string][]liveRecipe) string {
	for i := range live[r.Family] {
		if lr := &live[r.Family][i]; lr.Ref == r.Ref && lr.Fold != "" {
			return lr.Fold
		}
	}
	if isTestRecipe(r.Program, r.Name) {
		return "it is test work"
	}
	return ""
}

// readPortfolioRows reads the learned and the program rows side by side.
func (s *Server) readPortfolioRows(ctx context.Context, reach access.Reach) (learned, programs []portfolio.Row, err error) {
	var learnedErr, programErr error
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		learned, learnedErr = s.listLearnedRows(ctx, reach)
	}()
	go func() {
		defer wg.Done()
		programs, programErr = s.listProgramRows(ctx, reach)
	}()
	wg.Wait()
	return learned, programs, errors.Join(learnedErr, programErr)
}

func listedFamilies(rows []portfolio.Row) map[string]bool {
	listed := map[string]bool{}
	for i := range rows {
		listed[rows[i].Family] = true
	}
	return listed
}

func (s *Server) listLearnedRows(ctx context.Context, reach access.Reach) ([]portfolio.Row, error) {
	if s.deps.Home.Blobs == nil {
		return nil, nil
	}
	families, err := s.readFamilies(ctx, reach, "list_models")
	if err != nil {
		return nil, err
	}
	type part struct {
		rows []portfolio.Row
		err  error
	}
	parts := inOrder(len(families), func(i int) part {
		rows, err := s.familyLearnedRows(ctx, families[i])
		return part{rows, err}
	})
	out := []portfolio.Row{}
	for _, p := range parts {
		if p.err != nil {
			return nil, p.err
		}
		out = append(out, p.rows...)
	}
	return out, nil
}

// familyLearnedRows are one family's learned models as portfolio rows; a family whose facts cannot be read adds none.
func (s *Server) familyLearnedRows(ctx context.Context, id string) ([]portfolio.Row, error) {
	x, actions, err := s.suggestActions(ctx, id)
	if err != nil {
		return nil, nil
	}
	st, _, err := brain.ReadState(ctx, s.deps.Home.Blobs, id)
	if err != nil {
		return nil, err
	}
	w := s.pinWriter(x.Family)
	var out []portfolio.Row
	for i := range st.Models {
		if st.Models[i].State == "no_labels" {
			continue
		}
		r, err := s.learnedRow(ctx, w, x.Family, &st.Models[i], actions)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, nil
}

func (s *Server) listProgramRows(ctx context.Context, reach access.Reach) ([]portfolio.Row, error) {
	if s.deps.Catalog == nil || s.deps.Models.Registry == nil {
		return nil, nil
	}
	programs, err := s.deps.Catalog.ListPrograms(ctx, reach)
	if err != nil {
		return nil, fmt.Errorf("list program models: %w", err)
	}
	models := s.programModels(ctx, programs)
	picked := firstOfEach(models)
	views := inOrder(len(picked), func(j int) *portfolio.Row {
		view, err := registry.DescribeModel(ctx, s.deps.Models.Registry, models[picked[j]])
		if err != nil {
			return nil
		}
		r := portfolio.Program(programs[picked[j]].ID, view)
		return &r
	})
	out := []portfolio.Row{}
	for _, r := range views {
		if r != nil {
			out = append(out, *r)
		}
	}
	return out, nil
}

// programModels is the rank model each program names, read side by side; "" for a program that names none.
func (s *Server) programModels(ctx context.Context, programs []program.Version) []string {
	return inOrder(len(programs), func(i int) string {
		v, err := s.deps.Programs.GetLatestProgram(ctx, programs[i].ID)
		if err != nil {
			return ""
		}
		b, problems := program.ParseBundle([]byte(v.SpecYAML), []byte(v.GapsSQL))
		if len(problems) > 0 || b.Spec.Rank == nil {
			return ""
		}
		return b.Spec.Rank.Model
	})
}

// firstOfEach is the index of the first program naming each model.
func firstOfEach(models []string) []int {
	seen := map[string]bool{}
	var picked []int
	for i, m := range models {
		if m != "" && !seen[m] {
			seen[m] = true
			picked = append(picked, i)
		}
	}
	return picked
}

func convertModelRow(r *portfolio.Row) gen.ModelRow {
	drives := make([]gen.ModelDrive, 0, len(r.Drives))
	for _, d := range r.Drives {
		drives = append(drives, gen.ModelDrive{Id: d.ID, Title: d.Title, State: d.State, Blocked: optional(d.Blocked)})
	}
	out := gen.ModelRow{Ref: r.Ref, Name: r.Name, Path: r.Path, Family: optional(r.Family), Program: optional(r.Program), Outcome: plain.Text(cmpText(r.Outcome == "", r.Name, r.Outcome)),
		Verdict: plain.Text(r.Verdict), Decider: r.Decider, Drives: &drives, Link: r.Link,
		AtStake: gen.AtStake{Value: r.AtStake.Value, Unit: r.AtStake.Unit, Pin: optional(r.AtStake.Pin), Text: r.AtStake.Text},
		Trust:   gen.ModelTrustLine{Trusted: r.Trust.Trusted, Flags: append([]string{}, r.Trust.Flags...)},
		Health:  gen.ModelHealthLine{State: r.Health.State, Reason: plain.Text(r.Health.Reason)}}
	if r.Version > 0 {
		out.Version = &r.Version
	}
	return out
}

func convertMemo(m memo.Memo, versions int) gen.Memo {
	out := gen.Memo{Id: m.ID, Version: m.Version, Versions: versions, Title: m.Title, State: m.State, FrozenAt: m.FrozenAt, Words: m.Words,
		Source: gen.MemoSource{Kind: m.Source.Kind, Family: m.Source.Family, Id: m.Source.ID}, Summary: optional(m.Summary), Decision: optional(m.Decision),
		Parts: make([]gen.MemoPart, 0, len(m.Parts)), Numbers: make([]gen.MemoNumber, 0, len(m.Numbers)), Changed: make([]gen.MemoChange, 0, len(m.Changed))}
	for _, p := range m.Parts {
		items, charts := append([]string{}, p.Items...), convertCharts(p.Charts)
		out.Parts = append(out.Parts, gen.MemoPart{Key: p.Key, Title: p.Title, Text: p.Text, Items: &items, Charts: &charts})
	}
	for _, n := range m.Numbers {
		out.Numbers = append(out.Numbers, gen.MemoNumber{Pin: n.Pin, Label: n.Label, Value: n.Value, Unit: n.Unit, Text: n.Text})
	}
	for _, c := range m.Changed {
		out.Changed = append(out.Changed, gen.MemoChange{Label: c.Label, Before: c.Before, After: c.After})
	}
	if iv := m.Interval; iv != nil {
		out.Interval = &gen.MemoInterval{Kind: iv.Kind, Mid: iv.Mid, Low: iv.Low, High: iv.High, Pin: iv.Pin, LikelyTooHigh: optional(iv.LikelyTooHigh), Text: iv.Text}
	}
	out.Period, out.OutcomePin, out.Decided = optional(m.Period), optional(m.Outcome), convertDecided(m.Decided)
	return out
}

func convertCharts(charts []memo.Chart) []gen.MemoChart {
	out := make([]gen.MemoChart, 0, len(charts))
	for _, c := range charts {
		out = append(out, *convertChart(&c))
	}
	return out
}

func convertChart(c *memo.Chart) *gen.MemoChart {
	if c == nil {
		return nil
	}
	raw, _ := json.Marshal(c)
	return decodeAs[gen.MemoChart](raw)
}

func (s *Server) ListAudit(ctx context.Context, req gen.ListAuditRequestObject) (gen.ListAuditResponseObject, error) {
	if s.deps.Trail == nil {
		return gen.ListAudit200JSONResponse(gen.AuditList{Items: []gen.AuditEntry{}}), nil
	}
	limit := 0
	if req.Params.Limit != nil {
		limit = *req.Params.Limit
	}
	entries, next, err := s.readAudit(ctx, req.Params.Unit, derefText(req.Params.Before), limit)
	if err != nil {
		return nil, err
	}
	out := gen.AuditList{Items: make([]gen.AuditEntry, 0, len(entries)), Next: optional(next)}
	cache := map[string]audit.Outcome{}
	for i := range entries {
		e := &entries[i]
		after := audit.DescribeAfter(*e, s.outcomeOfEntry(ctx, e, cache), s.deps.Now())
		item := convertEntry(e, after)
		item.ActorName = optional(s.personName(ctx, e))
		item.Text = optional(s.wordEntry(ctx, e, describeEntry(e)))
		path := s.unitPath(ctx, e.Unit)
		item.UnitPath = &path
		out.Items = append(out.Items, item)
	}
	return gen.ListAudit200JSONResponse(out), nil
}

// readAudit reads the whole trail for a person who reaches the whole organization, else the index items of the
// units in reach or of the subtree asked for.
func (s *Server) readAudit(ctx context.Context, unit *string, before string, limit int) ([]audit.Entry, string, error) {
	reach, err := readReach(ctx, unit)
	if err != nil {
		return nil, "", err
	}
	units, all, err := reach.Units(ctx)
	if err != nil {
		return nil, "", err
	}
	if all {
		return s.trail().List(ctx, before, limit)
	}
	return s.trail().ListUnits(ctx, units, before, limit)
}

func convertEntry(e *audit.Entry, after audit.After) gen.AuditEntry {
	pins := append([]string{}, e.Pins...)
	afterPins := append([]string{}, after.Pins...)
	return gen.AuditEntry{Id: e.ID, At: e.At, Unit: e.Unit, Actor: e.Actor, ActorKind: optional(e.ActorKind), Verb: e.Verb, Text: optional(describeEntry(e)),
		Object: gen.AuditObject{Kind: e.Object.Kind, Id: e.Object.ID, Label: e.Object.Label, To: optional(e.Object.To)},
		Pins:   pins, Before: optional(e.Before), After: optional(e.After), Note: optional(e.Note), Legacy: e.Legacy,
		HappenedAfter: &gen.HappenedAfter{Kind: after.Kind, Text: after.Text, Pins: &afterPins}}
}

// outcomeOfEntry reads, at view time, what followed an action start or a proposal accept: its program's readout.
func (s *Server) outcomeOfEntry(ctx context.Context, e *audit.Entry, cache map[string]audit.Outcome) audit.Outcome {
	programID := e.Object.Program
	if programID == "" {
		return audit.Outcome{}
	}
	if o, ok := cache[programID]; ok {
		return o
	}
	o := s.readProgramOutcome(ctx, programID)
	cache[programID] = o
	return o
}

// readProgramOutcome reads a program's readout once an hour; the audit page reads it for many entries.
func (s *Server) readProgramOutcome(ctx context.Context, programID string) audit.Outcome {
	key := "AUDITAFTER2#" + programID
	if s.deps.Home.Blobs != nil {
		if body, ok, err := s.deps.Home.Blobs.GetBlob(ctx, key, indexSK); err == nil && ok {
			var c cachedOutcome
			if json.Unmarshal(body, &c) == nil && s.deps.Now().Sub(c.At) < time.Hour {
				return c.Outcome
			}
		}
	}
	o := s.measureProgramOutcome(ctx, programID)
	if s.deps.Home.Blobs != nil {
		if body, err := json.Marshal(cachedOutcome{At: s.deps.Now(), Outcome: o}); err == nil {
			_ = s.deps.Home.Blobs.PutBlob(ctx, key, indexSK, body, s.deps.Now())
		}
	}
	return o
}

type cachedOutcome struct {
	At      time.Time     `json:"at"`
	Outcome audit.Outcome `json:"outcome"`
}

func (s *Server) measureProgramOutcome(ctx context.Context, programID string) audit.Outcome {
	got, err := s.GetProgramReadout(ctx, gen.GetProgramReadoutRequestObject{Id: programID})
	r, ok := got.(gen.GetProgramReadout200JSONResponse)
	if err != nil || !ok {
		return audit.Outcome{}
	}
	pins := []string{}
	if r.Pins != nil {
		for _, id := range *r.Pins {
			pins = append(pins, id)
		}
		slices.Sort(pins)
	}
	if r.Status == "ok" && r.Uplift != nil && len(r.Uplift.Ci95) == 2 && r.Arms.Holdout.Outcomes > 0 {
		return audit.Outcome{Holdout: &audit.Uplift{Abs: r.Uplift.Abs, Low: r.Uplift.Ci95[0], High: r.Uplift.Ci95[1], From: r.Window.From, To: r.Window.To, Simulated: r.Replayed}, Pins: pins}
	}
	if r.Arms.Treated.Outcomes > 0 {
		return audit.Outcome{Outcomes: fmt.Sprintf("%d of %d treated records had the outcome, %s to %s", r.Arms.Treated.Successes, r.Arms.Treated.Outcomes, r.Window.From, r.Window.To), Pins: pins}
	}
	return audit.Outcome{}
}

// learnedRow is the Models row of one learned model, naming the champion from the champion pointer.
func (s *Server) learnedRow(ctx context.Context, w *pin.Writer, f home.Family, m *brain.Model, actions []home.Action) (portfolio.Row, error) {
	r, err := portfolio.Learned(ctx, w, f.ID, familyReads(f), m, actions)
	if err != nil {
		return portfolio.Row{}, err
	}
	r.Outcome = s.outcomeOf(ctx, f, m.Name).Label
	r.Version, err = s.championVersion(ctx, r.Ref, m)
	return r, err
}
