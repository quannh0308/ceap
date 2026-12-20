package pipeline

import (
	"testing"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/understand/business"
)

func TestTheTablesLinkOnlyByTheirForeignKeysOnceEach(t *testing.T) {
	cols := func(names ...string) []dataset.ColumnProfile {
		var out []dataset.ColumnProfile
		for _, n := range names {
			out = append(out, dataset.ColumnProfile{Name: n})
		}
		return out
	}
	g := business.Group{Tables: []business.Table{
		{Dataset: "fin_account", Key: []string{"pk"}, Columns: cols("pk", "district_id", "fk_district_district_id")},
		{Dataset: "fin_trans", Key: []string{"pk"}, Columns: cols("pk", "account_id", "fk_account_account_id")},
		{Dataset: "fin_district", Key: []string{"pk"}, Columns: cols("pk", "a2")},
	}}
	g.Links = business.FindLinks(g.Tables)
	got := tableArrows(g)
	want := []DiagramArrow{{From: "t:fin_account", To: "t:fin_district", Label: "by district"}, {From: "t:fin_trans", To: "t:fin_account", Label: "by account"}}
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("arrows %+v", got)
	}
}
