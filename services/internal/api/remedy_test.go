package api

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/quannh0308/ceap/services/internal/config"
	"github.com/quannh0308/ceap/services/internal/health"
	"github.com/quannh0308/ceap/services/internal/remedy"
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
	if code != http.StatusOK || body["challengerRole"] != "the previous champion" || body["next"] == "" || body["gateText"] == "" {
		t.Fatalf("code %d body %v", code, body)
	}
	steps := body["steps"].([]any)
	if !strings.Contains(steps[1].(map[string]any)["text"].(string), "Version 20, the previous champion, scored 12,556 records") {
		t.Fatalf("%v", steps[1])
	}
	if steps[3].(map[string]any)["link"] != "/models/"+lowRef+"/remedy" {
		t.Fatalf("%v", steps[3])
	}
}
