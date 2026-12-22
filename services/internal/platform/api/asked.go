package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
	"github.com/quannh0308/ceap/services/internal/understand/brief"
	"github.com/quannh0308/ceap/services/internal/understand/cube"
	"github.com/quannh0308/ceap/services/internal/understand/home"
)

const (
	askedPrefix = "ASKED#"
	rolePrefix  = "ROLE#"
	roleSK      = "LATEST"
)

type storedRole struct {
	Role string `json:"role"`
}

func (s *Server) readRole(ctx context.Context, id string) (string, error) {
	body, ok, err := s.deps.Home.Blobs.GetBlob(ctx, rolePrefix+id, roleSK)
	if err != nil || !ok {
		return "", err
	}
	var r storedRole
	if err := json.Unmarshal(body, &r); err != nil {
		return "", fmt.Errorf("decode the role of %s: %w", id, err)
	}
	return r.Role, nil
}

// briefGoals are the titles of the goals the owner's brief names; CEAP's own data goals are not the owner's.
func (s *Server) briefGoals(ctx context.Context, id string) ([]string, error) {
	st, err := s.readBriefStore(ctx, id)
	if err != nil {
		return nil, err
	}
	var out []string
	for i := range st.Read.Goals {
		if g := &st.Read.Goals[i]; g.Source == brief.SourceBrief || g.Source == brief.SourceBoth {
			out = append(out, g.Title)
		}
	}
	return out, nil
}

func askedKey(p cube.Plan, role string) (pk, sk string) {
	return askedPrefix + p.Dataset, fmt.Sprintf("VERSION#%06d#%s", p.Version, role)
}

// familyQuestions asks the family's questions from its story member's cube for its role, or says why it cannot yet.
// A stored run of the same cube, role, goals and engine format is read back.
func (s *Server) familyQuestions(ctx context.Context, f home.Family) (gen.FamilyQuestions, error) {
	out := gen.FamilyQuestions{Id: f.ID, Status: "none", Roles: []gen.OwnerRole{}, Goals: []string{}, Asked: []gen.AskedQuestion{}, Cannot: []string{}}
	qs, _, reason, err := s.familyAsked(ctx, f)
	if err != nil || reason != "" {
		if reason != "" {
			out.Reason = &reason
		}
		if reason == AskingReason {
			out.Status = askingStatus
		}
		return out, err
	}
	return convertAsked(out, qs), nil
}

// familyAsked is the family's engine run and the plan of its story member, or the reason there is none yet.
func (s *Server) familyAsked(ctx context.Context, f home.Family) (cube.Questions, cube.Plan, string, error) {
	story, built, err := s.familyStory(ctx, f)
	if err != nil {
		return cube.Questions{}, cube.Plan{}, "", err
	}
	if built == nil {
		reason := "the data story is not built yet, and the questions read the same cube"
		if story.Reason != nil {
			reason += ": " + *story.Reason
		}
		return cube.Questions{}, cube.Plan{}, reason, nil
	}
	p, _, err := s.storyMember(ctx, f)
	if err != nil {
		return cube.Questions{}, cube.Plan{}, "", err
	}
	st, _, err := cube.ReadState(ctx, s.deps.Home.Blobs, p.Dataset, p.Version)
	if err != nil {
		return cube.Questions{}, cube.Plan{}, "", err
	}
	picked, err := s.readRole(ctx, f.ID)
	if err != nil {
		return cube.Questions{}, cube.Plan{}, "", err
	}
	goals, err := s.briefGoals(ctx, f.ID)
	if err != nil {
		return cube.Questions{}, cube.Plan{}, "", err
	}
	role, _ := cube.PickRole(p.Shape, picked, cube.RolesOf(p, isShop(f)))
	enriched, models, err := s.askInputs(ctx, f)
	if err != nil {
		return cube.Questions{}, cube.Plan{}, "", err
	}
	qs, reason, err := s.askedOrLater(ctx, askInput{f: f, p: p, st: st, picked: picked, role: role.ID, goals: goals, enriched: enriched, models: models})
	return qs, p, reason, err
}

