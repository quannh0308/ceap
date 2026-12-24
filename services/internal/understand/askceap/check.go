package askceap

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// Refusal is a plan the SQL check refuses, with the reason in words.
type Refusal struct {
	Reason string
	// Record says the refused plan read other rows than the question names, which the next answer records.
	Record bool
	// Unit says the refused plan counted the table's rows as a thing one row is not, such as order lines as items.
	Unit bool
	// UnitNoun is the question's noun the refused plan counted the rows as.
	UnitNoun string
}

func (r *Refusal) Error() string { return "plan refused: " + r.Reason }

func refuse(format string, args ...any) error { return &Refusal{Reason: fmt.Sprintf(format, args...)} }

// Clarify is a text value that matches no known value of its column, with the nearest known values.
type Clarify struct {
	Column  string
	Asked   string
	Nearest []string
}

func (c *Clarify) Error() string { return fmt.Sprintf("no %s is called %q", c.Column, c.Asked) }

// Checked is a plan that passed the SQL check, in canonical form, with what it reads.
type Checked struct {
	Plan   Plan
	Table  *Table
	Grain  Grain
	Lookup *Lookup
	// Notes are lines the answer shows about how CEAP read the question's words, such as the merchant codes it matched.
	Notes []string
	// changeFrom and changeTo are the key values of the first and last group a change compares, such as 2015 and 2016.
	changeFrom, changeTo string
	// blank says a shown group's one group column holds no value.
	blank bool
	// unitSeen says CEAP's check already refused a plan of this ask for counting rows as another thing.
	unitSeen bool
	// modelKept says the model planned this after CEAP's check refused its first plan for its count unit, not CEAP's
	// fallback to that first plan.
	modelKept bool
	// unitLine says the answer counts the table's rows, not the thing the question counts.
	unitLine string
	// given are the plan's measures as the model wrote them, before a fold dropped a column it named.
	given []Measure
	// base is the base table of a cube's dataset, which holds the columns the cube keeps no count or sum of.
	base *Table
	// groupNoun is the question's own noun for the groups, such as house for a sensor column.
	groupNoun string
	// twins are the other base tables of the family whose one row is the same thing, so an answer names its table.
	twins []string
}

// Check refuses a plan unless it keeps every rule of the SQL check, and returns it in canonical form.
func Check(s *Scope, p Plan) (Checked, error) {
	p = foldByValueToBase(s, p)
	p = foldFlagKind(s, p)
	p = foldTemplateWord(s, p)
	t, ok := s.table(p.Table)
	if !ok {
		return Checked{}, refuse("CEAP may not read table %q for this family", p.Table)
	}
	c := Checked{Plan: p, Table: t, given: slices.Clone(p.Measures), base: cubeBase(s, t), twins: s.twinsOf(t)}
	c.foldLimit()
	c.foldSameMeasures()
	c.foldYearOfMonth()
	c.foldMonthOfDays()
	c.foldOneValueGroup()
	c.foldColumns(s)
	if err := c.checkShape(s); err != nil {
		return Checked{}, err
	}
	c.foldBaseCounts()
	c.foldFlagShare()
	c.foldFlagSum()
	c.foldGroupShare()
	if err := c.checkMeasures(); err != nil {
		return Checked{}, err
	}
	if err := c.checkGroups(); err != nil {
		return Checked{}, err
	}
	if err := c.checkFilters(); err != nil {
		return Checked{}, err
	}
	if err := c.checkOrder(); err != nil {
		return Checked{}, err
	}
	c.canonicalize()
	return c, nil
}

func cubeBase(s *Scope, t *Table) *Table {
	if !t.Cube {
		return nil
	}
	return s.baseOf(t)
}

// foldColumns moves a cube measure's column into its measure, as in mean with column fare to mean:fare, and names a
// lookup column by its join, as in borough to zones.borough, because the model often writes them that way.
func (c *Checked) foldColumns(s *Scope) {
	if !c.Table.Cube {
		return
	}
	c.Plan.Groups = slices.Clone(c.Plan.Groups)
	c.Plan.Filters = slices.Clone(c.Plan.Filters)
	for i := range c.Plan.Groups {
		c.Plan.Groups[i] = c.joinName(s, c.Plan.Groups[i])
	}
	for i := range c.Plan.Filters {
		c.Plan.Filters[i].Column = c.joinName(s, c.Plan.Filters[i].Column)
	}
	c.Plan.Measures = slices.Clone(c.Plan.Measures)
	for i := range c.Plan.Measures {
		m := &c.Plan.Measures[i]
		if m.Column == "" {
			continue
		}
		if (m.Measure == "sum" || m.Measure == "mean") && slices.Contains(c.Table.Measures, m.Column) {
			m.Measure += ":" + m.Column
		}
		m.Column = ""
	}
}

