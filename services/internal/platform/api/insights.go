package api

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/models/modelrecipe/plain"
	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
	"github.com/quannh0308/ceap/services/internal/understand/check"
	"github.com/quannh0308/ceap/services/internal/understand/clean"
	"github.com/quannh0308/ceap/services/internal/understand/cube"
	"github.com/quannh0308/ceap/services/internal/understand/home"
	"github.com/quannh0308/ceap/services/internal/understand/story"
)

var ErrChecksNotConfigured = errors.New("this stage has no checks job")

func (s *Server) GetDatasetInsights(ctx context.Context, req gen.GetDatasetInsightsRequestObject) (gen.GetDatasetInsightsResponseObject, error) {
	d, err := dataset.ReadDataset(ctx, s.deps.Datasets, req.Id)
	if err != nil {
		return nil, err
	}
	all, err := s.readFindings(ctx, d)
	if err != nil {
		return nil, err
	}
	empty, reversed := s.design(ctx, d.ID)
	failing := splitReversals(s.dropNoneMeaning(ctx, d.ID, check.SelectFailing(all)), reversed)
	c := s.buildFitContext(ctx, d, failing)
	c.Empty = empty
	failing = dropDesignRepeats(failing, d.ID, c.RowNoun)
	told, err := s.buildStory(ctx, d, failing, c)
	if err != nil {
		return nil, err
	}
	told.Needs = append(told.Needs, s.describeTopNeed(ctx, d.ID)...)
	out := gen.DatasetInsights{
		Id: d.ID, Version: d.Version, Summary: summarizeDataset(d), Roles: convertRoles(d.Schema), Story: told,
		ChecksRun: check.CountChecks(all), Findings: convertFindings(failing, c),
	}
	s.recordSurfaceCheck(ctx, d.ID, "findings", "The fixes CEAP can run", findingHits(out.Findings, columnNames(d.Schema.Meanings)))
	if d.ChecksSkipped != "" {
		out.ChecksSkipped = &d.ChecksSkipped
	}
	out.Skipped = convertSkipped(d.Skipped)
	hide, err := hidesPersonal(ctx, d.ID)
	if err != nil {
		return nil, err
	}
	if hide {
		out.Roles.PersonalData, out.PersonalHidden = []string{}, &hide
	}
	if t, ok := check.FindTiers(all); ok {
		out.ValueTiers = convertTiers(t)
		out.Story.Needs = append(check.DescribeTiers(t, c.Templates), out.Story.Needs...)
	}
	return gen.GetDatasetInsights200JSONResponse(out), nil
}

// dropNoneMeaning leaves out the not-empty findings of columns whose emptiness means none: a column that lists
// problems, or one a person confirmed on the family's main table.
func (s *Server) dropNoneMeaning(ctx context.Context, id string, failing []check.Finding) []check.Finding {
	choices := map[string]string{}
	if main, err := s.familyMain(ctx, id); err == nil {
		choices, _ = home.ReadChoices(ctx, s.deps.Home.Blobs, main)
	}
	return slices.DeleteFunc(failing, func(f check.Finding) bool {
		return f.Kind == "not_empty" && (home.ListsProblems(f.Column) || choices[id+":"+f.Column] == home.MeaningNone)
	})
}

func (s *Server) RunDatasetChecks(ctx context.Context, req gen.RunDatasetChecksRequestObject) (gen.RunDatasetChecksResponseObject, error) {
	d, err := dataset.ReadDataset(ctx, s.deps.Datasets, req.Id)
	if err != nil {
		return nil, err
	}
	if d.Status != dataset.StatusReady {
		return nil, &dataset.StatusError{ID: d.ID, Version: d.Version, Status: d.Status, Err: dataset.ErrNotReady}
	}
	if s.deps.Checks == nil {
		return nil, fmt.Errorf("run checks on %s: %w", d.ID, ErrChecksNotConfigured)
	}
	if err := s.deps.Checks.StartChecks(ctx, d.ID, d.Version); err != nil {
		return nil, err
	}
	return gen.RunDatasetChecks202JSONResponse{Id: d.ID, Version: d.Version}, nil
}

func (s *Server) readFindings(ctx context.Context, d dataset.Dataset) ([]check.Finding, error) {
	if s.deps.Findings == nil {
		return nil, nil
	}
	return s.deps.Findings.ListFindings(ctx, d.ID, d.Version)
}

func (s *Server) startChecksAfterConfirm(ctx context.Context, id string, version int) {
	if s.deps.Checks == nil {
		return
	}
	if err := s.deps.Checks.StartChecks(ctx, id, version); err != nil {
		slog.ErrorContext(ctx, "the checks did not start after confirm", "dataset", id, "version", version, "error", err)
	}
}

