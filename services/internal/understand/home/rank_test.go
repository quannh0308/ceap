package home

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"pgregory.net/rapid"

	"github.com/quannh0308/ceap/services/internal/understand/business"
)

func olistWithProductGaps() Facts {
	x := olistFacts()
	for i := range x.Family.Members {
		m := &x.Family.Members[i]
		if m.Dataset != "olist_products" {
			continue
		}
		m.Columns = append(m.Columns, col("product_name_len", "bigint", 60, 32951, 610), col("product_description_len", "bigint", 2900, 32951, 610),
			col("product_weight_g", "bigint", 2200, 32951, 2))
	}
	tagAll(&x.Family)
	x.Issues = FindIssues(x.Family, x.Rollup, nil)
	return x
}

func tagAll(f *Family) {
	f.Tags = nil
	for _, m := range f.Members {
		f.Tags = append(f.Tags, business.RuleRoles(m.Table)...)
	}
}

func TestRequestsMergePerTableAndDropTinyGaps(t *testing.T) {
	x := olistWithProductGaps()
	x.Rollup.EmptyRecords = map[string]int64{"olist_products": 611}
	all := SuggestActions(x)
	req, ok := FindAction(all, "request-olist_products")
	if !ok || req.Count != 611 || req.Title != "Ask the source owner to fill 4 columns of olist_products" || len(req.Columns) != 4 {
		t.Fatalf("products request %+v", req)
	}
	if req.Why != "611 of 32,951 products in olist_products (1.9%) miss category name, photos qty, name len or description len." {
		t.Fatalf("why %q", req.Why)
	}
	if slices.Contains(req.Columns, "product_weight_g") {
		t.Fatal("a gap under 0.1% of the table is no request")
	}
	n := 0
	for _, a := range all {
		if a.Kind == KindDataRequest && a.ID != ActionContact {
			n++
		}
	}
	if n != 2 {
		t.Fatalf("requests %d, want one per table", n)
	}
	x.Rollup.EmptyRecords = nil
	if req, _ := FindAction(SuggestActions(x), "request-olist_products"); req.Count != 610 {
		t.Fatalf("without the rollup count the request uses its largest column: %d", req.Count)
	}
}

func TestStatusColumnsFollowTheTopRunnableCustomerAndSourceActions(t *testing.T) {
	all := SuggestActions(olistWithProductGaps())
	at := slices.IndexFunc(all, func(a Action) bool { return a.ID == ActionStatus })
	firstCustomers := slices.IndexFunc(all, func(a Action) bool { return a.By == ByCustomers && a.State != StateBlocked })
	firstSource := slices.IndexFunc(all, func(a Action) bool { return a.By == BySource })
	if at != max(firstCustomers, firstSource)+1 {
		t.Fatalf("status at %d, customers %d, source %d: %+v", at, firstCustomers, firstSource, all)
	}
}

func TestBlockedCampaignsGoLastAndTheContactFixLeads(t *testing.T) {
	all := SuggestActions(olistWithProductGaps())
	if all[0].ID != ActionContact || all[0].Kind != KindDataRequest || all[0].By != BySource || all[0].Title != "Add a contact column so CEAP can ask customers" {
		t.Fatalf("first %+v", all[0])
	}
	if all[0].Count != 96096 || all[0].Unit != "people" || all[0].Dataset != "olist_customers" || all[0].NeedID != "measured:contact" {
		t.Fatalf("contact fix %+v", all[0])
	}
	seenBlocked := false
	for _, a := range all {
		if a.State == StateBlocked {
			seenBlocked = true
			continue
		}
		if seenBlocked {
			t.Fatalf("%s can run but sits under a blocked action: %+v", a.ID, all)
		}
	}
	if !seenBlocked {
		t.Fatal("olist campaigns are blocked without a contact column")
	}
	top := PickTop(all)
	if top[0].ID != ActionContact || slices.ContainsFunc(top, func(a Action) bool { return a.State == StateBlocked }) {
		t.Fatalf("top %+v", top)
	}
}

