package business

import (
	"cmp"
	"fmt"
	"math"
	"regexp"
	"strings"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/understand/packs"
)

var (
	personName = regexp.MustCompile(`customer|person|user|nameorig|buyer|client`)
	amountName = regexp.MustCompile(`amount|value|price|total|payment|spend|revenue|surcharge|fee|toll|fare|tip`)
)

var RFMSegments = []string{"champions", "loyal", "new", "at risk", "dormant"}

// rfmWords are the words a family that is not a shop reads for the shop's segments.
var rfmWords = map[string]string{"champions": "most active", "loyal": "regular", "new": "new", "at risk": "slowing", "dormant": "inactive"}

// SegmentWord is the word the family's packs use for a segment: the shop keeps "champions" and "loyal", other data reads "most active" and "regular".
func SegmentWord(active []packs.Pack, segment string) string {
	if shopActive(active) {
		return segment
	}
	return cmp.Or(rfmWords[segment], segment)
}

const RFMCase = `CASE WHEN r >= 4 AND f >= 4 AND m >= 4 THEN 'champions' WHEN r >= 4 AND f <= 2 THEN 'new' ` +
	`WHEN r >= 3 AND f >= 3 THEN 'loyal' WHEN r <= 2 AND f >= 3 THEN 'at risk' WHEN r <= 2 THEN 'dormant' ELSE 'others' END`

func plain(name string) string {
	return strings.NewReplacer("_", "", " ", "").Replace(strings.ToLower(name))
}

func pickRFM(t Table) (person, at, amount string, ok bool) {
	for ic := range t.Columns {
		c := &t.Columns[ic]
		switch {
		case strings.HasSuffix(c.Name, dataset.HashSuffix):
		case person == "" && personName.MatchString(plain(c.Name)) && c.DistinctCount >= MinSupport:
			person = c.Name
		case amount == "" && c.Mean != nil && c.DistinctCount > 10 && amountName.MatchString(plain(c.Name)) && !strings.HasSuffix(c.Name, "_id"):
			amount = c.Name
		case at == "" && (c.Name == t.Time || IsTime(*c)):
			at = c.Name
		}
	}
	return person, at, amount, person != "" && at != "" && amount != ""
}

func timeValue(t Table, col string) string {
	if c, ok := t.Column(col); ok && c.Mean != nil && !IsTime(c) {
		return "CAST(" + Quote(col) + " AS double)"
	}
	if c, ok := t.Column(col); ok && IsTime(c) && c.Type == "string" {
		return "to_unixtime(" + ts(Quote(col)) + ")"
	}
	return "to_unixtime(CAST(" + Quote(col) + " AS timestamp))"
}

func RFMProbes(g Group) []Probe {
	var out []Probe
	for _, t := range g.Tables {
		person, at, amount, ok := pickRFM(t)
		if !ok {
			continue
		}
		out = append(out, rfmProbe(t, person, at, amount, g.Packs))
	}
	return out
}

func rfmProbe(t Table, person, at, amount string, active []packs.Pack) Probe {
	sql := fmt.Sprintf(`SELECT segment, count(*), max(repeaters) FROM (SELECT %s segment, repeaters FROM (SELECT ntile(5) OVER (ORDER BY last) r, `+
		`ntile(5) OVER (ORDER BY n) f, ntile(5) OVER (ORDER BY spend) m, count_if(n >= 2) OVER () repeaters FROM (SELECT %s p, max(%s) last, `+
		`count(*) n, sum(try_cast(%s AS double)) spend FROM %s WHERE %s IS NOT NULL GROUP BY 1))) GROUP BY 1 ORDER BY 2 DESC`,
		RFMCase, Quote(person), timeValue(t, at), Quote(amount), Pin(t), Quote(person))
	return Probe{SQL: sql, Facts: func(rows [][]string) []Fact { return rfmFacts(t, person, sql, rows, active) }}
}

func rfmFacts(t Table, person, sql string, rows [][]string, active []packs.Pack) []Fact {
	counts := map[string]int64{}
	var total, repeaters int64
	for _, r := range rows {
		v, err := parseInts(r[1:min(len(r), 3)], 2)
		if err == nil {
			counts[r[0]], total, repeaters = v[0], total+v[0], v[1]
		}
	}
	if total < MinSupport || repeaters < MinSupport/10 {
		return nil
	}
	var bars []Bar
	var parts, names []string
	for _, s := range RFMSegments {
		w := SegmentWord(active, s)
		bars = append(bars, Bar{Label: w, Value: float64(counts[s])})
		parts, names = append(parts, fmt.Sprintf("%s %s", count(counts[s]), w)), append(names, w)
	}
	return []Fact{{
		Kind: "segment", Dataset: t.Dataset, Columns: []string{person},
		Question: fmt.Sprintf("Which of the %s %s values are %s or %s?", count(total), words(person), strings.Join(names[:len(names)-1], ", "), names[len(names)-1]),
		Finding:  fmt.Sprintf("By recency, frequency and spend in fifths: %s (%s in no segment).", strings.Join(parts, ", "), count(counts["others"])),
		Score:    1 + math.Log10(float64(total)), Support: total, SQL: sql, Chart: bars, Action: "segment",
	}}
}
