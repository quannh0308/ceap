package domain

import (
	"slices"
	"strings"
)

const minPlaceMatches = 3

// places are the name sets of known places: a lookup whose values hold at least three of a set is in that place.
var places = []struct {
	Name  string
	Names []string
}{
	{Name: "New York", Names: []string{"manhattan", "brooklyn", "queens", "bronx", "staten island"}},
}

// currencies are the currencies of one country only; a shared currency such as the euro names no place.
var currencies = map[string]string{"KES": "Kenya", "CZK": "Czechia", "INR": "India", "GBP": "United Kingdom", "JPY": "Japan"}

// PlaceOf is the place of the data, from code alone: the outside lookup's names, else one country value, else one
// currency of one country, else none.
func PlaceOf(in *Input) string {
	for _, l := range in.Lookups {
		if p := placeOfNames(l.Values); p != "" {
			return p
		}
	}
	if c := only(in.Countries); c != "" {
		return c
	}
	return currencies[strings.ToUpper(only(in.Currencies))]
}

func placeOfNames(values []string) string {
	lower := make([]string, len(values))
	for i, v := range values {
		lower[i] = strings.ToLower(strings.TrimSpace(v))
	}
	for _, p := range places {
		n := 0
		for _, name := range p.Names {
			if slices.Contains(lower, name) {
				n++
			}
		}
		if n >= minPlaceMatches {
			return p.Name
		}
	}
	return ""
}

func only(values []string) string {
	vs := slices.Compact(slices.Sorted(slices.Values(values)))
	if len(vs) != 1 {
		return ""
	}
	return strings.TrimSpace(vs[0])
}