// KindPeople counts the distinct people of a base table, such as unique customers, not its rows.
const KindPeople = "people"

var peopleNames = []string{"customers", "people", "persons", "buyers", "clients", "users", "shoppers", "subscribers", "members"}

// foldBaseCounts reads a base-table count of a column that holds a value on every row as a count of rows, and a count
// named for people on a table that names its people as a count of distinct people: customers by state are people, not
// their rows.
func (c *Checked) foldBaseCounts() {
	if c.Table.Cube {
		return
	}
	c.Plan.Measures = slices.Clone(c.Plan.Measures)
	for i := range c.Plan.Measures {
		m := &c.Plan.Measures[i]
		if c.foldDistinctIDs(m) || m.Measure != "count" {
			continue
		}
		if c.Table.People != "" && slices.Contains(peopleNames, m.Name) {
			m.Measure, m.Column = KindPeople, ""
			continue
		}
		if col, ok := c.Table.Column(m.Column); ok && col.Full && !c.Table.linked(m.Column) {
			m.Column = ""
		}
	}
}

func (c *Checked) joinName(s *Scope, name string) string {
	if _, _, ok := lookupColumn(name); ok || name == GroupYear || c.isKey(name) {
		return name
	}
	l, ok := s.lookup(c.Plan.Join)
	if !ok {
		return name
	}
	for _, col := range l.Columns {
		if col.Name == name {
			return l.Name + "." + name
		}
	}
	return name
}

func (c *Checked) isKey(name string) bool {
	for _, g := range c.Table.grains() {
		if slices.Contains(g.Keys, name) {
			return true
		}
	}
	return false
}

// repairGrain moves a plan off a named grain that lacks a key it groups or filters on, to the grain with the fewest
// keys that holds them all. A plan with no grain is still refused: the grain must be named.
func (c *Checked) repairGrain(s *Scope) {
	need := c.neededKeys()
	g, ok := c.Table.grain(c.Plan.Grain)
	if !ok || coversKeys(g, need, c.Plan.Join, s) {
		return
	}
	best := Grain{}
	for _, cand := range c.Table.grains() {
		if cand.ByKind != g.ByKind || !coversKeys(cand, need, c.Plan.Join, s) || cand.Digest != g.Digest && c.hasQuantile() {
			continue
		}
		if best.Name == "" || len(cand.Keys) < len(best.Keys) {
			best = cand
		}
	}
	if best.Name != "" {
		c.Plan.Grain = best.Name
	}
}

func (c *Checked) neededKeys() []string {
	var need []string
	for _, name := range append(slices.Clone(c.Plan.Groups), filterColumns(c.Plan.Filters)...) {
		if _, _, ok := lookupColumn(name); !ok {
			need = append(need, name)
		}
	}
	return need
}

func filterColumns(fs []Filter) []string {
	out := make([]string, 0, len(fs))
	for _, f := range fs {
		out = append(out, f.Column)
	}
	return out
}

func coversKeys(g Grain, need []string, join string, s *Scope) bool {
	for _, k := range need {
		if k == GroupYear && (slices.Contains(g.Keys, "month") || slices.Contains(g.Keys, "day")) {
			continue
		}
		if !slices.Contains(g.Keys, k) {
			return false
		}
	}
	if l, ok := s.lookup(join); ok && join != "" {
		return slices.Contains(g.Keys, l.On)
	}
	return true
}

func (c *Checked) checkShape(s *Scope) error {
	p := &c.Plan
	if p.Limit < 1 || p.Limit > MaxLimit {
		return refuse("the limit must be 1 to %d, not %d", MaxLimit, p.Limit)
	}
	if len(p.Measures) == 0 {
		return refuse("the plan names no measure")
	}
	if err := c.checkJoin(s); err != nil {
		return err
	}
	if !c.Table.Cube {
		if p.Grain != "" {
			return refuse("a base table has no grain")
		}
		return nil
	}
	if p.Grain == "" {
		return refuse("a cube plan must name its grain")
	}
	c.repairGrain(s)
	g, ok := c.Table.grain(p.Grain)
	if !ok {
		return refuse("the cube keeps no grain %q that holds rows; pick one of %s", p.Grain, c.Table.grainNames())
	}
	c.Grain = g
	if c.Lookup != nil && !slices.Contains(g.Keys, c.Lookup.On) {
		return refuse("the %s grain keeps no %s to join %s on", g.Name, c.Lookup.On, c.Lookup.Name)
	}
	if g.ByKind && !slices.ContainsFunc(p.Filters, func(f Filter) bool { return f.Column == "kind" && f.Op == "=" }) {
		return refuse("the %s grain needs one kind = <column> filter", g.Name)
	}
	return c.checkByValueKind()
}

