// Package story proposes what a dataset means from its profile and sample, and words its facts and story.
package story

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/ingest/personal"
	"github.com/quannh0308/ceap/services/internal/platform/llm"
	"github.com/quannh0308/ceap/services/internal/understand/check"
	"github.com/quannh0308/ceap/services/internal/understand/need"
)

type RowSampler interface {
	SampleRows(ctx context.Context, d dataset.Dataset, n int) (dataset.Sample, error)
}

type Labeler interface {
	LabelSchema(ctx context.Context, p llm.Prompt) (llm.SchemaLabels, error)
}

type ProposeDeps struct {
	Repo     dataset.Repository
	Profiles dataset.ProfileReader
	Sampler  RowSampler
	Labeler  Labeler
	Logger   *slog.Logger
	Findings check.FindingReader
	Checks   check.Store
	Counter  dataset.RuleCounter
	Apps     []string
	Needs    NeedSaver
	Personal dataset.PersonalReader
}

type NeedSaver interface {
	ListNeeds(ctx context.Context, datasetID string) ([]need.Need, []need.Request, error)
	PutNeed(ctx context.Context, datasetID string, n need.Need) error
}

func ProposeSchema(ctx context.Context, d ProposeDeps, id string, version int) (dataset.Schema, error) {
	v, err := d.Repo.GetDatasetVersion(ctx, id, version)
	if err != nil {
		return dataset.Schema{}, fmt.Errorf("propose schema %s version %d: %w", id, version, err)
	}
	if v.Status != dataset.StatusReady {
		return dataset.Schema{}, &dataset.StatusError{ID: id, Version: version, Status: v.Status, Err: dataset.ErrNotReady}
	}
	cols, err := d.Profiles.ReadProfile(ctx, id, version)
	if err != nil {
		return dataset.Schema{}, fmt.Errorf("propose schema %s version %d: %w", id, version, err)
	}
	schema, changed, err := reusePreviousSchema(ctx, d, id, version, cols)
	if err != nil {
		return dataset.Schema{}, err
	}
	if schema.Status == "" {
		if schema, err = proposeFreshSchema(ctx, d, v, cols); err != nil {
			return dataset.Schema{}, err
		}
	}
	if len(changed) > 0 {
		schema.Reasons = append(schema.Reasons, "changed since the confirmed schema: "+strings.Join(changed, ", "))
	}
	if err := d.Repo.PutSchema(ctx, id, version, schema); err != nil {
		return dataset.Schema{}, fmt.Errorf("propose schema %s version %d: %w", id, version, err)
	}
	d.Logger.InfoContext(ctx, "schema proposed", "dataset", id, "version", version,
		"schemaStatus", schema.Status, "source", schema.Source, "piiColumns", len(schema.PIIColumns))
	return schema, nil
}

func reusePreviousSchema(ctx context.Context, d ProposeDeps, id string, version int, cols []dataset.ColumnProfile) (dataset.Schema, []string, error) {
	if version <= 1 {
		return dataset.Schema{}, nil, nil
	}
	prev, err := d.Repo.GetDatasetVersion(ctx, id, version-1)
	if errors.Is(err, dataset.ErrNotFound) {
		return dataset.Schema{}, nil, nil
	}
	if err != nil {
		return dataset.Schema{}, nil, fmt.Errorf("propose schema %s: read version %d: %w", id, version-1, err)
	}
	if prev.Schema.Status != dataset.SchemaConfirmed {
		return dataset.Schema{}, nil, nil
	}
	prevCols, err := d.Profiles.ReadProfile(ctx, id, version-1)
	if err != nil {
		return dataset.Schema{}, nil, fmt.Errorf("propose schema %s: read profile %d: %w", id, version-1, err)
	}
	schema, changed := dataset.ReuseSchema(prev.Schema, prevCols, cols)
	return schema, changed, nil
}

