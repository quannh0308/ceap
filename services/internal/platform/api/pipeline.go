package api

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/models/brain"
	"github.com/quannh0308/ceap/services/internal/models/health"
	"github.com/quannh0308/ceap/services/internal/models/pipeline"
	"github.com/quannh0308/ceap/services/internal/models/remedy"
	"github.com/quannh0308/ceap/services/internal/platform/access"
	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
	"github.com/quannh0308/ceap/services/internal/prove/pin"
	"github.com/quannh0308/ceap/services/internal/understand/home"
)

const maxHits = 20

var ErrPinsOff = errors.New("pins are not set up on this stage")

func (s *Server) pinWriter(f home.Family) *pin.Writer {
	w := &pin.Writer{Store: s.deps.Pins, Objects: s.deps.PinObjects, Now: s.deps.Now, Personal: personalColumns(f)}
	if r, ok := s.deps.Readouts.Queries.(pin.Runner); ok {
		w.Runner = r
	}
	return w
}

func personalColumns(f home.Family) []string {
	var out []string
	for _, m := range f.Members {
		for i := range m.Columns {
			if name, ok := strings.CutSuffix(m.Columns[i].Name, dataset.HashSuffix); ok {
				out = append(out, name)
			}
		}
		if m.Notes != nil {
			out = append(out, m.Notes.PII...)
		}
	}
	return out
}

func (s *Server) GetPipeline(ctx context.Context, req gen.GetPipelineRequestObject) (gen.GetPipelineResponseObject, error) {
	if s.deps.Pins == nil {
		return nil, ErrPinsOff
	}
	in, err := s.readPipelineInput(ctx, req.Id)
	if err != nil {
		return nil, err
	}
	w := s.pinWriter(in.Facts.Family)
	if in.RowPins, err = s.pinRows(ctx, w, in.Facts.Family); err != nil {
		return nil, err
	}
	p, err := pipeline.Read(ctx, w, &in)
	if err != nil {
		return nil, err
	}
	runs := s.pipelineRuns(ctx, req.Id)
	out := gen.Pipeline{Id: p.Family, Name: p.Name, Span: p.Span, ColdStart: convertCards(p.ColdStart, runs), Production: convertCards(p.Production, runs)}
	if l, ok := pipeline.TraceChampion(p.Family, in.Brain, in.Actions); ok {
		converted := convertLineage(l)
		out.Lineage = &converted
	}
	all := []gen.Lineage{}
	for _, l := range pipeline.TraceChampions(p.Family, in.Brain, in.Actions) {
		all = append(all, convertLineage(l))
	}
	out.Lineages = &all
	return gen.GetPipeline200JSONResponse(out), nil
}

func (s *Server) readPipelineInput(ctx context.Context, id string) (pipeline.Input, error) {
	x, actions, err := s.suggestActions(ctx, id)
	if err != nil {
		return pipeline.Input{}, err
	}
	in := pipeline.Input{Facts: x, Actions: actions, Now: s.deps.Now()}
	if in.Tally, err = s.familyTally(ctx, x.Family, actions); err != nil {
		return pipeline.Input{}, err
	}
	if in.Brain, in.Learned, err = s.readBrainState(ctx, x.Family.ID); err != nil {
		return pipeline.Input{}, err
	}
	models, err := s.learnedModels(ctx, x.Family)
	if err != nil {
		return pipeline.Input{}, err
	}
	in.Brain, in.Learned = mergeModels(in.Brain, in.Learned, models)
	st, err := s.readBriefStore(ctx, x.Family.ID)
	if err != nil {
		return pipeline.Input{}, err
	}
	in.Mode, in.Goals, in.Runs = st.Mode(), len(st.Read.Goals), runsOf(x, in.Brain)
	in.Health = s.newestHealth(ctx, x.Family.ID, in.Brain)
	in.Waiting = s.waitingRungs(ctx, in.Health)
	findings, err := s.listFamilyFindings(ctx, x.Family)
	for _, all := range findings {
		in.Findings += len(all)
	}
	return in, err
}

func (s *Server) readBrainState(ctx context.Context, id string) (brain.State, bool, error) {
	if s.deps.Home.Blobs == nil {
		return brain.State{}, false, nil
	}
	st, ok, err := brain.ReadState(ctx, s.deps.Home.Blobs, id)
	return st, ok && (st.LearnedAt != "" || st.Error != "" || st.Status == brain.StateLearning), err
}

func convertCards(cards []pipeline.Card, runs map[string]pipeline.FlowTimes) []gen.StepCard {
	out := make([]gen.StepCard, 0, len(cards))
	for i := range cards {
		c := &cards[i]
		counts := make([]gen.PinnedCount, 0, len(c.Counts))
		for _, n := range c.Counts {
			counts = append(counts, gen.PinnedCount{Label: n.Label, Value: n.Value, Unit: n.Unit, Pin: n.Pin})
		}
		out = append(out, gen.StepCard{Loop: c.Loop, Number: c.Number, Name: c.Name, Does: c.Does, State: c.State, Text: c.Text,
			Next: optional(c.Next), Link: &c.Link, Counts: counts, Runs: convertStepRuns(pipeline.RunsOfStep(c.Step, runs))})
	}
	return out
}

