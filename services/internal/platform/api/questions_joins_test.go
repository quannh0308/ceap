package api

import (
	"testing"

	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
)

func TestAStoryJoinIsListedOnBothTablesWithItsColumns(t *testing.T) {
	if !joinsOn("PickupZone", "PickupZone", "zone_code") || !joinsOn("drop_zone_code", "PickupZone", "zone_code") || joinsOn("fare", "PickupZone", "zone_code") || joinsOn("x_id", "", "id") {
		t.Fatal("joinsOn")
	}
	j := joinLink{from: "parcels", to: "depots", pairs: []gen.GroupLinkJoin{{Column: "from_depot_code", Other: "depot_code"}, {Column: "to_depot_code", Other: "depot_code"}}}
	var main, other []gen.GroupLink
	if h := joinLinkHits("parcels", []joinLink{j}, main); len(h) != 1 {
		t.Fatalf("an unlisted join is not a hit: %v", h)
	}
	mergeJoin(&main, j.to, j.pairs, "r")
	mergeJoin(&other, j.from, swapPairs(j.pairs), "r")
	if len(main) != 1 || main[0].Source != gen.GroupLinkSourceJoin || main[0].Column != "from_depot_code, to_depot_code" || (*other[0].Joins)[1].Other != "to_depot_code" {
		t.Fatalf("main %+v other %+v", main, other)
	}
	if h := append(joinLinkHits("parcels", []joinLink{j}, main), joinLinkHits("depots", []joinLink{j}, other)...); len(h) != 0 {
		t.Fatalf("listed joins still hit: %v", h)
	}
	found := []gen.GroupLink{{Dataset: "depots", Column: "depot_code", Source: gen.GroupLinkSourceFound}}
	mergeJoin(&found, "depots", j.pairs, "r")
	if len(found) != 1 || found[0].Source != gen.GroupLinkSourceFound || found[0].Joins == nil {
		t.Fatalf("a found link gains the join columns in place %+v", found)
	}
}
