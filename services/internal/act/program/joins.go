package program

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
)

const (
	JoinNameRule    = "^[a-z][a-z0-9_]{0,30}$"
	MaxJoins        = 4
	JoinPlaceholder = DatasetPlaceholder + ":"
)

var joinNamePattern = regexp.MustCompile(JoinNameRule)

func checkJoins(r *report, s Spec) {
	if len(s.Joins) > MaxJoins {
		r.addProblem("joins", "may name at most %d datasets, found %d", MaxJoins, len(s.Joins))
	}
	for _, name := range JoinNames(s.Joins) {
		id := s.Joins[name]
		path := "joins." + name
		switch {
		case !joinNamePattern.MatchString(name):
			r.addProblem(path, "the join name must match %s", JoinNameRule)
		case !datasetPattern.MatchString(id):
			r.addProblem(path, "must name a dataset id")
		case id == s.Dataset:
			r.addProblem(path, "names the program's own dataset; use {{dataset}} instead")
		}
	}
}

func JoinNames(joins map[string]string) []string {
	names := make([]string, 0, len(joins))
	for name := range joins {
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}

func isKnownPlaceholder(name string, joins map[string]string) bool {
	if slices.Contains(knownPlaceholders, name) {
		return true
	}
	join, ok := strings.CutPrefix(name, JoinPlaceholder)
	_, declared := joins[join]
	return ok && declared
}

func checkJoinsUsed(r *report, placeholders []string, joins map[string]string) {
	for _, name := range JoinNames(joins) {
		if !slices.Contains(placeholders, JoinPlaceholder+name) {
			r.addProblem("joins."+name, "is not read by the gap SQL; use {{dataset:%s}} or remove it", name)
		}
	}
}

func checkJoinedDatasets(ctx context.Context, ds DatasetReader, joins map[string]string) ([]Problem, error) {
	var problems []Problem
	for _, name := range JoinNames(joins) {
		id := joins[name]
		if !datasetPattern.MatchString(id) {
			continue
		}
		message, err := describeJoinedDataset(ctx, ds, id)
		if err != nil {
			return nil, fmt.Errorf("check join %s: %w", name, err)
		}
		if message != "" {
			problems = append(problems, Problem{Path: "joins." + name, Message: message})
		}
	}
	return problems, nil
}

func describeJoinedDataset(ctx context.Context, ds DatasetReader, id string) (string, error) {
	d, err := dataset.ReadDataset(ctx, ds.Repo, id)
	switch {
	case errors.Is(err, dataset.ErrNotFound):
		return "dataset " + id + " does not exist", nil
	case err != nil:
		return "", err
	}
	for d.Status != dataset.StatusReady || d.Schema.Status != dataset.SchemaConfirmed {
		if d.Version <= 1 {
			return "dataset " + id + " has no READY version with a confirmed schema", nil
		}
		if d, err = ds.Repo.GetDatasetVersion(ctx, id, d.Version-1); err != nil {
			return "", fmt.Errorf("read dataset %s: %w", id, err)
		}
	}
	return "", nil
}

func ReadJoins(specYAML string) map[string]string {
	b, problems := ParseBundle([]byte(specYAML), nil)
	if len(problems) > 0 || len(b.Spec.Joins) == 0 {
		return nil
	}
	return b.Spec.Joins
}
