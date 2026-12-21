package api

import (
	"cmp"
	"context"
	"strings"

	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
	"github.com/quannh0308/ceap/services/internal/understand/cube"
	"github.com/quannh0308/ceap/services/internal/understand/findings"
	"github.com/quannh0308/ceap/services/internal/understand/home"
)

// refreshFindings rebuilds the card "What the models found" of the story member's version and stores it with the
// home, so the Summary and the picture read no finder table. A stage with no run records or no query runner keeps none.
func (s *Server) refreshFindings(ctx context.Context, f home.Family) error {
	runs, ok := s.deps.Home.Blobs.(findings.RunLister)
	if !ok || s.deps.Readouts.Queries == nil {
		return nil
	}
	p, found, err := s.storyMember(ctx, f)
	if err != nil || !found {
		return err
	}
	all, err := findings.ReadRuns(ctx, runs, p.Dataset, p.Version)
	if err != nil || len(all) == 0 {
		return err
	}
	out, err := findings.ReadOutputs(ctx, s.deps.Readouts.Queries, p.Dataset, p.Version, all)
	if err != nil {
		return err
	}
	if len(f.Labels) > 0 {
		out.Label = strings.ReplaceAll(f.Labels[0].Column, "_", " ")
	}
	if notes := f.Table(p.Dataset).Notes; notes != nil {
		out.Meanings = notes.Meaning
	}
	out.Noun = cmp.Or(p.Noun, f.Nouns[p.Dataset])
	enriched, err := s.familyEnriched(ctx, f)
	if err != nil {
		return err
	}
	names, _, err := cube.ReadZoneNames(ctx, s.deps.Readouts.Queries, enriched)
	if err != nil {
		return err
	}
	return findings.Store(ctx, s.deps.Home.Blobs, findings.Build(all, out, names), s.deps.Now())
}

// readModelFindings reads the stored card of the story member's shown version; an older version's card reads as none.
func (s *Server) readModelFindings(ctx context.Context, f home.Family) (findings.Findings, bool, error) {
	if s.deps.Home.Blobs == nil {
		return findings.Findings{}, false, nil
	}
	p, found, err := s.storyMember(ctx, f)
	if err != nil || !found {
		return findings.Findings{}, false, err
	}
	return findings.Read(ctx, s.deps.Home.Blobs, p.Dataset, p.Version)
}

func (s *Server) GetModelFindings(ctx context.Context, req gen.GetModelFindingsRequestObject) (gen.GetModelFindingsResponseObject, error) {
	f, _, err := s.loadFamily(ctx, req.Id)
	if err != nil {
		return nil, err
	}
	card, ok, err := s.readModelFindings(ctx, f)
	if err != nil {
		return nil, err
	}
	out := gen.ModelFindings{Id: f.ID, Items: []gen.ModelFinding{}, Skipped: []gen.FinderSkip{}}
	if !ok {
		return gen.GetModelFindings200JSONResponse(out), nil
	}
	out.Version = &card.Version
	for _, it := range card.Items {
		item := gen.ModelFinding{Finder: gen.FinderName(it.Finder), Text: it.Text, Chip: it.Chip, Link: it.Link, Version: &card.Version}
		if j := it.Judge; j != nil {
			item.Judge = &gen.FinderJudge{Name: j.Name, Value: j.Value, Bar: j.Bar, Passed: j.Passed}
		}
		out.Items = append(out.Items, item)
	}
	for _, sk := range card.Skipped {
		out.Skipped = append(out.Skipped, gen.FinderSkip{Finder: gen.FinderName(sk.Finder), Reason: sk.Reason})
	}
	return gen.GetModelFindings200JSONResponse(out), nil
}
