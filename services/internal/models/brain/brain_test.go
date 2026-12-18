package brain

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"pgregory.net/rapid"

	cpacks "github.com/quannh0308/ceap/packs"
	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/understand/business"
	"github.com/quannh0308/ceap/services/internal/understand/home"
	"github.com/quannh0308/ceap/services/internal/understand/packs"
)

func ptr[T any](v T) *T { return &v }

func col(name, typ string) dataset.ColumnProfile {
	return dataset.ColumnProfile{Name: name, Type: typ, DistinctCount: 100}
}

func num(name string) dataset.ColumnProfile {
	c := col(name, "double")
	c.Mean = ptr(1.0)
	return c
}

func olistFamily() home.Family {
	tables := []business.Table{
		{Dataset: "olist_orders_full", Version: 1, Columns: []dataset.ColumnProfile{col("order_id", "string"), col("customer_id", "string"),
			col("order_purchase_timestamp", "timestamp"), col("order_delivered_customer_date", "timestamp"), col("order_estimated_delivery_date", "timestamp")}},
		{Dataset: "olist_order_reviews", Version: 2, Columns: []dataset.ColumnProfile{col("order_id", "string"), num("review_score"),
			col("review_comment_title", "string"), col("review_comment_message", "string"), col("review_creation_date", "timestamp")}},
		{Dataset: "olist_customers", Version: 1, Columns: []dataset.ColumnProfile{col("customer_id", "string"), col("customer_unique_id", "string"), col("customer_state", "string")}},
		{Dataset: "olist_order_items", Version: 1, Columns: []dataset.ColumnProfile{col("order_id", "string"), col("product_id", "string"), num("price"), num("freight_value")}},
		{Dataset: "olist_products", Version: 1, Columns: []dataset.ColumnProfile{col("product_id", "string"), col("product_category_name", "string"), num("product_description_size")}},
	}
	f := home.Family{ID: "olist_orders_full", Shop: home.Shop{Orders: "olist_orders_full", Reviews: "olist_order_reviews", People: "olist_customers",
		Lines: "olist_order_items", Products: "olist_products", OrderKey: "order_id", Buyer: "customer_id", OrderedAt: "order_purchase_timestamp",
		DeliveredAt: "order_delivered_customer_date", Item: "product_id", Amount: "price", PeopleKey: "customer_id", Person: "customer_unique_id",
		Region: "customer_state", Category: "product_category_name", Score: "review_score"}}
	for _, t := range tables {
		f.Members = append(f.Members, home.Member{Table: t})
	}
	return f
}

func TestPlanOutcomesOnOlist(t *testing.T) {
	p := PlanOutcomes(olistFamily())
	if got := p.Supported(); len(got) != 3 {
		t.Fatalf("supported = %v, outcomes %+v", got, p.Outcomes)
	}
	if p.Orders.Estimated != "order_estimated_delivery_date" || p.Reviews.Text != "review_comment_message" || p.Reviews.Created != "review_creation_date" {
		t.Fatalf("orders %+v reviews %+v", p.Orders, p.Reviews)
	}
	if p.Lines.Freight != "freight_value" || p.Products.Description != "product_description_size" || p.People.Person != "customer_unique_id" {
		t.Fatalf("lines %+v products %+v people %+v", p.Lines, p.Products, p.People)
	}
	if v := p.Versions(); v["olist_order_reviews"] != 2 || len(v) != 5 {
		t.Fatalf("versions = %v", v)
	}
}

func TestPickTextPrefersTheBodyOverTheTitle(t *testing.T) {
	tests := []struct {
		cols []string
		want string
	}{
		{[]string{"review_comment_title", "review_comment_message"}, "review_comment_message"},
		{[]string{"comment_title", "comment"}, "comment"},
		{[]string{"title"}, ""},
	}
	for _, tc := range tests {
		var tbl business.Table
		for _, c := range tc.cols {
			tbl.Columns = append(tbl.Columns, col(c, "string"))
		}
		if got := pickText(tbl); got != tc.want {
			t.Fatalf("%v: got %q, want %q", tc.cols, got, tc.want)
		}
	}
}

