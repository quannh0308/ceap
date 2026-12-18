package api

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/quannh0308/ceap/services/internal/act/program"
	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/platform/access"
	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
	"github.com/quannh0308/ceap/services/internal/platform/config"
	"github.com/quannh0308/ceap/services/internal/platform/org"
	"github.com/quannh0308/ceap/services/internal/platform/org/orgtest"
	"github.com/quannh0308/ceap/services/internal/prove/audit"
	"github.com/quannh0308/ceap/services/internal/prove/pin"
)

type rollupFixture struct {
	srv   *Server
	mem   *orgtest.Mem
	rec   *orgtest.Records
	d     *access.Decider
	pins  *memPins
	trail *memTrail
}

func newRollupFixture(t *testing.T) rollupFixture {
	t.Helper()
	m := orgtest.Example()
	r := orgtest.NewRecords(m)
	m.Give("linh", org.RootUnit, org.Admin)
	m.Give("mai", "u_care", org.Admin)
	m.Give("tuan", "u_orders", org.Scientist)
	for _, o := range []org.Owner{
		{Kind: "dataset", ID: "olist_orders_full", Unit: "u_orders"},
		{Kind: "dataset", ID: "olist_order_items", Unit: "u_orders"},
		{Kind: "dataset", ID: "olist_order_reviews", Unit: "u_care", Steward: "mai"},
		{Kind: "dataset", ID: "paysim", Unit: "u_fraud"},
		{Kind: "program", ID: "fraud-check", Unit: "u_fraud"},
		{Kind: "model", ID: "low-score-risk@olist_orders_full", Unit: "u_orders"},
		{Kind: "memo", ID: "late-orders", Unit: "u_orders"},
		{Kind: "memo", ID: "cash-outs", Unit: "u_fraud"},
	} {
		m.Owners[o.Kind+"|"+o.ID] = o
	}
	now := time.Date(2026, 12, 16, 9, 0, 0, 0, time.UTC)
	d := access.NewDecider(org.NewResolver(m, nil), r, nil)
	docs := memDocs{&memBlobs{items: map[string][]byte{}}}
	index, _ := json.Marshal([]memoIndexRow{
		{ID: "late-orders", Title: "Catch bad reviews on late orders", State: "shared", Version: 2, FrozenAt: now},
		{ID: "cash-outs", Title: "Hold risky cash-outs", State: "draft", Version: 1, FrozenAt: now},
	})
	_ = docs.PutBlob(context.Background(), memosIndex, indexSK, index, now)
	pins, trail := &memPins{items: map[string][]byte{}}, &memTrail{items: map[string][]byte{}}
	person := func(ctx context.Context) string { s, _ := ctx.Value(personKey{}).(string); return s }
	catalog := &fakeCatalog{datasets: []dataset.Dataset{
		{ID: "olist_orders_full", RowCount: 99441}, {ID: "olist_order_items", RowCount: 112650},
		{ID: "olist_order_reviews", RowCount: 99224}, {ID: "paysim", RowCount: 5000},
	}, programs: []program.Version{{ID: "fraud-check", DatasetID: "paysim"}}}
	mg := &org.Manager{Store: m, Records: r, Resolver: org.NewResolver(m, nil), Now: func() time.Time { return now }}
	srv := NewServer(config.Config{Stage: "dev"}, Deps{Org: mg, Access: d, Catalog: catalog, Docs: docs, Pins: pins, Trail: trail, Person: person, Now: func() time.Time { return now }})
	_ = r.AddSpend(context.Background(), []string{"u_fraud", "u_payments", org.RootUnit}, org.KindGlue, now.Format(org.MonthLayout), 0.03)
	return rollupFixture{srv: srv, mem: m, rec: r, d: d, pins: pins, trail: trail}
}

func (f rollupFixture) as(person string) context.Context {
	return access.WithReach(asPerson(person), f.d.InReach(person, org.ModeOn, nil))
}

func unitByID(items []gen.Unit) map[string]gen.Unit {
	out := map[string]gen.Unit{}
	for i := range items {
		out[items[i].Id] = items[i]
	}
	return out
}

func readPinValue(t *testing.T, pins *memPins, id string) pin.Pin {
	t.Helper()
	body, ok, _ := pins.GetPin(context.Background(), id)
	var p pin.Pin
	if !ok || json.Unmarshal(body, &p) != nil {
		t.Fatalf("pin %s not stored", id)
	}
	return p
}

