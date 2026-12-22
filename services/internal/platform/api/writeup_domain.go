package api

import (
	"context"
	"fmt"
	"log/slog"
	"slices"

	"github.com/quannh0308/ceap/services/internal/understand/askceap"
	"github.com/quannh0308/ceap/services/internal/understand/cube"
	"github.com/quannh0308/ceap/services/internal/understand/domain"
	"github.com/quannh0308/ceap/services/internal/understand/home"
	"github.com/quannh0308/ceap/services/internal/understand/writeup"
)

// wireWriteup gives the composer the server's readers and makes it the brief reader, the refreshHome composer and
// the domain store's rebuild.
func (s *Server) wireWriteup() {
	w := s.deps.Writeup.Writer
	if w == nil {
		return
	}
	w.Inputs, w.Versions = writeupInputs{s}, writeupInputs{s}
	if q := s.deps.Readouts.Queries; q != nil {
		w.Lines = lakeLines{q}
	}
	s.deps.Writeup.Briefs, s.deps.Writeup.Composer = WrittenBriefs{Reader: w}, w
	if step := s.deps.Writeup.Domain; step != nil {
		step.Store.Rebuild = domainRebuild{s}
		s.deps.Writeup.Domains = step.Store
		step.Checker.Runner = freeAskRunner{d: &s.deps.FreeAsk, blobs: s.deps.Home.Blobs, newID: s.deps.NewID}
		step.Checker.Budget = freeAskBudget{limits: s.deps.Limits, now: s.deps.Now}
		step.Picker.Budget = step.Checker.Budget
		step.Picker.Model = s.deps.FreeAsk.Model
		step.Knowledge = s.deps.FreeAsk.Knowledge
	}
}

// domainRebuild runs the domain step again after the owner picks a domain, then writes the brief.
type domainRebuild struct{ s *Server }

func (d domainRebuild) Compose(ctx context.Context, family string) error {
	f, _, err := d.s.loadFamily(ctx, family)
	if err != nil {
		return err
	}
	if err := d.s.runDomainStep(ctx, f); err != nil {
		return err
	}
	return d.s.deps.Writeup.Composer.Compose(ctx, f.ID)
}

// runDomainStep reads what the family is in the world and checks the playbook's practices on it, once per state;
// a stage with no ask model runs none.
func (s *Server) runDomainStep(ctx context.Context, f home.Family) error {
	step := s.deps.Writeup.Domain
	if step == nil || step.Picker.Model == nil {
		return nil
	}
	in, checks, meta, err := s.domainInputs(ctx, f)
	if err != nil {
		return err
	}
	step.Picker.Unit = meta.Unit
	rec, err := step.Run(ctx, in, checks, meta)
	if err != nil {
		return fmt.Errorf("the domain step of %s: %w", f.ID, err)
	}
	slog.InfoContext(ctx, "domain step", "family", f.ID, "domain", rec.Pick.Domain, "how", rec.Pick.How, "practices", len(rec.Practices))
	return nil
}

func (s *Server) domainInputs(ctx context.Context, f home.Family) (*domain.Input, *domain.CheckInput, askceap.Meta, error) {
	in, versions := domainInput(f)
	main, hasCube, err := s.storyMember(ctx, f)
	if err != nil {
		return nil, nil, askceap.Meta{}, err
	}
	in.State = writeup.StateKey(versions[main.Dataset], versions)
	in.Main = writeup.MainTable(briefTables(f, home.Numbers{}), main.Dataset).Name
	slices.SortStableFunc(in.Plans, func(a, b cube.Plan) int { return falseFirst(a.Dataset != in.Main, b.Dataset != in.Main) })
	checks := &domain.CheckInput{Main: main.Dataset}
	if !hasCube {
		checks.Main = f.ID
	}
	s.addCheckScope(ctx, f.ID, in, checks)
	if err := s.addCheckAnswers(ctx, f, checks); err != nil {
		return nil, nil, askceap.Meta{}, err
	}
	meta := askceap.Meta{Unit: s.probeGate(ctx, f.ID).unit, Family: f.ID, Dataset: checks.Main, Read: []string{checks.Main},
		Version: versions[checks.Main], Kind: askceap.KindPractice, WrittenAt: s.deps.Now().UTC().Format("2006-01-02T15:04:05Z")}
	return in, checks, meta, nil
}

// domainInput is the family's cube plans and column meanings keyed as table.column, with each table's version.
func domainInput(f home.Family) (in *domain.Input, versions map[string]int) {
	versions = map[string]int{}
	in = &domain.Input{Family: f.ID, Meanings: map[string]string{}}
	for _, m := range f.Members {
		versions[m.Dataset] = m.Version
		if p, ok := cube.BuildPlan(f.Table(m.Dataset)); ok {
			in.Plans = append(in.Plans, p)
		}
		if m.Notes != nil {
			for col, meaning := range m.Notes.Meaning {
				in.Meanings[m.Dataset+"."+col] = meaning
			}
		}
	}
	return in, versions
}

// addCheckScope gives the checks the free ask scope and the domain step the lookups' named values.
func (s *Server) addCheckScope(ctx context.Context, family string, in *domain.Input, checks *domain.CheckInput) {
	k, err := s.analystChecker(ctx, family)
	if err != nil {
		slog.InfoContext(ctx, "the practice checks have no free ask scope", "family", family, "error", err)
		return
	}
	checks.Scope = k.Scope
	for _, l := range k.Scope.Lookups {
		for _, c := range l.Columns {
			if len(c.Values) > 0 {
				in.Lookups = append(in.Lookups, domain.Lookup{Dataset: l.Dataset, Column: c.Name, Values: c.Values})
			}
		}
	}
}

// addCheckAnswers gives the checks the owner's role and the stored answers.
func (s *Server) addCheckAnswers(ctx context.Context, f home.Family, checks *domain.CheckInput) error {
	if s.deps.Home.Blobs == nil {
		return nil
	}
	qs, err := s.familyQuestions(ctx, f)
	if err != nil {
		return err
	}
	var a asked
	if err := roundTrip(qs, &a); err != nil {
		return err
	}
	checks.Role = askedRole(a, isShop(f))
	for _, q := range a.Asked {
		checks.Answers = append(checks.Answers, domain.Answer{ID: q.ID, Strength: q.Strength, Numbers: q.Numbers})
	}
	return nil
}

// askedRole is the run's role from the roles the run offered, so a bank's finance lead reads as the run read it; a
// run stored before its roles were kept falls back to the shape's set.
func askedRole(a asked, shop bool) cube.Role {
	if i := slices.IndexFunc(a.Roles, func(r cube.Role) bool { return r.ID == a.Role }); i >= 0 {
		return a.Roles[i]
	}
	set := cube.RolesShape
	if shop {
		set = cube.RolesShop
	}
	role, _ := cube.PickRole(a.Shape, a.Role, set)
	return role
}

// falseFirst orders false before true, so the main table's plan comes first.
func falseFirst(a, b bool) int {
	switch {
	case a == b:
		return 0
	case a:
		return 1
	}
	return -1
}
