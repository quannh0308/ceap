package api

import (
	"context"
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/understand/timeline"
)

type fakeTimeline struct {
	marks []timeline.Mark
	wrote []string
}

func (f *fakeTimeline) Begin(_ context.Context, id string, _ int, step, trigger string, _ time.Time) error {
	f.wrote = append(f.wrote, "begin "+id+" "+step+" "+trigger)
	return nil
}

func (f *fakeTimeline) Finish(_ context.Context, id string, _ int, step, outcome string, _ time.Time) error {
	f.wrote = append(f.wrote, "finish "+id+" "+step+" "+outcome)
	return nil
}

func (f *fakeTimeline) ReadMarks(context.Context, string, int) ([]timeline.Mark, error) {
	return f.marks, nil
}

func TestGetDatasetTimelineSaysHowLongCEAPTookOnItsOwn(t *testing.T) {
	d := proposedRetail()
	d.CreatedAt, d.FlowStartedAt = fixedNow.Add(-50*time.Minute), fixedNow.Add(-49*time.Minute)
	d.Schema.Status, d.Schema.ConfirmedBy = dataset.SchemaConfirmed, dataset.ReadByCEAP
	d.Costs = []dataset.StepCost{{Step: "ingest", StartedAt: fixedNow.Add(-48 * time.Minute), EndedAt: fixedNow.Add(-45 * time.Minute)}}
	rec := &fakeTimeline{marks: []timeline.Mark{
		{Step: timeline.StepBrief, Trigger: timeline.TriggerEvent, StartedAt: fixedNow.Add(-9 * time.Minute), LastStarted: fixedNow.Add(-9 * time.Minute), EndedAt: fixedNow.Add(-8 * time.Minute)},
	}}
	deps := schemaDeps(d, "")
	deps.Timeline = rec
	code, body := serve(t, deps, http.MethodGet, "/datasets/online_retail/timeline", "")
	if code != http.StatusOK || body["state"] != "understood" || body["words"] != "From upload to understood: 42 min" {
		t.Fatalf("status %d body %v", code, body)
	}
	steps, _ := body["steps"].([]any)
	if len(steps) != 3 || steps[1].(map[string]any)["trigger"] != "upload" || steps[1].(map[string]any)["seconds"] != 180.0 {
		t.Fatalf("steps %v", steps)
	}
}

func TestDescribeTimelineNamesTheRunningStepAndTheWait(t *testing.T) {
	working := timeline.Timeline{State: timeline.Working, Seconds: 125, Rows: []timeline.Row{{Name: "Build the summary table", State: timeline.StateRunning}}}
	if got := describeTimeline(working); got != "CEAP is still working, 2 min after the upload. Now: build the summary table" {
		t.Fatal(got)
	}
	waiting := timeline.Timeline{State: timeline.WaitingFor, Seconds: 7300, Waiting: "confirm the columns"}
	if got := describeTimeline(waiting); got != "Waiting for a person, 2 h 2 min after the upload: confirm the columns" {
		t.Fatal(got)
	}
	if got := describeTimeline(timeline.Timeline{State: timeline.Working, Seconds: 30}); got != "CEAP is still working, 30 s after the upload" {
		t.Fatal(got)
	}
}

func TestAPersonsConfirmIsMarkedAsAnAcceptOrACorrection(t *testing.T) {
	cases := []struct {
		name, by, body, want string
	}{
		{"first confirm", "", confirmBody, "finish online_retail accept confirmed by a person"},
		{"same reading", dataset.ReadByCEAP, confirmBody, "finish online_retail correct confirmed what CEAP read"},
		{"new time column", dataset.ReadByCEAP, `{"version":2,"entityKey":["stock_code"],"timeColumn":"invoice_date","piiColumns":[]}`, "finish online_retail correct corrected what CEAP read"},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			d := proposedRetail()
			if tt.by != "" {
				d.Schema.Status, d.Schema.ConfirmedBy = dataset.SchemaConfirmed, tt.by
			}
			rec := &fakeTimeline{}
			deps := schemaDeps(d, "user-sub-1")
			deps.Timeline = rec
			if code, body := serve(t, deps, http.MethodPatch, "/datasets/online_retail/schema", tt.body); code != http.StatusOK {
				t.Fatalf("status %d %v", code, body)
			}
			if !slices.Contains(rec.wrote, tt.want) || !slices.ContainsFunc(rec.wrote, func(w string) bool {
				return w == "begin online_retail accept person" || w == "begin online_retail correct person"
			}) {
				t.Fatalf("marks %v", rec.wrote)
			}
		})
	}
}