func proposeFreshSchema(ctx context.Context, d ProposeDeps, v dataset.Dataset, cols []dataset.ColumnProfile) (dataset.Schema, error) {
	sample, err := d.Sampler.SampleRows(ctx, v, llm.MaxSampleRows)
	if err != nil {
		return dataset.Schema{}, fmt.Errorf("propose schema %s version %d: %w", v.ID, v.Version, err)
	}
	rules := dataset.BuildRuleProposal(cols, sample)
	pii := make([]string, len(rules.PII))
	for i, h := range rules.PII {
		pii[i] = h.Column
	}
	in := BuildPromptInput(cols, sample, pii)
	findings := d.readFindings(ctx, v)
	uses := chooseUses(v, cols, pii, rules.SuggestedKey, findings)
	facts, err := json.Marshal(BuildFacts(v, cols, pii, findings, d.Apps, uses))
	if err != nil {
		return dataset.Schema{}, fmt.Errorf("propose schema %s version %d: %w", v.ID, v.Version, err)
	}
	in.Facts = json.RawMessage(facts)
	labels, reason := askLabeler(ctx, d, in)
	schema := dataset.MergeProposal(rules, labels, reason == "")
	dataset.ApplyPersonal(&schema, d.readPersonal(ctx, v))
	if reason != "" {
		schema.Reasons = append(schema.Reasons, reason)
		return schema, nil
	}
	GroundStory(&schema, string(facts))
	schema.GoodFor = check.MatchUses(schema.GoodFor, uses)
	d.saveProposedChecks(ctx, v, cols, findings, labels.Checks)
	d.saveProposedNeeds(ctx, v.ID, cols, labels.Needs)
	return schema, nil
}

func chooseUses(v dataset.Dataset, cols []dataset.ColumnProfile, pii, key []string, findings []check.Finding) []check.Use {
	failing := check.SelectFailing(findings)
	if len(v.Schema.EntityKey) > 0 {
		key = v.Schema.EntityKey
	}
	c := check.Context{RowNoun: v.Schema.RowNoun, PIIColumns: pii, KeyColumns: key, Cancellation: check.FindCancellations(failing)}
	return check.ChooseUses(failing, c, ListColumnNames(cols, v.Schema))
}

func askLabeler(ctx context.Context, d ProposeDeps, in llm.PromptInput) (labels llm.SchemaLabels, reason string) {
	p, err := llm.BuildSchemaPrompt(in)
	if err != nil {
		return llm.SchemaLabels{}, "the prompt was not sent: it is over the row or size limit"
	}
	labels, err = d.Labeler.LabelSchema(ctx, p)
	switch {
	case err == nil:
		return labels, ""
	case errors.Is(err, llm.ErrBadOutput):
		return llm.SchemaLabels{}, "the llm answer did not match the tool schema; used the rules"
	case errors.Is(err, context.DeadlineExceeded):
		return llm.SchemaLabels{}, "the llm call timed out; used the rules"
	default:
		d.Logger.WarnContext(ctx, "schema labeling failed", "error", err)
		return llm.SchemaLabels{}, "the llm call failed; used the rules"
	}
}

func BuildPromptInput(cols []dataset.ColumnProfile, s dataset.Sample, pii []string) llm.PromptInput {
	in := llm.PromptInput{Columns: make([]llm.Column, len(cols))}
	order := make([]int, len(cols))
	for i := range cols {
		c := &cols[i]
		order[i] = slices.Index(s.Columns, c.Name)
		in.Columns[i] = convertColumn(*c, c.Masked || slices.Contains(pii, c.Name))
	}
	for _, row := range s.Rows {
		aligned := make([]string, len(cols))
		for i, j := range order {
			if j >= 0 && j < len(row) {
				aligned[i] = row[j]
			}
		}
		in.Rows = append(in.Rows, aligned)
	}
	return in
}

