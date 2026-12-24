package api

import (
	"context"
	"fmt"
	"log/slog"
	"sync"

	"github.com/quannh0308/ceap/services/internal/act/program"
	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/platform/access"
	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
	"github.com/quannh0308/ceap/services/internal/understand/business"
	"github.com/quannh0308/ceap/services/internal/understand/home"
	"github.com/quannh0308/ceap/services/internal/understand/timeline"
)

type QuestionMiner interface {
	MineLater(ctx context.Context, datasetID string) error
}

type GroupStore interface {
	ReadConfirmed(ctx context.Context, datasetID string) ([]string, error)
	ConfirmJoin(ctx context.Context, datasetID, joined string) error
}

func (s *Server) ConfirmDatasetLink(ctx context.Context, req gen.ConfirmDatasetLinkRequestObject) (gen.ConfirmDatasetLinkResponseObject, error) {
	if err := dataset.ValidateDatasetID(req.Id); err != nil {
		return nil, err
	}
	if req.Body == nil || dataset.ValidateDatasetID(req.Body.Dataset) != nil || req.Body.Dataset == req.Id {
		return nil, fmt.Errorf("link of %s: %w", req.Id, dataset.ErrInvalid)
	}
	all, err := s.deps.DatasetVersions.ListDatasetVersions(ctx, req.Body.Dataset)
	if err != nil {
		return nil, err
	}
	if _, ok := business.PickReady(all); !ok || s.deps.Groups == nil {
		return nil, dataset.ErrNotFound
	}
	if err := s.deps.Groups.ConfirmJoin(ctx, req.Id, req.Body.Dataset); err != nil {
		return nil, err
	}
	if err := s.startMining(ctx, req.Id); err != nil {
		return nil, err
	}
	st, _, err := s.readStored(ctx, req.Id)
	return gen.ConfirmDatasetLink200JSONResponse(convertStored(req.Id, st, business.StatusMining)), err
}

func (s *Server) readStored(ctx context.Context, id string) (business.Stored, bool, error) {
	if s.deps.Questions == nil {
		return business.Stored{}, false, nil
	}
	return s.deps.Questions.ReadQuestions(ctx, id)
}

func (s *Server) readConfirmed(ctx context.Context, id string) ([]string, error) {
	if s.deps.Groups == nil {
		return nil, nil
	}
	return s.deps.Groups.ReadConfirmed(ctx, id)
}

func (s *Server) ListDatasetQuestions(ctx context.Context, req gen.ListDatasetQuestionsRequestObject) (gen.ListDatasetQuestionsResponseObject, error) {
	if err := dataset.ValidateDatasetID(req.Id); err != nil {
		return nil, err
	}
	if s.deps.Questions == nil {
		st, err := s.MineQuestions(ctx, req.Id)
		return gen.ListDatasetQuestions200JSONResponse(convertStored(req.Id, st, business.StatusReady)), err
	}
	st, ok, err := s.deps.Questions.ReadQuestions(ctx, req.Id)
	if err != nil {
		return nil, err
	}
	current, err := business.IsCurrent(ctx, s.deps.DatasetVersions, st)
	if err != nil {
		return nil, err
	}
	active, err := s.activePacks(ctx, req.Id)
	if err != nil {
		return nil, err
	}
	if ok && current && samePacks(st.Result.Packs, packIDs(active)) {
		out := convertStored(req.Id, st, business.StatusReady)
		s.addJoinLinks(ctx, req.Id, &out)
		return gen.ListDatasetQuestions200JSONResponse(out), s.pinFacts(ctx, req.Id, &out)
	}
	if err := s.startMining(ctx, req.Id); err != nil {
		return nil, err
	}
	return gen.ListDatasetQuestions200JSONResponse(convertStored(req.Id, st, business.StatusMining)), nil
}

func (s *Server) startMining(ctx context.Context, id string) error {
	all, err := s.deps.DatasetVersions.ListDatasetVersions(ctx, id)
	if err != nil {
		return err
	}
	if _, ok := business.PickReady(all); !ok {
		return fmt.Errorf("questions of %s: %w", id, business.ErrNoReadyVersion)
	}
	if s.deps.Miner == nil {
		return nil
	}
	return s.deps.Miner.MineLater(ctx, id)
}