// checkByValueKind refuses a by_value plan whose kind filter names a value, such as VYBER, not one of the columns the
// grain counts by value: no cell holds it, so the answer would be empty. A value that one counted column alone holds
// reads as that column and that value, as kind = type and band = VYDAJ for kind = VYDAJ, when no band filter is set.
func (c *Checked) checkByValueKind() error {
	if c.Grain.Name != GrainByValue || len(c.Table.ByValue) == 0 {
		return nil
	}
	banded := slices.ContainsFunc(c.Plan.Filters, func(f Filter) bool { return f.Column == "band" })
	for i, f := range c.Plan.Filters {
		v := fmt.Sprint(f.Value)
		if f.Column != "kind" || slices.Contains(c.Table.ByValue, v) {
			continue
		}
		if home := c.byValueHome(v); home != "" && !banded && f.Op == "=" {
			c.Plan.Filters = slices.Clone(c.Plan.Filters)
			c.Plan.Filters[i] = Filter{Column: "kind", Op: "=", Value: home}
			c.Plan.Filters = append(c.Plan.Filters, Filter{Column: "band", Op: "=", Value: v})
			return nil
		}
		return refuse("on the %s grain kind names a column, one of %s; %s is a value, so filter kind on a grain whose kind holds it", GrainByValue, strings.Join(c.Table.ByValue, ", "), v)
	}
	return nil
}

// byValueHome is the one column the by_value grain counts whose known values hold a value, or "" when none or several do.
func (c *Checked) byValueHome(v string) string {
	if c.base == nil {
		return ""
	}
	var homes []string
	for _, name := range c.Table.ByValue {
		if col, ok := c.base.Column(name); ok && slices.ContainsFunc(col.Values, func(x string) bool { return strings.EqualFold(x, v) }) {
			homes = append(homes, name)
		}
	}
	if len(homes) != 1 {
		return ""
	}
	return homes[0]
}

func (c *Checked) checkJoin(s *Scope) error {
	if c.Plan.Join == "" {
		return nil
	}
	l, ok := s.lookup(c.Plan.Join)
	if !ok || !c.Table.Cube {
		return refuse("CEAP has not loaded %s for this family", c.Plan.Join)
	}
	c.Lookup = l
	return nil
}

