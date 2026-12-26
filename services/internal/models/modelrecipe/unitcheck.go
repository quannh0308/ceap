package modelrecipe

import (
	"fmt"
	"slices"
	"strings"
)

// UnitMismatch says, in words, when a recipe's unit names an entity its key does not: the key's own words name another
// entity or none, and the family's reading does not give that key to the unit. It is "" when the unit reads right,
// for any recipe on any family; units are the family's unit keys by kind, as Facts holds them.
func UnitMismatch(r Recipe, units map[string][]string) string {
	kind := r.Unit.Kind
	if kind == "" || kind == UnitDataset || len(r.Unit.Key) == 0 || slices.Equal(units[kind], r.Unit.Key) {
		return ""
	}
	named := unitOf(r.Unit.Key)
	if named == kind {
		return ""
	}
	key := strings.Join(r.Unit.Key, ", ")
	if named == UnitRow {
		return fmt.Sprintf("The recipe calls what it picks %s, but its key %s names no %s: it picks the rows of %s.",
			UnitPlural(kind), key, unitWords(kind), r.Table)
	}
	return fmt.Sprintf("The recipe calls what it picks %s, but its key %s names %s.", UnitPlural(kind), key, UnitPlural(named))
}

// UnitCorrection is the unit kind a recipe's own key names, when the stored kind no longer reads right by
// UnitMismatch's rule: the rows of its table, or the entity the key names.
func UnitCorrection(r Recipe, units map[string][]string) (string, bool) {
	if UnitMismatch(r, units) == "" {
		return "", false
	}
	return unitOf(r.Unit.Key), true
}
