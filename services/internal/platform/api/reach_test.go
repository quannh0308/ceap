package api

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/quannh0308/ceap/services/internal/act/program"
	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/ingest/personal"
	"github.com/quannh0308/ceap/services/internal/platform/access"
	"github.com/quannh0308/ceap/services/internal/platform/agent"
	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
	"github.com/quannh0308/ceap/services/internal/platform/config"
	"github.com/quannh0308/ceap/services/internal/platform/obs"
	"github.com/quannh0308/ceap/services/internal/platform/org"
	"github.com/quannh0308/ceap/services/internal/platform/org/orgtest"
	"github.com/quannh0308/ceap/services/internal/prove/readout"
	"github.com/quannh0308/ceap/services/internal/understand/business"
)

type versionsByID map[string]dataset.Dataset

func (v versionsByID) ListDatasetVersions(_ context.Context, id string) ([]dataset.Dataset, error) {
	if d, ok := v[id]; ok {
		return []dataset.Dataset{d}, nil
	}
	return nil, nil
}

type columnProfiles map[string][]string

func (c columnProfiles) ReadProfile(_ context.Context, id string, _ int) ([]dataset.ColumnProfile, error) {
	out := []dataset.ColumnProfile{}
	for _, n := range c[id] {
		out = append(out, dataset.ColumnProfile{Name: n})
	}
	return out, nil
}

type fullOverlap struct{}

func (fullOverlap) RunQuery(_ context.Context, sql string, _ []string) ([]readout.Row, error) {
	if strings.Contains(sql, "count_if(p.k IS NOT NULL)") {
		return []readout.Row{{"10", "10"}}, nil
	}
	return nil, nil
}

func readyTable(id string, key ...string) dataset.Dataset {
	return dataset.Dataset{ID: id, Version: 1, Status: dataset.StatusReady,
		Schema: dataset.Schema{Status: dataset.SchemaConfirmed, EntityKey: key}}
}

type reachRig struct {
	mem *orgtest.Mem
	srv *Server
	log *bytes.Buffer
}

func newReachRig(mode org.Mode, key string) *reachRig {
	m := orgtest.Example()
	m.Enforce = mode
	for id, unit := range map[string]string{"olist_orders": "u_orders", "olist_customers": "u_orders", "paysim": "u_fraud", "fraud-memo": "u_fraud", "orders-memo": "u_orders",
		"fraud-program": "u_fraud", "orders-program": "u_orders", "fraud-risk": "u_fraud"} {
		kind := "dataset"
		switch {
		case strings.HasSuffix(id, "-memo"):
			kind = "memo"
		case strings.HasSuffix(id, "-program"):
			kind = "program"
		case id == "fraud-risk":
			kind = "model"
		}
		m.Owners[kind+"|"+id] = org.Owner{Kind: kind, ID: id, Unit: unit}
	}
	m.Give("tuan", "u_orders", org.Scientist)
	m.Give("linh", org.RootUnit, org.Admin)
	tables := []dataset.Dataset{readyTable("olist_orders", "order_id"), readyTable("olist_customers", key), readyTable("paysim", key)}
	versions := versionsByID{}
	for i := range tables {
		versions[tables[i].ID] = tables[i]
	}
	buf := &bytes.Buffer{}
	d := access.NewDecider(org.NewResolver(m, nil), m, nil)
	deps := Deps{DatasetVersions: versions, Profiles: columnProfiles{"olist_orders": {"order_id", key}}, Readouts: ReadoutDeps{Queries: fullOverlap{}},
		Questions: &memQuestions{items: map[string]business.Stored{}}, Access: d,
		Catalog: &fakeCatalog{datasets: tables, programs: []program.Version{{ID: "fraud-program", DatasetID: "paysim"}, {ID: "orders-program", DatasetID: "olist_orders"}}}}
	srv := NewServer(config.Config{}, deps)
	slog.SetDefault(slog.New(slog.NewJSONHandler(buf, nil)))
	return &reachRig{mem: m, srv: srv, log: buf}
}

func (r *reachRig) as(person string) context.Context {
	mode, _ := r.srv.deps.Access.Mode(context.Background())
	return access.WithReach(context.Background(), r.srv.deps.Access.InReach(person, mode, slog.Default()))
}

func linkedIDs(st business.Stored) []string {
	var out []string
	for _, l := range st.Result.Links {
		out = append(out, l.Dataset)
	}
	for _, rd := range st.Result.Reads {
		out = append(out, rd.Dataset)
	}
	slices.Sort(out)
	return slices.Compact(out)
}

func TestMiningOlistFindsNoPaySimLink(t *testing.T) {
	defer slog.SetDefault(slog.Default())
	r := newReachRig(org.ModeOn, "customer_id")
	st, err := r.srv.MineQuestions(context.Background(), "olist_orders")
	if err != nil {
		t.Fatal(err)
	}
	if got := linkedIDs(st); slices.Contains(got, "paysim") || !slices.Contains(got, "olist_customers") {
		t.Fatalf("links and reads: %v", got)
	}
	r = newReachRig(org.ModeLog, "customer_id")
	st, err = r.srv.MineQuestions(context.Background(), "olist_orders")
	if err != nil || !slices.Contains(linkedIDs(st), "paysim") || !strings.Contains(r.log.String(), `"operation":"catalog_datasets","person":"unit:u_orders","object":"dataset:paysim"`) {
		t.Fatalf("mode log keeps and logs: %v %v %s", linkedIDs(st), err, r.log.String())
	}
}

