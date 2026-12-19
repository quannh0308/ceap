package askceap

import (
	"strings"
	"testing"
)

func TestNoShapeAsksTheHourCellsOrTheProfiles(t *testing.T) {
	for shape, grains := range shapeGrains {
		for _, g := range GrainsOf(shape) {
			if g.Name == "place_hour_day" || strings.Contains(g.Name, "profile") {
				t.Errorf("shape %s offers grain %s to the ask", shape, g.Name)
			}
		}
		if len(grains) == 0 {
			t.Errorf("shape %s has no grain", shape)
		}
	}
}
