package writeup

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"

	"github.com/quannh0308/ceap/services/internal/models/pipeline"
)

var runsReadAt = time.Date(2026, 12, 19, 21, 0, 0, 0, time.UTC)

type runsFixtureRun struct {
	Flow      string    `json:"flow"`
	Title     string    `json:"title"`
	Triggers  []string  `json:"triggers"`
	Last      time.Time `json:"last"`
	LastState string    `json:"lastState"`
	Next      time.Time `json:"next"`
	Cost      *struct {
		PerRunUSD float64 `json:"perRunUsd"`
	} `json:"cost"`
}

// runsFixtureFlows reads the flows of a proof family as the dev flows reader drew them on 19 Dec.
func runsFixtureFlows(t *testing.T, family string) pipeline.Flows {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", family+".json"))
	if err != nil {
		t.Fatal(err)
	}
	var f struct {
		Runs []runsFixtureRun `json:"runs"`
	}
	if err := json.Unmarshal(raw, &f); err != nil {
		t.Fatal(err)
	}
	var out pipeline.Flows
	for i := range f.Runs {
		r := &f.Runs[i]
		fl := pipeline.Flow{Kind: r.Flow, Title: r.Title, Next: r.Next}
		for _, w := range r.Triggers {
			fl.Triggers = append(fl.Triggers, pipeline.Trigger{Words: w, Enabled: true})
		}
		if !r.Last.IsZero() {
			fl.Last = &pipeline.LastRun{At: r.Last, Result: r.LastState}
		}
		if r.Cost != nil {
			fl.Cost = pipeline.Cost{PerRunUSD: r.Cost.PerRunUSD, Known: true}
		}
		out.Live = append(out.Live, fl)
	}
	return out
}

func runsUnderstandFlow() pipeline.Flow {
	t, _ := pipeline.TemplateOf(pipeline.FlowUnderstand)
	f := pipeline.Flow{Kind: t.Kind, Title: t.Title, Next: time.Date(2026, 12, 20, 4, 0, 0, 0, time.UTC),
		Last: &pipeline.LastRun{At: time.Date(2026, 12, 19, 20, 19, 0, 0, time.UTC), Result: "succeeded"}}
	for _, tt := range t.Triggers {
		f.Triggers = append(f.Triggers, pipeline.Trigger{Words: tt.Words, Enabled: true})
	}
	return f
}

func TestNYCYellowRunsOnItsOwnAfterEachVersionDailyAndOnMondays(t *testing.T) {
	flows := runsFixtureFlows(t, "nyc_yellow")
	flows.Live = append(flows.Live, runsUnderstandFlow())
	r := RunsOf("nyc_yellow", flows, runsReadAt)
	want := "Runs on its own after each new version and daily at 04:00 UTC (Glue, Step Functions, Bedrock), Mondays at 03:00 UTC (Glue, Step Functions). Next: 20 Dec."
	if got := RunsSentence(r); got != want {
		t.Fatalf("sentence\n got %q\nwant %q", got, want)
	}
	for _, it := range r.Items {
		if it.Flow == pipeline.FlowRecheck || it.Flow == pipeline.FlowImport || it.Flow == pipeline.FlowCampaign || strings.HasPrefix(it.Trigger, "when you") {
			t.Fatalf("a person's press is kept: %+v", it)
		}
	}
	fold := RunsFold(r)
	for _, part := range []string{"Mondays at 03:00 UTC: every Monday: relearn, last 18 Dec 05:19 UTC (succeeded), next 21 Dec 03:00 UTC, 3.27 USD a run.",
		"Daily at 04:00 UTC: understand with models, last 19 Dec 20:19 UTC (succeeded), next 20 Dec 04:00 UTC.", "Read at 21:00 UTC."} {
		if !strings.Contains(fold, part) {
			t.Fatalf("fold misses %q:\n%s", part, fold)
		}
	}
}

func TestRunsDropsItsLastPhraseUntilItFitsItsBudget(t *testing.T) {
	for _, fam := range []string{"card_history", "hdfs_1b"} {
		flows := runsFixtureFlows(t, fam)
		flows.Live = append(flows.Live, runsUnderstandFlow())
		got := RunsSentence(RunsOf(fam, flows, runsReadAt))
		if n := wordCount(got) + moreControl; n > Budgets[PartRuns] || !strings.Contains(got, "after each new version") {
			t.Fatalf("%s: %d words: %q", fam, n, got)
		}
	}
}

func TestTheRelearnRunsOnceAWeekAndTheCatchUpCostsNothingOnAQuietDay(t *testing.T) {
	flows := runsFixtureFlows(t, "nyc_yellow")
	flows.Live = append(flows.Live, runsUnderstandFlow())
	for _, it := range RunsOf("nyc_yellow", flows, runsReadAt).Items {
		switch it.Trigger {
		case "Mondays at 03:00 UTC":
			if it.PerDay != 1.0/7 || it.PerRunUSD < 3.27 || it.PerRunUSD > 3.28 {
				t.Fatalf("relearn %+v", it)
			}
		case "daily at 04:00 UTC", phraseNewData:
			if it.PerDay != 0 {
				t.Fatalf("%s runs %v a quiet day", it.Trigger, it.PerDay)
			}
		}
	}
}