func convertLineage(l pipeline.Lineage) gen.Lineage {
	out := gen.Lineage{Model: l.Model, Nodes: make([]gen.LineageNode, 0, len(l.Nodes))}
	for _, n := range l.Nodes {
		out.Nodes = append(out.Nodes, gen.LineageNode{Kind: n.Kind, Id: n.ID, Label: n.Label, Note: optional(n.Note), Link: n.Link})
	}
	return out
}

func (s *Server) GetLineage(ctx context.Context, req gen.GetLineageRequestObject) (gen.GetLineageResponseObject, error) {
	_, family, ok := strings.Cut(req.Params.Model, "@")
	if !ok {
		return nil, &dataset.FieldError{Field: "model", Reason: "must be name@family"}
	}
	inReach, err := access.ReachOf(ctx).Keeps(ctx, "get_lineage", access.Object{Kind: "dataset", ID: family}, "read")
	if err != nil {
		return nil, err
	}
	if !inReach {
		return nil, fmt.Errorf("family %s: %w", family, dataset.ErrNotFound)
	}
	x, actions, err := s.suggestActions(ctx, family)
	if err != nil {
		return nil, err
	}
	st, _, err := s.readBrainState(ctx, x.Family.ID)
	if err != nil {
		return nil, err
	}
	m, ok := pipeline.FindModel(st, req.Params.Model)
	if !ok {
		return nil, fmt.Errorf("model %s: %w", req.Params.Model, dataset.ErrNotFound)
	}
	return s.keepLineage(ctx, convertLineage(pipeline.TraceModel(x.Family.ID, m, actions)))
}

// keepLineage drops the source tables outside the caller's reach and counts them.
func (s *Server) keepLineage(ctx context.Context, l gen.Lineage) (gen.GetLineageResponseObject, error) {
	reach := access.ReachOf(ctx)
	kept := l.Nodes[:0:0]
	for _, n := range l.Nodes {
		ok, err := keepsNode(ctx, reach, n)
		if err != nil {
			return nil, err
		}
		if ok {
			kept = append(kept, n)
		}
	}
	if other := len(l.Nodes) - len(kept); other > 0 {
		l.OtherUnitSources = &other
	}
	l.Nodes = kept
	return gen.GetLineage200JSONResponse(l), nil
}

func keepsNode(ctx context.Context, reach access.Reach, n gen.LineageNode) (bool, error) {
	if n.Kind != pipeline.NodeSource {
		return true, nil
	}
	id, _, _ := strings.Cut(n.Id, "@")
	return reach.Keeps(ctx, "get_lineage", access.Object{Kind: "dataset", ID: id}, "read")
}

func (s *Server) ListCapabilities(_ context.Context, _ gen.ListCapabilitiesRequestObject) (gen.ListCapabilitiesResponseObject, error) {
	out := gen.Capabilities{Items: make([]gen.Capability, 0, len(pipeline.Steps))}
	for _, st := range pipeline.Steps {
		out.Items = append(out.Items, gen.Capability{Loop: st.Loop, Number: st.Number, Name: st.Name, Does: st.Does, Capability: st.Capability,
			Planned: optional(st.Planned), Milestone: optional(st.Milestone)})
	}
	return gen.ListCapabilities200JSONResponse(out), nil
}

func (s *Server) Search(ctx context.Context, req gen.SearchRequestObject) (gen.SearchResponseObject, error) {
	q := strings.ToLower(strings.TrimSpace(req.Params.Q))
	hits := []gen.SearchHit{}
	reach := access.ReachOf(ctx)
	datasets, err := s.deps.Catalog.ListDatasets(ctx, reach)
	if err != nil {
		return nil, fmt.Errorf("search: %w", err)
	}
	for i := range datasets {
		hits = append(hits, gen.SearchHit{Kind: "dataset", Id: datasets[i].ID, Label: datasets[i].ID, To: "/data/" + datasets[i].ID})
	}
	programs, err := s.deps.Catalog.ListPrograms(ctx, reach)
	if err != nil {
		return nil, fmt.Errorf("search: %w", err)
	}
	for i := range programs {
		hits = append(hits, gen.SearchHit{Kind: "program", Id: programs[i].ID, Label: programs[i].ID, Note: optional("on " + programs[i].DatasetID), To: "/programs/" + programs[i].ID})
	}
	models, err := s.listBrainModels(ctx, reach)
	if err != nil {
		return nil, err
	}
	hits = append(hits, models...)
	words, err := s.searchFamilies(ctx, reach, datasets, &hits)
	if err != nil {
		return nil, err
	}
	hits = slices.DeleteFunc(hits, func(h gen.SearchHit) bool {
		return !strings.Contains(strings.ToLower(h.Label+" "+h.Id+" "+words[h.Id]), q)
	})
	return gen.Search200JSONResponse(gen.SearchHits{Items: hits[:min(maxHits, len(hits))]}), nil
}

