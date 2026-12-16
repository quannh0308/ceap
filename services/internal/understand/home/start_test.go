package home

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/quannh0308/ceap/services/internal/act/program"
	"github.com/quannh0308/ceap/services/internal/understand/business"
)

func checkBundle(t *testing.T, c Campaign) program.Spec {
	t.Helper()
	b, problems := program.ParseBundle([]byte(c.SpecYAML), []byte(c.GapsSQL))
	if len(problems) > 0 {
		t.Fatalf("problems %v in\n%s\n%s", problems, c.SpecYAML, c.GapsSQL)
	}
	if problems, _ := program.ValidateRules(b); len(problems) > 0 {
		t.Fatalf("rule problems %v in\n%s", problems, c.SpecYAML)
	}
	return b.Spec
}

func TestBuildCampaignForEachAsk(t *testing.T) {
	x := olistFacts()
	all := SuggestActions(x)
	for _, id := range []string{ActionReviews, ActionPhotos, ActionQuestions} {
		t.Run(id, func(t *testing.T) {
			a, _ := FindAction(all, id)
			c, err := BuildCampaign(x.Family, a, "", nil)
			if err != nil {
				t.Fatal(err)
			}
			spec := checkBundle(t, c)
			if spec.Program != a.ProgramID || spec.Holdout < MinHoldout || spec.Eligibility.CooldownDays != CooldownDay || !program.IsScheduled(spec) {
				t.Fatalf("spec %+v", spec)
			}
			if spec.Dataset != "olist_orders_full" || spec.Joins["lines"] != "olist_order_items" || spec.Joins["people"] != "olist_customers" {
				t.Fatalf("joins %v", spec.Joins)
			}
		})
	}
}

func TestBuildCampaignCadenceAndProducts(t *testing.T) {
	x := olistFacts()
	a, _ := FindAction(SuggestActions(x), ActionReviews)
	c, err := BuildCampaign(x.Family, a, "weekly", []string{"p1", "p2"})
	if err != nil {
		t.Fatal(err)
	}
	spec := checkBundle(t, c)
	if spec.Schedule != "weekly(MON) 09:00" || !strings.Contains(c.GapsSQL, `AND CAST(l."product_id" AS varchar) IN ('p1', 'p2')`) {
		t.Fatalf("schedule %s gaps %s", spec.Schedule, c.GapsSQL)
	}
	photos, _ := FindAction(SuggestActions(x), ActionPhotos)
	c, _ = BuildCampaign(x.Family, photos, "daily", []string{"p9"})
	if !strings.Contains(c.GapsSQL, "IN ('p9')\nGROUP BY") || !strings.Contains(c.SpecYAML, "products: olist_products") {
		t.Fatalf("photo gaps %s", c.GapsSQL)
	}
	checkBundle(t, c)
}

func TestBuildCampaignRefusesWhatItCannotStart(t *testing.T) {
	x := olistFacts()
	a, _ := FindAction(SuggestActions(x), ActionReviews)
	if _, err := BuildCampaign(x.Family, a, "hourly", nil); !errors.Is(err, ErrNotStartable) {
		t.Fatal(err)
	}
	if _, err := BuildCampaign(x.Family, a, "", []string{"x'; --"}); !errors.Is(err, ErrBadProduct) {
		t.Fatal(err)
	}
	st, _ := FindAction(SuggestActions(x), ActionStatus)
	if _, err := BuildCampaign(x.Family, st, "", nil); !errors.Is(err, ErrNotStartable) {
		t.Fatal(err)
	}
}

func TestStatusSettingRoundTrip(t *testing.T) {
	ctx, b := context.Background(), &fakeBlobs{}
	if s, err := ReadSetting(ctx, b, "olist"); err != nil || s.Enabled {
		t.Fatalf("empty %+v %v", s, err)
	}
	at := time.Date(2026, 12, 14, 0, 0, 0, 0, time.UTC)
	if err := WriteSetting(ctx, b, "olist", Setting{Enabled: true, By: "p", At: at}); err != nil {
		t.Fatal(err)
	}
	if s, err := ReadSetting(ctx, b, "olist"); err != nil || !s.Enabled || s.By != "p" || !s.At.Equal(at) {
		t.Fatalf("read %+v %v", s, err)
	}
	b.items[StatusKey("olist")+"/"+ResultSK] = []byte(`{"table":"status_olist","rows":3,"counts":[{"nextAction":"none","rows":3}]}`)
	r, ok, err := ReadStatusResult(ctx, b, "olist")
	if err != nil || !ok || r.Rows != 3 || r.Counts[0].NextAction != "none" {
		t.Fatalf("result %+v %v", r, err)
	}
	b.items[StatusKey("bad")+"/"+ResultSK] = []byte(`[`)
	if _, _, err := ReadStatusResult(ctx, b, "bad"); err == nil {
		t.Fatal("decode error")
	}
}

func TestPlanStatusFlagsEmptyColumnsAndJoinsTheShop(t *testing.T) {
	x := olistFacts()
	p := PlanStatus(x.Family, []string{"campaign-reviews-olist-orders-full"})
	if p.Table != "status_olist_orders_full" || p.Main.Key != "order_id" || p.Main.Masked || len(p.Programs) != 1 {
		t.Fatalf("plan %+v", p.Main)
	}
	names := []string{}
	for _, f := range p.Flags {
		names = append(names, f.Name)
	}
	if !strings.Contains(strings.Join(names, ","), "no_order_delivered_customer_date") {
		t.Fatalf("flags %v", names)
	}
	if p.Orders == nil || p.Orders.Time != "order_purchase_timestamp" || p.Reviews == nil || p.Lines == nil {
		t.Fatalf("shop %+v", p)
	}
	customers := BuildFamily(olistGroup(), nil)
	customers.ID = "olist_customers"
	cp := PlanStatus(customers, nil)
	if cp.Orders != nil || cp.Main.Dataset != "olist_customers" {
		t.Fatalf("customers plan %+v", cp)
	}
	pii := olistGroup()
	pii.Tables[0].Notes = &businessNotes
	if !PlanStatus(BuildFamily(pii, nil), nil).Main.Masked {
		t.Fatal("a personal key is masked")
	}
}

var businessNotes = business.Notes{PII: []string{"order_id"}}
