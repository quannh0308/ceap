package business

import (
	"strings"
	"testing"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
)

func TestASurchargeFilledOn30RowsMakesNoFactAndComparesLikeWithLike(t *testing.T) {
	mean, lo, hi := 2.0, "0", "2.5"
	surcharge := dataset.ColumnProfile{Name: "congestion_surcharge", Type: "double", RowCount: 962_681_221, NullCount: 962_681_191, NonNullCount: 30, DistinctCount: 2, Mean: &mean, Min: &lo, Max: &hi}
	flag := dataset.ColumnProfile{Name: "store_and_fwd_flag", Type: "string", RowCount: 962_681_221, DistinctCount: 3}
	g := Group{Tables: []Table{{Dataset: "nyc_yellow", Version: 2, Rows: 962_681_221, Columns: []dataset.ColumnProfile{surcharge, flag}}}}
	if probes := RateProbes(g); len(probes) != 0 {
		t.Fatalf("a not-collected column is mined: %v", probes[0].SQL)
	}
	p := rateProbe(g.Tables[0], "congestion_surcharge", "store_and_fwd_flag")
	if !strings.Contains(p.SQL, `/ sum(count(try_cast("congestion_surcharge" AS double))) OVER ()`) {
		t.Fatalf("the overall mean must count the same filled rows as the group mean: %s", p.SQL)
	}
	if got := p.Facts([][]string{{"Y", "30", "2.0", "2.0"}, {"N", "962681191", "", "2.0"}}); len(got) != 0 {
		t.Fatalf("2.00 against 2.00 is no relation: %+v", got)
	}
}
