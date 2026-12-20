package dataset

import (
	"slices"
	"strings"
	"time"
)

// ReadByCEAP is who confirmed a schema that CEAP accepted on its own; a person's confirm replaces it.
const ReadByCEAP = "ceap"

const noKeyReason = "no column is a key candidate; confirm a key"

// AcceptReading confirms CEAP's own reading of a version when it is confident, so the understanding steps run with no
// click: the language model read the columns, or the reading is carried over from the confirmed previous version,
// and the key and time column pass the rules a person's confirm passes. A table with no unique column is keyed by the
// suggested pair. A rules-only reading, which means the model call failed, waits for a person.
func AcceptReading(s Schema, cols []ColumnProfile, now time.Time) (Schema, bool) {
	if s.Source != SourceLLM && s.Source != SourcePrevious {
		return s, false
	}
	out := s
	out.Reasons = slices.Clone(s.Reasons)
	switch {
	case s.Status == SchemaProposed:
	case s.Status == SchemaNeedsInput && len(s.EntityKey) == 0 && len(s.SuggestedKey) > 0:
		out.EntityKey = slices.Clone(s.SuggestedKey)
		out.Reasons = slices.DeleteFunc(out.Reasons, func(r string) bool { return r == noKeyReason })
		out.Reasons = append(out.Reasons, "no one column is unique, so CEAP keys the rows by "+strings.Join(out.EntityKey, " and "))
	default:
		return s, false
	}
	req := Confirmation{EntityKey: out.EntityKey, TimeColumn: out.TimeColumn, PIIColumns: out.PIIColumns, Meanings: out.Meanings}
	if ValidateConfirmation(req, cols) != nil {
		return s, false
	}
	out.Status, out.ConfirmedBy, out.ConfirmedAt = SchemaConfirmed, ReadByCEAP, now.UTC().Truncate(time.Second)
	return out, true
}

// ReadOnly reports whether CEAP accepted the schema on its own and no person has confirmed it yet.
func (s Schema) AcceptedByCEAP() bool {
	return s.Status == SchemaConfirmed && s.ConfirmedBy == ReadByCEAP
}

// Corrects reports whether a person's confirm changes what CEAP read: the key, the time column or the personal columns.
func Corrects(before, after Schema) bool {
	same := func(a, b []string) bool {
		x, y := slices.Clone(a), slices.Clone(b)
		slices.Sort(x)
		slices.Sort(y)
		return slices.Equal(x, y)
	}
	return !same(before.EntityKey, after.EntityKey) || before.TimeColumn != after.TimeColumn || !same(before.PIIColumns, after.PIIColumns)
}