func convertColumn(c dataset.ColumnProfile, pii bool) llm.Column {
	out := llm.Column{
		Name: c.Name, Type: c.Type, RowCount: c.RowCount, NullCount: c.NullCount, DistinctCount: c.DistinctCount,
		Min: c.Min, Max: c.Max, PII: pii,
		Safe: !pii && (c.Type == "string" || c.Type == "boolean") && c.DistinctCount <= llm.MaxSafeDistinct,
	}
	if c.Mean != nil {
		mean := strconv.FormatFloat(*c.Mean, 'g', 6, 64)
		out.Mean = &mean
	}
	for _, t := range c.TopValues {
		out.TopValues = append(out.TopValues, t.Value)
	}
	return out
}

func RefreshStory(ctx context.Context, d ProposeDeps, id string, version int) (dataset.Schema, error) {
	v, err := d.Repo.GetDatasetVersion(ctx, id, version)
	if err != nil {
		return dataset.Schema{}, fmt.Errorf("refresh story %s version %d: %w", id, version, err)
	}
	cols, err := d.Profiles.ReadProfile(ctx, id, version)
	if err != nil {
		return dataset.Schema{}, fmt.Errorf("refresh story %s version %d: %w", id, version, err)
	}
	fresh, err := proposeFreshSchema(ctx, d, v, cols)
	if err != nil {
		return dataset.Schema{}, err
	}
	if fresh.Source != dataset.SourceLLM {
		return v.Schema, fmt.Errorf("refresh story %s version %d: %w", id, version, llm.ErrLabelFailed)
	}
	schema := v.Schema
	schema.Summary, schema.About, schema.GoodFor = fresh.Summary, fresh.About, fresh.GoodFor
	if len(fresh.Reasons) > 0 {
		schema.Reasons = fresh.Reasons
	}
	if schema.RowNoun == "" {
		schema.RowNoun = fresh.RowNoun
	}
	schema.Meanings = addMissing(schema.Meanings, fresh.Meanings)
	if err := d.Repo.PutSchema(ctx, id, version, schema); err != nil {
		return dataset.Schema{}, fmt.Errorf("refresh story %s version %d: %w", id, version, err)
	}
	return schema, nil
}

// addMissing gives the columns with no meaning the fresh proposal's meaning; a meaning the owner confirmed stays.
func addMissing(kept, fresh map[string]string) map[string]string {
	out := maps.Clone(kept)
	if out == nil {
		out = map[string]string{}
	}
	for c, m := range fresh {
		if out[c] == "" {
			out[c] = m
		}
	}
	return out
}

func (d ProposeDeps) saveProposedNeeds(ctx context.Context, id string, cols []dataset.ColumnProfile, proposed []llm.ProposedNeed) {
	if d.Needs == nil || len(proposed) == 0 {
		return
	}
	existing, _, err := d.Needs.ListNeeds(ctx, id)
	if err != nil {
		d.Logger.WarnContext(ctx, "list needs", "dataset", id, "error", err)
		return
	}
	in := make([]need.Proposal, len(proposed))
	for i, p := range proposed {
		in[i] = need.Proposal{What: p.What, Why: p.Why, Column: p.Column, Type: p.Type}
	}
	columns := make([]need.Column, len(cols))
	for i := range cols {
		columns[i] = need.Column{Name: cols[i].Name}
	}
	fresh := need.ProposeNeeds(in, columns, existing)
	for i := range fresh {
		if err := d.Needs.PutNeed(ctx, id, fresh[i]); err != nil {
			d.Logger.WarnContext(ctx, "put proposed need", "dataset", id, "error", err)
		}
	}
}

func (d ProposeDeps) readPersonal(ctx context.Context, v dataset.Dataset) []personal.Finding {
	if d.Personal == nil {
		return nil
	}
	found, err := d.Personal.ReadPersonal(ctx, v.ID, v.Version)
	if err != nil {
		d.Logger.WarnContext(ctx, "read personal columns", "dataset", v.ID, "error", err)
		return nil
	}
	return found
}
