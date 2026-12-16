package readout

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestRunRowsRefusesSQLWithNoLimitOrALimitOver100(t *testing.T) {
	r := NewAthenaRunner(&fakeAthena{pages: [][][]string{{{"h"}, {"a"}}}}, "ceap-dev", "c", noSleep)
	ctx := context.Background()
	for _, sql := range []string{
		"SELECT * FROM ceap.ds_x",
		"SELECT * FROM ceap.ds_x LIMIT 101",
		"SELECT * FROM (SELECT * FROM ceap.ds_x LIMIT 5) WHERE a = 1",
	} {
		if _, err := r.RunRows(ctx, sql, nil, 100); !errors.Is(err, ErrNoLimit) {
			t.Fatalf("%q: %v", sql, err)
		}
	}
	if _, err := r.RunRows(ctx, "SELECT * FROM ceap.ds_x LIMIT 20", nil, 10); !errors.Is(err, ErrNoLimit) {
		t.Fatalf("over the caller's max: %v", err)
	}
	for _, sql := range []string{"select a from t limit 100", "SELECT a FROM t ORDER BY a LIMIT 5 OFFSET 10;", "SELECT a FROM t LIMIT 3\n"} {
		if rows, err := r.RunRows(ctx, sql, nil, 0); err != nil || len(rows) != 1 {
			t.Fatalf("%q: %v %v", sql, rows, err)
		}
	}
}

func TestRunMeasuredSaysTheBytesScannedAndAHeavyRunnerWaitsLonger(t *testing.T) {
	fake := &fakeAthena{pages: [][][]string{{{"h"}, {"7"}}}, scanned: 5 << 30}
	r := NewAthenaRunner(fake, "ceap-dev-heavy", "c", noSleep).WithWait(10 * time.Minute)
	rows, id, scanned, err := r.RunMeasured(context.Background(), "SELECT count(*) FROM t", nil)
	if err != nil || id != "q1" || scanned != 5<<30 || rows[0][0] != "7" || r.wait != 10*time.Minute {
		t.Fatalf("%v %q %d %v", rows, id, scanned, err)
	}
	fake.err = errors.New("down")
	if _, id, _, err := r.RunMeasured(context.Background(), "SELECT 1", nil); err == nil || id != "" {
		t.Fatalf("start error %q %v", id, err)
	}
}
