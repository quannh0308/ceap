package api

import (
	"context"
	"slices"
	"testing"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/platform/config"
	"github.com/quannh0308/ceap/services/internal/understand/business"
)

// A table that came after the family's main was mined, here the products, joins the family through its own mining.
// The main is mined again once, so the products become a member, and not again while the same table is missing.
func TestALaterMemberMinesTheFamilyMainAgainOnce(t *testing.T) {
	ctx := context.Background()
	h := newHomeFixture()
	cat := newShopCatalog()
	var sets []dataset.Dataset
	for _, id := range []string{"shop_customers", "shop_items", "shop_orders", "shop_products", "shop_reviews"} {
		sets = append(sets, cat.sets[id])
	}
	qs := h.deps.Questions.(*memQuestions)
	orders := qs.items["shop_orders"]
	orders.Result.Reads = slices.DeleteFunc(orders.Result.Reads, func(r business.Read) bool { return r.Dataset == "shop_products" })
	qs.items["shop_orders"] = orders
	qs.items["shop_products"] = business.Stored{Dataset: "shop_products", Result: business.Result{Reads: []business.Read{{Dataset: "shop_products", Version: 1}, {Dataset: "shop_items", Version: 1}}}}
	miner := &recordingMiner{}
	h.deps.Catalog, h.deps.Miner = &fakeCatalog{datasets: sets}, miner
	s := NewServer(config.Config{}, h.deps)
	if missing, err := s.missingMembers(ctx, "shop_orders"); err != nil || !slices.Equal(missing, []string{"shop_products"}) {
		t.Fatalf("missing %v %v", missing, err)
	}
	s.reassembleAfter(ctx, "shop_products")
	if again, err := s.reassemble(ctx, "shop_orders"); err != nil || again {
		t.Fatalf("the same missing member mined the main twice: %v %v", again, err)
	}
	if !slices.Equal(miner.ids, []string{"shop_orders"}) {
		t.Fatalf("mined %v", miner.ids)
	}
}

// A table mined before CEAP linked through a two-column key's own column, such as olist_customers, is mined again
// once; its new result carries the format, so the sweep leaves it alone after.
func TestAResultLinkedTheOlderWayIsMinedAgainOnce(t *testing.T) {
	ctx := context.Background()
	h := newHomeFixture()
	miner := &recordingMiner{}
	h.deps.Miner = miner
	qs := h.deps.Questions.(*memQuestions)
	st := qs.items["shop_orders"]
	st.Result.LinkFormat = 0
	qs.items["shop_orders"] = st
	s := NewServer(config.Config{}, h.deps)
	if again, err := s.reassemble(ctx, "shop_orders"); err != nil || !again || !slices.Equal(miner.ids, []string{"shop_orders"}) {
		t.Fatalf("again %v %v mined %v", again, err, miner.ids)
	}
	st.Result.LinkFormat = business.LinkFormat
	qs.items["shop_orders"] = st
	if again, err := s.reassemble(ctx, "shop_orders"); err != nil || again {
		t.Fatalf("a current result was mined again: %v %v", again, err)
	}
}
