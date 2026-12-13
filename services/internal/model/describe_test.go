package model

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/quannh0308/ceap/services/internal/program"
)

type fakeVersions map[string][]Version

func (f fakeVersions) GetChampion(context.Context, string) (Version, bool, error) {
	return Version{}, false, nil
}

func (f fakeVersions) ListVersions(_ context.Context, name string, _ int) ([]Version, error) {
	return f[name], nil
}

type fakePrograms struct {
	versions []program.Version
	err      error
}

func (f fakePrograms) ListPrograms(context.Context) ([]program.Version, error) {
	return f.versions, f.err
}

type recordingStarter struct{ target Target }

func (r *recordingStarter) StartTraining(_ context.Context, name string, target Target) (string, error) {
	r.target = target
	return "exec-" + name, nil
}

func ranked(id, dataset string, day int) program.Version {
	spec := "program: " + id + "\ndataset: " + dataset + "\nrank:\n  model: response-propensity\n"
	return program.Version{ID: id, SpecYAML: spec, CreatedAt: time.Date(2026, 12, day, 0, 0, 0, 0, time.UTC)}
}

func listRanked(versions ...program.Version) fakePrograms {
	return fakePrograms{versions: append(versions, program.Version{ID: "catalog-fill", SpecYAML: "program: catalog-fill\n"})}
}

func TestStartTrainingReadsTheDatasetOfTheProgramItTrainsFor(t *testing.T) {
	cases := []struct {
		name     string
		programs fakePrograms
		want     Target
		wantErr  error
	}{
		{"one ranking program", listRanked(ranked("review-request", "olist", 1)), Target{Program: "review-request", Dataset: "olist"}, nil},
		{"the newest ranking program wins", listRanked(ranked("review-request", "olist", 1), ranked("smoke-review-1", "smoke_olist_1", 9)), Target{Program: "smoke-review-1", Dataset: "smoke_olist_1"}, nil},
		{"same day picks the first id", listRanked(ranked("b-review", "b", 1), ranked("a-review", "a", 1)), Target{Program: "a-review", Dataset: "a"}, nil},
		{"no program ranks with it", listRanked(), Target{}, ErrModelNotFound},
		{"program list fails", fakePrograms{err: errors.New("boom")}, Target{}, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			starter := &recordingStarter{}
			_, err := StartTraining(context.Background(), tc.programs, starter, "response-propensity")
			if tc.want == (Target{}) && err == nil {
				t.Fatal("want an error")
			}
			if tc.wantErr != nil && !errors.Is(err, tc.wantErr) {
				t.Fatalf("err %v, want %v", err, tc.wantErr)
			}
			if tc.want != (Target{}) && (err != nil || starter.target != tc.want) {
				t.Fatalf("target %+v err %v, want %+v", starter.target, err, tc.want)
			}
		})
	}
}
