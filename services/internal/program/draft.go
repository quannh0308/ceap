package program

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/quannh0308/ceap/services/internal/dataset"
	"github.com/quannh0308/ceap/services/internal/llm"
)

const (
	MaxGoalLength      = 500
	TemplateRule       = "^[a-z][a-z0-9-]{2,39}$"
	SubjectPlaceholder = "{{subject}}"
	draftAttempts      = 2
	templateSpecFile   = "program.yaml"
)

var (
	ErrDraftFailed  = errors.New("the model reply was not a usable program draft")
	templatePattern = regexp.MustCompile(TemplateRule)
)

type DraftRequest struct {
	DatasetID string
	Template  string
	Goal      string
}

type Draft struct {
	SpecYAML string
	GapsSQL  string
	Problems []Problem
	Warnings []Warning
}

type draftParts struct {
	bundle   Bundle
	problems []Problem
	parsed   bool
}

type Drafter interface {
	DraftSpec(ctx context.Context, p llm.Prompt) (llm.DraftReply, error)
}

func DraftProgram(ctx context.Context, req DraftRequest, ds DatasetReader, d Drafter, tpl fs.FS) (Draft, error) {
	if err := validateDraftRequest(req); err != nil {
		return Draft{}, err
	}
	confirmed, err := ReadConfirmedDataset(ctx, ds, req.DatasetID)
	if err != nil {
		return Draft{}, err
	}
	var parts draftParts
	if req.Template != "" {
		parts, err = fillTemplate(tpl, req.Template, confirmed)
	} else {
		parts, err = askDrafter(ctx, ds, d, confirmed, req.Goal)
	}
	if err != nil {
		return Draft{}, err
	}
	b := parts.bundle
	draft := Draft{SpecYAML: b.SpecYAML, GapsSQL: b.GapsSQL, Problems: slices.Clone(parts.problems), Warnings: []Warning{}}
	if !parts.parsed {
		return draft, nil
	}
	rules, warnings := ValidateRules(b)
	draft.Problems = sortProblems(slices.Concat(parts.problems, rules, ValidateAgainstSchema(b, confirmed.Dataset.Schema, confirmed.Columns)))
	draft.Warnings = append(draft.Warnings, warnings...)
	return draft, nil
}

func validateDraftRequest(req DraftRequest) error {
	switch {
	case (req.Template == "") == (req.Goal == ""):
		return &dataset.FieldError{Field: "template", Reason: "set either template or goal"}
	case req.Template != "" && !templatePattern.MatchString(req.Template):
		return &dataset.FieldError{Field: "template", Reason: "must match " + TemplateRule}
	case utf8.RuneCountInString(req.Goal) > MaxGoalLength:
		return &dataset.FieldError{Field: "goal", Reason: fmt.Sprintf("must be at most %d characters", MaxGoalLength)}
	}
	return nil
}

func fillTemplate(tpl fs.FS, name string, c ConfirmedDataset) (draftParts, error) {
	raw, err := fs.ReadFile(tpl, path.Join(name, templateSpecFile))
	if errors.Is(err, fs.ErrNotExist) {
		return draftParts{}, &dataset.FieldError{Field: "template", Reason: "unknown template " + name}
	}
	if err != nil {
		return draftParts{}, fmt.Errorf("read template %s: %w", name, err)
	}
	spec, problems := parseSpec(raw)
	if len(problems) > 0 {
		return draftParts{}, fmt.Errorf("read template %s: %s: %s", name, problems[0].Path, problems[0].Message)
	}
	sql, err := fs.ReadFile(tpl, path.Join(name, spec.Gaps))
	if err != nil {
		return draftParts{}, fmt.Errorf("read template %s: %w", name, err)
	}
	key := c.Dataset.Schema.EntityKey
	if len(key) != 1 {
		problems = append(problems, Problem{Path: "subject", Message: fmt.Sprintf(
			"the entity key has %d columns (%s); a subject is one column, so pick one", len(key), strings.Join(key, ", "))})
	}
	if len(key) > 0 {
		spec.Subject = key[0]
	}
	spec.Dataset = c.Dataset.ID
	b, err := buildBundle(spec, strings.ReplaceAll(string(sql), SubjectPlaceholder, spec.Subject))
	return draftParts{bundle: b, problems: problems, parsed: true}, err
}

func buildBundle(spec Spec, gapsSQL string) (Bundle, error) {
	out, err := MarshalSpec(spec)
	if err != nil {
		return Bundle{}, err
	}
	return Bundle{Spec: spec, SpecYAML: string(out), GapsSQL: gapsSQL}, nil
}
