package registry

import "math"

const (
	AgreeWithin = 0.01
	AgreeShare  = 0.99
)

type ScorePair struct {
	Online float64
	Batch  float64
}

type Agreement struct {
	Pairs       int
	Agreed      int
	Share       float64
	LeaveShadow bool
}

func MergeFeatures(names []string, lookup, record map[string]float64) (map[string]float64, bool) {
	row := make(map[string]float64, len(names))
	cold := len(lookup) == 0
	for _, name := range names {
		row[name] = pickFeature(name, lookup, record)
	}
	return row, cold
}

func pickFeature(name string, lookup, record map[string]float64) float64 {
	if v, ok := record[name]; ok && !math.IsNaN(v) {
		return v
	}
	if v, ok := lookup[name]; ok && !math.IsNaN(v) {
		return v
	}
	return 0
}

func MeasureAgreement(pairs []ScorePair) Agreement {
	a := Agreement{Pairs: len(pairs)}
	for _, p := range pairs {
		if math.Abs(p.Online-p.Batch) <= AgreeWithin {
			a.Agreed++
		}
	}
	if a.Pairs > 0 {
		a.Share = float64(a.Agreed) / float64(a.Pairs)
	}
	a.LeaveShadow = a.Pairs > 0 && a.Share >= AgreeShare
	return a
}
