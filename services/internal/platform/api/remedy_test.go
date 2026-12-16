package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/quannh0308/ceap/services/internal/models/health"
	"github.com/quannh0308/ceap/services/internal/models/remedy"
	"github.com/quannh0308/ceap/services/internal/platform/config"
	"github.com/quannh0308/ceap/services/internal/understand/brain"
)

type memRemedy struct {
	gaps      map[string]*remedy.Gaps
	modes     map[string]string
	events    map[string][]remedy.Event
	proposals map[string]*remedy.Proposal
	champion  map[string]int
	prev      map[string]int
	overrides map[string]*remedy.Override
	spent     map[string][6]float64
}

func newMemRemedy() *memRemedy {
	return &memRemedy{gaps: map[string]*remedy.Gaps{}, modes: map[string]string{}, events: map[string][]remedy.Event{}, proposals: map[string]*remedy.Proposal{},
		champion: map[string]int{}, prev: map[string]int{}, overrides: map[string]*remedy.Override{}, spent: map[string][6]float64{}}
}

func (m *memRemedy) ReadGaps(_ context.Context, ref string) (*remedy.Gaps, error) {
	return m.gaps[ref], nil
}
func (m *memRemedy) ReadMode(_ context.Context, ref string) (string, error) {
	if v, ok := m.modes[ref]; ok {
		return v, nil
	}
	return remedy.Propose, nil
}
func (m *memRemedy) PutMode(_ context.Context, ref, mode string) error {
	m.modes[ref] = mode
	return nil
}
func (m *memRemedy) ListEvents(_ context.Context, ref string) ([]remedy.Event, error) {
	return m.events[ref], nil
}
func (m *memRemedy) AddEvent(_ context.Context, ref string, e remedy.Event) error {
	if e.At == "" {
		e.At = "2026-12-16T08:00:00Z"
	}
	m.events[ref] = append(m.events[ref], e)
	return nil
}
func (m *memRemedy) ReadProposal(_ context.Context, ref string, _ int) (*remedy.Proposal, error) {
	return m.proposals[ref], nil
}
func (m *memRemedy) PutProposal(_ context.Context, ref string, _ int, p remedy.Proposal) error {
	m.proposals[ref] = &p
	return nil
}
func (m *memRemedy) ReadPointer(_ context.Context, ref string) (champion, previous int, err error) {
	return m.champion[ref], m.prev[ref], nil
}
func (m *memRemedy) MovePointer(_ context.Context, ref string, to, from int, _ string) error {
	m.champion[ref], m.prev[ref] = to, from
	return nil
}
func (m *memRemedy) ReadOverride(_ context.Context, ref string) (*remedy.Override, error) {
	return m.overrides[ref], nil
}
func (m *memRemedy) PutOverride(_ context.Context, ref string, o remedy.Override) error {
	m.overrides[ref] = &o
	return nil
}
func (m *memRemedy) MonthSpent(_ context.Context, ref, _ string) ([6]float64, error) {
	return m.spent[ref], nil
}
func (m *memRemedy) AddSpent(_ context.Context, ref, _ string, rung int, usd float64) error {
	s := m.spent[ref]
	s[rung] += usd
	m.spent[ref] = s
	return nil
}

const lowRef = "low-score-risk@shop_orders"

func remedyFixture(t *testing.T) (homeFixture, *memHealth, *memRemedy) {
	t.Helper()
	h, _ := newPipelineFixture(t)
	mem, rem := newMemHealth(), newMemRemedy()
	h.deps.Health = HealthDeps{Store: mem, Remedy: rem}
	return h, mem, rem
}