func TestALinkToAnotherUnitNeedsAUseGrantAndJoinHashedOnAHashedKey(t *testing.T) {
	cases := []struct {
		key    string
		grant  org.Grant
		linked bool
	}{
		{"customer_id", org.Grant{Level: "read"}, false},
		{"customer_id", org.Grant{Level: "use"}, true},
		{"email__h", org.Grant{Level: "use"}, false},
		{"email__h", org.Grant{Level: "use", JoinHashed: true}, true},
	}
	for _, c := range cases {
		r := newReachRig(org.ModeOn, c.key)
		g := c.grant
		g.Kind, g.ID, g.Unit = "dataset", "paysim", "u_retail"
		r.mem.Grants = []org.Grant{g}
		st, err := r.srv.MineQuestions(context.Background(), "olist_orders")
		if err != nil || slices.Contains(linkedIDs(st), "paysim") != c.linked {
			t.Errorf("%s %+v: %v %v", c.key, c.grant, linkedIDs(st), err)
		}
	}
}

func TestListsKeepWhatIsInReachAndTakeAUnit(t *testing.T) {
	r := newReachRig(org.ModeOn, "customer_id")
	ctx := r.as("tuan")
	out, err := r.srv.ListDatasets(ctx, gen.ListDatasetsRequestObject{})
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, d := range out.(gen.ListDatasets200JSONResponse).Items {
		ids = append(ids, d.Id)
	}
	if strings.Join(ids, ",") != "olist_orders,olist_customers" {
		t.Errorf("tuan's datasets: %v", ids)
	}
	progs, err := r.srv.ListPrograms(ctx, gen.ListProgramsRequestObject{})
	if items := progs.(gen.ListPrograms200JSONResponse).Items; err != nil || len(items) != 1 || items[0].Id != "orders-program" {
		t.Errorf("tuan's programs: %+v %v", items, err)
	}
	fraud := "u_fraud"
	if _, err := r.srv.ListDatasets(ctx, gen.ListDatasetsRequestObject{Params: gen.ListDatasetsParams{Unit: &fraud}}); !errors.Is(err, org.ErrNotFound) {
		t.Errorf("a unit outside reach: %v", err)
	}
	all, err := r.srv.ListDatasets(r.as("linh"), gen.ListDatasetsRequestObject{Params: gen.ListDatasetsParams{Unit: &fraud}})
	if items := all.(gen.ListDatasets200JSONResponse).Items; err != nil || len(items) != 1 || items[0].Id != "paysim" {
		t.Errorf("root admin within Fraud: %+v %v", items, err)
	}
}

type proposalAgent struct {
	AgentStore
	items []agent.Proposal
}

func (p proposalAgent) ListProposals(context.Context) ([]agent.Proposal, error) { return p.items, nil }

func TestListProposalsDropsProposalsOutsideReach(t *testing.T) {
	r := newReachRig(org.ModeOn, "customer_id")
	r.srv.deps.Agent = proposalAgent{items: []agent.Proposal{
		{ItemID: "a", Kind: "RunFailed", Subject: "fraud-program"}, {ItemID: "b", Kind: "RunFailed", Subject: "orders-program"},
		{ItemID: "c", Kind: "InstallFailed", Subject: "slack"}, {ItemID: "d", Kind: "ModelDrifted", Subject: "fraud-risk"},
	}}
	for person, want := range map[string]string{"tuan": "b", "linh": "a,b,c,d"} {
		out, err := r.srv.ListProposals(r.as(person), gen.ListProposalsRequestObject{})
		var ids []string
		for _, p := range out.(gen.ListProposals200JSONResponse).Items {
			ids = append(ids, p.ItemId)
		}
		slices.Sort(ids)
		if err != nil || strings.Join(ids, ",") != want {
			t.Errorf("%s: %v %v", person, ids, err)
		}
	}
}

