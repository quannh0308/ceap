package registry

import (
	"context"
	"errors"
	"fmt"
	"github.com/quannh0308/ceap/services/internal/platform/access"

	"github.com/quannh0308/ceap/services/internal/act/program"
)

type View struct {
	Name     string
	Program  string
	Champion *Version
	Versions []Version
}

func DescribeModel(ctx context.Context, r Registry, name string) (View, error) {
	versions, err := r.ListVersions(ctx, name, HistoryLimit)
	if err != nil {
		return View{}, err
	}
	if len(versions) == 0 {
		return View{}, fmt.Errorf("model %s: %w", name, ErrModelNotFound)
	}
	view := View{Name: name, Program: versions[0].Program, Versions: versions}
	champion, found, err := r.GetChampion(ctx, name)
	if err != nil {
		return View{}, err
	}
	if found {
		view.Champion = &champion
	}
	return view, nil
}

func PlanPromotion(champion *Version, candidate Version, decision string) []Version {
	if decision != StatusChampion {
		candidate.Status = StatusRejected
		return []Version{candidate}
	}
	candidate.Status = StatusChampion
	if champion == nil {
		return []Version{candidate}
	}
	retired := *champion
	retired.Status = StatusRetired
	return []Version{candidate, retired}
}

var ErrTrainingInProgress = errors.New("training_in_progress")

type Target struct {
	Program string `json:"program"`
	Dataset string `json:"dataset"`
	Unit    string `json:"unit,omitempty"`
}

type WorkflowStarter interface {
	StartTraining(ctx context.Context, name string, target Target) (string, error)
}

type ProgramLister interface {
	ListPrograms(ctx context.Context, reach access.Reach) ([]program.Version, error)
}

func StartTraining(ctx context.Context, programs ProgramLister, w WorkflowStarter, name string) (string, error) {
	target, err := FindTrainingTarget(ctx, programs, name)
	if err != nil {
		return "", err
	}
	id, err := w.StartTraining(ctx, name, target)
	if err != nil {
		return "", fmt.Errorf("start training %s: %w", name, err)
	}
	return id, nil
}

func FindTrainingTarget(ctx context.Context, programs ProgramLister, name string) (Target, error) {
	all, err := programs.ListPrograms(ctx, access.ReachOf(ctx))
	if err != nil {
		return Target{}, fmt.Errorf("find program of model %s: %w", name, err)
	}
	var best *program.Version
	var target Target
	for i := range all {
		b, _ := program.ParseBundle([]byte(all[i].SpecYAML), []byte(all[i].GapsSQL))
		if b.Spec.Rank == nil || b.Spec.Rank.Model != name || !newer(&all[i], best) {
			continue
		}
		best, target = &all[i], Target{Program: all[i].ID, Dataset: b.Spec.Dataset}
	}
	if best == nil {
		return Target{}, fmt.Errorf("model %s: %w", name, ErrModelNotFound)
	}
	return target, nil
}

func newer(v, best *program.Version) bool {
	if best == nil || v.CreatedAt.After(best.CreatedAt) {
		return true
	}
	return v.CreatedAt.Equal(best.CreatedAt) && v.ID < best.ID
}