type refreshAfterMarks struct {
	rec  *fakeTimeline
	seen []string
}

func (r *refreshAfterMarks) StartRefresh(context.Context, string) error {
	r.seen = slices.Clone(r.rec.wrote)
	return nil
}

func TestTheQuestionsStepEndsBeforeTheRefreshItStarts(t *testing.T) {
	rec := &fakeTimeline{}
	refresh := &refreshAfterMarks{rec: rec}
	s := &Server{deps: Deps{FreeAsk: FreeAskDeps{Refresh: refresh}}}
	finish := func() { rec.wrote = append(rec.wrote, "finish questions") }
	s.refreshAfter(context.Background(), "online_retail", finish)
	if !slices.Equal(refresh.seen, []string{"finish questions"}) {
		t.Fatalf("marks when the refresh started %v", refresh.seen)
	}
}

type composeAfterMarks struct {
	rec  *fakeTimeline
	seen []string
}

func (c *composeAfterMarks) Compose(context.Context, string) error {
	c.seen = slices.Clone(c.rec.wrote)
	return nil
}

func TestTheBriefIsWrittenAgainAfterTheQuestions(t *testing.T) {
	rec := &fakeTimeline{}
	composer := &composeAfterMarks{rec: rec}
	s := &Server{deps: Deps{FreeAsk: FreeAskDeps{Refresh: &refreshAfterMarks{rec: rec}}, Writeup: WriteupDeps{Compose: true, Composer: composer}}}
	s.briefAfter(context.Background(), "online_retail", func() { rec.wrote = append(rec.wrote, "finish questions") })
	if !slices.Equal(composer.seen, []string{"finish questions"}) {
		t.Fatalf("marks when the brief was written %v", composer.seen)
	}
}

type closingTimeline struct {
	fakeTimeline
	closed []time.Time
}

func (c *closingTimeline) Close(_ context.Context, _ string, _ int, at time.Time) error {
	c.closed = append(c.closed, at)
	return nil
}

func TestTheFirstBriefThatLeavesAVersionUnderstoodIsKept(t *testing.T) {
	d := proposedRetail()
	d.CreatedAt, d.FlowStartedAt = fixedNow.Add(-50*time.Minute), fixedNow.Add(-49*time.Minute)
	d.Schema.Status, d.Schema.ConfirmedBy = dataset.SchemaConfirmed, dataset.ReadByCEAP
	end := fixedNow.Add(-8 * time.Minute)
	brief := timeline.Mark{Step: timeline.StepBrief, Trigger: timeline.TriggerEvent, StartedAt: fixedNow.Add(-9 * time.Minute), LastStarted: fixedNow.Add(-9 * time.Minute),
		EndedAt: end, FirstBegun: fixedNow.Add(-9 * time.Minute), FirstEnded: end, Runs: 1}
	rec := &closingTimeline{fakeTimeline: fakeTimeline{marks: []timeline.Mark{brief}}}
	s := &Server{deps: Deps{Timeline: rec, Datasets: &fakeDatasets{latest: d}, Now: func() time.Time { return fixedNow }}}
	s.finishStep(context.Background(), []memberVersion{{"online_retail", 1}}, timeline.StepBrief, "")
	if len(rec.closed) != 1 || !rec.closed[0].Equal(end) {
		t.Fatalf("closed %v", rec.closed)
	}
	rec.marks[0].UnderstoodAt = end
	s.finishStep(context.Background(), []memberVersion{{"online_retail", 1}}, timeline.StepBrief, "")
	if len(rec.closed) != 1 {
		t.Fatalf("a kept time is closed again %v", rec.closed)
	}
	s.finishStep(context.Background(), []memberVersion{{"online_retail", 1}}, timeline.StepQuestions, "")
	if len(rec.closed) != 1 {
		t.Fatalf("only the brief closes %v", rec.closed)
	}
}
