package api

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"sync"

	ceappacks "github.com/quannh0308/ceap/packs"
	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
	"github.com/quannh0308/ceap/services/internal/platform/store"
	"github.com/quannh0308/ceap/services/internal/understand/business"
	"github.com/quannh0308/ceap/services/internal/understand/packs"
)

// PackStore keeps the packs a person confirmed for each family.
type PackStore interface {
	GetPacks(ctx context.Context, family string) (store.PackChoice, bool, error)
	PutPacks(ctx context.Context, family string, c store.PackChoice) error
}

var loadPacks = sync.OnceValues(func() (map[string]packs.Pack, error) { return packs.Load(ceappacks.Files) })

func (s *Server) ListPacks(context.Context, gen.ListPacksRequestObject) (gen.ListPacksResponseObject, error) {
	all, err := loadPacks()
	if err != nil {
		return nil, err
	}
	out := gen.PackList{Packs: []gen.RolePack{}}
	for _, id := range sortedIDs(all) {
		out.Packs = append(out.Packs, convertPack(all[id]))
	}
	return gen.ListPacks200JSONResponse(out), nil
}

func (s *Server) GetFamilyPacks(ctx context.Context, req gen.GetFamilyPacksRequestObject) (gen.GetFamilyPacksResponseObject, error) {
	out, err := s.readFamilyPacks(ctx, req.Id)
	return gen.GetFamilyPacks200JSONResponse(out), err
}

func (s *Server) SetFamilyPacks(ctx context.Context, req gen.SetFamilyPacksRequestObject) (gen.SetFamilyPacksResponseObject, error) {
	if err := dataset.ValidateDatasetID(req.Id); err != nil {
		return nil, err
	}
	all, err := loadPacks()
	if err != nil {
		return nil, err
	}
	if req.Body == nil || s.deps.PackChoices == nil {
		return nil, fmt.Errorf("packs of %s: %w", req.Id, dataset.ErrInvalid)
	}
	if _, err := packs.Resolve(all, req.Body.Packs); err != nil {
		return nil, &dataset.FieldError{Field: "packs", Reason: err.Error()}
	}
	choice := store.PackChoice{Packs: slices.Compact(slices.Clone(req.Body.Packs)), ConfirmedBy: s.deps.Person(ctx), ConfirmedAt: s.deps.Now().UTC()}
	if !slices.Contains(choice.Packs, "general@1.0.0") {
		choice.Packs = append([]string{"general@1.0.0"}, choice.Packs...)
	}
	main, err := s.familyMain(ctx, req.Id)
	if err != nil {
		return nil, err
	}
	if err := s.deps.PackChoices.PutPacks(ctx, main, choice); err != nil {
		return nil, err
	}
	if err := s.startMining(ctx, main); err != nil {
		return nil, err
	}
	out, err := s.readFamilyPacks(ctx, req.Id)
	return gen.SetFamilyPacks200JSONResponse(out), err
}

func (s *Server) readFamilyPacks(ctx context.Context, id string) (gen.FamilyPacks, error) {
	f, _, err := s.loadFamily(ctx, id)
	if err != nil {
		return gen.FamilyPacks{}, err
	}
	choice, ok, err := s.readPackChoice(ctx, f.ID)
	if err != nil {
		return gen.FamilyPacks{}, err
	}
	out := gen.FamilyPacks{Id: f.ID, Packs: activeIDs(choice, ok), Confirmed: ok}
	if ok {
		out.ConfirmedBy, out.ConfirmedAt = optional(choice.ConfirmedBy), &choice.ConfirmedAt
	}
	all, err := loadPacks()
	if err != nil {
		return gen.FamilyPacks{}, err
	}
	if sug, found := packs.Suggest(all, familyColumns(f.Group)); found {
		out.Suggestion = &gen.PackSuggestion{Pack: sug.Pack, Reason: sug.Reason}
	}
	return out, nil
}

func (s *Server) readPackChoice(ctx context.Context, id string) (store.PackChoice, bool, error) {
	if s.deps.PackChoices == nil {
		return store.PackChoice{}, false, nil
	}
	return s.deps.PackChoices.GetPacks(ctx, id)
}

// activePacks resolves the packs a family reads; a family with no choice reads the defaults.
func (s *Server) activePacks(ctx context.Context, id string) ([]packs.Pack, error) {
	choice, ok, err := s.readPackChoice(ctx, id)
	if err != nil {
		return nil, err
	}
	all, err := loadPacks()
	if err != nil {
		return nil, err
	}
	return packs.Resolve(all, activeIDs(choice, ok))
}

func activeIDs(c store.PackChoice, ok bool) []string {
	if !ok || len(c.Packs) == 0 {
		return slices.Clone(packs.Defaults)
	}
	return slices.Clone(c.Packs)
}

func samePacks(mined, active []string) bool {
	if len(mined) == 0 {
		mined = packs.Defaults
	}
	return slices.Equal(mined, active)
}

func packIDs(active []packs.Pack) []string {
	out := make([]string, 0, len(active))
	for i := range active {
		out = append(out, active[i].ID())
	}
	return out
}

func familyColumns(g business.Group) []string {
	var out []string
	for _, t := range g.Tables {
		for i := range t.Columns {
			out = append(out, t.Columns[i].Name)
		}
	}
	return out
}

func sortedIDs(all map[string]packs.Pack) []string {
	ids := make([]string, 0, len(all))
	for id := range all {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

func convertPack(p packs.Pack) gen.RolePack {
	out := gen.RolePack{Id: p.ID(), Name: p.Name, Version: p.Version, Summary: p.Summary, Domain: p.Domain(),
		Roles: []gen.PackRole{}, Outcomes: []gen.OutcomeTemplate{}}
	for i := range p.Roles {
		r := &p.Roles[i]
		out.Roles = append(out.Roles, gen.PackRole{Name: r.Name, Kind: r.Kind, Describe: r.Describe, Personal: optional(r.Personal)})
	}
	for i := range p.Outcomes {
		o := &p.Outcomes[i]
		out.Outcomes = append(out.Outcomes, gen.OutcomeTemplate{Name: o.Name, Label: o.Label, Entity: o.Entity})
	}
	return out
}

func convertAnswers(all []packs.Answer) *[]gen.DataAnswer {
	out := make([]gen.DataAnswer, 0, len(all))
	for i := range all {
		a := &all[i]
		out = append(out, gen.DataAnswer{Name: a.Name, Pack: a.Pack, Label: a.Label, Entity: a.Entity, State: gen.DataAnswerState(a.State),
			Reason: a.Reason, Next: a.Next, App: optional(a.App), Dataset: optional(a.Dataset)})
	}
	return &out
}

func convertStandsOut(facts []business.Fact) *[]gen.StandOut {
	out := make([]gen.StandOut, 0, len(facts))
	for i := range facts {
		f := &facts[i]
		q := f.Question
		if f.Worded != "" {
			q = f.Worded
		}
		out = append(out, gen.StandOut{Kind: f.Kind, Dataset: f.Dataset, Question: q, Finding: f.Finding})
	}
	return &out
}
