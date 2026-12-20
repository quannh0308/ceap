package api

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/platform/access"
	"github.com/quannh0308/ceap/services/internal/understand/business"
	"github.com/quannh0308/ceap/services/internal/understand/cube"
	"github.com/quannh0308/ceap/services/internal/understand/finders"
	"github.com/quannh0308/ceap/services/internal/understand/timeline"
)

// FinderPicker answers the understand-with-models machine's PickFinders state and the catch-up's candidate list.
type FinderPicker interface {
	PickFinders(ctx context.Context, e CubePlanEvent) (finders.Picked, error)
	UnderstandCandidates(ctx context.Context) ([]finders.Candidate, error)
}

type findersEvent struct {
	PickFinders          *CubePlanEvent `json:"pickFinders"`
	UnderstandCandidates string         `json:"understandCandidates"`
}

// routeFinders answers the two finder requests with their result; handled is false for any other event.
func routeFinders(ctx context.Context, raw json.RawMessage, runs ScheduledRunner) (result any, handled bool, err error) {
	var e findersEvent
	picker, ok := runs.(FinderPicker)
	if !ok || json.Unmarshal(raw, &e) != nil {
		return nil, false, nil
	}
	switch {
	case e.PickFinders != nil:
		out, err := picker.PickFinders(ctx, *e.PickFinders)
		return out, true, err
	case e.UnderstandCandidates != "":
		out, err := picker.UnderstandCandidates(ctx)
		return out, true, err
	}
	return nil, false, nil
}

// PickFinders applies the shape rules to one version, with the cell count of its cube when one was built.
func (s *Server) PickFinders(ctx context.Context, e CubePlanEvent) (finders.Picked, error) {
	if err := dataset.ValidateDatasetID(e.ID); err != nil {
		return finders.Picked{}, err
	}
	s.beginStep(ctx, s.memberVersions(ctx, cmp.Or(e.Family, e.ID)), timeline.StepModels, cmp.Or(e.Trigger, timeline.TriggerEvent))
	t, err := business.LoadVersion(ctx, s.cubeSources(), e.ID, e.Version)
	if err != nil {
		return finders.Picked{}, err
	}
	p, _ := cube.BuildPlan(t)
	var cells int64
	if s.deps.Home.Blobs != nil {
		st, found, err := cube.ReadState(ctx, s.deps.Home.Blobs, e.ID, e.Version)
		if err != nil {
			return finders.Picked{}, err
		}
		if found {
			cells = st.Cells
		}
	}
	picked := finders.Pick(finders.Input{Table: t, Plan: p, Cells: cells})
	if e.Family != "" && e.Family != e.ID {
		if picked.FamilyProfile, err = s.familyProfile(ctx, e.Family, e.ID); err != nil {
			return finders.Picked{}, err
		}
	}
	return picked, nil
}

// familyProfile plans the profile of a family's customer table when its story reads another table; none when the
// family has no such table.
func (s *Server) familyProfile(ctx context.Context, family, story string) (*finders.FamilyProfile, error) {
	f, _, err := s.loadFamily(ctx, family)
	if errors.Is(err, dataset.ErrNotFound) || errors.Is(err, business.ErrNoReadyVersion) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var labels []string
	for i := range f.Labels {
		l := &f.Labels[i]
		if l.Dataset == f.Group.Main && !slices.Contains(labels, l.Column) {
			labels = append(labels, l.Column)
		}
	}
	if p, ok := cube.BuildPlan(f.Table(f.Group.Main)); ok && p.Outcome != "" && !slices.Contains(labels, p.Outcome) {
		labels = append(labels, p.Outcome)
	}
	fp, _ := finders.CustomerFamilyProfile(f.Group, story, labels)
	return fp, nil
}

// UnderstandCandidates is the story version of every ready family with its cube state, the list the catch-up reads.
func (s *Server) UnderstandCandidates(ctx context.Context) ([]finders.Candidate, error) {
	out := []finders.Candidate{}
	if s.deps.Catalog == nil || s.deps.Home.Blobs == nil {
		return out, nil
	}
	mains, err := s.readyFamilies(ctx)
	if err != nil {
		return nil, err
	}
	loaded, err := s.loadedTimes(ctx)
	if err != nil {
		return nil, err
	}
	for _, id := range mains {
		c, ok, err := s.candidate(ctx, id)
		if err != nil {
			return nil, err
		}
		if ok {
			c.Loaded = loaded[c.Dataset]
			out = append(out, c)
		}
	}
	return out, nil
}

func (s *Server) candidate(ctx context.Context, id string) (finders.Candidate, bool, error) {
	f, _, err := s.loadFamily(ctx, id)
	if errors.Is(err, dataset.ErrNotFound) || errors.Is(err, business.ErrNoReadyVersion) {
		return finders.Candidate{}, false, nil
	}
	if err != nil {
		return finders.Candidate{}, false, err
	}
	p, ok, err := s.storyMember(ctx, f)
	if err != nil || !ok {
		return finders.Candidate{}, false, err
	}
	st, found, err := cube.ReadState(ctx, s.deps.Home.Blobs, p.Dataset, p.Version)
	if err != nil {
		return finders.Candidate{}, false, err
	}
	state := finders.CubeNone
	if found {
		state = st.Status
	}
	return finders.Candidate{Family: f.ID, Dataset: p.Dataset, Version: p.Version, Cube: state, CubeAt: st.At}, true, nil
}

func (s *Server) loadedTimes(ctx context.Context) (map[string]time.Time, error) {
	datasets, err := s.deps.Catalog.ListDatasets(ctx, access.ReachOf(ctx))
	if err != nil {
		return nil, err
	}
	out := make(map[string]time.Time, len(datasets))
	for i := range datasets {
		out[datasets[i].ID] = datasets[i].UpdatedAt
	}
	return out, nil
}
