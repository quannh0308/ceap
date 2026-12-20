package cube

import (
	"testing"
	"time"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/understand/business"
)

func TestFeedLabelsOldDataAWorkedExampleWithItsYear(t *testing.T) {
	end := "2016-12-31 23:59:00"
	tbl := business.Table{Columns: []dataset.ColumnProfile{{Name: "pickup", Max: &end}}}
	now := time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC)
	f := ReadFeed(tbl, Plan{Time: "pickup"}, now)
	if f.Live || f.Snapshot {
		t.Fatalf("feed = %+v, want stopped", f)
	}
	if got := f.Example(ShapeTrip); got != "This data stopped on 31 Dec 2016. The plan below is a worked example. To run it, connect live trips." {
		t.Fatalf("Example = %q", got)
	}
	if got := ReadFeed(tbl, Plan{Time: "pickup"}, time.Date(2017, 1, 10, 0, 0, 0, 0, time.UTC)); !got.Live || got.Example(ShapeTrip) != "" {
		t.Fatalf("recent data must be live: %+v", got)
	}
	step := "743"
	if got := ReadFeed(business.Table{Columns: []dataset.ColumnProfile{{Name: "step", Max: &step}}}, Plan{Time: "step"}, now); !got.Steps || got.Live {
		t.Fatalf("a step count is no date: %+v", got)
	}
	if got := ReadFeed(business.Table{}, Plan{}, now); !got.Snapshot || got.Refusal() == "" {
		t.Fatalf("a table with no time column is a snapshot: %+v", got)
	}
}
