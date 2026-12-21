package api

import (
	"slices"
	"testing"
	"time"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/understand/business"

	"github.com/quannh0308/ceap/services/internal/understand/cube"
	"github.com/quannh0308/ceap/services/internal/understand/home"
	"github.com/quannh0308/ceap/services/internal/understand/need"
)

func TestANeedThatCannotExistInThisKindOfDataIsLeftOut(t *testing.T) {
	needs := []need.Need{
		{ID: "proposed:cancellationreasoncode", Source: need.SourceProposed, What: "reason code on cancellations", Suggested: &need.Suggestion{Column: "cancellation_reason_code"}},
		{ID: "proposed:productcategory", Source: need.SourceProposed, What: "product category", Suggested: &need.Suggestion{Column: "product_category"}},
		{ID: "template:delivered-at", Source: need.SourceTemplate, What: "No delivery date", Suggested: &need.Suggestion{Column: "delivered_at"}},
		{ID: "proposed:servicelevel", Source: need.SourceProposed, What: "service level", Suggested: &need.Suggestion{Column: "service_level"}},
	}
	ids := func(ns []need.Need) []string {
		var out []string
		for _, n := range ns {
			out = append(out, n.ID)
		}
		return out
	}
	if got := ids(dropUnfitNeeds(slices.Clone(needs), cube.ShapeTrip)); !slices.Equal(got, []string{"proposed:servicelevel"}) {
		t.Fatalf("taxi rides keep %v", got)
	}
	if got := ids(dropUnfitNeeds(slices.Clone(needs), cube.ShapeSnapshot)); !slices.Equal(got, []string{"proposed:cancellationreasoncode", "proposed:servicelevel"}) {
		t.Fatalf("subscribers keep %v", got)
	}
	if got := dropUnfitNeeds(slices.Clone(needs), cube.ShapeTransaction); len(got) != len(needs) {
		t.Fatalf("shop data keeps every need, got %v", ids(got))
	}
}

func TestTheBriefReadsTheGoalActionsThatCanStartInThePagesOrder(t *testing.T) {
	all := []home.Action{
		{ID: "watch-late-orders", Kind: home.KindCheck, Title: "Watch open orders at risk of a bad review", Rank: 1, State: home.StateSuggested, Count: 52},
		{ID: "status-columns", Kind: home.KindStatus, Title: "Write status columns", Rank: 2, State: home.StateRunning},
		{ID: "campaign-reviews", Kind: home.KindCampaign, Title: "Review campaign for products with none", Rank: 3, State: home.StateRunning, Count: 135},
		{ID: "fraud", Kind: home.KindProgram, Title: "Hold risky payments", Rank: 4, State: home.StateBlocked},
	}
	got := goalActions(all, "risk_lead", 2)
	if len(got) != 2 || got[0].ID != "watch-late-orders" || got[0].Rank != 3 || got[0].Who != "you, the risk lead" ||
		got[1].Title != "Review campaign for products with none. Running now" || got[1].Rank != 5 {
		t.Fatalf("goal actions %+v", got)
	}
}

func TestOrderLinesCountOnTheirOrdersPurchaseDateAndItsEnd(t *testing.T) {
	day := func(s string) *string { return &s }
	lines := business.Table{Dataset: "shop_lines", Version: 1, Columns: []dataset.ColumnProfile{{Name: "order_id"}, {Name: "shipping_limit_date", Max: day("2020-04-09 00:00:00")}}}
	orders := business.Table{Dataset: "shop_orders", Version: 3, Columns: []dataset.ColumnProfile{{Name: "order_id"}, {Name: "order_purchase_timestamp", Max: day("2018-10-17 17:30:18")}}}
	f := home.Family{Members: []home.Member{{Table: lines}, {Table: orders}}, Nouns: map[string]string{"shop_lines": "order line"},
		Shop: home.Shop{Orders: "shop_orders", Lines: "shop_lines", OrderKey: "order_id", OrderedAt: "order_purchase_timestamp"}}
	p := cube.Plan{Dataset: "shop_lines", Version: 1, Shape: cube.ShapeTransaction, Time: "shipping_limit_date"}
	linkTime(f, &p)
	if p.TimeFrom == nil || *p.TimeFrom != (cube.TimeLink{Dataset: "shop_orders", Version: 3, Key: "order_id", Column: "order_purchase_timestamp"}) || p.Noun != "order line" {
		t.Fatalf("plan %+v", p)
	}
	if feed := feedOf(f, p, time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC)); feed.End.Format(time.DateOnly) != "2018-10-17" {
		t.Fatalf("the data ends with its orders: %+v", feed)
	}
}

// Telco, walk 7: subscribers signed up until 1 Jan 2025 and their complaints run to 31 Dec 2025, the end the brief names.
func TestDataThatStoppedEndsOnTheFamilysLastDay(t *testing.T) {
	day := func(s string) *string { return &s }
	subs := business.Table{Dataset: "subs", Version: 1, Time: "signup_date", Columns: []dataset.ColumnProfile{{Name: "signup_date", Min: day("2022-07-01"), Max: day("2025-01-01")}}}
	complaints := business.Table{Dataset: "complaints", Version: 1, Time: "opened_at", Columns: []dataset.ColumnProfile{{Name: "opened_at", Min: day("2022-08-01"), Max: day("2025-12-31 10:00:00")}}}
	f := home.Family{Members: []home.Member{{Table: subs}, {Table: complaints}}}
	feed := feedOf(f, cube.Plan{Dataset: "subs", Time: "signup_date"}, time.Date(2026, 12, 21, 0, 0, 0, 0, time.UTC))
	if feed.Live || feed.Stopped() != "The data stopped on 31 Dec 2025, so its plans are worked examples." {
		t.Fatalf("%+v %q", feed, feed.Stopped())
	}
}
