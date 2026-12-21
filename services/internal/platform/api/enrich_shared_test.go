package api

import (
	"context"
	"testing"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/platform/config"
	"github.com/quannh0308/ceap/services/internal/understand/cube"
)

// A person uploaded the TLC zone lookup as tlc_zones and the Central Park weather by hand. Every taxi family reads
// them: the zone names through location_id, which ends its pu_location_id, and the weather by day over the days it holds.
func TestAnUploadedZoneLookupAndTheWeatherJoinEveryTaxiFamily(t *testing.T) {
	ctx := context.Background()
	_, h, _, _ := newSweepFixture(t)
	cat := h.deps.Datasets.(shopCatalog)
	cat.sets["tlc_zones"] = dataset.Dataset{ID: "tlc_zones", Version: 5, Status: dataset.StatusReady, RowCount: 265, Schema: dataset.Schema{Status: dataset.SchemaConfirmed,
		EntityKey: []string{"location_id"}, Meanings: map[string]string{"location_id": "zone id", "borough": "borough", "zone": "zone name", "service_zone": "service"}}}
	cat.sets[cube.SourceWeather] = dataset.Dataset{ID: cube.SourceWeather, Version: 2, Status: dataset.StatusReady, RowCount: 466_034, Schema: dataset.Schema{Status: dataset.SchemaConfirmed}}
	day := pcol("date", "bigint", 57_000, 466_034, 0)
	day.Min, day.Max = ptrTo("18690101"), ptrTo("20261211")
	cat.profiles[cube.SourceWeather] = []dataset.ColumnProfile{day}
	h.deps.Catalog = &fakeCatalog{datasets: []dataset.Dataset{cat.sets["taxi_trips"], cat.sets["tlc_zones"], cat.sets[cube.SourceWeather]}}
	s := NewServer(config.Config{}, h.deps)
	f, _, err := s.loadFamily(ctx, "taxi_trips")
	if err != nil {
		t.Fatal(err)
	}
	all, err := s.familyEnriched(ctx, f)
	if err != nil {
		t.Fatal(err)
	}
	zones, weather := all[cube.SourceZones], all[cube.SourceWeather]
	if !zones.Ready() || zones.Dataset != "tlc_zones" || zones.Version != 5 || zones.Source.Join["place"] != "location_id" {
		t.Fatalf("zones %+v", zones)
	}
	if want := `SELECT CAST(CAST("location_id" AS bigint) AS varchar) AS place, max(zone) AS zone, max(borough) AS borough FROM "ds_tlc_zones" WHERE _dataset_version = 5 GROUP BY 1`; cube.ZoneNamesSQL(zones) != want {
		t.Fatalf("zone sql %s", cube.ZoneNamesSQL(zones))
	}
	if !weather.Ready() || weather.Source.From != "1869-01-01" || weather.Source.To != "2026-12-11" {
		t.Fatalf("weather %+v", weather)
	}
	cat.sets["tlc_zones"] = dataset.Dataset{ID: "tlc_zones", Version: 5, Status: dataset.StatusReady, RowCount: 265, Schema: dataset.Schema{Status: dataset.SchemaConfirmed,
		EntityKey: []string{"location_id"}, Meanings: map[string]string{"location_id": "zone id", "name": "zone name"}}}
	if _, ok := zoneLookupKey(new(cat.sets["tlc_zones"]), "pu_location_id"); ok {
		t.Fatal("a table with no zone and borough is not a zone lookup")
	}
}
