package home

import (
	"slices"
	"strings"
	"testing"

	"pgregory.net/rapid"

	"github.com/quannh0308/ceap/services/internal/understand/business"
	"github.com/quannh0308/ceap/services/internal/understand/check"
)

func olistRollup() *Rollup {
	return &Rollup{Status: StateReady, Table: "rollup_olist_orders_full_product", Rows: 32951,
		Filters:        map[string]int64{"no_review": 162, "few_photos": 16489, "low_score": 300, "incomplete": 612},
		NoReviewPeople: 135, NoReviewProducts: 141, FewPhotoPeople: 50000, Buyers: 93358}
}

func olistFacts() Facts {
	f := BuildFamily(olistGroup(), nil)
	for _, t := range f.Group.Tables {
		f.Tags = append(f.Tags, business.RuleRoles(t)...)
	}
	r := olistRollup()
	c := &Customers{People: 96096, Repeat: 2997, Segments: []Segment{{"champions", 900}, {"at_risk", 4000}, {"dormant", 0}}, SQL: "rfm"}
	findings := map[string][]check.Finding{"olist_order_reviews": {{CheckID: "unique_key", Kind: "unique_key", Failing: 814, Share: 0.008}, {Kind: "pattern", Failing: 5}}}
	return Facts{Family: f, Rollup: r, Customers: c, Issues: FindIssues(f, r, findings),
		Questions: []business.Fact{{Kind: "target", Finding: "162 product id values have no review.", Support: 135, SQL: "WITH target"}, {Finding: "Second."}, {Finding: "Third."}}}
}

func TestFindIssuesRanksBySeverityThenRowsAndNamesWhoFixes(t *testing.T) {
	x := olistFacts()
	byID := map[string]Issue{}
	for _, is := range x.Issues {
		byID[is.ID] = is
	}
	delivery := byID["empty:olist_orders_full:order_delivered_customer_date"]
	if delivery.Count != 2965 || delivery.FixBy != FixSource || delivery.Unit != "orders" || delivery.ActionID != "request-olist_orders_full" || delivery.Label != "No delivered customer date" {
		t.Fatalf("delivery %+v", delivery)
	}
	if delivery.Severity != SeverityHigh {
		t.Fatalf("a missing key date is high: %+v", delivery)
	}
	if photos := byID["rollup:few_photos"]; photos.Count != 16489 || photos.FixBy != FixSource || photos.Severity != SeverityMedium {
		t.Fatalf("photos %+v", photos)
	}
	if dup := byID["check:olist_order_reviews:unique_key"]; dup.FixBy != FixCEAP || dup.Count != 814 {
		t.Fatalf("dup %+v", dup)
	}
	if _, ok := byID["rollup:no_review"]; !ok {
		t.Fatal("no review issue")
	}
	for i := 1; i < len(x.Issues); i++ {
		a, b := x.Issues[i-1], x.Issues[i]
		if severityRank[b.Severity] < severityRank[a.Severity] || (a.Severity == b.Severity && b.Count > a.Count) {
			t.Fatalf("issues not ranked: %+v before %+v", a, b)
		}
	}
}

func TestRateSeverityReadsTheColumnRole(t *testing.T) {
	x := olistFacts()
	reviews, _ := x.Family.Member(RoleReviews)
	products, _ := x.Family.Member(RoleProducts)
	cases := []struct {
		m    Member
		col  string
		want string
	}{
		{reviews, "review_comment_title", SeverityLow},
		{products, "product_category_name", SeverityMedium},
		{products, "product_id", SeverityHigh},
		{reviews, "buyer_email", SeverityHigh},
	}
	for _, c := range cases {
		if got := rateSeverity(x.Family, c.m, c.col); got != c.want {
			t.Fatalf("%s: %s want %s", c.col, got, c.want)
		}
	}
}

