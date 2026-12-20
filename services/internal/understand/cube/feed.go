package cube

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/understand/business"
)

// FeedDays is how recent a table's last date must be for CEAP to count it as still getting new rows.
const FeedDays = 90

// Feed says whether a table still gets new rows: its time column's last date is within FeedDays of now. A table with
// no time column is one snapshot.
type Feed struct {
	Live     bool
	Snapshot bool
	// Steps marks a time column that counts steps, such as a simulation's hour index, not dates.
	Steps bool
	End   time.Time
}

// ReadFeed reads the feed of a table from its time column's profile.
func ReadFeed(t business.Table, p Plan, now time.Time) Feed {
	name := cmp.Or(p.Time, t.Time)
	i := slices.IndexFunc(t.Columns, func(c dataset.ColumnProfile) bool { return c.Name == name })
	if name == "" || i < 0 || t.Columns[i].Max == nil {
		return Feed{Snapshot: true}
	}
	end, ok := parseDay(*t.Columns[i].Max)
	if !ok {
		return Feed{Steps: true}
	}
	return Feed{Live: !end.Before(now.AddDate(0, 0, -FeedDays)), End: end}
}

// Example is the sentence that labels a plan a worked example when the data gets no new rows, or "" when it does.
func (f Feed) Example(shape string) string {
	if f.Live {
		return ""
	}
	if f.Snapshot {
		return "This data is one snapshot with no dates, so no test can read what changed. The plan below is a worked example. To test it, load a newer snapshot."
	}
	if f.Steps {
		return fmt.Sprintf("This data counts time in steps, not dates, so it gets no new rows. The plan below is a worked example. To run it, connect live %s.", feedNoun(shape))
	}
	return fmt.Sprintf("This data stopped on %s. The plan below is a worked example. To run it, connect live %s.", f.End.Format("2 Jan 2006"), feedNoun(shape))
}

func feedNoun(shape string) string {
	switch shape {
	case ShapeTrip:
		return "trips"
	case ShapeTransaction:
		return "payments"
	case ShapeLog:
		return "log runs"
	}
	return "data"
}

func parseDay(v string) (time.Time, bool) {
	if len(v) < len(time.DateOnly) {
		return time.Time{}, false
	}
	t, err := time.Parse(time.DateOnly, v[:len(time.DateOnly)])
	return t, err == nil
}

// Stopped says in one sentence that the plans are worked examples, or "" when the data gets new rows.
func (f Feed) Stopped() string {
	switch {
	case f.Live:
		return ""
	case f.Snapshot:
		return "The data is one snapshot, so its plans are worked examples."
	case f.Steps:
		return "The data counts time in steps, not dates, so its plans are worked examples."
	}
	return "The data stopped on " + f.End.Format("2 Jan 2006") + ", so its plans are worked examples."
}

// Refusal is why no test can start on data that gets no new rows.
func (f Feed) Refusal() string {
	if f.Live {
		return ""
	}
	return "No test can start: " + lowerFirst(f.Stopped())
}

func lowerFirst(s string) string {
	if s == "" {
		return s
	}
	return strings.ToLower(s[:1]) + s[1:]
}