func (c *Checked) checkMeasures() error {
	seen := map[string]bool{}
	for _, m := range c.Plan.Measures {
		if m.Name == "" || seen[m.Name] || !safeName(m.Name) {
			return refuse("measure name %q is empty, repeated or not a plain name", m.Name)
		}
		seen[m.Name] = true
		var err error
		if c.Table.Cube {
			err = c.checkCubeMeasure(m)
		} else {
			err = c.checkBaseMeasure(m)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func safeName(s string) bool {
	for _, r := range s {
		if (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '_' {
			return false
		}
	}
	return s != "" && (s[0] < '0' || s[0] > '9')
}

func (c *Checked) checkCubeMeasure(m Measure) error {
	kind, args := measureKind(m.Measure)
	switch {
	case m.Column != "":
		return refuse("a cube measure takes no column")
	case c.Grain.Name == GrainByValue && m.Measure != "rows" && slices.Contains(c.Table.Counts, m.Measure):
		return refuse("the %s grain keeps only row counts, no %s; measure rows there with the kind and band filters to count the rows of that value, or measure %s on a grain without byKind, such as month", GrainByValue, m.Measure, m.Measure)
	case c.Grain.Name == GrainByValue && m.Measure != "rows":
		return refuse("the %s grain keeps only row counts, no %s; for it pick a grain that keeps the keys, or the base table with a filter on the column", GrainByValue, m.Measure)
	case slices.Contains(cubeCounts, m.Measure) && c.keptCount(m.Measure):
		return nil
	case slices.Contains(cubeCounts, m.Measure):
		return refuse("the %s grain keeps no %s count for this data", c.Grain.Name, m.Measure)
	case (kind == "sum" || kind == "mean") && slices.Contains(c.Table.Measures, args[0]):
		return nil
	case kind == KindDerived:
		return c.checkDerived(args[0])
	case kind == "share" && args[0] == args[1]:
		return refuse("share:%s/%s is always one; for the share of a group among all rows, group by its column and measure rows", args[0], args[1])
	case kind == "share" && c.countMeasure(args[0]) && c.countMeasure(args[1]):
		return c.fakedRatio(args[0], args[1])
	case kind == "quantile":
		return c.checkQuantile(args)
	}
	return refuse("measure %q is not a cube measure of %s", m.Measure, c.Table.Name)
}

// keptCount says whether the cube keeps a count at this grain: rows and clean rows always; the label and payment
// counts only where the data has them, and never on by_value, which counts rows only.
func (c *Checked) keptCount(m string) bool {
	switch m {
	case "rows", "clean_rows":
		return true
	case "outcome", "card", "cash":
		return slices.Contains(c.Table.Counts, m) && !c.Grain.ByKind
	}
	return false
}

func (c *Checked) countMeasure(m string) bool {
	if slices.Contains(cubeCounts, m) {
		return c.keptCount(m)
	}
	kind, args := measureKind(m)
	return kind == "sum" && slices.Contains(c.Table.Measures, args[0])
}

func (c *Checked) checkQuantile(args []string) error {
	q, err := strconv.ParseFloat(args[1], 64)
	switch {
	case !slices.Contains(c.Table.Measures, args[0]) || err != nil || q <= 0 || q >= 1:
		return refuse("quantile needs a cube measure and a share between 0 and 1")
	case !c.Grain.Digest:
		return refuse("CEAP keeps no spread at the %s grain", c.Grain.Name)
	case c.Lookup != nil:
		return refuse("a quantile does not join a lookup")
	}
	return nil
}

func (c *Checked) checkBaseMeasure(m Measure) error {
	kind, args := measureKind(m.Measure)
	if kind == "share" {
		return c.checkBaseShare(m)
	}
	if kind == KindPeople {
		return c.checkPeople()
	}
	if kind == KindDistinct {
		return nil
	}
	if kind == "count" && m.Column == "" {
		return nil
	}
	if !slices.Contains(baseAggregates, kind) {
		return refuse("measure %q is not one of %s", m.Measure, strings.Join(baseAggregates, ", "))
	}
	col, err := c.baseColumn(m.Column)
	if err != nil {
		return err
	}
	if kind != "count" && !col.Number() && (!col.Bool() || kind != "sum" && kind != "avg") {
		return refuse("%s of %s needs a number column", kind, col.Name)
	}
	if kind == "approx_percentile" {
		if q, err := strconv.ParseFloat(args[0], 64); err != nil || q <= 0 || q >= 1 {
			return refuse("approx_percentile needs a share between 0 and 1")
		}
	}
	return nil
}

func (c *Checked) checkPeople() error {
	if c.Table.People == "" {
		return refuse("%s names no people column, so it cannot count people", c.Table.Name)
	}
	return nil
}

// checkBaseShare keeps a base-table share: the only measure of its plan, with filters on its column that pick the
// rows it counts.
func (c *Checked) checkBaseShare(m Measure) error {
	col, err := c.baseColumn(m.Column)
	switch {
	case err != nil:
		return err
	case col.Flag():
		return refuse("%s holds only true and false; its share is {\"measure\":\"avg\",\"column\":\"%s\"} with no filter on it", m.Column, m.Column)
	case len(c.Plan.Measures) != 1 || !slices.ContainsFunc(c.Plan.Filters, func(f Filter) bool { return f.Column == m.Column }):
		return refuse("a share on a base table is the only measure of its plan and needs filters on %s that pick the rows it counts", m.Column)
	case c.picksEveryValue(col):
		return refuse("the filters on %s keep every value it holds, so the share would always be one", m.Column)
	}
	return nil
}

// picksEveryValue says whether the plan's filters on a column keep every value code knows it holds.
func (c *Checked) picksEveryValue(col Column) bool {
	if len(col.Values) == 0 {
		return false
	}
	kept := map[string]bool{}
	for _, f := range c.Plan.Filters {
		if f.Column != col.Name || f.Op != "=" && f.Op != "in" {
			continue
		}
		for _, v := range filterValues(f) {
			kept[strings.ToLower(strings.TrimSuffix(v, ".0"))] = true
		}
	}
	for _, v := range col.Values {
		if !kept[strings.ToLower(strings.TrimSuffix(v, ".0"))] {
			return false
		}
	}
	return true
}

// shareColumn is the column of a base-table share: its filters pick the rows the share counts, not the rows it reads.
func (c *Checked) shareColumn() string {
	if c.Table.Cube {
		return ""
	}
	for _, m := range c.Plan.Measures {
		if kind, _ := measureKind(m.Measure); kind == "share" {
			return m.Column
		}
	}
	return ""
}

func (c *Checked) baseColumn(name string) (Column, error) {
	col, ok := c.Table.Column(name)
	switch {
	case !ok:
		return Column{}, refuse("%s holds no column %q", c.Table.Name, name)
	case col.Hidden || strings.HasSuffix(name, "__h") || strings.HasPrefix(name, "_"):
		return Column{}, refuse("column %q is hidden: a key, a personal column or a hash", name)
	}
	return col, nil
}

func (c *Checked) checkGroups() error {
	if len(c.Plan.Groups) > 3 {
		return refuse("a plan groups by at most 3 columns")
	}
	for _, g := range c.Plan.Groups {
		if err := c.checkGroup(g); err != nil {
			return err
		}
	}
	return nil
}

func (c *Checked) checkGroup(g string) error {
	if c.Table.Cube {
		_, err := c.cubeColumn(g)
		return err
	}
	if cut, name, ok := timeCut(g); ok {
		col, err := c.baseColumn(name)
		if err == nil && !col.Time {
			return refuse("%s of %s needs a time column", cut, name)
		}
		return err
	}
	col, err := c.baseColumn(g)
	switch {
	case err != nil:
		return err
	case col.Time:
		return refuse("group the time column %s by hour, day, month or year", g)
	case col.Distinct > MaxValues && !c.ranked():
		return refuse("%s holds %d values; a group holds at most %d, or order by a measure for the top groups", g, col.Distinct, MaxValues)
	}
	return nil
}

// ranked says the plan orders its groups by one of its measures, so it reads only its top groups: "which city had the
// most payments" may group a column with many values.
func (c *Checked) ranked() bool {
	return len(c.Plan.Order) > 0 && slices.ContainsFunc(c.Plan.Measures, func(m Measure) bool { return m.Name == c.Plan.Order[0].Column })
}

// cubeColumn is a column a cube plan may group or filter on: a key of its grain, year, or a lookup column.
func (c *Checked) cubeColumn(name string) (Column, error) {
	if join, column, ok := lookupColumn(name); ok {
		if c.Lookup == nil || c.Lookup.Name != join {
			return Column{}, refuse("%s needs the %s join", name, join)
		}
		for _, col := range c.Lookup.Columns {
			if col.Name == column && !col.Hidden {
				return col, nil
			}
		}
		return Column{}, refuse("%s holds no column %q", join, column)
	}
	if name == GroupYear && (slices.Contains(c.Grain.Keys, "month") || slices.Contains(c.Grain.Keys, "day")) {
		return Column{Name: GroupYear, Type: "string"}, nil
	}
	if !slices.Contains(c.Grain.Keys, name) {
		return Column{}, refuse("the %s grain keeps no %q", c.Grain.Name, name)
	}
	if col, ok := c.Table.Column(name); ok {
		return col, nil
	}
	return Column{Name: name, Type: "string"}, nil
}

func (c *Checked) checkOrder() error {
	names := slices.Clone(c.Plan.Groups)
	for _, m := range c.Plan.Measures {
		names = append(names, m.Name)
	}
	for _, o := range c.Plan.Order {
		if i := slices.IndexFunc(c.Plan.Measures, func(m Measure) bool { return m.Name == o.Column }); i >= 0 && strings.HasPrefix(c.Plan.Measures[i].Measure, "quantile:") {
			return refuse("a plan does not order by a quantile")
		}
		if !slices.Contains(names, o.Column) {
			return refuse("order by %q names no group or measure", o.Column)
		}
	}
	return nil
}

func (c *Checked) canonicalize() {
	p := &c.Plan
	slices.SortStableFunc(p.Filters, func(a, b Filter) int { return cmp.Compare(a.Column+a.Op, b.Column+b.Op) })
	if !c.Table.Cube {
		p.Join = ""
	}
}