func TestSuggestActionsRanksAndBlocksWithoutContact(t *testing.T) {
	x := olistFacts()
	all := SuggestActions(x)
	reviews, ok := FindAction(all, ActionReviews)
	if !ok || reviews.Count != 135 || reviews.Why != "135 people own 141 products with no review." || reviews.Evidence != "WITH target" {
		t.Fatalf("reviews %+v", reviews)
	}
	if reviews.State != StateBlocked || reviews.Blocked != NoContact || reviews.ProgramID != "campaign-reviews-olist-orders-full" || reviews.Holdout != 0.1 {
		t.Fatalf("reviews %+v", reviews)
	}
	if seg, ok := FindAction(all, "segment-at_risk"); !ok || seg.Kind != KindProgram || seg.Count != 4000 {
		t.Fatalf("segment %+v", seg)
	}
	if _, ok := FindAction(all, "segment-dormant"); ok {
		t.Fatal("an empty segment gets no action")
	}
	req, ok := FindAction(all, "request-olist_orders_full")
	if !ok || req.By != BySource || req.NeedID != "measured:order_delivered_customer_date" || req.Count != 2965 || req.Title != "Ask the source owner to fill 2 columns of olist_orders_full" {
		t.Fatalf("request %+v", req)
	}
	if req.Why != "At least 2,965 of 99,441 orders in olist_orders_full (3.0%) miss delivered customer date or delivered carrier date." || !strings.Contains(req.Evidence, "`order_delivered_carrier_date` 1,783 empty") {
		t.Fatalf("request %+v", req)
	}
	assertRanked(t, all)
}

func assertRanked(t *testing.T, all []Action) {
	t.Helper()
	if st, ok := FindAction(all, ActionStatus); !ok || st.Count != 99441 || st.Unit != "orders" {
		t.Fatalf("status %+v", st)
	}
	ranked := slices.DeleteFunc(slices.Clone(all), func(a Action) bool { return a.By == ByCEAP })
	for i := range all {
		if all[i].Rank != i+1 {
			t.Fatalf("rank %d %+v", i, all[i])
		}
	}
	for i := 1; i < len(ranked); i++ {
		a, b := ranked[i-1], ranked[i]
		if tierOf(b) < tierOf(a) || (tierOf(a) == tierOf(b) && b.Count > a.Count) {
			t.Fatalf("%s before %s", a.ID, b.ID)
		}
	}
	if _, ok := FindAction(all, "nope"); ok {
		t.Fatal("unknown action")
	}
}

func TestSuggestActionsReadState(t *testing.T) {
	x := olistFacts()
	x.Family.Members[0].Columns = append(x.Family.Members[0].Columns, col("email", "string", 10, 99441, 0))
	x.Running = map[string]bool{"campaign-photos-olist-orders-full": true}
	x.Needs = map[string]string{"measured:order_delivered_customer_date": "done", "measured:order_delivered_carrier_date": "done", "measured:product_category_name": "open"}
	x.StatusOn = true
	all := SuggestActions(x)
	want := map[string]string{ActionPhotos: StateRunning, ActionReviews: StateSuggested, ActionStatus: StateRunning,
		"request-olist_orders_full": StateDone, "request-olist_products": StateRunning}
	for id, state := range want {
		if a, _ := FindAction(all, id); a.State != state {
			t.Fatalf("%s state %s want %s", id, a.State, state)
		}
	}
}

func TestSuggestActionsWithoutRollupUsesTheTargetingFact(t *testing.T) {
	x := olistFacts()
	x.Rollup = nil
	reviews, ok := FindAction(SuggestActions(x), ActionReviews)
	if !ok || reviews.Count != 135 || !strings.HasPrefix(reviews.Why, "162 product") {
		t.Fatalf("reviews %+v", reviews)
	}
	retail := Facts{Family: BuildFamily(retailGroup(), nil), Rollup: &Rollup{Buyers: 10}}
	for _, a := range SuggestActions(retail) {
		if a.Kind == KindCampaign {
			t.Fatalf("retail has no orders table for campaigns: %+v", a)
		}
	}
}