func TestPlanOutcomesNamesMissingRoles(t *testing.T) {
	tests := []struct {
		name  string
		edit  func(f *home.Family)
		want  map[string]string
		count int
	}{
		{"no orders", func(f *home.Family) { f.Shop.Orders = "" }, map[string]string{LowScore: "an orders table with an order time", Repurchase: "an orders table with an order time"}, 0},
		{"no reviews", func(f *home.Family) { f.Shop.Reviews = "" }, map[string]string{LowScore: "a reviews table with a review score", ReviewText: "a reviews table with a review text"}, 1},
		{"no buyer", func(f *home.Family) { f.Shop.Buyer = "" }, map[string]string{Repurchase: "a buyer on each order"}, 2},
		{"no review date", func(f *home.Family) { f.Members[1].Columns = f.Members[1].Columns[:4] }, map[string]string{LowScore: "a review date"}, 1},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			f := olistFamily()
			tc.edit(&f)
			p := PlanOutcomes(f)
			for _, o := range p.Outcomes {
				if want, ok := tc.want[o.Name]; ok && o.Missing != want {
					t.Fatalf("%s missing = %q, want %q", o.Name, o.Missing, want)
				}
			}
			if len(p.Supported()) != tc.count {
				t.Fatalf("supported = %v", p.Supported())
			}
		})
	}
}

type fakeBlobs struct {
	items map[string][]byte
	err   error
}

func (f *fakeBlobs) PutBlob(_ context.Context, pk, sk string, body []byte, _ time.Time) error {
	if f.items == nil {
		f.items = map[string][]byte{}
	}
	f.items[pk+"/"+sk] = body
	return f.err
}

func (f *fakeBlobs) GetBlob(_ context.Context, pk, sk string) (body []byte, found bool, err error) {
	body, found = f.items[pk+"/"+sk]
	return body, found, nil
}

type fakeJobs struct {
	plans  []LearnRun
	scores []LearnRun
	err    error
}

func (f *fakeJobs) StartLearn(_ context.Context, r LearnRun) error {
	f.plans = append(f.plans, r)
	return f.err
}

func (f *fakeJobs) StartScore(_ context.Context, r LearnRun) error {
	f.scores = append(f.scores, r)
	return f.err
}

func TestStartAndRefreshLearning(t *testing.T) {
	ctx, now := context.Background(), time.Date(2026, 12, 15, 9, 0, 0, 0, time.UTC)
	b, jobs := &fakeBlobs{}, &fakeJobs{}
	p := PlanOutcomes(olistFamily())
	s, err := StartLearning(ctx, b, jobs, p, 100000, now)
	if err != nil || s.Status != StateLearning || s.Estimate != EstimateCost(100000) || len(jobs.plans) != 1 {
		t.Fatalf("state %+v err %v", s, err)
	}
	if _, err := StartLearning(ctx, b, jobs, p, 1, now); err != nil {
		t.Fatal(err)
	}
	ids, err := ReadIndex(ctx, b)
	if err != nil || len(ids) != 1 || ids[0] != p.Dataset {
		t.Fatalf("index %v err %v", ids, err)
	}
	if _, err := RefreshLearning(ctx, b, jobs, p, 1, now.Add(time.Minute)); err != nil || len(jobs.plans) != 2 {
		t.Fatalf("a recent run must not start again: %d %v", len(jobs.plans), err)
	}
	if _, err := RefreshLearning(ctx, b, jobs, p, 1, now.Add(2*time.Hour)); err != nil || len(jobs.plans) != 3 {
		t.Fatalf("a stale learning run starts again: %d %v", len(jobs.plans), err)
	}
	done := State{Status: StateReady, Versions: p.Versions()}
	if err := writeState(ctx, b, p.Dataset, done, now); err != nil {
		t.Fatal(err)
	}
	if _, err := RefreshLearning(ctx, b, jobs, p, 1, now); err != nil || len(jobs.plans) != 3 {
		t.Fatalf("same versions must not relearn: %d", len(jobs.plans))
	}
	p.Reviews.Version = 3
	if _, err := RefreshLearning(ctx, b, jobs, p, 1, now); err != nil || len(jobs.plans) != 4 {
		t.Fatalf("a new version relearns: %d", len(jobs.plans))
	}
}

