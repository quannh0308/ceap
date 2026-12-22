package writeup

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/quannh0308/ceap/services/internal/models/pipeline"
	"github.com/quannh0308/ceap/services/internal/platform/store"
)

type costJobRuns struct {
	runs  map[string][]pipeline.JobRun
	asked map[string]bool
	err   error
}

func (c *costJobRuns) ListJobRuns(_ context.Context, job string, m pipeline.JobMatch) ([]pipeline.JobRun, error) {
	c.asked[job] = true
	if m.Family != "nyc_yellow" {
		return nil, c.err
	}
	return c.runs[job], c.err
}

// costJobFixture holds one run per job with the job's 14 days of DPU-seconds on dev, read on 19 Dec.
func costJobFixture(t *testing.T, family string) *costJobRuns {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", family+".json"))
	if err != nil {
		t.Fatal(err)
	}
	var f struct {
		Cost struct {
			Glue map[string]struct {
				DPUSec float64 `json:"dpuSec"`
			} `json:"glue14d"`
		} `json:"cost"`
	}
	if err := json.Unmarshal(raw, &f); err != nil {
		t.Fatal(err)
	}
	out := &costJobRuns{runs: map[string][]pipeline.JobRun{}, asked: map[string]bool{}}
	for job, g := range f.Cost.Glue {
		out.runs[job] = []pipeline.JobRun{{ID: "jr_" + job, Start: runsReadAt.Add(-48 * time.Hour), DPUSeconds: g.DPUSec},
			{ID: "jr_old", Start: runsReadAt.Add(-15 * 24 * time.Hour), DPUSeconds: 1e6}}
	}
	return out
}

type costRuns struct{ r Runs }

func (c costRuns) ReadRuns(context.Context, string) (Runs, bool, error) { return c.r, true, nil }

type costBuilt struct{ b Built }

func (c costBuilt) ReadBuilt(context.Context, string) (Built, bool, error) { return c.b, true, nil }

type costLedger struct{ days map[string][]store.CostDay }

func (c costLedger) ReadDays(_ context.Context, family string, _, _ time.Time) ([]store.CostDay, error) {
	return c.days[family], nil
}

func nycCostBook(t *testing.T) *CostBook {
	flows := runsFixtureFlows(t, "nyc_yellow")
	flows.Live = append(flows.Live, runsUnderstandFlow())
	built := Built{Items: []BuiltItem{{Store: "S3 Tables", USDMonth: 37.6 * 0.0265}, {Store: "S3", USDMonth: 25.1 * 0.023}}}
	return &CostBook{Stage: "dev", Jobs: costJobFixture(t, "nyc_yellow"), Runs: costRuns{RunsOf("nyc_yellow", flows, runsReadAt)},
		Built: costBuilt{built}, Ledger: costLedger{}, Members: func(context.Context, string) ([]string, error) { return []string{"nyc_yellow", "taxi_zones"}, nil }}
}

func TestBeforeTheLedgerNYCYellowCostsFiftyTwoCentsAQuietDayAndGlueFromJobRuns(t *testing.T) {
	b := nycCostBook(t)
	c, err := b.ReadCost(context.Background(), "nyc_yellow", runsReadAt)
	if err != nil {
		t.Fatal(err)
	}
	if want := "Costs about 0.52 USD a quiet day and 2.08 USD a day over 14 days (estimates; data jobs only so far)."; CostSentence(c) != want {
		t.Fatalf("sentence %q", CostSentence(c))
	}
	if c.Source != SourceJobRuns || c.Accuracy[ServiceGlue] != AccuracyRough || math.Abs(c.ByService[ServiceGlue]-29.16) > 0.01 || len(c.NotCounted) != 5 {
		t.Fatalf("cost %+v", c)
	}
	if !b.Jobs.(*costJobRuns).asked["ceap-dev-cube"] || !b.Jobs.(*costJobRuns).asked["ceap-dev-brain"] {
		t.Fatal("the fallback reads every job the flows name")
	}
	fold := CostFold(c, b.Runs.(costRuns).r)
	for _, part := range []string{"Quiet day: every monday: relearn 0.47 USD (3.27 USD a run, once a week) and storage about 0.05 USD (rough).",
		"14 days of data jobs: 29.16 USD (data jobs only, from their runs; runs on spare capacity counted at the full rate).", "Not counted: the API, the workflows, CEAP's records, logs, data transfer."} {
		if !strings.Contains(fold, part) {
			t.Fatalf("fold misses %q:\n%s", part, fold)
		}
	}
}

