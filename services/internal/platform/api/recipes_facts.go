package api

import (
	"regexp"
	"strings"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
	"github.com/quannh0308/ceap/services/internal/understand/business"
	"github.com/quannh0308/ceap/services/internal/understand/cube"
	"github.com/quannh0308/ceap/services/internal/understand/home"
)

var unitColumns = []struct {
	re   *regexp.Regexp
	unit string
}{
	{regexp.MustCompile(`^(customer|client|buyer|user)_?(id|key|no)?$`), mr.UnitCustomer},
	{regexp.MustCompile(`^subscriber_?(id|key)?$`), mr.UnitSubscriber},
	{regexp.MustCompile(`^card_?(id|key|no|number)?$`), mr.UnitCard},
	{regexp.MustCompile(`^(account_?(id|key|no)?|nameorig)$`), mr.UnitAccount},
	{regexp.MustCompile(`^(order_?(id|key|no)?|invoice_?(id|no)?)$`), mr.UnitOrder},
}

func factsOf(f home.Family) mr.Facts {
	facts := mr.Facts{Units: map[string][]string{}, Columns: map[string][]string{}}
	for i := range f.Members {
		t := f.Members[i].Table
		facts.Columns[t.Dataset] = tableUnits(facts.Units, t)
		if p, ok := cube.BuildPlan(t); ok && p.Shape == cube.ShapeTrip {
			facts.Units[mr.UnitZoneHour] = []string{"place", "day", "hour"}
		}
	}
	for _, c := range []struct{ col, unit string }{{f.Shop.Buyer, mr.UnitCustomer}, {f.Shop.OrderKey, mr.UnitOrder}} {
		if _, ok := facts.Units[c.unit]; c.col != "" && !ok {
			facts.Units[c.unit] = []string{c.col}
		}
	}
	for i := range f.Labels {
		for _, leak := range f.Labels[i].Leakage {
			facts.Leakage = append(facts.Leakage, leak.Column)
		}
	}
	return facts
}

func tableUnits(units map[string][]string, t business.Table) []string {
	names := make([]string, 0, len(t.Columns))
	for i := range t.Columns {
		name := t.Columns[i].Name
		if strings.HasSuffix(name, dataset.HashSuffix) {
			continue
		}
		names = append(names, name)
		addUnit(units, name)
	}
	return names
}

func addUnit(units map[string][]string, column string) {
	plain := strings.ToLower(column)
	for _, u := range unitColumns {
		if _, ok := units[u.unit]; !ok && u.re.MatchString(plain) {
			units[u.unit] = []string{column}
		}
	}
}
