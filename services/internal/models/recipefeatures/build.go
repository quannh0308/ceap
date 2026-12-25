package recipefeatures

import (
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Inputs are what one event brings and what the online items hold for it.
type Inputs struct {
	// Record is the event's own values, by source column.
	Record map[string]any
	// Stored is the unit's last batch feature row, for features no record column gives.
	Stored map[string]float64
	// History is the history key's earlier rows; nil reads as a key with no earlier rows.
	History *HistoryItem
	// Embedding is the vector of the version's embedded input, when it uses one.
	Embedding []float64
	// Now is the event's time when the record names none.
	Now time.Time
}

// Row is one feature row; a missing value is NaN, as the batch matrix holds it.
type Row map[string]float64

// Built is a feature row and, for each feature, where its value came from.
type Built struct {
	Row     Row
	From    map[string]string
	Missing []string
}

var unsafeChars = regexp.MustCompile(`[^a-z0-9_]`)

// SafeName is a column's name as the feature names spell it.
func SafeName(name string) string { return unsafeChars.ReplaceAllString(strings.ToLower(name), "_") }

// Build makes the version's feature row from one event, by the same rules the batch serve job used.
func (s Spec) Build(in Inputs) Built {
	b := Built{Row: Row{}, From: map[string]string{}}
	at, hasAt := s.eventTime(in)
	var hist map[string]float64
	for _, f := range s.Features {
		v, from := math.NaN(), ""
		switch {
		case slices.Contains(s.Stored, f):
		case strings.HasPrefix(f, "r_"):
			v, from = s.number(f, in)
		case strings.HasPrefix(f, "c_"):
			v, from = s.code(f, in)
		case f == "t_hour" || f == "t_weekday":
			v, from = clockFeature(f, at, hasAt)
		case strings.HasPrefix(f, "h_"):
			if hist == nil {
				hist = s.History.Features(in.History, at)
			}
			v, from = hist[f], "history"
		case strings.HasPrefix(f, "e_"):
			v, from = embedded(f, s.Embedding, in.Embedding)
		}
		if from == "" {
			if stored, ok := in.Stored[f]; ok {
				v, from = stored, "stored"
			}
		}
		if from == "" {
			b.Missing = append(b.Missing, f)
		}
		b.Row[f], b.From[f] = v, from
	}
	return b
}

func (s Spec) number(f string, in Inputs) (v float64, from string) {
	raw, ok := in.Record[s.Numbers[f]]
	if !ok {
		return math.NaN(), ""
	}
	return toDouble(raw), "record"
}

func (s Spec) code(f string, in Inputs) (v float64, from string) {
	col := s.Categories[f]
	raw, ok := in.Record[col.Name]
	if !ok {
		return 0, ""
	}
	text, ok := SparkText(raw, col.Type)
	if !ok {
		return 0, "record"
	}
	return s.Codes[col.Name][text], "record"
}

// eventTime is the record's time value, else the event's own time.
func (s Spec) eventTime(in Inputs) (float64, bool) {
	if s.Time == nil {
		return math.NaN(), false
	}
	if raw, ok := in.Record[s.Time.Column]; ok && raw != nil {
		if !s.Time.Clock {
			v := toDouble(raw)
			return v, !math.IsNaN(v)
		}
		if t, ok := ReadTime(raw); ok {
			return float64(t.Unix()), true
		}
		return math.NaN(), false
	}
	if in.Now.IsZero() {
		return math.NaN(), false
	}
	return float64(in.Now.UTC().Unix()), true
}

func clockFeature(f string, at float64, ok bool) (v float64, from string) {
	if !ok {
		return math.NaN(), "record"
	}
	t := time.Unix(int64(at), 0).UTC()
	if f == "t_hour" {
		return float64(t.Hour()), "record"
	}
	return float64(int(t.Weekday()) + 1), "record"
}

func embedded(f string, e *Embedding, vec []float64) (v float64, from string) {
	if e == nil || len(vec) == 0 {
		return math.NaN(), ""
	}
	i, err := strconv.Atoi(strings.TrimPrefix(f, e.Prefix))
	if err != nil || i < 0 || i >= len(vec) {
		return math.NaN(), ""
	}
	return vec[i], "embedding"
}

// toDouble reads a value as Spark's cast to double does: numbers, numeric text and booleans; anything else is NaN.
func toDouble(raw any) float64 {
	switch x := raw.(type) {
	case float64:
		return x
	case float32:
		return float64(x)
	case int:
		return float64(x)
	case int64:
		return float64(x)
	case json.Number:
		v, err := x.Float64()
		if err != nil {
			return math.NaN()
		}
		return v
	case bool:
		if x {
			return 1
		}
		return 0
	case string:
		v, err := strconv.ParseFloat(strings.TrimSpace(x), 64)
		if err != nil {
			return math.NaN()
		}
		return v
	}
	return math.NaN()
}

var timeLayouts = []string{time.RFC3339Nano, "2006-01-02 15:04:05.999999999", "2006-01-02T15:04:05.999999999", time.DateTime, time.DateOnly}

// ReadTime reads a time value as UTC: RFC 3339 text, Spark's timestamp text, a date, or epoch seconds.
func ReadTime(raw any) (time.Time, bool) {
	switch x := raw.(type) {
	case string:
		s := strings.TrimSuffix(strings.TrimSpace(x), " UTC")
		for _, layout := range timeLayouts {
			if t, err := time.Parse(layout, s); err == nil {
				return t.UTC(), true
			}
		}
		return time.Time{}, false
	case time.Time:
		return x.UTC(), true
	}
	v := toDouble(raw)
	if math.IsNaN(v) {
		return time.Time{}, false
	}
	return time.Unix(int64(math.Floor(v)), 0).UTC(), true
}

// SparkText is a value as Spark's cast to string writes it for a column of the given type, which is how the
// frequency codes were keyed; false means the value is null.
func SparkText(raw any, kind string) (string, bool) {
	if raw == nil {
		return "", false
	}
	kind = strings.ToLower(kind)
	switch {
	case kind == "boolean":
		return strconv.FormatBool(toDouble(raw) != 0), true
	case kind == "date":
		t, ok := ReadTime(raw)
		return t.Format(time.DateOnly), ok
	case strings.HasPrefix(kind, "timestamp"):
		t, ok := ReadTime(raw)
		return t.Format(time.DateTime), ok
	case kind == "double" || kind == "float":
		v := toDouble(raw)
		return JavaDouble(v), !math.IsNaN(v) || isNaNText(raw)
	case isInteger(kind):
		v := toDouble(raw)
		if math.IsNaN(v) {
			return "", false
		}
		return strconv.FormatInt(int64(v), 10), true
	}
	switch x := raw.(type) {
	case string:
		return x, true
	case bool:
		return strconv.FormatBool(x), true
	}
	v := toDouble(raw)
	if math.IsNaN(v) {
		return fmt.Sprint(raw), true
	}
	return strconv.FormatFloat(v, 'f', -1, 64), true
}

func isNaNText(raw any) bool {
	s, ok := raw.(string)
	return ok && strings.EqualFold(strings.TrimSpace(s), "nan")
}

func isInteger(kind string) bool {
	switch kind {
	case "bigint", "int", "integer", "smallint", "tinyint", "long", "short", "byte":
		return true
	}
	return false
}

// JavaDouble writes a double as Java's Double.toString does: plain with at least one decimal between 1e-3 and 1e7,
// else as d.dddE±n.
func JavaDouble(v float64) string {
	switch {
	case math.IsNaN(v):
		return "NaN"
	case math.IsInf(v, 1):
		return "Infinity"
	case math.IsInf(v, -1):
		return "-Infinity"
	case v == 0:
		if math.Signbit(v) {
			return "-0.0"
		}
		return "0.0"
	}
	a := math.Abs(v)
	if a >= 1e-3 && a < 1e7 {
		s := strconv.FormatFloat(v, 'f', -1, 64)
		if !strings.Contains(s, ".") {
			s += ".0"
		}
		return s
	}
	s := strconv.FormatFloat(v, 'E', -1, 64)
	mant, exp, _ := strings.Cut(s, "E")
	if !strings.Contains(mant, ".") {
		mant += ".0"
	}
	n, _ := strconv.Atoi(exp)
	return mant + "E" + strconv.Itoa(n)
}
