package home

import (
	"strings"
	"testing"

	"github.com/quannh0308/ceap/services/internal/understand/business"
)

func TestWatchSQLCountsOpenOrdersAsTheBrainJobDoes(t *testing.T) {
	f := Family{ID: "o", Members: []Member{{Table: business.Table{Dataset: "o", Version: 5}}}, Shop: Shop{Orders: "o", OrderKey: "order_id", OrderedAt: "bought", DeliveredAt: "delivered"}}
	sql := watchSQL(f, Prediction{ScoreTable: "score_o_low", TopCut: 0.1234})
	for _, want := range []string{`FROM "score_o_low" s JOIN (SELECT * FROM "ds_o" WHERE _dataset_version = 5) o`, `s.chance > 0.1234`, `try_cast(o."delivered" AS timestamp) IS NULL`, `INTERVAL '60' DAY`} {
		if !strings.Contains(sql, want) {
			t.Errorf("%s lacks %s", sql, want)
		}
	}
	if got := watchSQL(Family{}, Prediction{ScoreTable: "s", TopCut: 0.5}); got != `SELECT count(*) FROM "s" s WHERE s.chance > 0.5000` {
		t.Errorf("no order columns: %s", got)
	}
}
