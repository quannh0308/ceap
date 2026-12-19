package api

import (
	"context"
	"fmt"
	"log/slog"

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
	versions := map[string]int{}
	in := &domain.Input{Family: f.ID, Meanings: map[string]string{}}
	for _, m := range f.Members {
		versions[m.Dataset] = m.Version
		if p, ok := cube.BuildPlan(f.Table(m.Dataset)); ok {
			in.Plans = append(in.Plans, p)
		}
		if m.Notes != nil {
			for col, meaning := range m.Notes.Meaning {
				in.Meanings[col] = meaning
			}
		}
	}
	main, hasCube, err := s.storyMember(ctx, f)
	if err != nil {
		return nil, nil, askceap.Meta{}, err
	}
	in.State = writeup.StateKey(versions[main.Dataset], versions)
	checks := &domain.CheckInput{Main: main.Dataset}
	if !hasCube {
		checks.Main = f.ID
	}
	if k, err := s.analystChecker(ctx, f.ID); err == nil {
		checks.Scope = k.Scope
		for _, l := range k.Scope.Lookups {
			for _, c := range l.Columns {
				if len(c.Values) > 0 {
					in.Lookups = append(in.Lookups, domain.Lookup{Dataset: l.Dataset, Column: c.Name, Values: c.Values})
				}
			}
		}
	} else {
		slog.InfoContext(ctx, "the practice checks have no free ask scope", "family", f.ID, "error", err)
	}
	if s.deps.Home.Blobs != nil {
		qs, err := s.familyQuestions(ctx, f)
		if err != nil {
			return nil, nil, askceap.Meta{}, err
		}
		var a asked
		if err := roundTrip(qs, &a); err != nil {
			return nil, nil, askceap.Meta{}, err
		}
		checks.Role, _ = cube.PickRole(a.Shape, a.Role)
		for _, q := range a.Asked {
			checks.Answers = append(checks.Answers, domain.Answer{ID: q.ID, Strength: q.Strength, Numbers: q.Numbers})
		}
	}
	meta := askceap.Meta{Unit: s.probeGate(ctx, f.ID).unit, Family: f.ID, Dataset: checks.Main, Read: []string{checks.Main},
		Version: versions[checks.Main], Kind: askceap.KindPractice, WrittenAt: s.deps.Now().UTC().Format("2006-01-02T15:04:05Z")}
	return in, checks, meta, nil
}
