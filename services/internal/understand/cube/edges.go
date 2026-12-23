package cube

import "slices"

// partialEdge is the share of a series' middle value under which a first or last period reads as one the data
// covers only in part, such as a shop's first week of trade or a month cut short by the export.
const partialEdge = 0.1

// FullPeriods is the first and the last period of a series whose row count is not a part period at its edge: an edge
// under a tenth of the series' middle count is left out, so a trend line never starts or ends on a period the data
// holds only part of. trimmed says some edge was left out; a series of fewer than 2 such periods keeps every period.
func FullPeriods(rows []float64) (lo, hi int, trimmed bool) {
	if len(rows) < 3 {
		return 0, len(rows) - 1, false
	}
	sorted := slices.Clone(rows)
	slices.Sort(sorted)
	bar := sorted[len(sorted)/2] * partialEdge
	lo, hi = 0, len(rows)-1
	for lo < hi && rows[lo] < bar {
		lo++
	}
	for hi > lo && rows[hi] < bar {
		hi--
	}
	if hi-lo < 1 {
		return 0, len(rows) - 1, false
	}
	return lo, hi, lo > 0 || hi < len(rows)-1
}
