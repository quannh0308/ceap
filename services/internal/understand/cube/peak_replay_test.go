package cube

import (
	"strings"
	"testing"
)

func TestAReplayReadsItsOwnRunAndRefusesARunIDItDidNotMint(t *testing.T) {
	sqlText, err := ReplayPeakSQL("nyc_yellow", 2, "replay-20161130-20261220t010203")
	if err != nil || !strings.Contains(sqlText, `"ds_nyc_yellow__find_forecast_replay"`) || !strings.Contains(sqlText, "run_id = 'replay-20161130-20261220t010203'") {
		t.Fatalf("replay sql %q %v", sqlText, err)
	}
	if _, err := ReplayPeakSQL("nyc_yellow", 2, "x' OR 1=1 --"); err == nil {
		t.Fatal("a run id with a quote reached the query")
	}
	if PeakSQL("nyc_yellow", 2) == sqlText || !strings.Contains(PeakSQL("nyc_yellow", 2), "max_by(run_id, written_at)") {
		t.Fatal("the shown forecast must keep reading its latest run")
	}
}

func TestAReplayIsReadAgainstWhatHappenedInBothZonesAndSaysNoPushWasSent(t *testing.T) {
	pp, err := ProposePeakPush(PeakInput{Dataset: "nyc_yellow", Version: 2, Points: peakPoints(), Pairs: peakPairs, Replay: true,
		Names: map[string]string{"237": "Upper East Side South", "79": "East Village"}})
	if err != nil {
		t.Fatal(err)
	}
	after := AfterSQL(Plan{Dataset: "nyc_yellow", Version: 2, Distance: "trip_distance"}, pp)
	if !strings.Contains(after, `"ds_nyc_yellow__cube"`) || !strings.Contains(after, "'237'") || !strings.Contains(after, "'79'") ||
		!strings.Contains(after, "'2016-12-01'") || !strings.Contains(after, "element_at(sums, 'trip_distance')") {
		t.Fatalf("after sql %q", after)
	}
	var rows [][]string
	for _, s := range pp.Slots {
		rows = append(rows, []string{s.Zone, s.At.Format("2006-01-02"), itoa(s.At.Hour()), "1000", "3000", "1200000"},
			[]string{s.Held, s.At.Format("2006-01-02"), itoa(s.At.Hour()), "500", "1000", "600000"})
	}
	hours := ReadAfter(append(rows, []string{"x", "not a day", "1", "1", "1", "1"}))
	if len(hours) != 2*len(pp.Slots) || hours[0].Speed != 9 {
		t.Fatalf("after %+v", hours[:2])
	}
	r := PeakReplay{State: ReplayForecasting, Label: ReplayLabel, Origin: "2016-11-30", Plan: pp}
	ReadReplay(&r, peakPoints(), hours)
	first := r.Slots[0]
	if len(r.Slots) != len(pp.Slots) || first.Actual != 1000 || first.HeldActual != 500 || first.Name == "" {
		t.Fatalf("slots %+v", r.Slots)
	}
	if r.Rides == nil || r.Rides.Label != ReplayLabel || pp.Label != ReplayLabel {
		t.Fatalf("reads %+v label %q", r.Rides, pp.Label)
	}
	if !strings.HasPrefix(r.Text, "Replay, not a test: the forecast knew the data up to 30 Nov 2016") || !strings.Contains(r.Text, "No push reached anyone") {
		t.Fatalf("text %q", r.Text)
	}
}

func itoa(n int) string { return fmtN(float64(n), 0) }
