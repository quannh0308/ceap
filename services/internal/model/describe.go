package model

import (
	"context"
	"fmt"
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