func TestNoContactFixWhenCampaignsCanRun(t *testing.T) {
	x := olistFacts()
	x.Family.Members[0].Columns = append(x.Family.Members[0].Columns, col("email", "string", 10, 99441, 0))
	if _, ok := FindAction(SuggestActions(x), ActionContact); ok {
		t.Fatal("a family with a contact column needs no contact fix")
	}
}

func TestStatusColumnsShowWhenTheyWereLastWritten(t *testing.T) {
	x := olistFacts()
	at := time.Date(2026, 12, 14, 23, 11, 4, 0, time.UTC)
	x.StatusWritten = at
	st, _ := FindAction(SuggestActions(x), ActionStatus)
	if st.State != StateRunning || !st.Since.Equal(at) || !strings.HasPrefix(st.Why, "CEAP writes quality flags") {
		t.Fatalf("written status columns are on: %+v", st)
	}
	x.Since = map[string]time.Time{"campaign-photos-olist-orders-full": at}
	x.Running = map[string]bool{"campaign-photos-olist-orders-full": true}
	if p, _ := FindAction(SuggestActions(x), ActionPhotos); !p.Since.Equal(at) || p.State != StateRunning {
		t.Fatalf("running campaign %+v", p)
	}
}

func TestPickTopHoldsOneActionPerAudience(t *testing.T) {
	top := PickTop(SuggestActions(olistWithProductGaps()))
	if len(top) != TopActions {
		t.Fatalf("top %+v", top)
	}
	got := []string{top[0].By, top[1].By, top[2].By}
	if !slices.Contains(got, ByCustomers) || !slices.Contains(got, BySource) || !slices.Contains(got, ByCEAP) || top[0].ID != ActionContact {
		t.Fatalf("audiences %v", got)
	}
	only := PickTop([]Action{{ID: "a", By: ByCustomers, Kind: KindProgram}, {ID: "b", By: ByCustomers, Kind: KindProgram}})
	if len(only) != 2 || only[0].ID != "a" {
		t.Fatalf("only customers %+v", only)
	}
	if len(PickTop(nil)) != 0 {
		t.Fatal("no actions")
	}
}

func TestPickTopPrefersTheValuedDataOwnerAction(t *testing.T) {
	x := olistWithProductGaps()
	x.Predictions = map[string]Prediction{OutcomeLowScore: lowScorePrediction(52, 52)}
	top := PickTop(SuggestActions(x))
	if !slices.ContainsFunc(top, func(a Action) bool { return a.ID == ActionWatchLate }) {
		t.Fatalf("top %+v", top)
	}
}

func TestPickTopNeverRepeatsAnAction(t *testing.T) {
	bys := []string{ByCustomers, BySource, ByCEAP}
	kinds := []string{KindCampaign, KindProgram, KindDataRequest}
	rapid.Check(t, func(t *rapid.T) {
		n := rapid.IntRange(0, 8).Draw(t, "n")
		all := make([]Action, n)
		for i := range all {
			all[i] = Action{ID: string(rune('a' + i)), By: rapid.SampledFrom(bys).Draw(t, "by"), Kind: rapid.SampledFrom(kinds).Draw(t, "kind")}
		}
		top := PickTop(all)
		ids := map[string]bool{}
		for _, a := range top {
			ids[a.ID] = true
		}
		if len(top) != min(n, TopActions) || len(ids) != len(top) {
			t.Fatalf("top %+v of %+v", top, all)
		}
	})
}

func TestBlockedCampaignSaysATestRunStillWorks(t *testing.T) {
	reviews, _ := FindAction(SuggestActions(olistFacts()), ActionReviews)
	if reviews.State != StateBlocked || reviews.Blocked != "No email or phone column yet. A test run without sending still works." {
		t.Fatalf("reviews %+v", reviews)
	}
}