func TestEachProofFamilySaysWhatStartsItsNextRun(t *testing.T) {
	for fam, want := range map[string]string{
		"hdfs_1b":           "Runs on its own after each new version and each log run (Glue, Step Functions). Next: when a log run lands.",
		"card_history":      "Runs on its own after each new version and when the data settles (Glue, Step Functions). Next: when you load a new version.",
		"telco_subscribers": "Runs on its own after each new version (Glue, Step Functions). Next: when you load a new version.",
	} {
		if got := RunsSentence(RunsOf(fam, runsFixtureFlows(t, fam), runsReadAt)); got != want {
			t.Fatalf("%s\n got %q\nwant %q", fam, got, want)
		}
	}
	if got := RunsSentence(Runs{}); got != "Nothing runs on its own yet." {
		t.Fatal(got)
	}
}

func TestTheSentenceNamesAtMostThreeTriggers(t *testing.T) {
	var flows pipeline.Flows
	for i, w := range []string{"Every Monday 03:00 UTC", "Every Tuesday 03:00 UTC", "Every day 02:00 UTC", "Every Friday 03:00 UTC"} {
		flows.Live = append(flows.Live, pipeline.Flow{Kind: pipeline.FlowTrainScore, Title: "Model train and daily score",
			Triggers: []pipeline.Trigger{{Words: w}}, Next: runsReadAt.Add(time.Duration(i+1) * time.Hour)})
	}
	got := RunsSentence(RunsOf("x", flows, runsReadAt))
	if strings.Contains(got, "Fridays") || !strings.Contains(got, "Mondays at 03:00 UTC and Tuesdays at 03:00 UTC and daily at 02:00 UTC (Glue, Step Functions)") {
		t.Fatal(got)
	}
}

type runsSnapshotTable struct {
	items map[string]map[string]types.AttributeValue
	err   error
}

func (s *runsSnapshotTable) PutItem(_ context.Context, in *dynamodb.PutItemInput, _ ...func(*dynamodb.Options)) (*dynamodb.PutItemOutput, error) {
	if s.err != nil {
		return nil, s.err
	}
	s.items[in.Item["pk"].(*types.AttributeValueMemberS).Value+"|"+in.Item["sk"].(*types.AttributeValueMemberS).Value] = in.Item
	return &dynamodb.PutItemOutput{}, nil
}

func (s *runsSnapshotTable) GetItem(_ context.Context, in *dynamodb.GetItemInput, _ ...func(*dynamodb.Options)) (*dynamodb.GetItemOutput, error) {
	if s.err != nil {
		return nil, s.err
	}
	return &dynamodb.GetItemOutput{Item: s.items[in.Key["pk"].(*types.AttributeValueMemberS).Value+"|"+in.Key["sk"].(*types.AttributeValueMemberS).Value]}, nil
}

func TestTheHourlySnapshotIsWhatTheBriefReads(t *testing.T) {
	db := &runsSnapshotTable{items: map[string]map[string]types.AttributeValue{}}
	flows := runsFixtureFlows(t, "nyc_yellow")
	s := &RunsSnapshots{DB: db, Table: "t", Now: func() time.Time { return runsReadAt },
		Flows: func(context.Context, string) (pipeline.Flows, error) { return flows, nil }}
	if _, ok, err := s.ReadRuns(context.Background(), "nyc_yellow"); ok || err != nil {
		t.Fatalf("no snapshot yet %v %v", ok, err)
	}
	if err := s.Write(context.Background(), "nyc_yellow"); err != nil {
		t.Fatal(err)
	}
	if _, ok := db.items["RUNS#nyc_yellow|SNAPSHOT"]; !ok {
		t.Fatalf("items %v", db.items)
	}
	got, ok, err := s.ReadRuns(context.Background(), "nyc_yellow")
	if err != nil || !ok || got.Family != "nyc_yellow" || !got.ReadAt.Equal(runsReadAt) || RunsSentence(got) != RunsSentence(RunsOf("nyc_yellow", flows, runsReadAt)) {
		t.Fatalf("read %+v %v %v", got, ok, err)
	}
	s.Flows = func(context.Context, string) (pipeline.Flows, error) { return pipeline.Flows{}, errRunsRead }
	if err := s.Write(context.Background(), "nyc_yellow"); !errors.Is(err, errRunsRead) {
		t.Fatalf("flows err %v", err)
	}
	if err := (&RunsSnapshots{}).Write(context.Background(), "x"); err != nil {
		t.Fatalf("an unwired source writes nothing: %v", err)
	}
}

var errRunsRead = errors.New("boom")
