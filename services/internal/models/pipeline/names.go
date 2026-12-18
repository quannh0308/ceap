package pipeline

import (
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/quannh0308/ceap/services/internal/understand/cube"
	"github.com/quannh0308/ceap/services/internal/understand/home"
)

const (
	MaxTitle   = 32
	MaxLine    = 64
	NotReadYet = "Not read yet"
)

var kindWords = map[string]string{
	home.KindReference: "a lookup list",
	home.KindEntity:    "one row each",
	home.KindLink:      "links two tables",
	home.KindEvent:     "events in time",
}

var cubeGrains = map[string]string{
	cube.ShapeTrip:     "Zone and hour",
	cube.ShapeSnapshot: "Segment",
	cube.ShapeLog:      "Template and hour",
}

// Capitalise puts the first letter of a phrase in upper case.
func Capitalise(s string) string {
	if s == "" {
		return s
	}
	r, n := utf8.DecodeRuneInString(s)
	return strings.ToUpper(string(r)) + s[n:]
}

// DisplayName is a dataset id read as words, the title of a thing CEAP has no words for yet.
func DisplayName(id string) string {
	return Capitalise(strings.TrimSpace(strings.ReplaceAll(id, "_", " ")))
}

// Fit cuts a phrase at a word boundary so it holds at most limit characters.
func Fit(s string, limit int) string {
	if utf8.RuneCountInString(s) <= limit {
		return s
	}
	words := strings.Fields(s)
	out := ""
	for _, w := range words {
		next := strings.TrimSpace(out + " " + w)
		if utf8.RuneCountInString(next) > limit {
			break
		}
		out = next
	}
	if out == "" {
		return string([]rune(s)[:limit])
	}
	return out
}

// TableTitle names a table from its row noun and its span: calendar years, a time index, or one row each.
func TableTitle(t home.TableNumbers, index IndexSpan) string {
	if t.Noun == "" || t.Noun == "row" {
		return Fit(DisplayName(t.Dataset), MaxTitle)
	}
	nouns := Capitalise(home.Plural(t.Noun))
	switch {
	case len(t.From) >= 4 && len(t.To) >= 4:
		years := t.From[:4]
		if t.To[:4] != years {
			years += "-" + t.To[:4]
		}
		return Fit(nouns+" "+years, MaxTitle)
	case index.Count > 0:
		return Fit(fmt.Sprintf("%s, %s %s", nouns, home.FormatCount(index.Count), index.Unit), MaxTitle)
	}
	return Fit(nouns+", one row each", MaxTitle)
}

// TableLine says a table's rows and its role in words.
func TableLine(t home.TableNumbers) string {
	if t.Noun == "" || t.Noun == "row" {
		return NotReadYet
	}
	line := home.CountOf(t.Rows, t.Noun)
	if words := kindWords[t.Role]; words != "" {
		line += ", " + words
	}
	return Fit(line, MaxLine)
}

// IndexSpan is the span of a time index column, such as 743 hours.
type IndexSpan struct {
	Count int64
	Unit  string
}

// ReadIndexSpan reads the span of a numeric time index from its profile's minimum and maximum.
func ReadIndexSpan(column string, lowest, highest *string) IndexSpan {
	if lowest == nil || highest == nil {
		return IndexSpan{}
	}
	lo, errLo := strconv.ParseFloat(*lowest, 64)
	hi, errHi := strconv.ParseFloat(*highest, 64)
	if errLo != nil || errHi != nil || hi < lo {
		return IndexSpan{}
	}
	unit := "steps"
	if c := strings.ToLower(column); c == "step" || strings.Contains(c, "hour") {
		unit = "hours"
	}
	return IndexSpan{Count: int64(hi-lo) + 1, Unit: unit}
}

// CubeTitle names the cube by its grain, such as "Zone and hour summary".
func CubeTitle(p cube.Plan) string {
	grain, ok := cubeGrains[p.Shape]
	if p.Shape == cube.ShapeTransaction {
		unit := "day"
		if p.TimeKind == cube.TimeIndex {
			unit = "hour"
		}
		grain, ok = "Day", true
		if p.Type != "" {
			grain = "Type and " + unit
		} else if unit == "hour" {
			grain = "Hour"
		}
	}
	if !ok {
		return "Summary"
	}
	return grain + " summary"
}

// OutcomeWords reads an outcome column as words: is_fraud is "fraud", tip_amount is "tip".
func OutcomeWords(column string) string {
	c := strings.ToLower(column)
	for _, prefix := range []string{"is_", "has_", "was_"} {
		c = strings.TrimPrefix(c, prefix)
	}
	for _, suffix := range []string{"_amount", "_flag", "_label", "_id"} {
		c = strings.TrimSuffix(c, suffix)
	}
	return strings.TrimSpace(strings.ReplaceAll(c, "_", " "))
}

// LabelTitle names a label column, such as "Fraud label".
func LabelTitle(column string) string {
	return Fit(Capitalise(OutcomeWords(column))+" label", MaxTitle)
}

// ModelTitle names a model by its outcome, "(weak)" under an AUC of 0.65.
func ModelTitle(outcome string, auc *float64) string {
	title := Capitalise(OutcomeWords(outcome)) + " model"
	if auc != nil && *auc < WeakAUC {
		title += " (weak)"
	}
	return Fit(title, MaxTitle)
}

// WeakAUC is the AUC under which a model reads as weak, from spec 46.
const WeakAUC = 0.65

// JoinWords says what two tables join on, such as "by account".
func JoinWords(column string) string {
	c := strings.ToLower(column)
	for _, suffix := range []string{"_id", "_key", "_no", "_code"} {
		c = strings.TrimSuffix(c, suffix)
	}
	c = strings.TrimSpace(strings.ReplaceAll(c, "_", " "))
	if c == "" || c == "id" {
		return "by key"
	}
	return "by " + c
}
