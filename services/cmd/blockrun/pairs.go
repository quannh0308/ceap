package main

import (
	"fmt"
	"slices"

	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
	"github.com/quannh0308/ceap/services/internal/understand/cube"
)

// heldPairs are the stored pairs whose two zones are both still in the scored zone set (kept or set aside by the
// filter), as PickPeaks takes them, and
// the pairs dropped because a zone left the set; re-pairing needs a new recipe version.
func heldPairs(pairs []mr.Pair, units []Unit) (held map[string]string, dropped []string) {
	zones := map[string]bool{}
	for i := range units {
		zones[units[i].Zone] = true
	}
	held = map[string]string{}
	for _, p := range pairs {
		if zones[p.Treated] && zones[p.Held] {
			held[p.Treated] = p.Held
			continue
		}
		dropped = append(dropped, fmt.Sprintf("%s with %s", p.Treated, p.Held))
	}
	slices.Sort(dropped)
	return held, dropped
}

func readPairs(v any) ([]mr.Pair, error) {
	pairs, ok := v.([]mr.Pair)
	if !ok || len(pairs) == 0 {
		return nil, permanent("the peak rule needs the matched pairs of this recipe version; accept the version to make them")
	}
	return pairs, nil
}

// forecastPoints are the rides forecast of the zone-hours in the form PickPeaks and the peak push read.
func forecastPoints(units []Unit) []cube.ForecastPoint {
	out := make([]cube.ForecastPoint, 0, len(units))
	for i := range units {
		u := &units[i]
		if u.Band != cube.PeakBand {
			continue
		}
		out = append(out, cube.ForecastPoint{Zone: u.Zone, At: readAt(u.At), Rides: u.Values["rides"], Speed: u.Values["speed"], Peak: u.Peak,
			Origin: readAt(u.Origin), Method: u.Method})
	}
	return out
}
