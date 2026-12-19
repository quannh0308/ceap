package home

import (
	"testing"
	"time"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/understand/business"
)

var loadStart = time.Date(2026, 12, 17, 3, 48, 9, 0, time.UTC)

func at(seconds int) time.Time { return loadStart.Add(time.Duration(seconds) * time.Second) }

func glueStep(step string, reserved, started, run int, usd float64) dataset.StepCost {
	return dataset.StepCost{Step: step, Estimate: usd * 4, Actual: usd, HasActual: true, ReservedAt: at(reserved), StartedAt: at(started),
		EndedAt: at(started + run), RunSeconds: run, Runs: 1}
}

func measuredLoad() dataset.Dataset {
	return dataset.Dataset{ID: "nyc_yellow", Version: 1, Status: dataset.StatusReady, RowCount: 962_681_221, FlowStartedAt: loadStart,
		Expected: &dataset.Expected{Rows: 962_681_221, IngestMinutes: 113, ProfileMinutes: 113, IngestTimeoutMinutes: 226, ProfileTimeoutMin: 226},
		Costs: []dataset.StepCost{
			{Step: "copy", Estimate: 0.08, Actual: 0.08, HasActual: true, ReservedAt: at(0), EndedAt: at(56)},
			glueStep("ingest", 70, 120, 1759, 1.08), glueStep("profile", 1900, 2200, 1226, 0.45),
			glueStep("checks", 3450, 3500, 304, 0.11), glueStep("anomaly", 3810, 3830, 240, 0.09),
		}}
}

func TestTimeLoadReadsEachStepFromItsRecordAndTheRestIsWaiting(t *testing.T) {
	got := TimeLoad(measuredLoad(), business.Stored{}, at(9000))
	if !got.Recorded || got.Running || got.WallSeconds != 4070 {
		t.Fatalf("load %+v", got)
	}
	if got.WaitSeconds != 4070-56-1759-1226-304-240 {
		t.Fatalf("waiting and start-up %d", got.WaitSeconds)
	}
	ingest := got.Steps[1]
	if ingest.Step != "ingest" || ingest.Source != SourceGlue || ingest.Seconds != 1759 || ingest.ExpectedSeconds != 6780 || ingest.TimeoutSeconds != 13560 || ingest.Rows != 962_681_221 {
		t.Fatalf("ingest %+v", ingest)
	}
	if p := got.Steps[2]; p.WaitedSeconds != 300 {
		t.Fatalf("profile started 300 s after its reservation: %+v", p)
	}
	if c := got.Steps[0]; c.Source != SourceStates || c.Seconds != 56 {
		t.Fatalf("copy %+v", c)
	}
	if m := got.Steps[len(got.Steps)-1]; m.Step != StepMining || m.State != StepNotRecorded {
		t.Fatalf("mining %+v", m)
	}
}

func TestTimeLoadSaysWhatIsRunningFailedOrSkipped(t *testing.T) {
	d := measuredLoad()
	d.Costs = d.Costs[:3]
	d.Costs[2].EndedAt, d.Costs[2].HasActual, d.Costs[2].RunSeconds = time.Time{}, false, 0
	d.Status = dataset.StatusProfiling
	got := TimeLoad(d, business.Stored{}, at(2200+14*60))
	if p := got.Steps[2]; p.State != StepRunning || p.Seconds != 14*60 || !got.Running {
		t.Fatalf("running profile %+v", p)
	}
	d.Status, d.Reason = dataset.StatusFailed, "out of memory"
	if p := TimeLoad(d, business.Stored{}, at(9000)).Steps[2]; p.State != StepFailed || p.Reason != "out of memory" {
		t.Fatalf("failed profile %+v", p)
	}
	d.Skipped = []dataset.Skip{{Step: "anomaly check", Reason: "the budget gate refused it"}}
	steps := TimeLoad(d, business.Stored{}, at(9000)).Steps
	if s := steps[len(steps)-2]; s.Step != "anomaly" || s.State != StepSkipped || s.Reason != "the budget gate refused it" {
		t.Fatalf("skipped anomaly %+v", s)
	}
}

func TestTimeLoadReadsMiningFromItsRecordAndOldVersionsSayNotRecorded(t *testing.T) {
	mined := business.Stored{MinedAt: at(4305), Result: business.Result{StartedAt: at(4100), Reads: []business.Read{{Dataset: "nyc_yellow", Version: 1}}}}
	got := TimeLoad(measuredLoad(), mined, at(9000))
	if m := got.Steps[len(got.Steps)-1]; m.State != StepDone || m.Seconds != 205 || m.Source != SourceMining || got.WallSeconds != 4305 {
		t.Fatalf("mining %+v wall %d", m, got.WallSeconds)
	}
	old := dataset.Dataset{ID: "nyc_yellow", Version: 1, Status: dataset.StatusReady, RowCount: 10}
	if o := TimeLoad(old, mined, at(9000)); o.Recorded {
		t.Fatalf("a version loaded before times were kept: %+v", o)
	}
}

func TestBuildTimingGivesTheMainTablesFirstAndLatestAndEveryTable(t *testing.T) {
	f := BuildFamily(olistGroup(), nil)
	v1, v2 := measuredLoad(), measuredLoad()
	v1.ID, v2.ID, v2.Version = "olist_orders_full", "olist_orders_full", 2
	got := BuildTiming(f, map[string][]dataset.Dataset{"olist_orders_full": {v2, v1}}, business.Stored{}, at(9000))
	if got.First == nil || got.First.Version != 1 || got.Latest == nil || got.Latest.Version != 2 || len(got.Tables) != 1 {
		t.Fatalf("timing %+v", got)
	}
}

func TestAReadyVersionHasNoStepRunningEvenWithoutAnEndTime(t *testing.T) {
	start := time.Date(2026, 12, 17, 3, 0, 0, 0, time.UTC)
	d := dataset.Dataset{ID: "trips", Version: 2, Status: dataset.StatusReady, FlowStartedAt: start,
		Costs: []dataset.StepCost{{Step: "ingest", StartedAt: start}}}
	lt := TimeLoad(d, business.Stored{}, start.Add(38*time.Hour))
	if lt.Running || lt.Steps[0].State != StepNotRecorded {
		t.Fatalf("load %+v", lt)
	}
}