func TestRemedyAcceptsTheRetrainProposalAndRollsBack(t *testing.T) {
	h, mem, rem := remedyFixture(t)
	mem.records[lowRef] = []health.Record{{Ref: lowRef, DataVersion: 104, State: "watch", Reason: "flagged once"}}
	rem.champion[lowRef] = 21
	rem.proposals[lowRef] = &remedy.Proposal{State: "waiting", Version: 25, Current: 21, AUC: 0.81, CurrentAUC: 0.77, GapLow: 0.01, GapHigh: 0.06, Bar: true}
	rem.events[lowRef] = []remedy.Event{{At: "2026-12-14T03:10:00Z", Rung: 3, Action: "proposed", Text: "Retrain with replay, version 25: the gate passed."}}
	code, body := serve(t, h.deps, http.MethodGet, "/models/"+lowRef+"/remedy", "")
	if code != http.StatusOK || !strings.HasPrefix(body["next"].(string), "Accept the retrain proposal: version 25") || body["mode"] != "propose" {
		t.Fatalf("code %d body %v", code, body)
	}
	if code, body = serve(t, h.deps, http.MethodPost, "/models/"+lowRef+"/remedy/3/run", ""); code != http.StatusOK {
		t.Fatalf("run code %d body %v", code, body)
	}
	if rem.champion[lowRef] != 25 || rem.prev[lowRef] != 21 || rem.proposals[lowRef].State != "accepted" {
		t.Fatalf("pointer %d prev %d", rem.champion[lowRef], rem.prev[lowRef])
	}
	if code, _ = serve(t, h.deps, http.MethodPost, "/models/"+lowRef+"/remedy/3/run", ""); code != http.StatusConflict {
		t.Fatalf("a second accept gives %d", code)
	}
	if code, body = serve(t, h.deps, http.MethodPost, "/models/"+lowRef+"/rollback", ""); code != http.StatusOK || rem.champion[lowRef] != 21 || rem.prev[lowRef] != 25 {
		t.Fatalf("rollback code %d champion %d body %v", code, rem.champion[lowRef], body)
	}
	last := rem.events[lowRef][len(rem.events[lowRef])-1]
	if last.Action != "rolled_back" || last.DataVersion != 104 {
		t.Fatalf("event %+v", last)
	}
}

func TestRemedyModeIsSetAndRecorded(t *testing.T) {
	h, _, rem := remedyFixture(t)
	code, body := serve(t, h.deps, http.MethodPut, "/models/"+lowRef+"/remedy", `{"mode":"auto"}`)
	if code != http.StatusOK || body["mode"] != "auto" || rem.modes[lowRef] != "auto" {
		t.Fatalf("code %d body %v", code, body)
	}
	if e := body["history"].([]any)[0].(map[string]any); e["action"] != "mode" || e["text"] != "A person set the mode from propose to auto." {
		t.Fatalf("history %v", body["history"])
	}
	if code, _ = serve(t, h.deps, http.MethodPut, "/models/"+lowRef+"/remedy", `{"mode":"always"}`); code != http.StatusBadRequest {
		t.Fatalf("bad mode gives %d", code)
	}
}

func TestRemedyCheckLetsTheRuleDecideInProposeMode(t *testing.T) {
	h, mem, rem := remedyFixture(t)
	h.deps.Home.Blobs = nil
	mem.records[lowRef] = []health.Record{{Ref: lowRef, DataVersion: 105, State: "watch", Decider: "model", ModelVersion: 21,
		Ladder: health.Ladder{State: "measured", Rule: &health.RuleGate{Gain: 0.2, Low: 0.05, High: 0.3, Triggered: true}}}}
	rem.champion[lowRef] = 21
	s := NewServer(config.Config{Stage: "dev"}, h.deps)
	for range 2 {
		if err := s.RemedyCheck(context.Background(), RemedyCheckEvent{Ref: lowRef, DataVersion: 105}); err != nil {
			t.Fatal(err)
		}
	}
	o := rem.overrides[lowRef]
	if o == nil || o.Decider != "rule" || o.ForModel != 21 || len(rem.events[lowRef]) != 1 {
		t.Fatalf("override %+v events %+v", o, rem.events[lowRef])
	}
	if err := s.rollBack(context.Background(), mustFacts(t, s), "a person"); err != nil {
		t.Fatal(err)
	}
	if o := rem.overrides[lowRef]; o.Decider != "" || o.Version != 2 || rem.champion[lowRef] != 21 {
		t.Fatalf("after roll back %+v", o)
	}
}

