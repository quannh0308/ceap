package api

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/models/brain"
	"github.com/quannh0308/ceap/services/internal/models/pipeline"
	"github.com/quannh0308/ceap/services/internal/platform/access"
	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
	"github.com/quannh0308/ceap/services/internal/understand/cube"
	"github.com/quannh0308/ceap/services/internal/understand/home"
)

// GetUnderstood draws what CEAP understood about a family from records it already keeps.
func (s *Server) GetUnderstood(ctx context.Context, req gen.GetUnderstoodRequestObject) (gen.GetUnderstoodResponseObject, error) {
	engineer, err := canAdminister(ctx, req.Id)
	if err != nil {
		return nil, err
	}
	u, err := s.readUnderstanding(ctx, req.Id)
	if err != nil {
		return nil, err
	}
	pic := pipeline.DrawUnderstanding(&u, access.JoinedDataset)
	return gen.GetUnderstood200JSONResponse(convertPicture(u.Family, pic, engineer)), nil
}

// readUnderstanding is the one reader of what CEAP understood. It reads the stored story and questions blobs by their
// keys and never starts the question engine, tells a story or runs a query.
func (s *Server) readUnderstanding(ctx context.Context, id string) (pipeline.Understanding, error) {
	x, actions, err := s.suggestActions(ctx, id)
	if err != nil {
		return pipeline.Understanding{}, err
	}
	u := pipeline.Understanding{Family: x.Family, Accepted: x.Accepted, Hidden: map[string]bool{}, Now: s.deps.Now().UTC(), Loaded: map[string]time.Time{}}
	s.readLoadTimes(ctx, &u)
	for i := range actions {
		if actions[i].State == home.StateSuggested {
			u.Proposals++
		}
	}
	for i := range x.Issues {
		if x.Issues[i].Severity == home.SeverityHigh {
			u.Blocking++
		}
	}
	if err := s.readReachOfMembers(ctx, &u); err != nil {
		return u, err
	}
	if s.deps.Home.Blobs == nil {
		return u, nil
	}
	if err := s.readStoredCube(ctx, &u); err != nil {
		return u, err
	}
	if u.Sources, err = s.readSources(ctx, x.Family.ID); err != nil {
		return u, err
	}
	st, _, err := brain.ReadState(ctx, s.deps.Home.Blobs, x.Family.ID)
	if err != nil {
		return u, err
	}
	u.Models = st.Models
	err = s.readOutcomeModels(ctx, &u)
	return u, err
}

// readOutcomeModels adds each learned outcome model, with the AUC its judge kept, that the brain state does not list.
func (s *Server) readOutcomeModels(ctx context.Context, u *pipeline.Understanding) error {
	names, err := brain.ListOutcomes(ctx, s.deps.Home.Blobs, u.Family.ID)
	if err != nil {
		return err
	}
	for _, name := range names {
		if slices.ContainsFunc(u.Models, func(m brain.Model) bool { return m.Name == name }) {
			continue
		}
		o, ok, err := brain.ReadOutcome(ctx, s.deps.Home.Blobs, u.Family.ID, name)
		if err != nil {
			return err
		}
		if ok && o.Latest != nil && o.Latest.Judge != nil {
			u.Models = append(u.Models, outcomeModel(name, o.Latest.Judge))
		}
	}
	return nil
}

func outcomeModel(name string, judge map[string]any) brain.Model {
	m := brain.Model{Name: name}
	if auc, ok := judge["auc"].(float64); ok {
		m.AUC = &auc
		if rule, ok := judge["ruleAuc"].(float64); ok && rule >= auc {
			m.Decider = "rule"
		}
	}
	return m
}

// readReachOfMembers hides each member of the family that the caller cannot read.
func (s *Server) readReachOfMembers(ctx context.Context, u *pipeline.Understanding) error {
	reach := access.ReachOf(ctx)
	for _, m := range u.Family.Members {
		ok, err := reach.Keeps(ctx, "get_understood", access.Object{Kind: "dataset", ID: m.Dataset}, "read")
		if err != nil {
			return err
		}
		u.Hidden[m.Dataset] = !ok
	}
	return nil
}