func TestStartLearningErrors(t *testing.T) {
	ctx, now := context.Background(), time.Now()
	p := PlanOutcomes(olistFamily())
	big := &fakeJobs{}
	if _, err := StartLearning(ctx, &fakeBlobs{}, big, p, 24_937_300, now); err != nil || big.plans[0].Steps[KindShop].Workers <= 2 {
		t.Fatalf("a large family is sized from its rows, not refused by a fixed cap: %+v %v", big.plans, err)
	}
	if _, err := StartLearning(ctx, &fakeBlobs{}, &fakeJobs{err: errors.New("boom")}, p, 1, now); err == nil {
		t.Fatal("job error must surface")
	}
	b := &fakeBlobs{items: map[string][]byte{Key(p.Dataset) + "/" + LatestSK: []byte("{")}}
	if _, _, err := ReadState(ctx, b, p.Dataset); err == nil {
		t.Fatal("bad state must fail")
	}
	if _, err := StartLearning(ctx, b, &fakeJobs{}, p, 1, now); err == nil {
		t.Fatal("bad state must fail start")
	}
	if _, err := RefreshLearning(ctx, b, &fakeJobs{}, p, 1, now); err == nil {
		t.Fatal("bad state must fail refresh")
	}
	idx := &fakeBlobs{items: map[string][]byte{IndexPK + "/" + IndexSK: []byte("[")}}
	if _, err := ReadIndex(ctx, idx); err == nil {
		t.Fatal("bad index must fail")
	}
	if _, err := StartLearning(ctx, &fakeBlobs{err: errors.New("put")}, &fakeJobs{}, p, 1, now); err == nil {
		t.Fatal("put error must surface")
	}
	empty := Plan{Dataset: "x"}
	if s, err := RefreshLearning(ctx, &fakeBlobs{}, &fakeJobs{}, empty, 1, now); err != nil || s.Status != "" {
		t.Fatalf("no outcomes, no run: %+v %v", s, err)
	}
}

func TestShopRunsAreSizedFromRows(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		rows := rapid.Int64Range(0, 2_000_000_000).Draw(t, "rows")
		s := SizeShop(rows)[KindShop]
		if s.Workers < 2 || s.Workers > 10 || s.Minutes < 30 || EstimateCost(rows) < 0 {
			t.Fatalf("step %+v for %d rows", s, rows)
		}
	})
}

func TestPredictionsKeepScoredChampionsOnly(t *testing.T) {
	scores := &Scores{Table: "score_o_low_score_risk", TopCut: 0.3, Open: 10, Watch: 2, WatchChance: 0.6, ProductTable: "risk_o_product"}
	s := State{Models: []Model{
		{Name: LowScore, State: "champion", Version: 3, Scores: scores, Drivers: []Driver{{Feature: "days_late", Label: "Days late", Weight: 0.4, Direction: "up"}}},
		{Name: ReviewText, State: "rejected", Scores: scores},
		{Name: Repurchase, State: "champion"},
	}}
	got := Predictions(s)
	p, ok := got[LowScore]
	if len(got) != 1 || !ok || p.Model != "low-score-risk@3" || p.Watch != 2 || p.ProductTable != "risk_o_product" || p.Drivers[0].Direction != "up" {
		t.Fatalf("predictions %+v", got)
	}
}

func TestRecordOutcomeStoresBothArmsPerRun(t *testing.T) {
	b := &fakeBlobs{}
	o := CampaignOutcome{Action: "campaign-reviews", Program: "campaign-reviews-shop", Run: "v1-2026-12-15", Treated: 90, Holdout: 10, TreatedAnswers: 9, HoldoutAnswers: 0}
	if err := RecordOutcome(context.Background(), b, o, time.Date(2026, 12, 15, 0, 0, 0, 0, time.UTC)); err != nil {
		t.Fatal(err)
	}
	var got CampaignOutcome
	if err := json.Unmarshal(b.items["OUTCOME#campaign-reviews#v1-2026-12-15/"+OutcomeSK], &got); err != nil || got.Holdout != 10 || got.TreatedAnswers != 9 || got.RecordedAt != "2026-12-15T00:00:00Z" {
		t.Fatalf("outcome %+v %v", got, err)
	}
	if FindCampaign("campaign-photos-shop") != "campaign-photos" || FindCampaign("review-request") != "" {
		t.Fatal("find campaign")
	}
}

