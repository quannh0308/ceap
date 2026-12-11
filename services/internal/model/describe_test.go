package model

import (
	"context"
	"errors"
	"testing"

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

type recordingStarter struct{ program string }

func (r *recordingStarter) StartTraining(_ context.Context, name, owner string) (string, error) {
	r.program = owner
	return "exec-" + name, nil
}

func listRanked(ids ...string) fakePrograms {
	out := fakePrograms{}
	for _, id := range ids {
		spec := "program: " + id + "\nrank:\n  model: response-propensity\n"
		out.versions = append(out.versions, program.Version{ID: id, SpecYAML: spec})
	}
	out.versions = append(out.versions, program.Version{ID: "catalog-fill", SpecYAML: "program: catalog-fill\n"})
	return out
}

func TestStartTrainingPicksTheOwner(t *testing.T) {
	cases := []struct {
		name     string
		versions fakeVersions
		programs fakePrograms
		want     string
		wantErr  error
	}{
		{"from the newest version", fakeVersions{"response-propensity": {{Version: 1, Program: "old-owner"}}}, listRanked("review-request"), "old-owner", nil},
		{"first training finds the ranking program", fakeVersions{}, listRanked("smoke-review-1", "review-request"), "review-request", nil},
		{"no program ranks with it", fakeVersions{}, listRanked(), "", ErrModelNotFound},
		{"program list fails", fakeVersions{}, fakePrograms{err: errors.New("boom")}, "", nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			starter := &recordingStarter{}
			_, err := StartTraining(context.Background(), tc.versions, tc.programs, starter, "response-propensity")
			if tc.want == "" && err == nil {
				t.Fatal("want an error")
			}
			if tc.wantErr != nil && !errors.Is(err, tc.wantErr) {
				t.Fatalf("err %v, want %v", err, tc.wantErr)
			}
			if tc.want != "" && (err != nil || starter.program != tc.want) {
				t.Fatalf("program %q err %v, want %q", starter.program, err, tc.want)
			}
		})
	}
}