func TestOrgTreeRollupsAreTheSumOfTheChildrenAndEachIsADerivedPin(t *testing.T) {
	f := newRollupFixture(t)
	got, err := f.srv.GetOrgTree(f.as("linh"), gen.GetOrgTreeRequestObject{})
	if err != nil {
		t.Fatal(err)
	}
	units := unitByID(got.(gen.GetOrgTree200JSONResponse).Items)
	root, retail := units[org.RootUnit].Rollup, units["u_retail"].Rollup
	if root == nil || root.Datasets != 4 || root.Rows != 316315 || root.Models != 0 || root.MemosWaiting != 1 || root.SpendUsd != 0.03 || root.Members != 3 {
		t.Fatalf("root rollup %+v", root)
	}
	orders, care := units["u_orders"].Rollup, units["u_care"].Rollup
	if retail.Rows != orders.Rows+care.Rows || retail.Datasets != orders.Datasets+care.Datasets || orders.Rows != 212091 {
		t.Fatalf("Retail %+v, Orders %+v, Care %+v", retail, orders, care)
	}
	if units["u_payments"].Rollup.SpendUsd != 0.03 || units["u_retail"].Rollup.SpendUsd != 0 {
		t.Fatal("spend comes from each unit's spend item")
	}
	p := readPinValue(t, f.pins, root.Pins.Rows)
	if p.Kind != pin.KindDerived || pin.Number(&p) != 316315 || len(p.Inputs) != 2 {
		t.Fatalf("root rows pin %+v", p)
	}
	if p.Inputs[0] != units["u_payments"].Rollup.Pins.Rows && p.Inputs[1] != units["u_payments"].Rollup.Pins.Rows {
		t.Fatalf("the root pin reads the pins of its child units: %v", p.Inputs)
	}
	spend := readPinValue(t, f.pins, units["u_payments"].Rollup.Pins.SpendUsd)
	if spend.Label != "spent this month by Payments" || spend.Params["unit"] != "usd" || !strings.HasSuffix(strings.Split(spend.Formula, " (")[0], "= $0.03") {
		t.Fatalf("spend pin %+v", spend)
	}
	leaf := readPinValue(t, f.pins, orders.Pins.Rows)
	if leaf.Formula != "olist_order_items 112,650 + olist_orders_full 99,441 = 212,091 (rows of each dataset Orders and delivery owns)" {
		t.Fatalf("leaf formula %q", leaf.Formula)
	}
}

func TestOrgTreeShowsUnitsAboveTheReachWithNoNumbers(t *testing.T) {
	f := newRollupFixture(t)
	got, err := f.srv.GetOrgTree(f.as("mai"), gen.GetOrgTreeRequestObject{})
	if err != nil {
		t.Fatal(err)
	}
	units := unitByID(got.(gen.GetOrgTree200JSONResponse).Items)
	if len(units) != 3 || units[org.RootUnit].Rollup != nil || units["u_retail"].Rollup != nil || units["u_care"].Rollup.Rows != 99224 {
		t.Fatalf("Customer care admin: %+v", units)
	}
}

func TestObjectOwnerNamesTheUnitPathAndTheSteward(t *testing.T) {
	f := newRollupFixture(t)
	f.mem.People["mai"] = org.Person{Sub: "mai", Email: "mai@example.com"}
	got, err := f.srv.GetObjectOwner(f.as("mai"), gen.GetObjectOwnerRequestObject{Kind: "dataset", Id: "olist_order_reviews"})
	if err != nil {
		t.Fatal(err)
	}
	o := got.(gen.GetObjectOwner200JSONResponse)
	if o.UnitName != "Customer care" || len(*o.UnitPath) != 3 || (*o.UnitPath)[1] != "Retail" || *o.Steward != "mai" || !*o.Found {
		t.Fatalf("owner %+v", o)
	}
	none, err := f.srv.GetObjectOwner(f.as("linh"), gen.GetObjectOwnerRequestObject{Kind: "report", Id: "old-report"})
	if err != nil || none.(gen.GetObjectOwner200JSONResponse).Unit != org.RootUnit || *none.(gen.GetObjectOwner200JSONResponse).Found {
		t.Fatalf("an object with no owner item works under the root and says no owner is set: %+v %v", none, err)
	}
	f.mem.Owners["dataset|nyc_yellow"] = org.Owner{Kind: "dataset", ID: "nyc_yellow", Unit: org.RootUnit}
	root, err := f.srv.GetObjectOwner(f.as("linh"), gen.GetObjectOwnerRequestObject{Kind: "dataset", Id: "nyc_yellow"})
	if err != nil || *root.(gen.GetObjectOwner200JSONResponse).Found {
		t.Fatalf("an object the root unit holds is owned by no team: %+v %v", root, err)
	}
}

func TestMemosGroupByUnitCountsTheMemosWaiting(t *testing.T) {
	f := newRollupFixture(t)
	by := gen.ListMemosParamsGroupByUnit
	got, err := f.srv.ListMemos(f.as("linh"), gen.ListMemosRequestObject{Params: gen.ListMemosParams{GroupBy: &by}})
	if err != nil {
		t.Fatal(err)
	}
	list := got.(gen.ListMemos200JSONResponse)
	if list.Groups == nil || len(*list.Groups) != 2 {
		t.Fatalf("groups %+v", list.Groups)
	}
	fraud, orders := (*list.Groups)[0], (*list.Groups)[1]
	if orders.Unit != "u_orders" || *orders.Waiting != 1 || orders.Text != "1 waits for a decision" || fraud.Unit != "u_fraud" || *fraud.Waiting != 0 {
		t.Fatalf("groups in tree order, Payments before Retail: %+v %+v", orders, fraud)
	}
	if *list.Items[0].Unit != "u_orders" || len(orders.UnitPath) != 3 || orders.UnitPath[1] != "Retail" {
		t.Fatalf("each memo names its unit: %+v", list.Items[0])
	}
}