func TestPredictionsUseTheRuleWhenItDecides(t *testing.T) {
	scores := &Scores{Table: "score_o_review_writer", UnreviewedPeople: 40, PersonChance: 0.3}
	s := State{Models: []Model{{Name: ReviewText, State: "rejected", Decider: DeciderRule, Version: 5, Scores: scores,
		Drivers: []Driver{{Feature: "price", Weight: 1}}}}}
	p, ok := Predictions(s)[ReviewText]
	if !ok || p.Decider != DeciderRule || p.Model != "rule: The buyer's earlier written reviews" || len(p.Drivers) != 0 || p.People != 40 || p.PersonChance != 0.3 {
		t.Fatalf("prediction %+v", p)
	}
	if DeciderOf(&Model{State: "champion"}) != "" || DeciderOf(&Model{State: "champion", Scores: scores}) != DeciderModel {
		t.Fatal("decider")
	}
}

func TestAnInvoiceAndADateMakeAnOrdersTable(t *testing.T) {
	when := col("invoice_date", "timestamp")
	when.Min, when.Max = ptr("2010-12-01 08:26:00"), ptr("2011-01-06 16:00:00")
	tb := business.Table{Dataset: "online_retail", Version: 1, Rows: 3000, Key: []string{"stock_code"}, Time: "invoice_date",
		Columns: []dataset.ColumnProfile{col("invoice", "bigint"), col("stock_code", "bigint"), when, col("customer_id", "double")}}
	p := PlanOutcomes(home.BuildFamily(business.Group{Main: "online_retail", Tables: []business.Table{tb}}, nil))
	if p.Orders == nil || p.Orders.Key != "invoice" || p.Orders.Person != "customer_id" || p.Orders.Ordered != "invoice_date" {
		t.Fatalf("orders %+v", p.Orders)
	}
	if got := p.Outcomes[2]; got.Name != Repurchase || got.Missing != "180 days of data; the data covers 37 days" {
		t.Fatalf("repeat %+v", got)
	}
	if len(p.Supported()) != 0 {
		t.Fatalf("supported %v", p.Supported())
	}
}

func TestAStoredModelWithTheOldKeyReadsGainAtTop(t *testing.T) {
	var old, current Model
	if err := json.Unmarshal([]byte(`{"name": "m", "liftAtTop": 0.2}`), &old); err != nil || old.GainAtTop == nil || *old.GainAtTop != 0.2 || old.Name != "m" {
		t.Fatalf("old %+v err %v", old, err)
	}
	if err := json.Unmarshal([]byte(`{"gainAtTop": 0.3, "liftAtTop": 0.2}`), &current); err != nil || *current.GainAtTop != 0.3 {
		t.Fatalf("current %+v err %v", current, err)
	}
	out, _ := json.Marshal(old)
	if !strings.Contains(string(out), `"gainAtTop":0.2`) || strings.Contains(string(out), "liftAtTop") {
		t.Fatalf("written %s", out)
	}
}

func TestACardFamilyListsItsLabelAndNoShopOutcome(t *testing.T) {
	all, err := packs.Load(cpacks.Files)
	if err != nil {
		t.Fatal(err)
	}
	active, err := packs.Resolve(all, []string{"general@1.0.0", "bank@1.1.0"})
	if err != nil {
		t.Fatal(err)
	}
	hist := business.Table{Dataset: "card_history", Version: 1, Rows: 24_937_300, Time: "timestamp",
		Columns: []dataset.ColumnProfile{col("card", "bigint"), num("amount"), col("merchant_id", "bigint"), col("timestamp", "timestamp")}}
	g := business.Group{Main: "card_history", Tables: []business.Table{hist}, Packs: active}
	f := home.BuildFamily(g, nil)
	f.Labels = []business.Label{{Dataset: "card_history", Column: "is_fraud", Positive: "1", Positives: 105_740, Rows: 24_937_300}}
	p := PlanOutcomes(f)
	names := map[string]Outcome{}
	for _, o := range p.Outcomes {
		names[o.Name] = o
	}
	label := names["label-card_history-is_fraud"]
	if label.Pack == nil || label.Pack.Via != ViaLabel || label.Label != "Learn which card payments are fraud" ||
		!strings.HasPrefix(label.Pack.Reason, "is_fraud marks 105,740 of 24,937,300 card payments (0.42%)") {
		t.Fatalf("label outcome = %+v", label)
	}
	for _, name := range []string{LowScore, ReviewText, Repurchase, "loan-default", "cross-sell"} {
		if _, ok := names[name]; ok {
			t.Errorf("%s is listed on a card family", name)
		}
	}
	if len(p.Supported()) != 0 {
		t.Errorf("nothing learns before a person accepts: %v", p.Supported())
	}
}
