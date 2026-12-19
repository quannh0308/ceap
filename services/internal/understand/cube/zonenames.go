package cube

import (
	"context"
	"fmt"
	"strings"

	"github.com/quannh0308/ceap/services/internal/prove/readout"
)

// Zone is one row of the zone lookup.
type Zone struct {
	Name    string `json:"name"`
	Borough string `json:"borough,omitempty"`
}

// Label is how a person reads the zone: "Penn Station/Madison Sq West (Manhattan)"; the id stays in the engineer view.
func (z Zone) Label() string {
	if z.Borough == "" || strings.EqualFold(z.Borough, "unknown") || strings.EqualFold(z.Borough, z.Name) {
		return z.Name
	}
	return z.Name + " (" + z.Borough + ")"
}

// ZoneNames are the zones of the loaded zone lookup by place id.
type ZoneNames map[string]Zone

// Labels maps each place id to its label.
func (n ZoneNames) Labels() PlaceNames {
	out := PlaceNames{}
	for id, z := range n {
		out[id] = z.Label()
	}
	return out
}

// ZoneNamesSQL is the one query that reads the zone lookup: the place id as text, its zone and its borough.
func ZoneNamesSQL(e Enriched) string {
	return fmt.Sprintf(`SELECT %s AS place, max(zone) AS zone, max(borough) AS borough FROM %s WHERE _dataset_version = %d GROUP BY 1`,
		placeKey(joinColumn(e, "place")), enrichTable(e), e.Version)
}

// ReadZoneNames is the shared reader of the zone lookup, used by the story, the answers, the findings, the actions and
// the picture. A family with no loaded lookup has no names.
func ReadZoneNames(ctx context.Context, q readout.QueryRunner, enriched map[string]Enriched) (ZoneNames, string, error) {
	e, ok := enriched[SourceZones]
	if !ok || !e.Ready() {
		return nil, "", nil
	}
	sqlText := ZoneNamesSQL(e)
	rows, err := q.RunQuery(ctx, sqlText, nil)
	if err != nil {
		return nil, sqlText, fmt.Errorf("read the zone names: %w", err)
	}
	return readZoneRows(rows), sqlText, nil
}

func readZoneRows(rows []readout.Row) ZoneNames {
	out := ZoneNames{}
	for _, r := range rows {
		if len(r) >= 2 && r[1] != "" {
			z := Zone{Name: r[1]}
			if len(r) >= 3 {
				z.Borough = r[2]
			}
			out[strings.TrimSuffix(r[0], ".0")] = z
		}
	}
	return out
}