// readStoredCube reads the cube plan, its built state, and the stored story and questions of the story member.
func (s *Server) readStoredCube(ctx context.Context, u *pipeline.Understanding) error {
	p, ok, err := s.storyMember(ctx, u.Family)
	if err != nil || !ok {
		return err
	}
	u.Plan = &p
	if p.TimeKind == cube.TimeIndex {
		t := u.Family.Table(p.Dataset)
		if i := slices.IndexFunc(t.Columns, func(c dataset.ColumnProfile) bool { return c.Name == p.Time }); i >= 0 {
			u.Index = pipeline.ReadIndexSpan(p.Time, t.Columns[i].Min, t.Columns[i].Max)
		}
	}
	st, found, err := cube.ReadState(ctx, s.deps.Home.Blobs, p.Dataset, p.Version)
	if err != nil {
		return err
	}
	u.CubeBuilt = found && st.Status == cube.StatusBuilt
	if u.CubeBuilt {
		u.CubeAt = st.At
	}
	pk, sk := storyKey(p.Dataset, p.Version)
	if err := readBlobInto(ctx, s, pk, sk, &u.Story); err != nil {
		return err
	}
	picked, err := s.readRole(ctx, u.Family.ID)
	if err != nil {
		return err
	}
	role, _ := cube.PickRole(p.Shape, picked)
	var qs *cube.Questions
	pk, sk = askedKey(p, role.ID)
	if err := readBlobInto(ctx, s, pk, sk, &qs); err != nil {
		return err
	}
	if qs != nil {
		u.Asked, u.AskedAt = len(qs.Asked), qs.AskedAt
		if top := cube.BusinessActions(*qs, cube.CheckAsk(u.Family.Table(p.Dataset), p.Shape)); len(top) > 0 {
			u.TopAction = top[0].Title
		}
	}
	return nil
}

// readLoadTimes reads when each member's version loaded; a version it cannot read has no load time.
func (s *Server) readLoadTimes(ctx context.Context, u *pipeline.Understanding) {
	if s.deps.Datasets == nil {
		return
	}
	for _, m := range u.Family.Members {
		if v, err := s.deps.Datasets.GetDatasetVersion(ctx, m.Dataset, m.Version); err == nil {
			u.Loaded[m.Dataset] = v.UpdatedAt
		}
	}
}

func readBlobInto[T any](ctx context.Context, s *Server, pk, sk string, out **T) error {
	body, ok, err := s.deps.Home.Blobs.GetBlob(ctx, pk, sk)
	if err != nil || !ok {
		return err
	}
	var v T
	if err := json.Unmarshal(body, &v); err != nil {
		return fmt.Errorf("decode %s %s: %w", pk, sk, err)
	}
	*out = &v
	return nil
}

func (s *Server) readSources(ctx context.Context, id string) ([]cube.Enriched, error) {
	all, err := cube.ReadEnriched(ctx, s.deps.Home.Blobs, id)
	if err != nil {
		return nil, err
	}
	out := make([]cube.Enriched, 0, len(all))
	for _, k := range slices.Sorted(maps.Keys(all)) {
		out = append(out, all[k])
	}
	return out, nil
}

func convertPicture(f home.Family, p pipeline.Picture, engineer bool) gen.Understood {
	out := gen.Understood{Id: f.ID, Name: f.Name, Engineer: engineer, Lanes: make([]gen.DiagramLane, 0, len(p.Lanes)), Arrows: make([]gen.DiagramArrow, 0, len(p.Arrows))}
	for _, l := range p.Lanes {
		lane := gen.DiagramLane{Name: l.Name, Cards: make([]gen.DiagramCard, 0, len(l.Cards))}
		if l.Unordered {
			lane.Unordered = &l.Unordered
		}
		for i := range l.Cards {
			lane.Cards = append(lane.Cards, convertDiagramCard(&l.Cards[i], engineer))
		}
		out.Lanes = append(out.Lanes, lane)
	}
	for _, a := range p.Arrows {
		out.Arrows = append(out.Arrows, gen.DiagramArrow{From: a.From, To: a.To, Label: optional(a.Label)})
	}
	return out
}

func convertDiagramCard(c *pipeline.DiagramCard, engineer bool) gen.DiagramCard {
	out := gen.DiagramCard{Id: c.ID, Icon: c.Icon, Title: c.Title, Line: c.Line, Dashed: c.Dashed, Link: optional(c.Link)}
	if c.Badge != "" {
		b := gen.DiagramCardBadge(c.Badge)
		out.Badge = &b
	}
	if r := c.Run; r != nil {
		out.Run = &gen.DiagramRun{Auto: r.Auto, Trigger: r.Trigger, Next: r.Next}
		if at, err := time.Parse(time.RFC3339, r.Last); err == nil {
			out.Run.Last = &at
		}
	}
	if engineer && c.EngineerIcon != "" {
		out.Engineer = &gen.DiagramEngineer{Icon: c.EngineerIcon, Names: append([]string{}, c.EngineerNames...)}
	}
	return out
}
