package program

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/understand/story"
)

var ErrSchemaNotConfirmed = errors.New("the dataset has no version with a confirmed schema")

type DatasetReader struct {
	Repo     dataset.Repository
	Profiles dataset.ProfileReader
	Sampler  story.RowSampler
}

type ConfirmedDataset struct {
	Dataset dataset.Dataset
	Columns []dataset.ColumnProfile
}

func ReadConfirmedDataset(ctx context.Context, ds DatasetReader, id string) (ConfirmedDataset, error) {
	d, err := dataset.ReadDataset(ctx, ds.Repo, id)
	if err != nil {
		return ConfirmedDataset{}, err
	}
	for d.Schema.Status != dataset.SchemaConfirmed {
		if d.Version <= 1 {
			return ConfirmedDataset{}, fmt.Errorf("dataset %s: %w", id, ErrSchemaNotConfirmed)
		}
		if d, err = ds.Repo.GetDatasetVersion(ctx, id, d.Version-1); err != nil {
			return ConfirmedDataset{}, fmt.Errorf("read dataset %s: %w", id, err)
		}
	}
	cols, err := ds.Profiles.ReadProfile(ctx, id, d.Version)
	if err != nil {
		return ConfirmedDataset{}, fmt.Errorf("read profile %s version %d: %w", id, d.Version, err)
	}
	return ConfirmedDataset{Dataset: d, Columns: dataset.MaskProfile(cols, d.Schema)}, nil
}

func ValidateAgainstSchema(b Bundle, s dataset.Schema, cols []dataset.ColumnProfile) []Problem {
	var problems []Problem
	if s.Status != dataset.SchemaConfirmed {
		problems = append(problems, Problem{Path: "dataset", Message: "has no confirmed schema"})
	}
	hasColumn := func(name string) bool {
		return slices.ContainsFunc(cols, func(c dataset.ColumnProfile) bool { return c.Name == name })
	}
	if b.Spec.Subject != "" && !hasColumn(b.Spec.Subject) {
		problems = append(problems, Problem{Path: "subject", Message: "is not a column of dataset " + b.Spec.Dataset})
	}
	return problems
}

func checkDataset(ctx context.Context, ds DatasetReader, b Bundle) (ConfirmedDataset, []Problem, error) {
	if !datasetPattern.MatchString(b.Spec.Dataset) {
		return ConfirmedDataset{}, nil, nil
	}
	confirmed, err := ReadConfirmedDataset(ctx, ds, b.Spec.Dataset)
	if errors.Is(err, dataset.ErrNotFound) {
		return ConfirmedDataset{}, []Problem{{Path: "dataset", Message: "dataset " + b.Spec.Dataset + " does not exist"}}, nil
	}
	if err != nil {
		return ConfirmedDataset{}, nil, err
	}
	return confirmed, ValidateAgainstSchema(b, confirmed.Dataset.Schema, confirmed.Columns), nil
}
