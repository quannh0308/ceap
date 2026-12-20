package api

import (
	"testing"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/understand/business"
	"github.com/quannh0308/ceap/services/internal/understand/home"
)

func TestAFreeAskMayCutATimeKeyButNeverAPersonalTime(t *testing.T) {
	tbl := business.Table{Dataset: "nyc_yellow", Version: 2, Key: []string{"pickup_at", "rider_id"}, Notes: &business.Notes{Personal: map[string]string{"born_at": "birth date"}},
		Columns: []dataset.ColumnProfile{{Name: "pickup_at", Type: "timestamp", DistinctCount: 1e8}, {Name: "rider_id", Type: "string", DistinctCount: 1e8},
			{Name: "born_at", Type: "timestamp", DistinctCount: 1e6}}}
	got := baseTable(home.Family{}, &tbl)
	want := map[string]bool{"pickup_at": false, "rider_id": true, "born_at": true}
	for _, c := range got.Columns {
		if c.Hidden != want[c.Name] {
			t.Errorf("%s hidden %v", c.Name, c.Hidden)
		}
	}
}
