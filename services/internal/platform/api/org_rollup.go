package api

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"math"
	"slices"
	"strings"

	"github.com/quannh0308/ceap/services/internal/platform/access"
	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
	"github.com/quannh0308/ceap/services/internal/platform/org"
	"github.com/quannh0308/ceap/services/internal/prove/pin"
	"github.com/quannh0308/ceap/services/internal/understand/home"
)

// ownPart is what one unit owns itself, with the named parts each rollup formula lists.
type ownPart struct {
	figures org.Figures
	rows    []namedCount
	objects map[string][]string
}

type namedCount struct {
	name  string
	value int
}

// GetOrgTree lists the units in reach with their rollups; each number equals the unit's own part plus its child units.
func (s *Server) GetOrgTree(ctx context.Context, _ gen.GetOrgTreeRequestObject) (gen.GetOrgTreeResponseObject, error) {
	m, err := s.orgManager()
	if err != nil {
		return nil, err
	}
	o, views, err := m.Units(ctx, s.deps.Person(ctx))
	if err != nil {
		return nil, err
	}
	t, err := m.Resolver.Tree(ctx)
	if err != nil {
		return nil, err
	}
	own, err := s.readOwnParts(ctx, t, views)
	if err != nil {
		return nil, err
	}
	totals := rollupTotals(t, views, own)
	pins, err := s.pinRollups(ctx, t, views, own, totals)
	if err != nil {
		return nil, err
	}
	out := gen.UnitList{Org: convertOrg(o), Items: make([]gen.Unit, 0, len(views))}
	for i := range views {
		u := convertUnit(views[i])
		if views[i].InReach {
			u.Rollup = convertRollup(totals[views[i].ID], pins[views[i].ID])
		}
		out.Items = append(out.Items, u)
	}
	return gen.GetOrgTree200JSONResponse(out), nil
}

func rollupTotals(t org.Tree, views []org.UnitView, own map[string]ownPart) map[string]org.Figures {
	figures := map[string]org.Figures{}
	for id := range own {
		figures[id] = own[id].figures
	}
	totals := map[string]org.Figures{}
	for _, top := range topUnits(views) {
		maps.Copy(totals, org.Rollup(t, top, figures))
	}
	return totals
}

// pinRollups pins the units from the leaves up, so that each unit's pins can read its child units' pins.
func (s *Server) pinRollups(ctx context.Context, t org.Tree, views []org.UnitView, own map[string]ownPart, totals map[string]org.Figures) (map[string]gen.UnitRollupPins, error) {
	w := &pin.Writer{Store: s.deps.Pins, Objects: s.deps.PinObjects, Now: s.deps.Now}
	pins := map[string]gen.UnitRollupPins{}
	for i := len(views) - 1; i >= 0; i-- {
		if !views[i].InReach {
			continue
		}
		p, err := s.pinRollup(ctx, w, t, views[i].Unit, own[views[i].ID], totals, pins)
		if err != nil {
			return nil, err
		}
		pins[views[i].ID] = p
	}
	return pins, nil
}

func convertRollup(f org.Figures, p gen.UnitRollupPins) *gen.UnitRollup {
	return &gen.UnitRollup{Members: f.Members, Datasets: f.Datasets, Rows: f.Rows, Models: f.Models, Attention: f.Attention,
		MemosWaiting: f.MemosWaiting, SpendUsd: float32(f.SpendUSD), Pins: p}
}

// topUnits are the units in reach whose parent is not in reach; each one heads a rollup.
func topUnits(views []org.UnitView) []string {
	in := map[string]bool{}
	for i := range views {
		in[views[i].ID] = views[i].InReach
	}
	out := []string{}
	for i := range views {
		if views[i].InReach && !in[views[i].Parent] {
			out = append(out, views[i].ID)
		}
	}
	return out
}

