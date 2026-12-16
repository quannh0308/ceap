package home

import (
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/understand/business"
)

var ErrBadCustomerRows = errors.New("bad customer rows")

const allRow = "_all"

// Customers holds the people counts of a family, read with one version-pinned query.
type Customers struct {
	People, Repeat, Active90, Active180, MaxOrders, Contactable int64
	TopRegion                                                   string
	TopShare                                                    float64
	Segments                                                    []Segment
	Versions                                                    map[string]int
	SQL                                                         string
	Pin                                                         string `json:",omitempty"`
}

type Segment struct {
	Name   string
	People int64
}

func q(col string) string { return business.Quote(col) }

func ts(col string) string { return "try_cast(" + col + " AS timestamp)" }

func CustomersSQL(f Family) (string, bool) {
	s := f.Shop
	if !s.HasBuyers() {
		return "", false
	}
	return fmt.Sprintf(`WITH o AS (%s), m AS (%s), `+
		`per AS (SELECT o.p, count(DISTINCT o.k) n, max(o.t) last, coalesce(sum(m.a), count(DISTINCT o.k)) spend FROM o LEFT JOIN m ON m.k = o.k GROUP BY 1), `+
		`ref AS (SELECT max(last) top FROM per), `+
		`seg AS (SELECT p, n, last, %s segment FROM (SELECT p, n, last, ntile(5) OVER (ORDER BY last) r, ntile(5) OVER (ORDER BY n) f, ntile(5) OVER (ORDER BY spend) m FROM per)) `+
		`SELECT '%s', count(*), count_if(n >= 2), count_if(last > (SELECT top FROM ref) - INTERVAL '90' DAY), `+
		`count_if(last > (SELECT top FROM ref) - INTERVAL '180' DAY), max(n), (SELECT count(DISTINCT p) FROM o WHERE c IS NOT NULL) FROM seg `+
		`UNION ALL SELECT segment, count(*), 0, 0, 0, 0, 0 FROM seg GROUP BY 1`,
		ordersCTE(f), amountCTE(f), business.RFMCase, allRow), true
}

func ordersCTE(f Family) string {
	s := f.Shop
	person, join := "o."+q(s.Buyer), ""
	if s.People != "" && s.Person != "" {
		person = "u." + q(s.Person)
		join = fmt.Sprintf(" JOIN %s u ON u.%s = o.%s", business.Pin(f.Table(s.People)), q(s.PeopleKey), q(s.Buyer))
	}
	source, distinct := s.Orders, ""
	if source == "" {
		source, distinct = s.Lines, "DISTINCT "
	}
	return fmt.Sprintf("SELECT %s%s p, %s t, CAST(o.%s AS varchar) k, %s c FROM %s o%s WHERE %s IS NOT NULL",
		distinct, person, ts("o."+q(s.OrderedAt)), q(s.OrderKey), contactExpr(f, source), business.Pin(f.Table(source)), join, person)
}

func contactExpr(f Family, source string) string {
	for _, id := range []string{f.Shop.People, source} {
		t := f.Table(id)
		if c := pick(t, named(contactName)); c != "" {
			alias := "u."
			if id == source {
				alias = "o."
			}
			return "CAST(" + alias + q(c) + " AS varchar)"
		}
	}
	return "CAST(NULL AS varchar)"
}

func amountCTE(f Family) string {
	s := f.Shop
	if s.Amount == "" {
		return "SELECT CAST(NULL AS varchar) k, CAST(NULL AS double) a WHERE false"
	}
	value := "try_cast(" + q(s.Amount) + " AS double)"
	if s.Quantity != "" {
		value += " * coalesce(try_cast(" + q(s.Quantity) + " AS double), 1)"
	}
	return fmt.Sprintf("SELECT CAST(%s AS varchar) k, sum(%s) a FROM %s GROUP BY 1", q(s.OrderKey), value, business.Pin(f.Table(s.Lines)))
}

func ReadCustomers(f Family, sql string, rows [][]string) (Customers, error) {
	c := Customers{Versions: f.Versions(), SQL: sql}
	byName := map[string]int64{}
	for _, r := range rows {
		if len(r) < 7 {
			return Customers{}, fmt.Errorf("read customers of %s: %w", f.ID, ErrBadCustomerRows)
		}
		v, err := parseCounts(r[1:7])
		if err != nil {
			return Customers{}, fmt.Errorf("read customers of %s: %w", f.ID, err)
		}
		if r[0] == allRow {
			c.People, c.Repeat, c.Active90, c.Active180, c.MaxOrders, c.Contactable = v[0], v[1], v[2], v[3], v[4], v[5]
			continue
		}
		byName[r[0]] = v[0]
	}
	for _, name := range business.RFMSegments {
		c.Segments = append(c.Segments, Segment{Name: strings.ReplaceAll(name, " ", "_"), People: byName[name]})
	}
	c.TopRegion, c.TopShare = findTopRegion(f)
	return c, nil
}

func parseCounts(fields []string) ([]int64, error) {
	out := make([]int64, len(fields))
	for i, s := range fields {
		if s == "" {
			continue
		}
		n, err := strconv.ParseInt(s, 10, 64)
		if err != nil {
			return nil, fmt.Errorf("%w: %q", ErrBadCustomerRows, s)
		}
		out[i] = n
	}
	return out, nil
}

func findTopRegion(f Family) (region string, share float64) {
	s := f.Shop
	t := f.Table(s.People)
	if t.Dataset == "" {
		t = f.Table(s.Lines)
	}
	c, ok := t.Column(s.Region)
	if !ok || len(c.TopValues) == 0 || c.RowCount == 0 || isPersonal(t, c) {
		return "", 0
	}
	return c.TopValues[0].Value, float64(c.TopValues[0].Count) / float64(c.RowCount)
}

func isPersonal(t business.Table, c dataset.ColumnProfile) bool {
	if c.Masked {
		return true
	}
	if t.Notes == nil {
		return false
	}
	for _, p := range t.Notes.PII {
		if p == c.Name {
			return true
		}
	}
	return false
}
