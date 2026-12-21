package home

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
)

type fakeBlobs struct {
	items map[string][]byte
	err   error
}

func (f *fakeBlobs) PutBlob(_ context.Context, pk, sk string, body []byte, _ time.Time) error {
	if f.err != nil {
		return f.err
	}
	if f.items == nil {
		f.items = map[string][]byte{}
	}
	f.items[pk+"/"+sk] = body
	return nil
}

func (f *fakeBlobs) GetBlob(_ context.Context, pk, sk string) (body []byte, found bool, err error) {
	b, ok := f.items[pk+"/"+sk]
	return b, ok, f.err
}

type fakeJobs struct {
	started []Plan
	err     error
}

func (f *fakeJobs) StartJob(_ context.Context, _ string, p Plan) error {
	f.started = append(f.started, p)
	return f.err
}

func TestPlanRollupNamesEveryOlistTableAtItsVersion(t *testing.T) {
	p, ok := PlanRollup(BuildFamily(olistGroup(), nil))
	if !ok {
		t.Fatal("olist rolls up")
	}
	if p.Table != "rollup_olist_orders_full_product" || p.Lines.Item != "product_id" || p.Lines.Person != "" || p.Lines.Amount != "price" {
		t.Fatalf("lines %+v", p.Lines)
	}
	if p.Orders.Done != "delivered" || p.People.Person != "customer_unique_id" || p.Reviews.Score != "review_score" || p.Products.Photos != "product_photos_qty" {
		t.Fatalf("plan %+v %+v %+v %+v", p.Orders, p.People, p.Reviews, p.Products)
	}
	v := p.Versions()
	if v["olist_order_items"] != 2 || v["olist_products"] != 2 || v["olist_order_reviews"] != 1 || len(v) != 5 {
		t.Fatalf("versions %v", v)
	}
	if strings.Contains(strings.Join(p.Products.Columns, ","), "product_id") {
		t.Fatal("key is not a completeness column")
	}
}

func TestPlanRollupNeedsItems(t *testing.T) {
	if _, ok := PlanRollup(BuildFamily(paysimGroup(), nil)); ok {
		t.Fatal("paysim has no items")
	}
	p, ok := PlanRollup(BuildFamily(retailGroup(), nil))
	if !ok || p.Orders != nil || p.Lines.Person != "customer_id" || p.Lines.Quantity != "quantity" {
		t.Fatalf("retail plan %+v", p.Lines)
	}
}

func TestRefreshRollupStartsOnceForNewVersions(t *testing.T) {
	ctx, now := context.Background(), time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC)
	p, _ := PlanRollup(BuildFamily(olistGroup(), nil))
	blobs, jobs := &fakeBlobs{}, &fakeJobs{}
	r, err := RefreshRollup(ctx, blobs, jobs, "ceap-dev-rollup", p, now)
	if err != nil || r.Status != StateBuilding || len(jobs.started) != 1 {
		t.Fatalf("first refresh %+v %v %d", r, err, len(jobs.started))
	}
	if _, err := RefreshRollup(ctx, blobs, jobs, "j", p, now.Add(time.Minute)); err != nil || len(jobs.started) != 1 {
		t.Fatalf("a building rollup starts again: %v %d", err, len(jobs.started))
	}
	if _, err := RefreshRollup(ctx, blobs, jobs, "j", p, now.Add(RebuildAfter+time.Minute)); err != nil || len(jobs.started) != 2 {
		t.Fatalf("a stuck build is not restarted: %d", len(jobs.started))
	}
	ready, _ := json.Marshal(Rollup{Status: StateReady, Versions: p.Versions(), Rows: 3})
	blobs.items[RollupKey(p.Dataset)+"/"+RollupSK] = ready
	got, err := RefreshRollup(ctx, blobs, jobs, "j", p, now)
	if err != nil || got.Status != StateReady || got.Rows != 3 || len(jobs.started) != 2 {
		t.Fatalf("ready %+v %v", got, err)
	}
	stale := p
	stale.Lines = &PlanTable{Dataset: "olist_order_items", Version: 3}
	if got, _ := RefreshRollup(ctx, blobs, jobs, "j", stale, now); got.Status != StateBuilding || got.Rows != 3 || len(jobs.started) != 3 {
		t.Fatalf("stale %+v", got)
	}
}

func TestRefreshRollupErrors(t *testing.T) {
	ctx := context.Background()
	p, _ := PlanRollup(BuildFamily(olistGroup(), nil))
	if _, err := RefreshRollup(ctx, &fakeBlobs{err: errors.New("boom")}, nil, "j", p, time.Now()); err == nil {
		t.Fatal("read error")
	}
	if _, err := RefreshRollup(ctx, &fakeBlobs{}, &fakeJobs{err: errors.New("boom")}, "j", p, time.Now()); err == nil {
		t.Fatal("start error")
	}
	if r, err := RefreshRollup(ctx, &fakeBlobs{}, nil, "j", p, time.Now()); err != nil || r.Status != "" {
		t.Fatalf("no job runner %+v %v", r, err)
	}
	bad := &fakeBlobs{items: map[string][]byte{RollupKey(p.Dataset) + "/" + RollupSK: []byte("{")}}
	if _, _, err := ReadRollup(ctx, bad, p.Dataset); err == nil {
		t.Fatal("decode error")
	}
}

func TestARetailRollupBuiltWithoutItemNamesIsBuiltAgain(t *testing.T) {
	ctx, now := context.Background(), time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)
	p, _ := PlanRollup(BuildFamily(retailGroup(), nil))
	if p.Lines.Name != "description" {
		t.Fatalf("retail names its items by %q", p.Lines.Name)
	}
	blobs, jobs := &fakeBlobs{items: map[string][]byte{}}, &fakeJobs{}
	old, _ := json.Marshal(Rollup{Status: StateReady, Versions: p.Versions(), Rows: 3, EmptyRecords: map[string]int64{}})
	blobs.items[RollupKey(p.Dataset)+"/"+RollupSK] = old
	if got, _ := RefreshRollup(ctx, blobs, jobs, "j", p, now); got.Status != StateBuilding || len(jobs.started) != 1 {
		t.Fatalf("unnamed %+v", got)
	}
	named, _ := json.Marshal(Rollup{Status: StateReady, Versions: p.Versions(), Rows: 3, EmptyRecords: map[string]int64{}, Named: true})
	blobs.items[RollupKey(p.Dataset)+"/"+RollupSK] = named
	if got, _ := RefreshRollup(ctx, blobs, jobs, "j", p, now); got.Status != StateReady || len(jobs.started) != 1 {
		t.Fatalf("named %+v", got)
	}
}