// askedOrLater is the stored run, or a run in the background when the stage has one, or a run now.
func (s *Server) askedOrLater(ctx context.Context, in askInput) (cube.Questions, string, error) {
	if old, ok, err := s.storedAsked(ctx, in); err != nil || ok {
		return old, "", err
	}
	if s.deps.AskLater != nil && !askingNow(ctx) {
		reason, err := s.askLater(ctx, in)
		return cube.Questions{}, reason, err
	}
	qs, err := s.askNow(ctx, in)
	if err != nil && askingNow(ctx) {
		err = errors.Join(err, s.putAskingMark(ctx, in, err.Error()))
	}
	return qs, "", err
}

// isShop is whether the family holds a shop's order lines, whose roles lead with the shop owner.
func isShop(f home.Family) bool { return f.Shop.Lines != "" }

// askInputs are what a run reads besides the cube: the family's outside sources and its passing models.
func (s *Server) askInputs(ctx context.Context, f home.Family) (enriched map[string]cube.Enriched, models []cube.Model, err error) {
	if enriched, err = s.familyEnriched(ctx, f); err != nil {
		return nil, nil, err
	}
	models, err = s.familyModels(ctx, f)
	return enriched, models, err
}

type askInput struct {
	f        home.Family
	p        cube.Plan
	st       cube.State
	picked   string
	role     string
	goals    []string
	enriched map[string]cube.Enriched
	models   []cube.Model
}

// storedAsked is the stored run of the same cube, role, goals, outside sources, models and engine format.
func (s *Server) storedAsked(ctx context.Context, in askInput) (cube.Questions, bool, error) {
	pk, sk := askedKey(in.p, in.role)
	body, ok, err := s.deps.Home.Blobs.GetBlob(ctx, pk, sk)
	if err != nil || !ok {
		return cube.Questions{}, false, err
	}
	var old cube.Questions
	if json.Unmarshal(body, &old) != nil || old.CubeAt != in.st.At || old.Format != cube.EngineFormat || old.Inputs != cube.Fingerprint(in.enriched, in.models) ||
		!slices.Equal(old.Goals, goalsOr(in.goals, old.Goals)) || (in.picked != "" && old.RolePick != cube.RolePicked) {
		return cube.Questions{}, false, nil
	}
	cube.RefreshLoads(&old, in.enriched)
	return old, true, nil
}

func (s *Server) askNow(ctx context.Context, in askInput) (cube.Questions, error) {
	f, p := in.f, in.p
	qs, err := cube.Engine(ctx, s.deps.Readouts.Queries, cube.Ask{Plan: p, State: in.st, Role: in.picked, Goals: in.goals, Hidden: cube.HiddenColumns(f.Table(p.Dataset)),
		Enriched: in.enriched, Models: in.models, Shop: isShop(f)})
	if err != nil {
		return cube.Questions{}, fmt.Errorf("ask the questions of %s: %w: %w", f.ID, dataset.ErrQueryFailed, err)
	}
	cube.Phrase(ctx, s.deps.QuestionWords, MemoModelID, &qs)
	qs.AskedAt = s.deps.Now().UTC().Format("2006-01-02T15:04:05Z")
	body, err := json.Marshal(qs)
	if err != nil {
		return cube.Questions{}, fmt.Errorf("encode the questions of %s: %w", f.ID, err)
	}
	pk, sk := askedKey(p, in.role)
	if err := s.deps.Home.Blobs.PutBlob(ctx, pk, sk, body, s.deps.Now()); err != nil {
		slog.WarnContext(ctx, "keep the questions failed", "dataset", p.Dataset, "error", err)
	}
	return qs, nil
}

// goalsOr is the brief's goals, or the stored ones when the brief names none: the role's default goal.
func goalsOr(goals, stored []string) []string {
	if len(goals) == 0 {
		return stored
	}
	return goals
}

func (s *Server) GetFamilyQuestions(ctx context.Context, req gen.GetFamilyQuestionsRequestObject) (gen.GetFamilyQuestionsResponseObject, error) {
	f, _, err := s.loadFamily(ctx, req.Id)
	if err != nil {
		return nil, err
	}
	if s.deps.Home.Blobs == nil {
		return gen.GetFamilyQuestions200JSONResponse(gen.FamilyQuestions{Id: f.ID, Status: "none", Roles: []gen.OwnerRole{}, Goals: []string{}, Asked: []gen.AskedQuestion{}, Cannot: []string{}}), nil
	}
	out, err := s.familyQuestions(ctx, f)
	return gen.GetFamilyQuestions200JSONResponse(out), err
}