func mustFacts(t *testing.T, s *Server) remedy.Facts {
	t.Helper()
	f, _, err := s.remedyFacts(context.Background(), lowRef)
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func TestModelGapsNamesTheConfirmedSlice(t *testing.T) {
	h, _, rem := remedyFixture(t)
	auc := 0.61
	rem.gaps[lowRef] = &remedy.Gaps{Ref: lowRef, DataVersion: 108, Source: "test set", Examples: 12000, Positives: 1500, Slices: 120, TooSmall: 30, Draws: 2000, RunID: "jr_9",
		Confirmed: []remedy.Slice{{Feature: "region", Value: "SP", Examples: 5000, Positives: 600, AUC: &auc, ExcessB: 0.031, Low: 0.012, High: 0.05, ErrorShare: 0.44, RowShare: 0.41}},
		Features:  []remedy.Impact{{Feature: "days_to_delivery", PSI: 0.39, NullPSI: 0.001, Importance: 0.54, Impact: 0.9}}}
	code, body := serve(t, h.deps, http.MethodGet, "/models/"+lowRef+"/gaps", "")
	if code != http.StatusOK || body["state"] != "found" || !strings.Contains(body["verdict"].(string), "buyer region = SP") {
		t.Fatalf("code %d body %v", code, body)
	}
	if body["checked"].(float64) != 90 || body["slices"].([]any)[0].(map[string]any)["pin"] == "" {
		t.Fatalf("body %v", body)
	}
	delete(rem.gaps, lowRef)
	if _, body = serve(t, h.deps, http.MethodGet, "/models/"+lowRef+"/gaps", ""); body["state"] != "not_run" {
		t.Fatalf("body %v", body)
	}
}

func TestPlantedNoteSaysWhyAPlantedVersionIsHealthy(t *testing.T) {
	h := health.Record{Replay: "planted: +5 days for RJ", Drift: health.Drift{Features: []health.Feature{{Feature: "days_to_delivery", PSI: 0.031, NullPSI: 0.002, State: "stable"}}}}
	if got := plantedNote(&h); !strings.Contains(got, "PSI 0.031") || !strings.Contains(got, "under the 0.1 watch line") {
		t.Fatal(got)
	}
	if plantedNote(&health.Record{Replay: "replayed: orders to 2018-05-31"}) != "" {
		t.Fatal("a replayed version needs no note")
	}
}

func TestHealthPageNamesThePreviousChampionAndTheNextStep(t *testing.T) {
	h, mem, rem := remedyFixture(t)
	prev := 20
	mem.records[lowRef] = []health.Record{{Ref: lowRef, DataVersion: 104, State: "watch", Reason: "flagged once", Flags: []string{"drift:days_to_delivery"}, Shadow: health.Shadow{Challenger: &prev, Scored: 12556}}}
	rem.champion[lowRef], rem.prev[lowRef] = 23, 20
	code, body := serve(t, h.deps, http.MethodGet, "/models/"+lowRef+"/health", "")
	if code != http.StatusOK || body["challengerRole"] != "the version kept for roll back" || body["next"] == "" || body["gateText"] == "" {
		t.Fatalf("code %d body %v", code, body)
	}
	steps := body["steps"].([]any)
	if !strings.Contains(steps[1].(map[string]any)["text"].(string), "Version 20, the version kept for roll back, scored 12,556 records") {
		t.Fatalf("%v", steps[1])
	}
	if steps[3].(map[string]any)["link"] != "/models/"+lowRef+"/remedy" {
		t.Fatalf("%v", steps[3])
	}
}

func TestEveryPageNamesTheChampionFromThePointer(t *testing.T) {
	h, mem, rem := remedyFixture(t)
	ref := brain.Repurchase + "@shop_orders"
	mem.records[ref] = []health.Record{{Ref: ref, DataVersion: 108, Replay: "planted: +5 days", State: "watch", Decider: "model", ModelVersion: 1}}
	rem.champion[ref], rem.prev[ref] = 3, 2
	index, _ := json.Marshal([]string{"shop_orders"})
	h.blobs.items[brain.IndexPK+"/"+brain.IndexSK] = index
	_, hb := serve(t, h.deps, http.MethodGet, "/models/"+ref+"/health", "")
	_, rb := serve(t, h.deps, http.MethodGet, "/models/"+ref+"/remedy", "")
	_, mb := serve(t, h.deps, http.MethodGet, "/models", "")
	var row map[string]any
	for _, it := range mb["items"].([]any) {
		if r := it.(map[string]any); r["ref"] == ref {
			row = r
		}
	}
	if row == nil || hb["champion"] != 3.0 || rb["champion"] != 3.0 || row["version"] != 3.0 || hb["previous"] != 2.0 || rb["previous"] != 2.0 {
		t.Fatalf("health %v/%v remedy %v/%v models %v", hb["champion"], hb["previous"], rb["champion"], rb["previous"], row)
	}
	gate := hb["steps"].([]any)[4].(map[string]any)["text"].(string)
	if !strings.HasPrefix(gate, "Version 3 passed the bar") || !strings.Contains(hb["measured"].(string), "measured version 1, not the champion, version 3") {
		t.Fatalf("gate %q measured %v", gate, hb["measured"])
	}
	if !strings.Contains(rb["rollBack"].(string), "version 2 the champion again; version 3 becomes the version kept for roll back") {
		t.Fatalf("roll back %v", rb["rollBack"])
	}
}

func TestModelGapsWithNoExamplesIsNotRunAndSaysWhy(t *testing.T) {
	h, mem, rem := remedyFixture(t)
	goal := "goal-more-good-reviews@shop_orders"
	rem.gaps[goal] = &remedy.Gaps{Ref: goal, DataVersion: 108, ModelVersion: 11, Source: "test set", Draws: 2000, Confirmed: []remedy.Slice{}}
	mem.records[goal] = []health.Record{{Ref: goal, DataVersion: 108, State: "watch", Flags: []string{"drift:days_late"}}}
	_, body := serve(t, h.deps, http.MethodGet, "/models/"+goal+"/gaps", "")
	if body["state"] != "not_run" || body["verdict"] != "Not run: no labelled examples on data version 108." || !strings.Contains(body["reason"].(string), "does not build goal examples yet") || body["scored"] != nil {
		t.Fatalf("body %v", body)
	}
	_, hb := serve(t, h.deps, http.MethodGet, "/models/"+goal+"/health", "")
	if c := hb["steps"].([]any)[2].(map[string]any); c["state"] != "not_run" || !strings.HasPrefix(c["text"].(string), "Not run") {
		t.Fatalf("card %v", c)
	}
}

func TestModelGapsMergesSlicesWithTheSameExamplesAndPinsEachOnItsOwn(t *testing.T) {
	h, mem, rem := remedyFixture(t)
	rem.gaps[lowRef] = &remedy.Gaps{Ref: lowRef, DataVersion: 108, ModelVersion: 21, Replay: "planted: +5 days", Source: "test set", Examples: 19852, Positives: 2000, Slices: 100, Draws: 2000, RunID: "jr_9",
		Confirmed: []remedy.Slice{{Feature: "region", Value: "SP", Examples: 8938, ExcessB: 0.474, Low: 0.448, High: 0.504},
			{Feature: "days_late", Value: "missing", Examples: 9194, ExcessB: 0.449, Low: 0.42, High: 0.48},
			{Feature: "days_to_delivery", Value: "missing", Examples: 9194, ExcessB: 0.449, Low: 0.418, High: 0.481},
			{Feature: "category", Value: "toys", Examples: 900, ExcessB: 0.005, Low: 0.0003, High: 0.043}}}
	mem.records[lowRef] = []health.Record{{Ref: lowRef, DataVersion: 108, Decider: "rule", ModelVersion: 21}}
	_, body := serve(t, h.deps, http.MethodGet, "/models/"+lowRef+"/gaps", "")
	rows := body["slices"].([]any)
	if len(rows) != 2 || rows[1].(map[string]any)["also"].([]any)[0] != "days from purchase to delivery = missing" || rows[0].(map[string]any)["pin"] == rows[1].(map[string]any)["pin"] {
		t.Fatalf("rows %v", rows)
	}
	if !strings.HasPrefix(body["scored"].(string), "The slices score the chances of the rule (its band rates, saved with version 21) on the test set of version 21") || body["decider"] != "rule" {
		t.Fatalf("scored %v", body["scored"])
	}
}

func TestBarTextSaysTheGateReadsTheTestSet(t *testing.T) {
	gain, calib := 0.028, 0.021
	got := barText(&brain.Model{Version: 24, GainAtTop: &gain, Calibration: &calib})
	if got != "The gate reads the test set, not these rows: on its own test set, version 24 finds +2.8% positives against the rule in the top 10%, with calibration error 0.021, under the 10% bar. The shadow rows are newly labelled open records." {
		t.Fatal(got)
	}
	if barText(&brain.Model{Version: 1}) != "" {
		t.Fatal("no test set numbers, no text")
	}
}

func TestWaitingRungsLeaveOutTheRelearnOfAModelWithNoChampion(t *testing.T) {
	h, mem, rem := remedyFixture(t)
	lsr := "low-score-risk@shop_orders"
	r := &health.Record{Ref: lsr, DataVersion: 108, State: "watch", Concept: health.Concept{State: health.Drifted}}
	rw := &health.Record{Ref: "review-writer@shop_orders", DataVersion: 108, State: "watch"}
	mem.records[lsr] = []health.Record{*r}
	rem.events[rw.Ref] = []remedy.Event{{Rung: remedy.Retrain, Action: "failed"}}
	rem.champion[rw.Ref] = 23
	s := NewServer(config.Config{Stage: "dev"}, h.deps)
	got := s.waitingRungs(context.Background(), map[string]*health.Record{lsr: r, rw.Ref: rw})
	if _, ok := got[lsr]; ok || got[rw.Ref] != remedy.FixFeatures {
		t.Fatalf("waiting %v", got)
	}
	rem.champion[lsr] = 21
	if got := s.waitingRungs(context.Background(), map[string]*health.Record{lsr: r}); got[lsr] != remedy.Retrain {
		t.Fatalf("with a champion the retrain waits for a person: %v", got)
	}
}
