package writeup

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"

	"github.com/quannh0308/ceap/services/internal/models/pipeline"
)

const (
	maxRunPhrases  = 3
	phraseNewData  = "after each new version"
	phraseLogRun   = "each log run"
	nextNewVersion = "when you load a new version"
	nextLogRun     = "when a log run lands"
	daysInWeek     = 7
	snapshotBody   = "body"
	dayWords       = "2 Jan"
	timeWords      = "2 Jan 15:04 UTC"
	clockWords     = "15:04 UTC"
)

// serviceOrder is the order the AWS services are named in, with their words.
var serviceOrder = []string{"Glue", "Step Functions", "Bedrock", "Lambda", "S3 Vectors"}

var bindServices = map[string]string{pipeline.BindGlue: "Glue", pipeline.BindSFN: "Step Functions"}

// personWords start the triggers a person presses; the brief keeps only what runs without one.
var personWords = []string{"When you ", "Once,", "When an import starts"}

// eventPhrases say a known event trigger as the brief says it.
var eventPhrases = map[string]string{
	"After each cube": phraseNewData, "When a new version is ready": phraseNewData, "When an import runs": phraseNewData,
	"When a log run lands": phraseNewData, "After each new version and each campaign run": phraseNewData, "When a log run starts": phraseLogRun,
}

var weekdays = map[string]string{"Monday": "Mondays", "Tuesday": "Tuesdays", "Wednesday": "Wednesdays", "Thursday": "Thursdays",
	"Friday": "Fridays", "Saturday": "Saturdays", "Sunday": "Sundays"}

// FlowsSource draws the live flows of a family; the API's flows reader, read as the system with the engineer view.
type FlowsSource func(ctx context.Context, family string) (pipeline.Flows, error)

// SnapshotAPI is the state table calls a snapshot needs.
type SnapshotAPI interface {
	PutItem(ctx context.Context, in *dynamodb.PutItemInput, opts ...func(*dynamodb.Options)) (*dynamodb.PutItemOutput, error)
	GetItem(ctx context.Context, in *dynamodb.GetItemInput, opts ...func(*dynamodb.Options)) (*dynamodb.GetItemOutput, error)
}

// RunsSnapshots writes the runs snapshot of a family each hour at RUNS#<family> / SNAPSHOT and reads it for the brief,
// so the page never waits on a cold flows read.
type RunsSnapshots struct {
	Flows FlowsSource
	DB    SnapshotAPI
	Table string
	Now   func() time.Time
}

// Write reads the family's flows and replaces its runs snapshot.
func (s *RunsSnapshots) Write(ctx context.Context, family string) error {
	if s.Flows == nil {
		return nil
	}
	flows, err := s.Flows(ctx, family)
	if err != nil {
		return fmt.Errorf("read the flows of %s: %w", family, err)
	}
	return putSnapshot(ctx, s.DB, s.Table, RunsPrefix+family, RunsOf(family, flows, s.Now()))
}

// ReadRuns reads the family's runs snapshot.
func (s *RunsSnapshots) ReadRuns(ctx context.Context, family string) (Runs, bool, error) {
	var r Runs
	ok, err := getSnapshot(ctx, s.DB, s.Table, RunsPrefix+family, &r)
	return r, ok, err
}

func putSnapshot(ctx context.Context, db SnapshotAPI, table, pk string, v any) error {
	body, err := json.Marshal(v)
	if err != nil {
		return fmt.Errorf("encode %s: %w", pk, err)
	}
	_, err = db.PutItem(ctx, &dynamodb.PutItemInput{TableName: aws.String(table), Item: map[string]types.AttributeValue{
		"pk": &types.AttributeValueMemberS{Value: pk}, "sk": &types.AttributeValueMemberS{Value: SnapshotSK}, snapshotBody: &types.AttributeValueMemberS{Value: string(body)},
	}})
	if err != nil {
		return fmt.Errorf("write %s: %w", pk, err)
	}
	return nil
}

