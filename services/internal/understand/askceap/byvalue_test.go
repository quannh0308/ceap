package askceap

import "testing"

func TestAByValueKindFilterOnAValueOneCountedColumnHoldsReadsAsThatColumnAndValue(t *testing.T) {
	base := &Table{Columns: []Column{{Name: "type", Values: []string{"PRIJEM", "VYDAJ"}}, {Name: "operation", Values: []string{"VYBER", "PREVOD"}}}}
	c := Checked{Table: &Table{ByValue: []string{"type", "operation"}}, Grain: Grain{Name: GrainByValue}, base: base,
		Plan: Plan{Filters: []Filter{{Column: "kind", Op: "=", Value: "VYDAJ"}, {Column: "year", Op: "=", Value: "1997"}}}}
	if err := c.checkByValueKind(); err != nil || len(c.Plan.Filters) != 3 || c.Plan.Filters[0].Value != "type" || c.Plan.Filters[2] != (Filter{Column: "band", Op: "=", Value: "VYDAJ"}) {
		t.Fatalf("%v %+v", err, c.Plan.Filters)
	}
	base.Columns[1].Values = append(base.Columns[1].Values, "VYDAJ")
	c.Plan.Filters = []Filter{{Column: "kind", Op: "=", Value: "VYDAJ"}}
	if err := c.checkByValueKind(); err == nil {
		t.Fatal("a value two counted columns hold was read as one of them")
	}
}