func TestHeadlineUsesTheProductsProfileWhileTheRollupBuilds(t *testing.T) {
	x := olistFacts()
	x.Rollup = &Rollup{Status: StateBuilding}
	h := buildHeadline(x, FamilyNumbers(x.Family))
	if len(h) != 4 || h[1].Label != "products" || h[1].Value != 32951 || h[1].Note != "review counts are being built" {
		t.Fatalf("headline %+v", h)
	}
	x.Rollup = olistRollup()
	if h := buildHeadline(x, FamilyNumbers(x.Family)); h[1].Note != "162 with no review" || h[2].Note != "99,441 customer ids; one person can have several" {
		t.Fatalf("headline %+v", h)
	}
}

func TestLabelColumnDropsTheTablePrefix(t *testing.T) {
	cases := map[[2]string]string{
		{RoleOrders, "order_delivered_customer_date"}: "delivered customer date",
		{RoleProducts, "product_name_len"}:            "name len",
		{RoleProducts, "product_"}:                    "product ",
		{RoleLines, "order_item_id"}:                  "order item id",
		{RoleProducts, "product_name_lenght"}:         "name length",        //nolint:misspell // dataset column spelling
		{RoleProducts, "product_description_lenght"}:  "description length", //nolint:misspell // dataset column spelling
	}
	for in, want := range cases {
		if got := labelColumn(in[0], in[1]); got != want {
			t.Fatalf("%v: %q want %q", in, got, want)
		}
	}
}

func TestRequestStateReadsEveryColumn(t *testing.T) {
	a := &Action{Columns: []string{"a", "b"}}
	cases := []struct {
		needs map[string]string
		want  string
	}{
		{nil, StateSuggested},
		{map[string]string{"measured:a": StateDone}, StateRunning},
		{map[string]string{"measured:a": StateDone, "measured:b": "delivered"}, StateDone},
		{map[string]string{"measured:b": "sent"}, StateRunning},
	}
	for _, c := range cases {
		if got := requestState(c.needs, a); got != c.want {
			t.Fatalf("%v: %s want %s", c.needs, got, c.want)
		}
	}
}

func TestPlanRollupCountsEmptyRecordsOfEachRequest(t *testing.T) {
	x := olistWithProductGaps()
	p, _ := PlanRollup(x.Family)
	if len(p.Empty) != 2 || p.Empty[0].Dataset != "olist_orders_full" || len(p.Empty[1].Columns) != 4 || p.Empty[1].Version != 2 {
		t.Fatalf("empty %+v", p.Empty)
	}
	ctx, now := context.Background(), time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC)
	ready, _ := json.Marshal(Rollup{Status: StateReady, Versions: p.Versions(), Rows: 3})
	blobs := &fakeBlobs{items: map[string][]byte{RollupKey(p.Dataset) + "/" + RollupSK: ready}}
	jobs := &fakeJobs{}
	if r, err := RefreshRollup(ctx, blobs, jobs, "j", p, now); err != nil || r.Status != StateBuilding || len(jobs.started) != 1 {
		t.Fatalf("a rollup without empty counts rebuilds once: %+v %v", r, err)
	}
	counted, _ := json.Marshal(Rollup{Status: StateReady, Versions: p.Versions(), Rows: 3, EmptyRecords: map[string]int64{}})
	blobs.items[RollupKey(p.Dataset)+"/"+RollupSK] = counted
	if r, _ := RefreshRollup(ctx, blobs, jobs, "j", p, now); r.Status != StateReady || len(jobs.started) != 1 {
		t.Fatalf("counted rollup %+v", r)
	}
}

func TestSummaryAndActionsShowTheSameTopActionsInOrder(t *testing.T) {
	for _, x := range []Facts{olistWithProductGaps(), olistFacts()} {
		all, h := SuggestActions(x), BuildHome(x)
		for i, a := range h.Actions {
			if all[i].ID != a.ID || all[i].Rank != i+1 {
				t.Fatalf("summary %d is %s, actions list has %s", i, a.ID, all[i].ID)
			}
		}
	}
}