func getSnapshot(ctx context.Context, db SnapshotAPI, table, pk string, v any) (bool, error) {
	out, err := db.GetItem(ctx, &dynamodb.GetItemInput{TableName: aws.String(table), Key: map[string]types.AttributeValue{
		"pk": &types.AttributeValueMemberS{Value: pk}, "sk": &types.AttributeValueMemberS{Value: SnapshotSK},
	}})
	if err != nil {
		return false, fmt.Errorf("read %s: %w", pk, err)
	}
	body, ok := out.Item[snapshotBody].(*types.AttributeValueMemberS)
	if !ok {
		return false, nil
	}
	if err := json.Unmarshal([]byte(body.Value), v); err != nil {
		return false, fmt.Errorf("decode %s: %w", pk, err)
	}
	return true, nil
}

// RunsOf keeps each flow trigger that is a schedule, an event or a new version, one item per trigger phrase.
func RunsOf(family string, flows pipeline.Flows, now time.Time) Runs {
	out := Runs{Family: family, ReadAt: now.UTC(), Items: []RunItem{}}
	for i := range flows.Live {
		f := &flows.Live[i]
		seen := map[string]bool{}
		for _, t := range f.Triggers {
			phrase, schedule, ok := triggerPhrase(t.Words)
			if !ok || seen[phrase] {
				continue
			}
			seen[phrase] = true
			out.Items = append(out.Items, runItem(f, t.Words, phrase, schedule))
		}
	}
	return out
}

func runItem(f *pipeline.Flow, words, phrase string, schedule bool) RunItem {
	it := RunItem{Flow: f.Kind, Title: f.Title, Trigger: phrase, Services: flowServices(f.Kind), PerRunUSD: f.Cost.PerRunUSD}
	if f.Last != nil {
		it.Last, it.LastState = f.Last.At.UTC(), f.Last.Result
	}
	if schedule {
		it.Next, it.PerDay = f.Next.UTC(), runsPerDay(words)
	}
	return it
}

// triggerPhrase says a trigger as the brief says it, and whether it is a schedule; false for a person's press.
func triggerPhrase(words string) (phrase string, schedule, ok bool) {
	for _, p := range personWords {
		if strings.HasPrefix(words, p) {
			return "", false, false
		}
	}
	if rest, every := strings.CutPrefix(words, "Every "); every {
		return schedulePhrase(rest), true, true
	}
	if p, known := eventPhrases[words]; known {
		return p, false, true
	}
	return strings.ToLower(words[:1]) + words[1:], false, true
}

// schedulePhrase turns "day 04:00 UTC, for versions not run yet" into "daily at 04:00 UTC" and "Monday 03:00 UTC"
// into "Mondays at 03:00 UTC".
func schedulePhrase(rest string) string {
	rest, _, _ = strings.Cut(rest, ",")
	when, clock, _ := strings.Cut(rest, " ")
	switch {
	case when == "day":
		when = "daily"
	case weekdays[when] != "":
		when = weekdays[when]
	default:
		return "every " + rest
	}
	if clock == "" {
		return when
	}
	return when + " at " + clock
}

// runsPerDay is how often a schedule runs on a quiet day; a run that only catches up on versions not run yet is 0.
func runsPerDay(words string) float64 {
	rest, _ := strings.CutPrefix(words, "Every ")
	when, _, _ := strings.Cut(rest, " ")
	switch {
	case strings.Contains(words, "not run yet"):
		return 0
	case when == "day":
		return 1
	case weekdays[when] != "":
		return 1.0 / daysInWeek
	}
	return 0
}

// flowServices names the AWS services a flow runs on, from its template's binds; the understand flow adds Bedrock
// for its analyst step. The shared API Lambda is not named.
func flowServices(kind string) []string {
	t, ok := pipeline.TemplateOf(kind)
	if !ok {
		return nil
	}
	has := map[string]bool{}
	for _, s := range t.Steps {
		for _, b := range s.Binds {
			has[bindServices[b.Kind]] = true
		}
	}
	if kind == pipeline.FlowUnderstand {
		has["Bedrock"] = true
	}
	var out []string
	for _, s := range serviceOrder {
		if has[s] {
			out = append(out, s)
		}
	}
	return out
}