// readOwnParts reads what each unit in reach owns: its members, datasets with their rows, the models the Models page lists, models in attention,
// memos waiting and the spend of this month less the spend of its child units.
func (s *Server) readOwnParts(ctx context.Context, t org.Tree, views []org.UnitView) (map[string]ownPart, error) {
	rows, err := s.readDatasetRows(ctx)
	if err != nil {
		return nil, err
	}
	attention, waiting, err := s.readAttentionAndWaiting(ctx)
	if err != nil {
		return nil, err
	}
	spend, err := s.readUnitSpend(ctx, views)
	if err != nil {
		return nil, err
	}
	ownSpend := org.OwnSpend(t, spend)
	out := map[string]ownPart{}
	for i := range views {
		v := &views[i]
		if !v.InReach {
			continue
		}
		objs, err := s.deps.Org.Records.ListUnitObjects(ctx, v.ID)
		if err != nil {
			return nil, err
		}
		p := ownPart{figures: org.Figures{Members: v.Members, SpendUSD: ownSpend[v.ID]}, objects: groupListed(objs, attention)}
		for _, id := range p.objects["dataset"] {
			p.rows = append(p.rows, namedCount{name: id, value: rows[id]})
			p.figures.Rows += rows[id]
		}
		p.figures.Datasets, p.figures.Models = len(p.objects["dataset"]), len(p.objects["model"])
		p.figures.Attention = countIn(p.objects["model"], attention)
		p.figures.MemosWaiting = countIn(p.objects["memo"], waiting)
		slices.SortFunc(p.rows, func(a, b namedCount) int { return strings.Compare(a.name, b.name) })
		out[v.ID] = p
	}
	return out, nil
}

// groupListed groups a unit's objects by kind, keeping only the models the Models page lists.
func groupListed(objs []org.Owner, listedModels map[string]bool) map[string][]string {
	out := map[string][]string{}
	for _, o := range objs {
		if _, listed := listedModels[o.ID]; o.Kind == "model" && !listed {
			continue
		}
		out[o.Kind] = append(out[o.Kind], o.ID)
	}
	return out
}

func countIn(ids []string, set map[string]bool) int {
	n := 0
	for _, id := range ids {
		if set[id] {
			n++
		}
	}
	return n
}

func (s *Server) readDatasetRows(ctx context.Context) (map[string]int, error) {
	out := map[string]int{}
	if s.deps.Catalog == nil {
		return out, nil
	}
	ds, err := s.deps.Catalog.ListDatasets(ctx, access.ReachOf(ctx))
	if err != nil {
		return nil, fmt.Errorf("rollup datasets: %w", err)
	}
	for i := range ds {
		out[ds[i].ID] = int(ds[i].RowCount)
	}
	return out, nil
}

// readAttentionAndWaiting reads the models whose health needs attention and the memos shared and not yet decided.
func (s *Server) readAttentionAndWaiting(ctx context.Context) (attention, waiting map[string]bool, err error) {
	attention, waiting = map[string]bool{}, map[string]bool{}
	models, err := s.ListModels(context.WithValue(ctx, internalModels{}, true), gen.ListModelsRequestObject{})
	if err != nil {
		return nil, nil, err
	}
	items := models.(gen.ListModels200JSONResponse).Items
	for i := range items {
		attention[items[i].Ref] = items[i].Health.State == "attention"
	}
	memos, err := s.ListMemos(ctx, gen.ListMemosRequestObject{})
	if err != nil {
		return nil, nil, err
	}
	for _, m := range memos.(gen.ListMemos200JSONResponse).Items {
		waiting[m.Id] = m.State == "shared"
	}
	return attention, waiting, nil
}

func (s *Server) readUnitSpend(ctx context.Context, views []org.UnitView) (map[string]float64, error) {
	ids := []string{}
	for i := range views {
		if views[i].InReach {
			ids = append(ids, views[i].ID)
		}
	}
	out := map[string]float64{}
	month := s.deps.Now().UTC().Format(org.MonthLayout)
	for _, kind := range []string{org.KindAI, org.KindGlue} {
		b, err := s.deps.Org.Records.ReadBudgets(ctx, ids, kind, month)
		if err != nil {
			return nil, err
		}
		for id, v := range b {
			out[id] += v.Spent
		}
	}
	return out, nil
}

// rollupTerm is one figure of the rollup: how to read it from a set of figures, and how to word its parts.
type rollupTerm struct {
	label string
	of    func(org.Figures) float64
	own   func(ownPart) []string
	pin   func(*gen.UnitRollupPins) *string
	money bool
}