func (s *Server) MineQuestions(ctx context.Context, id string) (business.Stored, error) {
	finish := sync.OnceFunc(s.timeStep(ctx, id, timeline.StepQuestions))
	defer finish()
	reach, err := s.familyReach(ctx, id)
	if err != nil {
		return business.Stored{}, err
	}
	programs, all, err := s.readCatalog(ctx, reach)
	if err != nil {
		return business.Stored{}, err
	}
	confirmed, err := s.readConfirmed(ctx, id)
	if err != nil {
		return business.Stored{}, err
	}
	active, err := s.activePacks(ctx, id)
	if err != nil {
		return business.Stored{}, err
	}
	src := business.Sources{Versions: s.deps.DatasetVersions, Profiles: s.deps.Profiles, Programs: programs, Worder: s.deps.Worder,
		Models: s.deps.Models.Registry, Roles: s.deps.Roles, Confirmed: confirmed, Packs: active, Admit: admitIn(reach),
		Probes: s.probeGate(ctx, id)}
	st := s.deps.Questions
	if st == nil {
		st = discardQuestions{}
	}
	stored, err := business.MineAndStore(ctx, src, s.deps.Readouts.Queries, all, st, id, s.deps.Now)
	if err != nil {
		return business.Stored{}, err
	}
	s.reassembleAfter(ctx, id)
	f, ferr := home.LoadFamily(ctx, src, id, stored.Result)
	if ferr != nil {
		s.refreshAfter(ctx, id, finish)
		return stored, nil
	}
	if _, rerr := s.refreshRollup(ctx, f); rerr != nil {
		slog.WarnContext(ctx, "rollup refresh after mining failed", "dataset", id, "error", rerr)
	}
	s.briefAfter(ctx, f.ID, finish)
	return stored, nil
}

type discardQuestions struct{}

func (discardQuestions) ReadQuestions(context.Context, string) (business.Stored, bool, error) {
	return business.Stored{}, false, nil
}

func (discardQuestions) WriteQuestions(context.Context, business.Stored) error { return nil }

func (s *Server) readCatalog(ctx context.Context, reach access.Reach) ([]program.Version, []dataset.Dataset, error) {
	if s.deps.Catalog == nil {
		return nil, nil, nil
	}
	programs, err := s.deps.Catalog.ListPrograms(ctx, reach)
	if err != nil {
		return nil, nil, err
	}
	all, err := s.deps.Catalog.ListDatasets(ctx, reach)
	return programs, all, err
}

func convertStored(id string, st business.Stored, status string) gen.DatasetQuestions {
	out := convertQuestions(id, st.Result)
	out.Status = gen.DatasetQuestionsStatus(status)
	if !st.MinedAt.IsZero() {
		out.MinedAt = &st.MinedAt
	}
	return out
}

func convertQuestions(id string, r business.Result) gen.DatasetQuestions {
	out := gen.DatasetQuestions{Id: id, Probes: r.Probes, Questions: []gen.DataQuestion{}, Reads: []struct {
		Dataset string `json:"dataset"`
		Version int    `json:"version"`
	}{}}
	out.Roles, out.Links = convertRoleTags(r.Roles), convertLinks(r.Links)
	for _, read := range r.Reads {
		out.Reads = append(out.Reads, struct {
			Dataset string `json:"dataset"`
			Version int    `json:"version"`
		}{read.Dataset, read.Version})
	}
	questions := business.SeparateCounts(r.Questions)
	for i := range questions {
		f := &questions[i]
		q := gen.DataQuestion{Kind: f.Kind, Dataset: f.Dataset, Columns: f.Columns, Question: f.Question, Finding: f.Finding,
			Score: f.Score, Support: f.Support, Sql: f.SQL, Action: f.Action}
		q.Next.Kind, q.Next.Label = gen.DataQuestionNextKind(f.Next.Kind), f.Next.Label
		q.Next.Template, q.Next.Goal, q.Next.Rule = optional(f.Next.Template), optional(f.Next.Goal), optional(f.Next.Rule)
		q.Next.Spec, q.Next.Gaps = optional(f.Next.Spec), optional(f.Next.Gaps)
		q.Worded, q.Drill = optional(f.Worded), convertDrill(f.Drill)
		for _, b := range f.Chart {
			q.Chart = append(q.Chart, struct {
				Label string  `json:"label"`
				Value float64 `json:"value"`
			}{b.Label, b.Value})
		}
		if q.Chart == nil {
			q.Chart = []struct {
				Label string  `json:"label"`
				Value float64 `json:"value"`
			}{}
		}
		out.Questions = append(out.Questions, q)
	}
	return out
}

func optional(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func convertDrill(d *business.Drill) *gen.DrillDown {
	if d == nil {
		return nil
	}
	return &gen.DrillDown{AcceptedAt: d.AcceptedAt, Dataset: d.Dataset, Filter: d.Filter, GroupBy: d.GroupBy, Rows: firstRows(d.Rows), Sql: d.SQL}
}

func convertRoleTags(tags []business.RoleTag) *[]gen.ColumnRole {
	out := make([]gen.ColumnRole, 0, len(tags))
	for _, t := range business.ReviseRoles(tags) {
		out = append(out, gen.ColumnRole{Dataset: t.Dataset, Column: t.Column, Role: t.Role, Confidence: t.Confidence, Source: gen.ColumnRoleSource(t.Source),
			Pack: optional(t.Pack), PackRole: optional(t.PackRole), Reason: optional(t.Reason)})
	}
	return &out
}

func convertLinks(links []business.FoundLink) *[]gen.GroupLink {
	out := make([]gen.GroupLink, 0, len(links))
	for _, l := range links {
		out = append(out, gen.GroupLink{Dataset: l.Dataset, Column: l.Column, Overlap: l.Overlap, NameMatch: l.NameMatch, Source: gen.GroupLinkSource(l.Source)})
	}
	return &out
}
