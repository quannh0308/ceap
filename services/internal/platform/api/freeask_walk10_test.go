package api

import (
	"testing"

	"github.com/quannh0308/ceap/services/internal/understand/askceap"
)

func TestTheZonesAreLinkedOnEveryLocationTheCubeDoesNotKey(t *testing.T) {
	sc := &askceap.Scope{Tables: []askceap.Table{
		{Name: "ds_tlc__cube", Dataset: "tlc", Cube: true, Keys: map[string]string{"place": "pu_location_id"}},
		{Name: "ds_tlc", Dataset: "tlc", Columns: []askceap.Column{{Name: "pu_location_id"}, {Name: "do_location_id"}, {Name: "vendor_id"}}},
		{Name: "ds_fhv", Dataset: "fhv", Columns: []askceap.Column{{Name: "p_ulocation_id"}, {Name: "d_olocation_id"}}},
	}}
	zones := askceap.Lookup{Name: askceap.JoinZones, Dataset: "tlc_zones", Version: 3, Columns: []askceap.Column{{Name: "zone", Words: "pickup zone", Values: []string{"JFK Airport"}}, {Name: "borough", Words: "pickup borough"}}}
	linkZones(sc, &zones)
	tlc, fhv := sc.Tables[1], sc.Tables[2]
	if len(tlc.Links) != 1 || tlc.Links[0].On != "do_location_id" || tlc.Links[0].Prefix != "dropoff_" {
		t.Fatalf("%+v", tlc.Links)
	}
	if col, ok := tlc.Column("dropoff_zone"); !ok || col.Words != "dropoff zone" || len(col.Values) != 1 {
		t.Fatalf("%+v", tlc.Columns)
	}
	if len(fhv.Links) != 2 || fhv.Links[0].Prefix != "pickup_" || fhv.Links[1].Prefix != "dropoff_" {
		t.Fatalf("%+v", fhv.Links)
	}
	if zones.Columns[0].Name != "zone" || zones.Columns[0].Words != "pickup zone" {
		t.Fatalf("the cube's lookup changed: %+v", zones.Columns)
	}
}
