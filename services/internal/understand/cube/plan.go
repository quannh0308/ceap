// Package cube plans the cube Glue step of a dataset version, reads what it built and tells the data story from it.
// The cube is one Iceberg table per dataset, ds_<id>__cube, with one row per cell of the shape's grain.
package cube

import (
	"regexp"
	"slices"
	"strings"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/understand/business"
	"github.com/quannh0308/ceap/services/internal/understand/clean"
)

const (
	ShapeTrip        = "trip"
	ShapeSnapshot    = "snapshot"
	ShapeTransaction = "transaction"
	ShapeLog         = "log"

	TimeCalendar = "calendar"
	TimeIndex    = "index"

	MaxValues      = 10
	MaxByValue     = 6
	MaxEmpty       = 20
	MaxSegments    = 20
	MaxWhenRows    = 10_000_000
	MaxWhen        = 12
	MaxWhenNumbers = 4
	MaxPositive    = 12
	LogPartition   = "_run"
	TableSuffix    = "__cube"
	MinCellRows    = 20
	SnapshotShare  = 0.98
	MaxCoarse      = 1000
)

var (
	endName      = regexp.MustCompile(`(?i)drop_?off|end|finish|stop|arriv`)
	placeName    = regexp.MustCompile(`(?i)location|zone|station|place|borough|^pu_|pickup.*id`)
	levelName    = regexp.MustCompile(`(?i)^level$|severity|log_level`)
	templateName = regexp.MustCompile(`(?i)template`)
	eventName    = regexp.MustCompile(`(?i)event_type|message`)
	sourceName   = regexp.MustCompile(`(?i)^source$|component|logger`)
	indexName    = regexp.MustCompile(`(?i)^step$|hour_index|^tick$`)
	tenureName   = regexp.MustCompile(`(?i)tenure|months_active|age_months`)
	labelName    = regexp.MustCompile(`(?i)churn|fraud|label|target|default|left|cancel`)
	typeName     = regexp.MustCompile(`(?i)^type$|operation|_type$|kind|category|use_chip`)
	paymentName  = regexp.MustCompile(`(?i)payment_type|payment_method`)
)

// Plan is what the cube job reads: the shape, its key columns, the measures and the clean rules.
type Plan struct {
	Dataset  string `json:"dataset"`
	Version  int    `json:"version"`
	Rows     int64  `json:"rows"`
	Shape    string `json:"shape"`
	Time     string `json:"time,omitempty"`
	End      string `json:"end,omitempty"`
	TimeKind string `json:"timeKind,omitempty"`
	Place    string `json:"place,omitempty"`
	Type     string `json:"type,omitempty"`
	Amount   string `json:"amount,omitempty"`
	Distance string `json:"distance,omitempty"`
	Level    string `json:"level,omitempty"`
	Source   string `json:"source,omitempty"`
	Template string `json:"template,omitempty"`
	// TemplateText is the column that holds each log template's text beside its id, such as event_type beside
	// template_id, so the story names a template by its words.
	TemplateText string `json:"templateText,omitempty"`
	Tenure       string `json:"tenure,omitempty"`
	// TenureFrom and TenureTo are the dates a derived tenure reads: the months from signup to leaving, or to the
	// data's last date for a customer who stayed.
	TenureFrom   string       `json:"tenureFrom,omitempty"`
	TenureTo     string       `json:"tenureTo,omitempty"`
	Outcome      string       `json:"outcome,omitempty"`
	OutcomeValue string       `json:"outcomeValue,omitempty"`
	Card         string       `json:"card,omitempty"`
	CardValue    string       `json:"cardValue,omitempty"`
	CashValue    string       `json:"cashValue,omitempty"`
	Partition    string       `json:"partition,omitempty"`
	Measures     []string     `json:"measures,omitempty"`
	Empty        []string     `json:"empty,omitempty"`
	ByValue      []string     `json:"byValue,omitempty"`
	Segments     []string     `json:"segments,omitempty"`
	When         []string     `json:"when,omitempty"`
	Positive     []string     `json:"positive,omitempty"`
	Rules        []clean.Rule `json:"rules,omitempty"`
	// TimeFrom is the table whose date the cube reads as each row's time, through a key both share: an order line
	// counts on its order's purchase date, not its own shipping deadline. Time stays the row's own date column.
	TimeFrom *TimeLink `json:"timeFrom,omitempty"`
	// Noun is the table's row noun, such as order line, which the story names its rows by.
	Noun string `json:"noun,omitempty"`
	// Places is how many places a measurement table's readings come from, such as its stations.
	Places int64 `json:"places,omitempty"`
	// PlaceName is the one place of a measurement table that has only one, such as its station id.
	PlaceName string `json:"placeName,omitempty"`
	// PlacesEstimated marks Places as the profile's estimate, said "about", when no exact count could be read.
	PlacesEstimated bool `json:"-"`
	// Year is the year the family's name gives, which a measurement story tells when the readings hold all of it.
	Year int `json:"year,omitempty"`
}

