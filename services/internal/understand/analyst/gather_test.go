package analyst

import (
	"context"
	"strings"
	"testing"
)

func TestGatherReadsMonthsAndJudgedFinderOutputs(t *testing.T) {
	r := newRunner()
	k := checker(taxiScope(), r)
	r.on([][]string{{"2015-01", "1000", "12000", "3000"}, {"2015-02", "900", "10800", "2700"}, {"short"}}, `FROM "ds_nyc_yellow__cube" c`, "c.grain = 'month'")
	r.on([][]string{{"zone", "0", "40", `{"rides":1.5}`}, {"zone", "1", "30", "not json"}, {"x"}}, `"ds_nyc_yellow__find_segments"`, "entity_key IS NULL", "size >= 20")
	r.on([][]string{{"zone", "4", "265"}}, `"ds_nyc_yellow__find_anomalies"`, "entity_key IS NULL")
	in := &Inputs{Dataset: "nyc_yellow"}
	if err := k.Gather(context.Background(), in); err != nil {
		t.Fatalf("Gather: %v", err)
	}
	if len(in.Cells) != 3 || in.Cells[2].Grain != GrainYear || in.Cells[2].Rows != 1900 || in.Cells[2].Values["fare_amount"] != 22800 {
		t.Fatalf("want 2 months and their year, got %+v", in.Cells)
	}
	if len(in.Groups) != 1 || len(in.Flags) != 1 || in.Flags[0].Flagged != 4 || len(in.Changes) != 0 {
		t.Fatalf("want one group, one flag count and no change table, got %+v", in)
	}
	for _, j := range r.started {
		if strings.Contains(j.SQL, "__find_") && !strings.Contains(j.SQL, "judge_passed") {
			t.Fatalf("a finder read skips the judge: %s", j.SQL)
		}
	}
}

func TestGatherNeedsACube(t *testing.T) {
	k := checker(logScope(), newRunner())
	if err := k.Gather(context.Background(), &Inputs{Dataset: "nyc_yellow"}); err == nil {
		t.Fatal("want an error for a dataset with no cube in scope")
	}
	r := newRunner()
	r.fail = context.Canceled
	k = checker(logScope(), r)
	if err := k.Gather(context.Background(), &Inputs{Dataset: "hdfs_1b"}); err == nil {
		t.Fatal("a query that cannot start is an error")
	}
	k = checker(snapshotScope(), newRunner())
	if err := k.Gather(context.Background(), &Inputs{Dataset: "telco"}); err != nil {
		t.Fatalf("a snapshot has no months and no error: %v", err)
	}
}