var rollupTerms = []rollupTerm{
	{label: "members", of: func(f org.Figures) float64 { return float64(f.Members) }, pin: func(p *gen.UnitRollupPins) *string { return &p.Members }},
	{label: "datasets", of: func(f org.Figures) float64 { return float64(f.Datasets) }, own: ownIDs("dataset"), pin: func(p *gen.UnitRollupPins) *string { return &p.Datasets }},
	{label: "rows", of: func(f org.Figures) float64 { return float64(f.Rows) }, own: ownRows, pin: func(p *gen.UnitRollupPins) *string { return &p.Rows }},
	{label: "models", of: func(f org.Figures) float64 { return float64(f.Models) }, own: ownIDs("model"), pin: func(p *gen.UnitRollupPins) *string { return &p.Models }},
	{label: "models in attention", of: func(f org.Figures) float64 { return float64(f.Attention) }, pin: func(p *gen.UnitRollupPins) *string { return &p.Attention }},
	{label: "memos waiting", of: func(f org.Figures) float64 { return float64(f.MemosWaiting) }, pin: func(p *gen.UnitRollupPins) *string { return &p.MemosWaiting }},
	{label: "spend this month", of: func(f org.Figures) float64 { return f.SpendUSD }, pin: func(p *gen.UnitRollupPins) *string { return &p.SpendUsd }, money: true},
}

func ownIDs(kind string) func(ownPart) []string {
	return func(p ownPart) []string { return slices.Sorted(slices.Values(p.objects[kind])) }
}

func ownRows(p ownPart) []string {
	out := make([]string, 0, len(p.rows))
	for _, r := range p.rows {
		out = append(out, r.name+" "+home.FormatCount(int64(r.value)))
	}
	return out
}

// pinRollup writes one derived pin per figure: the unit's own part plus the pin of each child unit.
func (s *Server) pinRollup(ctx context.Context, w *pin.Writer, t org.Tree, u org.Unit, own ownPart, totals map[string]org.Figures, child map[string]gen.UnitRollupPins) (gen.UnitRollupPins, error) {
	var out gen.UnitRollupPins
	if s.deps.Pins == nil {
		return out, nil
	}
	for _, term := range rollupTerms {
		parts, inputs := s.ownWords(term, own), []string{}
		for _, c := range t.Children(u.ID) {
			if cp, ok := child[c.ID]; ok {
				parts = append(parts, c.Name+" "+term.word(totals[c.ID]))
				inputs = append(inputs, *term.pin(&cp))
			}
		}
		formula := describeSum(parts, term.word(totals[u.ID]), term.label, u.Name, len(inputs) == 0)
		p, err := w.DerivedNote(ctx, term.title(u.Name), formula, inputs, term.of(totals[u.ID]), term.params())
		if err != nil {
			return out, err
		}
		*term.pin(&out) = p.ID
	}
	return out, nil
}

func (s *Server) ownWords(term rollupTerm, own ownPart) []string {
	if term.own != nil {
		return term.own(own)
	}
	if v := term.of(own.figures); v != 0 {
		return []string{"own " + term.word(own.figures)}
	}
	return nil
}

func (term rollupTerm) title(unit string) string {
	if term.money {
		return "spent this month by " + unit
	}
	return term.label + " of " + unit
}

func (term rollupTerm) params() map[string]string {
	if term.money {
		return map[string]string{"unit": "usd"}
	}
	return nil
}

func (term rollupTerm) word(f org.Figures) string {
	if term.money {
		return fmt.Sprintf("$%.2f", term.of(f))
	}
	return home.FormatCount(int64(term.of(f)))
}

func describeSum(parts []string, total, label, unit string, leaf bool) string {
	if len(parts) == 0 {
		return "0 (" + unit + " has no " + label + ")"
	}
	what := "the unit's own part and the rollup of each child unit"
	if leaf {
		what = cmp.Or(map[string]string{"rows": "rows of each dataset " + unit + " owns", "datasets": "datasets " + unit + " owns",
			"models": "models " + unit + " owns"}[label], label+" of "+unit)
	}
	return strings.Join(parts, " + ") + " = " + total + " (" + what + ")"
}