// RunsSentence is the visible sentence: at most 3 trigger phrases, each group with its services, and the next run,
// with fewer phrases until it fits its budget with its More control.
func RunsSentence(r Runs) string {
	if len(r.Items) == 0 {
		return "Nothing runs on its own yet."
	}
	ps := sortedPhrases(r.Items)
	for n := min(len(ps), maxRunPhrases); ; n-- {
		text := "Runs on its own " + strings.Join(joinGroups(ps[:n]), ", ") + ". Next: " + nextWords(r.Items) + "."
		if n == 1 || wordCount(text)+moreControl <= Budgets[PartRuns] {
			return text
		}
	}
}

type phrase struct {
	words    string
	services []string
	next     time.Time
}

// sortedPhrases merges items by phrase, events first, then schedules by their next run.
func sortedPhrases(items []RunItem) []phrase {
	var all []phrase
	at := map[string]int{}
	for i := range items {
		it := &items[i]
		if j, ok := at[it.Trigger]; ok {
			all[j].services = unionServices(all[j].services, it.Services)
			continue
		}
		at[it.Trigger] = len(all)
		all = append(all, phrase{words: it.Trigger, services: it.Services, next: it.Next})
	}
	slices.SortStableFunc(all, comparePhrases)
	return all
}

// comparePhrases puts "after each new version" first, then the other events, then schedules by their next run.
func comparePhrases(a, b phrase) int {
	rank := func(p phrase) int {
		switch {
		case p.words == phraseNewData:
			return 0
		case p.next.IsZero():
			return 1
		}
		return 2
	}
	if c := rank(a) - rank(b); c != 0 {
		return c
	}
	return a.next.Compare(b.next)
}

// joinGroups joins phrases that run on the same services with "and" before naming the services once.
func joinGroups(ps []phrase) []string {
	var out []string
	for i := 0; i < len(ps); {
		j, words := i+1, []string{ps[i].words}
		for ; j < len(ps) && slices.Equal(ps[j].services, ps[i].services); j++ {
			words = append(words, ps[j].words)
		}
		g := strings.Join(words, " and ")
		if len(ps[i].services) > 0 {
			g += " (" + strings.Join(ps[i].services, ", ") + ")"
		}
		out, i = append(out, g), j
	}
	return out
}

func unionServices(a, b []string) []string {
	var out []string
	for _, s := range serviceOrder {
		if slices.Contains(a, s) || slices.Contains(b, s) {
			out = append(out, s)
		}
	}
	return out
}

// nextWords is the earliest next scheduled run, else what starts the next run.
func nextWords(items []RunItem) string {
	var next time.Time
	logRun := false
	for i := range items {
		if n := items[i].Next; !n.IsZero() && (next.IsZero() || n.Before(next)) {
			next = n
		}
		logRun = logRun || items[i].Trigger == phraseLogRun
	}
	switch {
	case !next.IsZero():
		return next.Format(dayWords)
	case logRun:
		return nextLogRun
	}
	return nextNewVersion
}

// RunsFold is the fold: each trigger with its flow, last run and result, next run and cost per run, then the read time.
func RunsFold(r Runs) string {
	lines := make([]string, 0, len(r.Items)+1)
	for i := range r.Items {
		lines = append(lines, foldLine(&r.Items[i]))
	}
	return strings.Join(append(lines, "Read at "+r.ReadAt.UTC().Format(clockWords)+"."), " ")
}

func foldLine(it *RunItem) string {
	parts := []string{strings.ToUpper(it.Trigger[:1]) + it.Trigger[1:] + ": " + strings.ToLower(it.Title[:1]) + it.Title[1:]}
	if it.Last.IsZero() {
		parts = append(parts, "not run yet")
	} else {
		parts = append(parts, "last "+it.Last.Format(timeWords)+" ("+it.LastState+")")
	}
	if !it.Next.IsZero() {
		parts = append(parts, "next "+it.Next.Format(timeWords))
	}
	if it.PerRunUSD > 0 {
		parts = append(parts, fmt.Sprintf("%.2f USD a run", it.PerRunUSD))
	}
	return strings.Join(parts, ", ") + "."
}
