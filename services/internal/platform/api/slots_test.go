package api

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/quannh0308/ceap/apps"
	"github.com/quannh0308/ceap/services/internal/models/brain"
	"github.com/quannh0308/ceap/services/internal/platform/app"
	"github.com/quannh0308/ceap/services/internal/platform/config"
	"github.com/quannh0308/ceap/services/internal/platform/store"
)

type recordingSlots struct {
	recordingBrain
	slots []brain.LearnRun
}

func (r *recordingSlots) StartSlot(_ context.Context, run brain.LearnRun) error {
	r.slots = append(r.slots, run)
	return nil
}

func newSlotFixture(t *testing.T) (homeFixture, *recordingSlots, *fakeAppRegistry) {
	t.Helper()
	h := newHomeFixture()
	jobs := &recordingSlots{}
	h.deps.Home.Learn, h.deps.Home.BrainJob = jobs, "ceap-dev-brain"
	catalog, err := app.LoadCatalog(apps.Catalog)
	if err != nil {
		t.Fatal(err)
	}
	reg := &fakeAppRegistry{installs: map[string]store.Install{}}
	h.deps.Apps, h.deps.AppRegistry = catalog, reg
	spec, _ := json.Marshal(brain.Spec{Name: "label-shop_orders-late", Dataset: "shop_orders", Label: brain.SpecLabel{Table: "shop_orders", Version: 1}})
	st := brain.OutcomeState{Spec: spec, Champion: json.RawMessage(`{"run":"r1"}`)}
	if err := brain.WriteOutcome(context.Background(), h.blobs, "shop_orders", "label-shop_orders-late", st, time.Now()); err != nil {
		t.Fatal(err)
	}
	return h, jobs, reg
}

func TestStartSlotRunNeedsAnInstalledStageApp(t *testing.T) {
	h, jobs, reg := newSlotFixture(t)
	body := `{"outcome":"label-shop_orders-late","app":"features-sql","stage":"features","config":{"sql":"select 1"}}`
	if code, out := serve(t, h.deps, http.MethodPost, "/datasets/shop_orders/brain/slots", body); code != http.StatusNotFound || len(jobs.slots) != 0 {
		t.Fatalf("not installed: code %d out %v", code, out)
	}
	reg.installs["features-sql"] = store.Install{AppID: "features-sql", Runtime: app.RuntimeGlue}
	code, out := serve(t, h.deps, http.MethodPost, "/datasets/shop_orders/brain/slots", body)
	if code != http.StatusAccepted || out["state"] != "running" || len(jobs.slots) != 1 || jobs.slots[0].Slot.Config["sql"] != "select 1" {
		t.Fatalf("code %d out %v runs %v", code, out, jobs.slots)
	}
	noSQL := `{"outcome":"label-shop_orders-late","app":"features-sql","stage":"features"}`
	if code, out := serve(t, h.deps, http.MethodPost, "/datasets/shop_orders/brain/slots", noSQL); code != http.StatusBadRequest {
		t.Fatalf("missing config: code %d out %v", code, out)
	}
}

func TestBrainListsTheJudgedSlotsOfAnOutcome(t *testing.T) {
	h, _, _ := newSlotFixture(t)
	card := `{"app":"features-sql","stage":"features","state":"passed","champion":true,"prAuc":0.99,"startedAt":"2026-12-18T08:00:00Z"}`
	h.blobs.items[brain.Key("shop_orders")+"/"+brain.SlotKey("label-shop_orders-late", "features-sql")] = []byte(card)
	srv := NewServer(config.Config{}, h.deps)
	slots, err := srv.listSlots(context.Background(), mustFamily(t, srv, "shop_orders"), "label-shop_orders-late")
	if err != nil || len(slots) != 1 || !*slots[0].Champion || slots[0].Stage != "features" {
		t.Fatalf("slots %+v err %v", slots, err)
	}
}
