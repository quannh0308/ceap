package api

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/models/brain"
	"github.com/quannh0308/ceap/services/internal/platform/config"
	"github.com/quannh0308/ceap/services/internal/understand/cube"
	"github.com/quannh0308/ceap/services/internal/understand/home"
)

type fakeFetch struct {
	body []byte
	urls []string
}

func (f *fakeFetch) Do(req *http.Request) (*http.Response, error) {
	f.urls = append(f.urls, req.URL.String())
	return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewReader(f.body))}, nil
}

func TestATableSourceLoadsFromItsFixedURLAndAFileWithNoZonesIsKeptAsFailed(t *testing.T) {
	deps, blobs, _ := newLabelFixture(t)
	fetch := &fakeFetch{body: []byte("not a zip")}
	deps.SourceFetch = fetch
	code, body := serve(t, deps, http.MethodPost, "/datasets/paysim/enrichments/taxi_zone_neighbours", "")
	if code != http.StatusAccepted || body["status"] != cube.EnrichFailed || len(fetch.urls) != 1 || fetch.urls[0] != "https://d37ci6vzurychx.cloudfront.net/misc/taxi_zones.zip" {
		t.Fatalf("load %d %v %v", code, body, fetch.urls)
	}
	all, err := cube.ReadEnriched(context.Background(), blobs, "paysim")
	if err != nil || all[cube.SourceNeighbours].Status != cube.EnrichFailed || all[cube.SourceNeighbours].Source.License == "" {
		t.Fatalf("kept %+v %v", all, err)
	}
	if code, _ := serve(t, deps, http.MethodPost, "/datasets/paysim/enrichments/no_such_source", ""); code != http.StatusNotFound {
		t.Fatalf("an unknown source answered %d", code)
	}
}

func TestOnlyAPassedModelWithAnAUCReachesTheModelRung(t *testing.T) {
	deps, blobs, _ := newLabelFixture(t)
	deps.Now = func() time.Time { return fixedNow }
	s := NewServer(config.Config{Stage: "dev"}, deps)
	f, _, err := s.loadFamily(context.Background(), "paysim")
	if err != nil {
		t.Fatal(err)
	}
	card := func(state string, judge map[string]any) {
		body, _ := json.Marshal(brain.OutcomeCard{State: state, Mode: brain.ModeFirst, TestRows: 1000, Judge: judge,
			Drivers: []brain.Driver{{Feature: "amount", Label: "Amount", Weight: 0.5}}})
		blobs.items[brain.Key("paysim")+"/"+brain.FirstKey("label-paysim-isFraud", 1)] = body
	}
	card("refused", map[string]any{"auc": 0.6, "passed": false})
	if ms := mustModels(t, s, f); len(ms) != 0 {
		t.Fatalf("a refused model %+v", ms)
	}
	card("passed", map[string]any{"auc": 0.91, "rule_auc": 0.7, "passed": true})
	ms := mustModels(t, s, f)
	if len(ms) != 1 || ms[0].AUC != 0.91 || ms[0].RuleAUC != 0.7 || ms[0].TestRows != 1000 || ms[0].Drivers[0] != "amount" {
		t.Fatalf("models %+v", ms)
	}
}

func mustModels(t *testing.T, s *Server, f home.Family) []cube.Model {
	t.Helper()
	ms, err := s.familyModels(context.Background(), f)
	if err != nil {
		t.Fatal(err)
	}
	return ms
}

func TestALoadThatSucceedsAfterAFailureDropsTheOldReason(t *testing.T) {
	e := cube.Enriched{Status: cube.EnrichFailed, Reason: "no object under the prefix"}
	if !loaded(&e, dataset.Dataset{Status: dataset.StatusReady, Version: 2, RowCount: 466034}, fixedNow) || e.Reason != "" || e.Rows != 466034 || e.Version != 2 {
		t.Fatalf("%+v", e)
	}
}

func TestTheHolidayTableLoadsFromTheRulesOfTheLawWithNoFetch(t *testing.T) {
	deps, blobs, _ := newLabelFixture(t)
	fetch := &fakeFetch{}
	deps.SourceFetch = fetch
	code, body := serve(t, deps, http.MethodPost, "/datasets/paysim/enrichments/us_holidays", "")
	if code != http.StatusAccepted || body["status"] != cube.EnrichLoaded || len(fetch.urls) != 0 {
		t.Fatalf("load %d %v %v", code, body, fetch.urls)
	}
	all, err := cube.ReadEnriched(context.Background(), blobs, "paysim")
	if h := all[cube.SourceHolidays]; err != nil || len(h.Holidays) != 59 || h.Rows != 59 || h.SHA256 == "" || h.Source.License != "public domain" {
		t.Fatalf("kept %+v %v", h, err)
	}
}

func TestAnAlertCountSaysItsBudgetAndWhatItFeeds(t *testing.T) {
	if got := alertBudget(2_632_534, 525_461_703, ""); got != "2,632,534 alerts: the top 0.5% of 525,461,703 scored rows, the alert budget of the scoring run. No action reads them." {
		t.Fatalf("no action: %q", got)
	}
	if got := alertBudget(50, 10_000, "Review"); !strings.HasSuffix(got, `They feed "Review".`) {
		t.Fatalf("feeds: %q", got)
	}
}

func TestATripFamilyWithNoZoneLookupOfItsOwnReadsTheInstallsLoadedOne(t *testing.T) {
	ctx := context.Background()
	s, h, _, _ := newSweepFixture(t)
	taxi, _, err := s.loadFamily(ctx, "taxi_trips")
	if err != nil {
		t.Fatal(err)
	}
	if all, err := s.familyEnriched(ctx, taxi); err != nil || len(all) != 0 {
		t.Fatalf("no lookup in the install gave %+v %v", all, err)
	}
	h.deps.Datasets.(shopCatalog).sets[cube.SourceZones] = dataset.Dataset{ID: cube.SourceZones, Version: 3, Status: dataset.StatusReady, RowCount: 265}
	all, err := s.familyEnriched(ctx, taxi)
	if z := all[cube.SourceZones]; err != nil || !z.Ready() || z.Dataset != cube.SourceZones || z.Version != 3 || z.Source.Join["place"] != "location_id" {
		t.Fatalf("the shared lookup read %+v %v", all, err)
	}
	if _, kept := h.blobs.items["ENRICH#taxi_trips/SOURCE#taxi_zones"]; kept {
		t.Fatal("reading the shared lookup wrote a source to the family")
	}
	shop, _, err := s.loadFamily(ctx, "shop_orders")
	if err != nil {
		t.Fatal(err)
	}
	if all, err := s.familyEnriched(ctx, shop); err != nil || len(all) != 0 {
		t.Fatalf("data that is not trips read the zone lookup: %+v %v", all, err)
	}
}
