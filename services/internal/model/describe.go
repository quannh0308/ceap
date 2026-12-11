package model

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/quannh0308/ceap/services/internal/program"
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

type WorkflowStarter interface {
	StartTraining(ctx context.Context, name, program string) (string, error)
}

type ProgramLister interface {
	ListPrograms(ctx context.Context) ([]program.Version, error)
}

func StartTraining(ctx context.Context, r Registry, programs ProgramLister, w WorkflowStarter, name string) (string, error) {
	owner, err := findOwner(ctx, r, programs, name)
	if err != nil {
		return "", err
	}
	id, err := w.StartTraining(ctx, name, owner)
	if err != nil {
		return "", fmt.Errorf("start training %s: %w", name, err)
	}
	return id, nil
}

func findOwner(ctx context.Context, r Registry, programs ProgramLister, name string) (string, error) {
	versions, err := r.ListVersions(ctx, name, 1)
	if err != nil {
		return "", err
	}
	if len(versions) > 0 {
		return versions[0].Program, nil
	}
	return FindRankingProgram(ctx, programs, name)
}

func FindRankingProgram(ctx context.Context, programs ProgramLister, name string) (string, error) {
	all, err := programs.ListPrograms(ctx)
	if err != nil {
		return "", fmt.Errorf("find program of model %s: %w", name, err)
	}
	var owners []string
	for i := range all {
		b, _ := program.ParseBundle([]byte(all[i].SpecYAML), []byte(all[i].GapsSQL))
		if b.Spec.Rank != nil && b.Spec.Rank.Model == name {
			owners = append(owners, all[i].ID)
		}
	}
	if len(owners) == 0 {
		return "", fmt.Errorf("model %s: %w", name, ErrModelNotFound)
	}
	slices.Sort(owners)
	return owners[0], nil
}