func TestEveryJobTheFlowsNameIsInTheFallback(t *testing.T) {
	jobs := map[string]bool{}
	for _, j := range glueJobs("dev") {
		jobs[j] = true
	}
	for _, j := range []string{"anomaly", "brain", "checks", "cube", "find-anomalies", "find-changes", "find-forecast", "find-segments", "hypotheses", "ingest", "profile", "profiles"} {
		if !jobs["ceap-dev-"+j] {
			t.Fatalf("%s missing from %v", j, jobs)
		}
	}
}

func TestWithFourteenLedgerDaysTheAverageComesFromTheLedgerByService(t *testing.T) {
	b := nycCostBook(t)
	days := map[string][]store.CostDay{}
	for i := range 14 {
		day := runsReadAt.AddDate(0, 0, -i).Format("2006-01-02")
		days["nyc_yellow"] = append(days["nyc_yellow"], store.CostDay{Day: day, GlueUSD: 2, AthenaUSD: 0.01,
			Models: map[string]store.ModelSpend{"us.anthropic.claude-sonnet-4-6": {USD: 0.02}}, Storage: map[string]store.StorageLine{"s3tables": {USD: 0.03}}})
	}
	days["taxi_zones"] = []store.CostDay{{Day: runsReadAt.Format("2006-01-02"), GlueUSD: 0.14, EmbedUSD: 0.001}}
	b.Ledger = costLedger{days}
	c, err := b.ReadCost(context.Background(), "nyc_yellow", runsReadAt)
	if err != nil {
		t.Fatal(err)
	}
	if c.Source != SourceLedger || c.Days != 14 || math.Abs(c.Avg14USD-(14*2.06+0.14+0.001)/14) > 1e-9 || c.Accuracy[ServiceAthena] != AccuracyClose || c.Accuracy[ServiceEmbed] != AccuracyRough {
		t.Fatalf("cost %+v", c)
	}
	if math.Abs(c.QuietDayUSD-(3.2728666/7+0.03)) > 1e-4 {
		t.Fatalf("quiet day takes the newest storage line: %v", c.QuietDayUSD)
	}
	if s := CostSentence(c); !strings.HasSuffix(s, "(estimates).") || !strings.Contains(CostFold(c, Runs{}), "data jobs 28.14 USD (close)") {
		t.Fatalf("%s / %s", s, CostFold(c, Runs{}))
	}
}

func TestAQuietFamilyCostsUnderACentAndAFailedReadIsAnError(t *testing.T) {
	c := Cost{QuietDayUSD: 0.001, Avg14USD: 0.09, Source: SourceJobRuns}
	if got := CostSentence(c); got != "Costs under 0.01 USD a quiet day and 0.09 USD a day over 14 days (estimates; data jobs only so far)." {
		t.Fatal(got)
	}
	b := nycCostBook(t)
	b.Jobs.(*costJobRuns).err = errRunsRead
	if _, err := b.ReadCost(context.Background(), "nyc_yellow", runsReadAt); !errors.Is(err, errRunsRead) {
		t.Fatalf("err %v", err)
	}
	b.Members = func(context.Context, string) ([]string, error) { return nil, errRunsRead }
	if _, err := b.ReadCost(context.Background(), "nyc_yellow", runsReadAt); !errors.Is(err, errRunsRead) {
		t.Fatalf("err %v", err)
	}
}