// TimeLink is a date column of another table and the key that joins it.
type TimeLink struct {
	Dataset string `json:"dataset"`
	Version int    `json:"version"`
	Key     string `json:"key"`
	Column  string `json:"column"`
}

// Derived is how Athena reads the plan's derived columns.
func (p Plan) Derived() clean.Derived {
	return clean.Derived{Start: p.Time, End: p.End, Distance: p.Distance, Fare: p.Amount}
}

func numeric(c dataset.ColumnProfile) bool {
	t := strings.ToLower(c.Type)
	return strings.Contains(t, "int") || strings.Contains(t, "double") || strings.Contains(t, "float") || strings.Contains(t, "decimal")
}

func isTime(c dataset.ColumnProfile) bool { return business.IsTime(c) }

// hidden is a column no dimension may use: a masked or personal column, the version, or a key, an id or a
// flagged column fine enough to point at one row. A zone or vendor id with at most 1,000 values stays coarse.
func hidden(t business.Table, c dataset.ColumnProfile) bool {
	if c.Masked || strings.HasPrefix(c.Name, "_") {
		return true
	}
	if n := t.Notes; n != nil && n.Personal[c.Name] != "" {
		return true
	}
	if c.DistinctCount <= MaxCoarse {
		return false
	}
	low := strings.ToLower(c.Name)
	flagged := t.Notes != nil && slices.Contains(t.Notes.PII, c.Name)
	return flagged || slices.Contains(t.Key, c.Name) || strings.HasSuffix(low, "_id") || low == "pk" || strings.HasPrefix(low, "fk_")
}

// HiddenColumns are the columns of a table no question may use as a dimension.
func HiddenColumns(t business.Table) []string {
	var out []string
	for i := range t.Columns {
		if hidden(t, t.Columns[i]) {
			out = append(out, t.Columns[i].Name)
		}
	}
	return out
}

func find(t business.Table, re *regexp.Regexp, ok func(dataset.ColumnProfile) bool) string {
	for i := range t.Columns {
		if c := t.Columns[i]; re.MatchString(c.Name) && ok(c) {
			return c.Name
		}
	}
	return ""
}

func anyColumn(dataset.ColumnProfile) bool { return true }

// times are the table's start time and, when one reads as an end, its end time.
func times(t business.Table) (start, end string) {
	if c, ok := t.Column(t.Time); ok && isTime(c) {
		start = t.Time
	}
	for i := range t.Columns {
		c := t.Columns[i]
		if !isTime(c) || c.Name == start {
			continue
		}
		switch {
		case start == "" && !endName.MatchString(c.Name):
			start = c.Name
		case end == "" && endName.MatchString(c.Name):
			end = c.Name
		}
	}
	return start, end
}

// Shape reads what the table is from its column roles; "" when it fits none.
func Shape(t business.Table) string {
	start, end := times(t)
	cols := clean.FindColumns(t.Columns, start, end)
	place := find(t, placeName, numericOrText)
	index := find(t, indexName, numeric)
	switch {
	case start != "" && find(t, levelName, anyColumn) != "" && template(t) != "":
		return ShapeLog
	case isMeasure(t):
		return ShapeMeasure
	case start != "" && place != "" && cols.Fare != "":
		return ShapeTrip
	case (start != "" || index != "") && cols.Fare != "":
		return ShapeTransaction
	case start != "" && place != "":
		return ShapeTrip
	case start == "" && index == "" && snapshotKey(t) && label(t) != "":
		return ShapeSnapshot
	}
	return ""
}

func template(t business.Table) string {
	if name := find(t, templateName, anyColumn); name != "" {
		return name
	}
	return find(t, eventName, anyColumn)
}

func numericOrText(c dataset.ColumnProfile) bool { return numeric(c) || c.Type == "string" }

// snapshotKey is a column that holds one value per row: one row per customer.
func snapshotKey(t business.Table) bool {
	for i := range t.Columns {
		if c := t.Columns[i]; t.Rows > 0 && float64(c.DistinctCount) >= SnapshotShare*float64(t.Rows) && c.Type == "string" {
			return true
		}
	}
	return len(t.Key) > 0
}

func label(t business.Table) string {
	for i := range t.Columns {
		if c := t.Columns[i]; c.DistinctCount == 2 && labelName.MatchString(c.Name) && !hidden(t, c) {
			return c.Name
		}
	}
	return ""
}

// positive is the value a two-valued label holds on its positive rows.
func positive(t business.Table, name string) string {
	c, _ := t.Column(name)
	if strings.Contains(strings.ToLower(c.Type), "bool") {
		return "true"
	}
	for _, v := range c.TopValues {
		if low := strings.ToLower(v.Value); low == "yes" || low == "true" {
			return v.Value
		}
	}
	return "1"
}
