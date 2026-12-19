package cube

import (
	"strings"
	"testing"
)

func TestTheForHireYearsReadTheLoadedRecordsAndTheCubeMonths(t *testing.T) {
	e := Enriched{Dataset: "fhv_trips_2015", Version: 3, Source: Source{Join: map[string]string{"time": "pickup_datetime"}}}
	got := ForHireYearsSQL(Plan{Dataset: "nyc_yellow", Version: 2}, e)
	for _, part := range []string{`year("pickup_datetime")`, `FROM "ds_fhv_trips_2015" WHERE _dataset_version = 3`, `FROM "ds_nyc_yellow__cube" WHERE _dataset_version = 2 AND grain = 'month' AND month >= '2015-01'`, "ON c.y = f.y ORDER BY 1"} {
		if !strings.Contains(got, part) {
			t.Fatalf("missing %q in %s", part, got)
		}
	}
}