func (s *Server) PutFamilyRole(ctx context.Context, req gen.PutFamilyRoleRequestObject) (gen.PutFamilyRoleResponseObject, error) {
	f, _, err := s.loadFamily(ctx, req.Id)
	if err != nil {
		return nil, err
	}
	p, ok, err := s.storyMember(ctx, f)
	if err != nil {
		return nil, err
	}
	if req.Body == nil || !ok || !slices.ContainsFunc(cube.Roles(p.Shape, cube.RolesOf(p, isShop(f))), func(r cube.Role) bool { return r.ID == req.Body.Role }) {
		return nil, fmt.Errorf("role of %s: %w", f.ID, dataset.ErrInvalid)
	}
	if s.deps.Home.Blobs == nil {
		return nil, ErrBriefStoreMissing
	}
	body, _ := json.Marshal(storedRole{Role: req.Body.Role})
	if err := s.deps.Home.Blobs.PutBlob(ctx, rolePrefix+f.ID, roleSK, body, s.deps.Now()); err != nil {
		return nil, err
	}
	out, err := s.familyQuestions(ctx, f)
	return gen.PutFamilyRole200JSONResponse(out), err
}

func convertAsked(out gen.FamilyQuestions, qs cube.Questions) gen.FamilyQuestions {
	out.Status = "ready"
	out.Dataset, out.Version, out.Shape, out.Role, out.RolePick = &qs.Dataset, &qs.Version, &qs.Shape, &qs.Role, &qs.RolePick
	if qs.Goals != nil {
		out.Goals = qs.Goals
	}
	if qs.Cannot != nil {
		out.Cannot = qs.Cannot
	}
	out.CostUsd, out.Queries, out.ModelUsed, out.AskedAt = &qs.CostUSD, &qs.Queries, &qs.ModelUsed, optional(qs.AskedAt)
	out.Stopped = optional(qs.Stopped)
	for _, r := range qs.Roles {
		out.Roles = append(out.Roles, gen.OwnerRole{Id: r.ID, Name: r.Name, Goal: r.Goal})
	}
	for i := range qs.Asked {
		out.Asked = append(out.Asked, convertQuestion(&qs.Asked[i]))
	}
	out.Enrichments, out.Checks = convertEnrichments(qs)
	return out
}

func convertQuestion(x *cube.Asked) gen.AskedQuestion {
	q, a := &x.Question, &x.Answer
	g := gen.AskedQuestion{Id: q.ID, Rank: q.Rank, Goal: optional(q.Goal), Text: q.Text, Template: optional(q.Template), Metric: q.Metric, Formula: q.Formula,
		Columns: nonNil(q.Columns), Method: q.Method, Readiness: q.Readiness, CostUsd: q.CostUSD, Value: q.Value, Confidence: q.Confidence,
		Actionability: q.Actionability, Why: q.Why[:], Score: q.Score, Strength: a.Strength, Answer: a.Text, Sql: nonNil(a.SQL), Numbers: a.Numbers, Phrased: a.Phrased}
	if len(q.Slots) > 0 {
		g.Slots = &q.Slots
	}
	if len(q.Enrichment) > 0 {
		g.Enrichment = &q.Enrichment
	}
	if len(a.Limits) > 0 {
		g.Limits = &a.Limits
	}
	if a.Band != nil {
		g.Band = &gen.AnswerBand{LowPct: a.Band.LowPct, HighPct: a.Band.HighPct, Months: a.Band.Months}
	}
	if q.Test != nil {
		g.Test = &gen.QuestionTest{Unit: q.Test.Unit, Size: q.Test.Size, Duration: q.Test.Duration, Who: q.Test.Who}
	}
	return g
}

func convertEnrichments(qs cube.Questions) (*[]gen.EnrichmentProposal, *[]gen.NeedCheck) {
	var e *[]gen.EnrichmentProposal
	if len(qs.Enrichments) > 0 {
		list := make([]gen.EnrichmentProposal, 0, len(qs.Enrichments))
		for i := range qs.Enrichments {
			list = append(list, convertEnrichment(qs.Enrichments[i]))
		}
		e = &list
	}
	var c *[]gen.NeedCheck
	if len(qs.Checks) > 0 {
		list := make([]gen.NeedCheck, 0, len(qs.Checks))
		for _, x := range qs.Checks {
			list = append(list, gen.NeedCheck{Source: x.Source, Needed: x.Needed, Reason: x.Reason})
		}
		c = &list
	}
	return e, c
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}
