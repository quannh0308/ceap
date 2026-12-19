package cube

import (
	"context"

	"github.com/quannh0308/ceap/services/internal/prove/readout"
)

// PlaceNames are the zone names by place id, read from the loaded zone lookup.
type PlaceNames map[string]string

// placeLabel names one place: "Penn Station/Madison Sq West (Manhattan)" once the lookup is loaded, else its column and
// id. The id stays in the statement's SQL and cube rows.
func placeLabel(p Plan, names PlaceNames, id string) string {
	if n := names[id]; n != "" {
		return n
	}
	return words(p.Place) + " " + id
}

// placeBar is a place's short label on a chart: its zone name, else its column and id.
func placeBar(p Plan, names PlaceNames, id string) string {
	if n := names[id]; n != "" {
		return n
	}
	return words(p.Place) + " " + id
}

// placesWord is the plural of the place column: "zones" once the lookup names them, else "<column> values".
func placesWord(p Plan, named bool) string {
	if named {
		return "zones"
	}
	return words(p.Place) + " values"
}

// ZonesReady is whether the zone lookup of a family is loaded, so its places read by name.
func ZonesReady(enriched map[string]Enriched) bool {
	e, ok := enriched[SourceZones]
	return ok && e.Ready()
}

// ReadPlaceNames reads the zone labels of the loaded zone lookup; no lookup gives no names.
func ReadPlaceNames(ctx context.Context, q readout.QueryRunner, p Plan, enriched map[string]Enriched) (PlaceNames, error) {
	if p.Place == "" {
		return nil, nil
	}
	zones, _, err := ReadZoneNames(ctx, q, enriched)
	if err != nil || zones == nil {
		return nil, err
	}
	return zones.Labels(), nil
}