// searchFamilies are the words a dataset is found by beyond its id, its family's name and what one row is, such as
// taxi ride; it adds each family's accepted models the brain state does not list, such as a taxi tip model.
func (s *Server) searchFamilies(ctx context.Context, reach access.Reach, datasets []dataset.Dataset, hits *[]gen.SearchHit) (map[string]string, error) {
	words := map[string]string{}
	if s.deps.Home.Blobs == nil {
		return words, nil
	}
	places, err := s.placeTables(ctx, reach, datasets)
	if err != nil {
		return nil, err
	}
	mains := familyMains(datasets, places, nil)
	families := make([]home.Family, len(mains))
	names := make([][]string, len(mains))
	limit := make(chan struct{}, datasetModelReaders)
	var wg sync.WaitGroup
	for i, id := range mains {
		wg.Add(1)
		limit <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-limit }()
			if f, _, err := s.loadFamily(ctx, id); err == nil {
				families[i] = f
			}
			names[i], _ = brain.ListOutcomes(ctx, s.deps.Home.Blobs, id)
		}()
	}
	wg.Wait()
	for i := range families {
		f := &families[i]
		outcomes := labelWords(f) + packRoleWords(f)
		for _, m := range f.Members {
			words[m.Dataset] = strings.ToLower(f.Name + " " + f.Noun(m.Dataset) + outcomes)
		}
		for _, name := range names[i] {
			id := name + "@" + mains[i]
			if !slices.ContainsFunc(*hits, func(h gen.SearchHit) bool { return h.Id == id }) {
				*hits = append(*hits, gen.SearchHit{Kind: "model", Id: id, Label: name, Note: optional("on " + mains[i]), To: "/data/" + mains[i] + "/brain"})
			}
		}
	}
	return words, nil
}

// labelWords are the family's outcome columns in words, such as churned, which search finds the family by.
func labelWords(f *home.Family) string {
	out := ""
	for i := range f.Labels {
		out += " " + strings.ReplaceAll(f.Labels[i].Column, "_", " ")
	}
	return out
}

// packRoleWords are what the family's pack-tagged columns hold, in the pack's own words, such as a cash withdrawal
// for a bank transaction type, so search finds the family by what its data holds.
func packRoleWords(f *home.Family) string {
	all, err := loadPacks()
	if err != nil {
		return ""
	}
	seen := map[string]bool{}
	out := ""
	for i := range f.Tags {
		t := &f.Tags[i]
		key := t.Pack + "/" + t.PackRole
		p, ok := all[t.Pack]
		if t.PackRole == "" || seen[key] || !ok {
			continue
		}
		seen[key] = true
		if r, ok := p.Role(t.PackRole); ok {
			out += " " + strings.ToLower(r.Describe)
		}
	}
	return out
}

func (s *Server) listBrainModels(ctx context.Context, reach access.Reach) ([]gen.SearchHit, error) {
	if s.deps.Home.Blobs == nil {
		return nil, nil
	}
	families, err := s.readFamilies(ctx, reach, "search")
	if err != nil {
		return nil, err
	}
	var out []gen.SearchHit
	for _, f := range families {
		st, _, err := brain.ReadState(ctx, s.deps.Home.Blobs, f)
		if err != nil {
			return nil, err
		}
		for i := range st.Models {
			m := &st.Models[i]
			out = append(out, gen.SearchHit{Kind: "model", Id: m.Name + "@" + f, Label: m.Name, Note: optional(strings.ReplaceAll(m.State, "_", " ") + " on " + f), To: "/data/" + f + "/brain"})
		}
	}
	return out, nil
}

// waitingRungs names the models whose picked rung waits for a person, with that rung; a model with no champion learns again on its own.
func (s *Server) waitingRungs(ctx context.Context, records map[string]*health.Record) map[string]int {
	out := map[string]int{}
	for ref, r := range records {
		if r == nil {
			continue
		}
		f, m, err := s.remedyFacts(ctx, ref)
		if err != nil {
			slog.WarnContext(ctx, "remedy read failed", "ref", ref, "error", err)
			continue
		}
		d := remedy.Decide(remedy.InputOf(f, false))
		noChampionRelearn := d.Rung == remedy.Retrain && f.Path == remedy.PathBrain && championOf(f, m) == 0
		if d.Rung != remedy.None && d.Action != remedy.ActRun && !noChampionRelearn {
			out[ref] = d.Rung
		}
	}
	return out
}