// GetObjectOwner reads an object's owning unit with its path and, for a dataset, its steward.
func (s *Server) GetObjectOwner(ctx context.Context, req gen.GetObjectOwnerRequestObject) (gen.GetObjectOwnerResponseObject, error) {
	if _, err := s.orgManager(); err != nil {
		return nil, err
	}
	o, found, err := s.deps.Access.Owner(ctx, access.Object{Kind: req.Kind, ID: req.Id})
	if err != nil {
		return nil, err
	}
	if !found {
		o = org.Owner{Kind: req.Kind, ID: req.Id, Unit: org.RootUnit}
	}
	out := s.convertOwner(ctx, o)
	path := s.unitPath(ctx, o.Unit)
	owned := found && o.Unit != org.RootUnit
	out.UnitPath, out.Found = &path, &owned
	if o.Steward != "" {
		out.StewardEmail = optional(s.personEmail(ctx, o.Steward))
	}
	return gen.GetObjectOwner200JSONResponse(out), nil
}

// unitPath is a unit's path as names, root first; a unit the tree does not hold is its id alone.
func (s *Server) unitPath(ctx context.Context, unit string) []string {
	if s.deps.Org == nil {
		return []string{unit}
	}
	t, err := s.deps.Org.Resolver.Tree(ctx)
	if err != nil {
		return []string{unit}
	}
	u, ok := t.Unit(unit)
	if !ok {
		return []string{unit}
	}
	out := []string{}
	for _, a := range t.Ancestors(unit) {
		out = append(out, a.Name)
	}
	return append(out, u.Name)
}

// unitOrder is each unit's place in the tree, depth first, so that groups read as the tree does.
func (s *Server) unitOrder(ctx context.Context) map[string]int {
	out := map[string]int{}
	if s.deps.Org == nil {
		return out
	}
	t, err := s.deps.Org.Resolver.Tree(ctx)
	if err != nil {
		return out
	}
	for i, u := range t.Subtree(org.RootUnit) {
		out[u.ID] = i
	}
	return out
}

type unitBucket struct {
	unit string
	ids  []string
}

func (s *Server) bucketByUnit(ctx context.Context, ids, units []string) []unitBucket {
	byUnit := map[string]*unitBucket{}
	order := []string{}
	for i, id := range ids {
		b, ok := byUnit[units[i]]
		if !ok {
			b = &unitBucket{unit: units[i]}
			byUnit[units[i]] = b
			order = append(order, units[i])
		}
		b.ids = append(b.ids, id)
	}
	place := s.unitOrder(ctx)
	slices.SortStableFunc(order, func(a, b string) int { return cmp.Compare(place[a], place[b]) })
	out := make([]unitBucket, 0, len(order))
	for _, u := range order {
		out = append(out, *byUnit[u])
	}
	return out
}

// modelUnit is the unit that owns a model row: its owner item, else the owner of its family or its program.
func (s *Server) modelUnit(ctx context.Context, family, program, ref string) string {
	if o, found, err := s.deps.Access.Owner(ctx, access.Object{Kind: "model", ID: ref}); err == nil && found {
		return o.Unit
	}
	if family != "" {
		u, _ := s.deps.Access.OwnerUnit(ctx, access.Object{Kind: "dataset", ID: family})
		return u
	}
	u, _ := s.deps.Access.OwnerUnit(ctx, access.Object{Kind: "program", ID: program})
	return u
}

