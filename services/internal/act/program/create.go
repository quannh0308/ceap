package program

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
)

var (
	ErrInvalidProgram = errors.New("invalid program")
	ErrTooLarge       = errors.New("the spec or the gap SQL is over its size limit")
)

type ProblemsError struct {
	Problems []Problem
}

func (e *ProblemsError) Error() string {
	if len(e.Problems) == 1 {
		return "1 problem"
	}
	return fmt.Sprintf("%d problems", len(e.Problems))
}

func (e *ProblemsError) Unwrap() error { return ErrInvalidProgram }

type Submission struct {
	SpecYAML string
	GapsSQL  string
	Actor    string
	Stage    string
	Now      time.Time
	Apps     InstalledApps
}

type Created struct {
	Version  Version
	New      bool
	Warnings []Warning
}

func CreateProgram(ctx context.Context, st Store, ds DatasetReader, sub Submission) (Created, error) {
	if sub.Actor == "" {
		return Created{}, dataset.ErrNoActor
	}
	if len(sub.SpecYAML) > MaxSpecBytes || len(sub.GapsSQL) > MaxGapsSQLBytes {
		return Created{}, ErrTooLarge
	}
	b, warnings, err := validateSubmission(ctx, ds, sub)
	if err != nil {
		return Created{}, err
	}
	next := Version{
		ID: b.Spec.Program, Version: 1, Hash: HashBundle(b), SpecYAML: b.SpecYAML, GapsSQL: b.GapsSQL,
		DatasetID: b.Spec.Dataset, CreatedBy: sub.Actor, CreatedAt: sub.Now.UTC().Truncate(time.Second),
	}
	latest, err := st.GetLatestProgram(ctx, next.ID)
	switch {
	case errors.Is(err, ErrProgramNotFound):
	case err != nil:
		return Created{}, fmt.Errorf("create program %s: %w", next.ID, err)
	case latest.Hash == next.Hash:
		return Created{Version: latest, Warnings: warnings}, nil
	default:
		next.Version = latest.Version + 1
	}
	if err := st.PutProgramVersion(ctx, next); err != nil {
		return Created{}, fmt.Errorf("create program %s: %w", next.ID, err)
	}
	return Created{Version: next, New: true, Warnings: warnings}, nil
}

func validateSubmission(ctx context.Context, ds DatasetReader, sub Submission) (Bundle, []Warning, error) {
	b, problems := ParseBundle([]byte(sub.SpecYAML), []byte(sub.GapsSQL))
	if len(problems) > 0 {
		return Bundle{}, nil, &ProblemsError{Problems: problems}
	}
	problems, warnings := ValidateRules(b)
	if len(problems) == 0 {
		if err := CheckJobs(b.Spec, sub.Stage); err != nil {
			return Bundle{}, nil, err
		}
	}
	appProblems, err := ValidateAppRefs(ctx, b.Spec, sub.Apps)
	if err != nil {
		return Bundle{}, nil, err
	}
	_, schemaProblems, err := checkDataset(ctx, ds, b)
	if err != nil {
		return Bundle{}, nil, err
	}
	joinProblems, err := checkJoinedDatasets(ctx, ds, b.Spec.Joins)
	if err != nil {
		return Bundle{}, nil, err
	}
	if problems = sortProblems(slices.Concat(problems, appProblems, schemaProblems, joinProblems)); len(problems) > 0 {
		return Bundle{}, nil, &ProblemsError{Problems: problems}
	}
	return b, warnings, nil
}