func summarizeDataset(d dataset.Dataset) string {
	if d.Schema.Summary != "" {
		return d.Schema.Summary
	}
	text := fmt.Sprintf("%s rows and %d columns", formatRows(d.RowCount), d.ColumnCount)
	if len(d.Schema.EntityKey) > 0 {
		text += ", about each " + strings.ReplaceAll(strings.Join(d.Schema.EntityKey, " and "), "_", " ")
	}
	if d.Schema.TimeColumn != "" {
		text += ", dated by " + strings.ReplaceAll(d.Schema.TimeColumn, "_", " ")
	}
	return text + "."
}

func formatRows(n int64) string {
	s := fmt.Sprintf("%d", n)
	var b strings.Builder
	for i, r := range s {
		if i > 0 && n >= 0 && (len(s)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(r)
	}
	return b.String()
}

func convertRoles(s dataset.Schema) gen.DatasetRoles {
	roles := gen.DatasetRoles{EntityKey: append([]string{}, s.EntityKey...), PersonalData: append([]string{}, s.PIIColumns...)}
	if s.TimeColumn != "" {
		roles.TimeColumn = &s.TimeColumn
	}
	return roles
}

func (s *Server) buildFitContext(ctx context.Context, d dataset.Dataset, failing []check.Finding) check.Context {
	c := check.Context{
		RowNoun: s.tableNoun(ctx, d), PIIColumns: d.Schema.PIIColumns, KeyColumns: d.Schema.EntityKey, Meanings: d.Schema.Meanings,
		Templates: s.listInstalledTemplates(ctx), Cancellation: check.FindCancellations(failing),
	}
	if checks, err := s.listChecks(ctx, d.ID); err == nil {
		c.Expected = check.CollectExpected(checks)
	}
	if check.HasExpectedColumns(c.Expected) {
		c.Cancellation = ""
	}
	return c
}

func (s *Server) listInstalledTemplates(ctx context.Context) []string {
	if s.deps.AppRegistry == nil {
		return nil
	}
	installs, _, err := s.readAppStates(ctx)
	if err != nil {
		return nil
	}
	var out []string
	entries := s.deps.Apps.Apps()
	for i := range entries {
		if _, ok := installs[entries[i].Manifest.App]; ok {
			out = append(out, entries[i].Manifest.TemplateNames()...)
		}
	}
	return out
}

func (s *Server) buildStory(ctx context.Context, d dataset.Dataset, failing []check.Finding, c check.Context) (gen.DataStory, error) {
	source := "llm"
	if len(d.Schema.About) == 0 {
		source = "rules"
	}
	var cols []dataset.ColumnProfile
	if s.deps.Profiles != nil {
		read, err := s.deps.Profiles.ReadProfile(ctx, d.ID, d.Version)
		if err != nil {
			return gen.DataStory{}, err
		}
		cols = read
	}
	uses := check.ChooseUses(failing, c, story.ListColumnNames(cols, d.Schema))
	about := story.DescribeDataset(d, cols)
	estimates := estimatedCounts(cols)
	for i := range about {
		about[i] = plain.Estimated(about[i], estimates)
	}
	s.recordSurfaceCheck(ctx, d.ID, "about", "What the data is", bareEstimateHits(about, estimates))
	return gen.DataStory{
		About: about, GoodFor: story.DescribeUses(d, uses),
		Needs: append([]string{}, check.BuildNeeds(failing, c)...), Source: source,
	}, nil
}

func convertFit(fit check.Fit) *gen.FindingFit {
	out := gen.FindingFit{Kind: fit.Kind, Label: fit.Label, Reason: fit.Reason}
	if fit.Template != "" {
		out.Template = &fit.Template
	}
	if fit.Goal != "" {
		out.Goal = &fit.Goal
	}
	return &out
}

func convertFillable(share *float64) *float32 {
	if share == nil {
		return nil
	}
	v := float32(*share)
	return &v
}

func convertFindings(list []check.Finding, c check.Context) []gen.Finding {
	out := make([]gen.Finding, 0, len(list))
	for i := range list {
		f := &list[i]
		examples := make([]map[string]string, 0, len(f.Examples))
		examples = append(examples, f.Examples...)
		sentence := plain.NameColumns(check.DescribeFinding(*f, c), c.Meanings)
		source := f.Source
		if source == "" {
			source = check.SourceBuiltIn
		}
		out = append(out, gen.Finding{
			CheckId: f.CheckID, Kind: gen.FindingKind(f.Kind), Column: f.Column, Explain: plain.NameColumns(check.ExplainFinding(*f), c.Meanings),
			Source: gen.FindingSource(source), Failing: f.Failing, Share: float32(f.Share), Examples: examples, Previous: f.Previous,
			Sentence: &sentence, Fit: convertFit(nameFit(check.FitFinding(*f, c), c.Meanings)), Fillable: convertFillable(f.Fillable),
			Joined: optionalText(f.Joined), PinSql: optionalText(f.PinSQL), Reversed: optionalCount(f.Reversed),
		})
	}
	return out
}

func convertTiers(f check.Finding) *gen.ValueTiers {
	out := &gen.ValueTiers{Amount: f.Column, Customers: f.Rows}
	for _, t := range check.ListTiers(f) {
		item := gen.ValueTier{Tier: gen.ValueTierTier(t.Name), Label: t.Label, Customers: t.Customers}
		if t.Template != "" {
			item.Template, item.Title = &t.Template, &t.Title
		}
		out.Tiers = append(out.Tiers, item)
	}
	return out
}

func convertSkipped(skipped []dataset.Skip) *[]gen.SkippedStep {
	if len(skipped) == 0 {
		return nil
	}
	steps := make([]gen.SkippedStep, len(skipped))
	for i, sk := range skipped {
		steps[i] = gen.SkippedStep{Step: sk.Step, Reason: sk.Reason}
	}
	return &steps
}

// design is what the data home knows about a table's blanks and negatives: why each empty column is no gap, read the
// way the data home reads it, and how many negatives of each amount are reversals by the clean rules. Then no page
// asks for a field the quality page calls not collected, or calls a reversal an error. It starts no scan.
func (s *Server) design(ctx context.Context, id string) (empty map[string]string, reversed map[string][2]int64) {
	if s.deps.Home.Blobs == nil || s.deps.Profiles == nil {
		return nil, nil
	}
	f, _, err := s.loadFamily(ctx, id)
	if err != nil {
		return nil, nil
	}
	f.Explained = s.explainedRows(ctx, f)
	empty = home.EmptyByDesign(f, id)
	if st, ok := s.keptStory(ctx, f); ok && st.Dataset == id {
		reversed = readReversals(st.Rules)
	}
	return empty, reversed
}

// readReversals pairs each "reversal of <amount>" clean rule with its "negative <amount> with no reversal code" rule:
// the reversals and the errors, by the amount's words.
func readReversals(rules []cube.RuleCount) map[string][2]int64 {
	out := map[string][2]int64{}
	for i := range rules {
		if rules[i].Kind == clean.KindRefund {
			name, _, _ := strings.Cut(strings.TrimPrefix(rules[i].Name, "negative "), ",")
			out[name] = [2]int64{rules[i].Count, 0}
			continue
		}
		if rules[i].Kind != clean.KindReversal {
			continue
		}
		amount := strings.TrimPrefix(rules[i].Name, "reversal of ")
		for j := range rules {
			if rules[j].Name == "negative "+amount+" with no reversal code" {
				out[amount] = [2]int64{rules[i].Count, rules[j].Count}
			}
		}
	}
	return out
}

// splitReversals counts a negative amount finding as its errors alone when the clean rules read the rest as
// reversals, and leaves it out when every negative is a reversal.
func splitReversals(failing []check.Finding, reversed map[string][2]int64) []check.Finding {
	out := failing[:0]
	for i := range failing {
		f := failing[i]
		if n, ok := reversed[strings.ReplaceAll(f.Column, "_", " ")]; ok && f.Kind == "non_negative" && f.Failing > 0 {
			if n[1] == 0 {
				continue
			}
			f.Share *= float64(n[1]) / float64(f.Failing)
			f.Failing, f.Reversed = n[1], n[0]
		}
		out = append(out, f)
	}
	return out
}

// nameFit words the columns a fit's goal and reason name, as the finding's sentence does.
func nameFit(f check.Fit, meanings map[string]string) check.Fit {
	f.Goal, f.Reason = plain.NameColumns(f.Goal, meanings), plain.NameColumns(f.Reason, meanings)
	return f
}

// dropDesignRepeats leaves out repeated-key findings on a column that does not name one row of its table: a person,
// account or time column repeats by design.
func dropDesignRepeats(failing []check.Finding, table, noun string) []check.Finding {
	return slices.DeleteFunc(failing, func(f check.Finding) bool {
		return f.Kind == "unique_key" && f.Column != "" && !check.NamesItsRow(f.Column, table, noun)
	})
}

// columnNames are the columns a schema names a meaning for.
func columnNames(meanings map[string]string) []string {
	out := make([]string, 0, len(meanings))
	for c := range meanings {
		out = append(out, c)
	}
	return out
}