func TestAGrantHolderGetsADatasetWithoutItsPersonalFields(t *testing.T) {
	r := newReachRig(org.ModeOn, "customer_id")
	r.mem.Grants = []org.Grant{{Kind: "dataset", ID: "paysim", Unit: "u_orders", Level: "read"}}
	d := readyTable("paysim", "customer_id")
	d.Schema.Personal = []personal.Finding{{Column: "email", Kind: "email"}}
	d.Schema.PIIColumns = []string{"email"}
	r.srv.deps.Datasets = &fakeDatasets{latest: &d}
	for person, hidden := range map[string]bool{"tuan": true, "linh": false} {
		out, err := r.srv.GetDataset(r.as(person), gen.GetDatasetRequestObject{Id: "paysim"})
		got := gen.Dataset(out.(gen.GetDataset200JSONResponse))
		if err != nil || (got.Schema.Personal == nil) != hidden || (got.PersonalHidden != nil && *got.PersonalHidden) != hidden {
			t.Errorf("%s getDataset: %+v %v", person, got.Schema.Personal, err)
		}
		ins, err := r.srv.GetDatasetInsights(r.as(person), gen.GetDatasetInsightsRequestObject{Id: "paysim"})
		gi := gen.DatasetInsights(ins.(gen.GetDatasetInsights200JSONResponse))
		if err != nil || (len(gi.Roles.PersonalData) == 0) != hidden || (gi.PersonalHidden != nil) != hidden {
			t.Errorf("%s getDatasetInsights: %+v %v", person, gi.Roles, err)
		}
	}
}

type fixedShadow struct {
	counts []obs.ShadowCount
	err    error
	window time.Duration
}

func (f *fixedShadow) CountShadowRefusals(_ context.Context, _ time.Time, window time.Duration) ([]obs.ShadowCount, error) {
	f.window = window
	return f.counts, f.err
}

func TestTheEnforcePageCountsTheLastSevenDaysOfShadowRefusals(t *testing.T) {
	m := orgtest.Example()
	m.Give("linh", org.RootUnit, org.Admin)
	s := orgServer(m)
	shadow := &fixedShadow{counts: []obs.ShadowCount{{Operation: "GetDataBrain", Count: 5}, {Operation: "ListDatasets", Count: 2}}}
	s.deps.Shadow = shadow
	read := func() *gen.ShadowRefusals {
		got, err := s.GetEnforce(asPerson("linh"), gen.GetEnforceRequestObject{})
		if err != nil {
			t.Fatal(err)
		}
		return got.(gen.GetEnforce200JSONResponse).Refusals
	}
	if read() != nil {
		t.Error("mode off counts nothing")
	}
	m.Enforce = org.ModeLog
	s.deps.Org.Resolver = org.NewResolver(m, nil)
	got := read()
	if got == nil || got.Days != 7 || got.Total != 7 || len(got.Operations) != 2 || got.Operations[0].Operation != "GetDataBrain" || shadow.window != 7*24*time.Hour {
		t.Fatalf("refusals: %+v", got)
	}
	shadow.err = errors.New("throttled")
	if read() != nil {
		t.Error("a failed read leaves the count out")
	}
}

func TestLineageDropsSourcesOutsideReachWithACount(t *testing.T) {
	r := newReachRig(org.ModeOn, "customer_id")
	if _, err := r.srv.GetLineage(r.as("tuan"), gen.GetLineageRequestObject{Params: gen.GetLineageParams{Model: "fraud@paysim"}}); !errors.Is(err, dataset.ErrNotFound) {
		t.Errorf("a family outside reach: %v", err)
	}
	l := gen.Lineage{Model: "late@olist_orders", Nodes: []gen.LineageNode{
		{Kind: "source", Id: "olist_orders@3"}, {Kind: "source", Id: "paysim@2"}, {Kind: "model", Id: "late@1"},
	}}
	out, err := r.srv.keepLineage(r.as("tuan"), l)
	got := gen.Lineage(out.(gen.GetLineage200JSONResponse))
	if err != nil || len(got.Nodes) != 2 || got.Nodes[1].Id != "late@1" || got.OtherUnitSources == nil || *got.OtherUnitSources != 1 {
		t.Fatalf("lineage: %+v %v", got, err)
	}
	out, _ = r.srv.keepLineage(r.as("linh"), l)
	if got := gen.Lineage(out.(gen.GetLineage200JSONResponse)); len(got.Nodes) != 3 || got.OtherUnitSources != nil {
		t.Fatalf("root admin: %+v", got)
	}
}

func TestAMemoNumberOverADatasetOutsideReachShowsItsValueWithoutItsSource(t *testing.T) {
	r := newReachRig(org.ModeOn, "customer_id")
	r.srv.deps.Pins = &memPins{items: map[string][]byte{
		"p-orders": []byte(`{"id":"p-orders","kind":"sql","reads":[{"dataset":"olist_orders","version":1}]}`),
		"p-both":   []byte(`{"id":"p-both","kind":"sql","reads":[{"dataset":"olist_orders","version":1},{"dataset":"paysim","version":2}]}`),
	}}
	numbers := []gen.MemoNumber{{Pin: "p-orders"}, {Pin: "p-both"}}
	if err := r.srv.markOtherUnitPins(r.as("tuan"), numbers); err != nil {
		t.Fatal(err)
	}
	if numbers[0].OtherUnit != nil || numbers[1].OtherUnit == nil || !*numbers[1].OtherUnit {
		t.Errorf("tuan's numbers: %+v", numbers)
	}
	numbers = []gen.MemoNumber{{Pin: "p-both"}}
	if err := r.srv.markOtherUnitPins(r.as("linh"), numbers); err != nil || numbers[0].OtherUnit != nil {
		t.Errorf("root admin: %+v %v", numbers, err)
	}
}
