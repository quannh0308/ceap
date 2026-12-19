package cube

import (
	"context"
	"fmt"
	"strings"

	"github.com/quannh0308/ceap/services/internal/prove/readout"
)

// PlaceNames are the zone names by place id, read from the loaded zone lookup.
type PlaceNames map[string]string

// placeLabel names one place: "zone 186 (Penn Station/Madison Sq West)" once the lookup is loaded, else its column and id.
func placeLabel(p Plan, names PlaceNames, id string) string {
	if n := names[id]; n != "" {
		return fmt.Sprintf("zone %s (%s)", id, n)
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

// ReadPlaceNames reads the zone names of the loaded zone lookup; no lookup gives no names.
func ReadPlaceNames(ctx context.Context, q readout.QueryRunner, p Plan, enriched map[string]Enriched) (PlaceNames, error) {
	e, ok := enriched[SourceZones]
	if !ok || !e.Ready() || p.Place == "" {
		return nil, nil
	}
	sqlText := fmt.Sprintf(`SELECT %s AS place, max(zone) AS zone FROM %s WHERE _dataset_version = %d GROUP BY 1`, placeKey(joinColumn(e, "place")), enrichTable(e), e.Version)
	rows, err := q.RunQuery(ctx, sqlText, nil)
	if err != nil {
		return nil, fmt.Errorf("read the zone names: %w", err)
	}
	out := PlaceNames{}
	for _, r := range rows {
		if len(r) >= 2 && r[1] != "" {
			out[strings.TrimSuffix(r[0], ".0")] = r[1]
		}
	}
	return out, nil
}
