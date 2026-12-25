package program

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"unicode/utf8"

	"go.yaml.in/yaml/v4"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/platform/llm"
	"github.com/quannh0308/ceap/services/internal/understand/story"
)

const fence = "```"

func buildDraftSystemText() string {
	return "You write one CEAP program for one dataset: a YAML spec and one gap SQL query. " +
		"You see the dataset id, the goal, the confirmed schema, a column profile and at most 20 sample rows. " +
		"Masked values replace each letter with a or A and each digit with #.\n" +
		"The spec has these keys: program (a name that matches " + ProgramRule + "), dataset (the dataset id), " +
		"gaps (gaps.sql), subject (one column that names what a gap is about), eligibility (exclude: names of boolean " +
		"columns the SQL returns, true means the gap is not eligible; cooldown_days), actions (a list; kind is one of " +
		strings.Join(ActionKinds, ", ") + "; auto_fill needs method " + strings.Join(AutoFillMethods, ", ") +
		" and may set min_confidence from 0 to 1; ask needs who and a channel from " + strings.Join(AskChannels, ", ") +
		"), choose (" + DefaultChoose + "), arbitration (priority from 0 to 100; budget keys from " +
		strings.Join(BudgetKeys, ", ") + " with positive numbers), holdout (from 0.01 to 0.5), success (one of " +
		strings.Join(SuccessMetrics, ", ") + ").\n" +
		"The SQL is one SELECT or WITH statement. It reads the table {{dataset}}, may use {{run_day}} as a yyyy-mm-dd date, " +
		"never writes data, and returns one row per gap with the columns subject, field, an optional detail of at most " +
		"200 characters, and one boolean column for each eligibility.exclude name. It runs in Spark SQL and Athena, so " +
		"use only functions both accept and write date arithmetic as date '{{run_day}}' - INTERVAL '30' DAY.\n" +
		"Answer with exactly two fenced blocks, first ```yaml and then ```sql, and nothing else."
}

func BuildDraftPrompt(in llm.PromptInput, d dataset.Dataset, goal string) (llm.Prompt, error) {
	if len(in.Rows) > llm.MaxSampleRows {
		return llm.Prompt{}, fmt.Errorf("build draft prompt: %d rows: %w", len(in.Rows), llm.ErrTooManyRows)
	}
	masked := llm.MaskColumns(in)
	body := map[string]any{
		"datasetId": d.ID,
		"goal":      llm.CleanText(goal, MaxGoalLength),
		"schema": map[string]any{
			"entityKey": d.Schema.EntityKey, "timeColumn": d.Schema.TimeColumn,
			"piiColumns": d.Schema.PIIColumns, "meanings": d.Schema.Meanings,
		},
		"columns": llm.DescribeColumns(masked.Columns),
		"rows":    masked.Rows,
	}
	user, err := json.Marshal(body)
	if err != nil {
		return llm.Prompt{}, fmt.Errorf("build draft prompt: %w", err)
	}
	p := llm.Prompt{System: buildDraftSystemText(), User: string(user)}
	for _, c := range masked.Columns {
		p.Columns = append(p.Columns, c.Name)
	}
	if n := utf8.RuneCountInString(p.System) + utf8.RuneCountInString(p.User); n > llm.MaxPromptChars {
		return llm.Prompt{}, fmt.Errorf("build draft prompt: %d characters: %w", n, llm.ErrPromptTooLong)
	}
	return p, nil
}

func askDrafter(ctx context.Context, ds DatasetReader, d Drafter, c ConfirmedDataset, goal string) (draftParts, error) {
	sample, err := ds.Sampler.SampleRows(ctx, c.Dataset, llm.MaxSampleRows)
	if err != nil {
		return draftParts{}, fmt.Errorf("draft program for %s: %w", c.Dataset.ID, err)
	}
	pii := append([]string{}, c.Dataset.Schema.PIIColumns...)
	for _, hit := range dataset.DetectPIIColumns(c.Columns, sample) {
		pii = append(pii, hit.Column)
	}
	p, err := BuildDraftPrompt(story.BuildPromptInput(c.Columns, sample, pii), c.Dataset, goal)
	if err != nil {
		return draftParts{}, fmt.Errorf("draft program for %s: %w", c.Dataset.ID, err)
	}
	for range draftAttempts {
		reply, err := d.DraftSpec(ctx, p)
		if err != nil {
			return draftParts{}, fmt.Errorf("draft program for %s: %w", c.Dataset.ID, err)
		}
		parts, reason := readDraftReply(reply.Text, c.Dataset.ID)
		if reason == "" {
			return parts, nil
		}
		p.User += "\n\nYour last answer could not be used: " + reason +
			". Answer again with exactly one ```yaml block and one ```sql block."
	}
	return draftParts{}, fmt.Errorf("draft program for %s: %w", c.Dataset.ID, ErrDraftFailed)
}

func readDraftReply(text, datasetID string) (parts draftParts, reason string) {
	specYAML, okSpec := extractBlock(text, "yaml", "yml")
	gapsSQL, okSQL := extractBlock(text, "sql")
	if !okSpec || !okSQL {
		return draftParts{}, "it did not hold a yaml block and a sql block"
	}
	var root yaml.Node
	if err := yaml.Unmarshal([]byte(specYAML), &root); err != nil || len(root.Content) == 0 || root.Content[0].Kind != yaml.MappingNode {
		return draftParts{}, "the yaml block is not one YAML mapping"
	}
	b, problems := ParseBundle([]byte(specYAML), []byte(gapsSQL))
	if len(problems) > 0 {
		return draftParts{bundle: Bundle{SpecYAML: specYAML, GapsSQL: gapsSQL}, problems: problems}, ""
	}
	b.Spec.Dataset = datasetID
	b, err := buildBundle(b.Spec, gapsSQL)
	if err != nil {
		return draftParts{}, err.Error()
	}
	return draftParts{bundle: b, parsed: true}, ""
}

func extractBlock(text string, langs ...string) (string, bool) {
	for _, lang := range langs {
		start := strings.Index(text, fence+lang+"\n")
		if start < 0 {
			continue
		}
		body := text[start+len(fence)+len(lang)+1:]
		if end := strings.Index(body, fence); end >= 0 {
			return body[:end], true
		}
	}
	return "", false
}