// groupModels groups the portfolio by owning unit, with at stake per week added up for each outcome.
func (s *Server) groupModels(ctx context.Context, rows []gen.ModelRow) ([]gen.UnitGroup, error) {
	ids, units := make([]string, 0, len(rows)), make([]string, 0, len(rows))
	byRef := map[string]*gen.ModelRow{}
	for i := range rows {
		ids, units = append(ids, rows[i].Ref), append(units, cmp.Or(derefText(rows[i].Unit), org.RootUnit))
		byRef[rows[i].Ref] = &rows[i]
	}
	w := &pin.Writer{Store: s.deps.Pins, Objects: s.deps.PinObjects, Now: s.deps.Now}
	out := []gen.UnitGroup{}
	for _, b := range s.bucketByUnit(ctx, ids, units) {
		g := gen.UnitGroup{Unit: b.unit, UnitPath: s.unitPath(ctx, b.unit), Ids: b.ids}
		if err := s.subtotalStake(ctx, w, &g, byRef); err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	return out, nil
}

func (s *Server) subtotalStake(ctx context.Context, w *pin.Writer, g *gen.UnitGroup, byRef map[string]*gen.ModelRow) error {
	sums, inputs, terms := map[string]float64{}, map[string][]string{}, map[string][]string{}
	outcomes := []string{}
	for _, ref := range g.Ids {
		r := byRef[ref]
		if r.AtStake.Value == nil || r.AtStake.Pin == nil {
			continue
		}
		if _, ok := sums[r.AtStake.Unit]; !ok {
			outcomes = append(outcomes, r.AtStake.Unit)
		}
		sums[r.AtStake.Unit] += *r.AtStake.Value
		inputs[r.AtStake.Unit] = append(inputs[r.AtStake.Unit], *r.AtStake.Pin)
		terms[r.AtStake.Unit] = append(terms[r.AtStake.Unit], fmt.Sprintf("%s %s", r.Name, tenths(*r.AtStake.Value)))
	}
	if len(outcomes) == 0 {
		g.Text = "nothing counted"
		return nil
	}
	words := make([]string, 0, len(outcomes))
	for _, o := range outcomes {
		v := math.Round(sums[o]*10) / 10
		words = append(words, fmt.Sprintf("about %s %s", tenths(v), o))
	}
	g.Text = strings.Join(words, " and ") + " a week"
	if len(outcomes) > 1 || s.deps.Pins == nil {
		return nil
	}
	o := outcomes[0]
	v := math.Round(sums[o]*10) / 10
	p, err := w.Derived(ctx, o+" per week of "+strings.Join(g.UnitPath, " > "), strings.Join(terms[o], " + ")+" = "+tenths(v)+" (at stake per week of each model the unit owns)", inputs[o], v)
	if err != nil {
		return err
	}
	g.Pin = &p.ID
	return nil
}

func tenths(v float64) string {
	return strings.TrimSuffix(fmt.Sprintf("%.1f", v), ".0")
}

// groupMemos groups the memos by owning unit, with how many wait for a decision.
func (s *Server) groupMemos(ctx context.Context, items []gen.MemoSummary) []gen.UnitGroup {
	ids, units := make([]string, 0, len(items)), make([]string, 0, len(items))
	waiting := map[string]bool{}
	for i := range items {
		ids, units = append(ids, items[i].Id), append(units, cmp.Or(derefText(items[i].Unit), org.RootUnit))
		waiting[items[i].Id] = items[i].State == "shared"
	}
	out := []gen.UnitGroup{}
	for _, b := range s.bucketByUnit(ctx, ids, units) {
		n := countIn(b.ids, waiting)
		text := map[bool]string{true: "1 waits for a decision", false: fmt.Sprintf("%d wait for a decision", n)}[n == 1]
		if n == 0 {
			text = "none waits for a decision"
		}
		out = append(out, gen.UnitGroup{Unit: b.unit, UnitPath: s.unitPath(ctx, b.unit), Ids: b.ids, Text: text, Waiting: &n})
	}
	return out
}

// objectUnit is the unit that owns an audit entry's object now: the object's own owner, else the dataset or program
// it belongs to.
func (s *Server) objectUnit(ctx context.Context, kind, id, programID string) string {
	switch kind {
	case "dataset", "program", "model", "memo", "report":
		u, _ := s.deps.Access.OwnerUnit(ctx, access.Object{Kind: kind, ID: id})
		return u
	case "proposal", "action":
		family, _, _ := strings.Cut(id, "/")
		u, _ := s.deps.Access.OwnerUnit(ctx, access.Object{Kind: "dataset", ID: family})
		return u
	}
	if programID != "" {
		u, _ := s.deps.Access.OwnerUnit(ctx, access.Object{Kind: "program", ID: programID})
		return u
	}
	return org.RootUnit
}

func (s *Server) personEmail(ctx context.Context, sub string) string {
	if s.deps.Org != nil {
		if people, err := s.deps.Org.Store.ListPeople(ctx, org.DefaultOrg); err == nil {
			if i := slices.IndexFunc(people, func(p org.Person) bool { return p.Sub == sub }); i >= 0 && people[i].Email != "" {
				return people[i].Email
			}
		}
	}
	return ""
}