func TestModelGroupsSubtotalAtStakePerWeek(t *testing.T) {
	f := newRollupFixture(t)
	three, one := 3.6, 1.4
	rows := []gen.ModelRow{
		{Ref: "low-score-risk@olist_orders_full", Unit: optional("u_orders"), AtStake: gen.AtStake{Value: &three, Unit: "bad reviews", Pin: optional("p1"), Text: "about 3.6 bad reviews a week"}},
		{Ref: "repurchase@olist_orders_full", Unit: optional("u_orders"), AtStake: gen.AtStake{Value: &one, Unit: "bad reviews", Pin: optional("p2"), Text: "about 1.4"}},
		{Ref: "review-writer@olist_orders_full", Unit: optional("u_orders"), AtStake: gen.AtStake{Unit: "outcomes", Text: "None: no action uses it"}},
		{Ref: "fraud-check", Unit: optional("u_fraud"), AtStake: gen.AtStake{Unit: "outcomes", Text: "Not counted"}},
	}
	groups, err := f.srv.groupModels(f.as("linh"), rows)
	if err != nil || len(groups) != 2 {
		t.Fatalf("groups %+v %v", groups, err)
	}
	fraud, orders := groups[0], groups[1]
	if orders.Text != "about 5 bad reviews a week" || orders.Pin == nil || len(orders.Ids) != 3 || fraud.Text != "nothing counted" || fraud.Pin != nil {
		t.Fatalf("subtotals %+v %+v", orders, fraud)
	}
	p := readPinValue(t, f.pins, *orders.Pin)
	if p.Kind != pin.KindDerived || pin.Number(&p) != 5 || len(p.Inputs) != 2 {
		t.Fatalf("subtotal pin %+v", p)
	}
}

func TestAuditEntryNamesTheOwningUnitOfItsObject(t *testing.T) {
	f := newRollupFixture(t)
	ctx := f.as("linh")
	cases := []struct {
		obj  audit.Object
		want string
	}{
		{audit.Object{Kind: "memo", ID: "cash-outs"}, "u_fraud"},
		{audit.Object{Kind: "proposal", ID: "olist_order_reviews/more-reviews"}, "u_care"},
		{audit.Object{Kind: "action", ID: "olist_orders_full/watch-late"}, "u_orders"},
		{audit.Object{Kind: "run", ID: "r1", Program: "fraud-check"}, "u_fraud"},
		{audit.Object{Kind: "model", ID: "low-score-risk@olist_orders_full"}, "u_orders"},
		{audit.Object{Kind: "app", ID: "catalog-fill"}, org.RootUnit},
	}
	for _, c := range cases {
		if err := f.srv.record(ctx, audit.Entry{Verb: "test", Object: c.obj}); err != nil {
			t.Fatal(err)
		}
	}
	entries, _, err := f.srv.trail().List(ctx, "", 50)
	if err != nil || len(entries) != len(cases) {
		t.Fatalf("entries %v %v", entries, err)
	}
	byObject := map[string]string{}
	for _, e := range entries {
		byObject[e.Object.ID] = e.Unit
	}
	for _, c := range cases {
		if byObject[c.obj.ID] != c.want {
			t.Errorf("%s %s: unit %q, want %q", c.obj.Kind, c.obj.ID, byObject[c.obj.ID], c.want)
		}
	}
}

func TestListAuditReadsOneSubtree(t *testing.T) {
	f := newRollupFixture(t)
	ctx := f.as("linh")
	for _, obj := range []audit.Object{{Kind: "memo", ID: "cash-outs"}, {Kind: "memo", ID: "late-orders"}, {Kind: "dataset", ID: "olist_order_reviews"}, {Kind: "app", ID: "x"}} {
		if err := f.srv.record(ctx, audit.Entry{Verb: "test", Object: obj}); err != nil {
			t.Fatal(err)
		}
	}
	read := func(ctx context.Context, unit *string) []gen.AuditEntry {
		t.Helper()
		got, err := f.srv.ListAudit(ctx, gen.ListAuditRequestObject{Params: gen.ListAuditParams{Unit: unit}})
		if err != nil {
			t.Fatal(err)
		}
		return got.(gen.ListAudit200JSONResponse).Items
	}
	retail := read(ctx, optional("u_retail"))
	if len(retail) != 2 || retail[0].Unit == "u_fraud" || retail[1].Unit == "u_fraud" {
		t.Fatalf("Retail subtree: %+v", retail)
	}
	if got := read(ctx, nil); len(got) != 4 {
		t.Fatalf("a root admin reads the whole trail: %d", len(got))
	}
	care := read(f.as("mai"), nil)
	if len(care) != 1 || care[0].Unit != "u_care" || len(*care[0].UnitPath) != 3 {
		t.Fatalf("Customer care admin: %+v", care)
	}
}