func TestBuildHomeShowsOneScreen(t *testing.T) {
	h := BuildHome(olistFacts())
	if h.Sentence != "An online store: 443,707 rows in 5 tables, Sep 2016 to Oct 2018. Most are order lines (112,650)." {
		t.Fatalf("sentence %q", h.Sentence)
	}
	if len(h.Headline) != 4 || h.Headline[0].Value != 443707 || h.Headline[1].Note != "162 with no review" || h.Headline[2].Value != 96096 || h.Headline[3].Unit != "share" {
		t.Fatalf("headline %+v", h.Headline)
	}
	if len(h.Notes) != 1 || h.Notes[0] != "Only 3.1% of people bought more than once, so most sales come from first-time buyers." {
		t.Fatalf("notes %q", h.Notes)
	}
	if h.Headline[2].Note != "99,441 customer ids; one person can have several" {
		t.Fatalf("people note %q", h.Headline[2].Note)
	}
	if len(h.Issues) != MaxIssues || len(h.Actions) != TopActions || len(h.Contains) != 5 {
		t.Fatalf("home %+v", h)
	}
	if h.Contains[1].Label != "olist_order_items, order lines" || h.Contains[2].Label != "olist_products, products" {
		t.Fatalf("contains %+v", h.Contains)
	}
	if h.Completeness <= 0.9 || h.Completeness >= 1 {
		t.Fatalf("completeness %f", h.Completeness)
	}
	one := BuildHome(Facts{Family: BuildFamily(paysimGroup(), nil)})
	if one.Sentence != "1,000 rows." || len(one.Headline) != 2 || one.Completeness != 1 {
		t.Fatalf("paysim %+v", one)
	}
}

func TestNotesTurnARelationIntoAJudgement(t *testing.T) {
	x := olistFacts()
	x.Questions = append(x.Questions,
		business.Fact{Kind: "contradiction", Finding: "In 15,902 of 110,196 rows; the other way round it is 76,955 rows."},
		business.Fact{Kind: "relation", Columns: []string{"review_score", "order_purchase_timestamp", "order_delivered_customer_date"},
			Chart: []business.Bar{{Label: "1", Value: 21.3}, {Label: "3", Value: 14}, {Label: "5", Value: 10.7}}})
	notes := buildNotes(x)
	want := "Orders with review score 1 took 21.3 days from purchase timestamp to delivered customer date, against 10.7 days at review score 5: slower orders got a lower review score in this data."
	if len(notes) != 2 || notes[0] != want {
		t.Fatalf("notes %q", notes)
	}
	for _, n := range notes {
		if strings.Contains(n, "other way round") {
			t.Fatalf("a contradiction sentence leaked: %q", n)
		}
	}
	if len(buildNotes(Facts{Family: x.Family})) != 0 {
		t.Fatal("no facts, no notes")
	}
}

func TestCompletenessStaysAShare(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		g := olistGroup()
		for i := range g.Tables {
			for j := range g.Tables[i].Columns {
				g.Tables[i].Columns[j].NullCount = rapid.Int64Range(0, g.Tables[i].Rows).Draw(t, "nulls")
			}
		}
		f := BuildFamily(g, nil)
		for _, tb := range g.Tables {
			f.Tags = append(f.Tags, business.RuleRoles(tb)...)
		}
		if c := Completeness(f); c < 0 || c > 1 {
			t.Fatalf("completeness %f", c)
		}
	})
}

func TestProgramIDFitsTheProgramRule(t *testing.T) {
	if id := ProgramID("campaign-questions", "a_very_long_dataset_name_here_x"); len(id) > 40 || strings.HasSuffix(id, "-") || strings.Contains(id, "_") {
		t.Fatalf("id %s", id)
	}
}

func TestADataSentenceSaysWhatTheDataIsWithNoTableID(t *testing.T) {
	n := Numbers{Rows: 962681221, Tables: []TableNumbers{{Dataset: "nyc_yellow", Noun: "taxi ride", Rows: 962681221}}}
	if got := describeKind("", n, ", Jan 2011 to Dec 2016"); got != "Taxi rides from Jan 2011 to Dec 2016." {
		t.Errorf("one table %q", got)
	}
	n.Tables = append(n.Tables, TableNumbers{Dataset: "zones", Noun: "zone", Rows: 265})
	if got := describeKind("", n, ""); strings.Contains(got, "A dataset") || strings.Contains(got, "nyc_yellow") {
		t.Errorf("two tables %q", got)
	}
}
