package domain

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/understand/askceap"
)

var now = time.Date(2026, 12, 19, 23, 0, 0, 0, time.UTC)

func newStore() (*Store, *fakeBlobs, *fakeRebuild) {
	b, r := newBlobs(), &fakeRebuild{}
	return &Store{Blobs: b, Rebuild: r, Now: func() time.Time { return now }}, b, r
}

func TestTheOwnersChoiceIsKeptAndRebuildsTheBrief(t *testing.T) {
	s, _, r := newStore()
	at, err := s.SetDomain(context.Background(), "card_history", "card_payments", "owner@example.com")
	if err != nil || !at.Equal(now) || len(r.families) != 1 {
		t.Fatalf("%v %v %v", at, err, r.families)
	}
	c, err := s.ReadOwner(context.Background(), "card_history")
	if err != nil || c == nil || c.Domain != "card_payments" || c.Person != "owner@example.com" {
		t.Fatalf("owner %+v %v", c, err)
	}
	if _, err := s.SetDomain(context.Background(), "card_history", Other, "o"); err != nil {
		t.Fatal("other is a choice:", err)
	}
	var fe *dataset.FieldError
	if _, err := s.SetDomain(context.Background(), "card_history", "airline", "o"); !errors.As(err, &fe) {
		t.Fatalf("an unknown domain is a field error: %v", err)
	}
	if c, _ := s.ReadOwner(context.Background(), "nobody"); c != nil {
		t.Fatal("no choice yet")
	}
}

func TestARecordIsReadByStateAndLatest(t *testing.T) {
	s, _, _ := newStore()
	r := &Record{Pick: Pick{Family: "f", State: "2.abc", Domain: "city_taxi"}}
	if err := s.Write(context.Background(), r); err != nil {
		t.Fatal(err)
	}
	for _, state := range []string{"2.abc", ""} {
		got, found, err := s.Read(context.Background(), "f", state)
		if err != nil || !found || got.Pick.Domain != "city_taxi" || got.At == "" {
			t.Fatalf("%q: %+v %v %v", state, got, found, err)
		}
	}
	if _, found, _ := s.Read(context.Background(), "f", "3.def"); found {
		t.Fatal("another state is not stored")
	}
}

func TestABrokenRecordIsAnError(t *testing.T) {
	s, b, _ := newStore()
	b.items[DomainPrefix+"f|"+LatestSK] = []byte("{")
	if _, _, err := s.Read(context.Background(), "f", ""); err == nil {
		t.Fatal("want an error")
	}
}

func TestTheStepRunsOncePerStateAndAgainWhenTheOwnerPicks(t *testing.T) {
	s, _, _ := newStore()
	m := &fakeModel{reply: `{"domain":"city_taxi","columns":["fare_amount"]}`}
	k := &fakeKnowledge{}
	step := &Step{Picker: &Picker{Model: m}, Checker: &Checker{Runner: &fakeRunner{rows: devHours()}, Sleep: noSleep}, Store: s, Knowledge: k}
	meta := askceap.Meta{Unit: "ops", Family: "nyc_yellow", Dataset: "nyc_yellow", Read: []string{"nyc_yellow"}, Version: 2, WrittenAt: now.Format(time.RFC3339)}
	r, err := step.Run(context.Background(), taxiInput(), nycInput(t), meta)
	if err != nil || r.Pick.Domain != "city_taxi" || len(r.Practices) != 3 || r.Practices[0].Data != DataInForce || len(k.written) != 3 {
		t.Fatalf("%+v %v %d entries", r.Pick, err, len(k.written))
	}
	if _, err := step.Run(context.Background(), taxiInput(), nycInput(t), meta); err != nil || m.calls != 1 {
		t.Fatalf("the same state ran again: %d calls %v", m.calls, err)
	}
	if _, err := s.SetDomain(context.Background(), "nyc_yellow", Other, "o"); err != nil {
		t.Fatal(err)
	}
	r, err = step.Run(context.Background(), taxiInput(), nycInput(t), meta)
	if err != nil || r.Pick.Domain != Other || r.Pick.How != StateOwner || len(r.Practices) != 0 || m.calls != 1 {
		t.Fatalf("owner pick %+v %v", r.Pick, err)
	}
}

func TestPracticeEntriesCarryTheChipAndTheSource(t *testing.T) {
	states, _ := (&Checker{Runner: &fakeRunner{rows: devHours()}, Sleep: noSleep}).CheckPractices(context.Background(), nycInput(t))
	meta := askceap.Meta{Unit: "ops", Family: "nyc_yellow", Dataset: "nyc_yellow", Read: []string{"nyc_yellow"}, Version: 2, WrittenAt: "2026-12-19T23:00:00Z"}
	es := PracticeEntries(meta, append(states, PracticeState{Domain: "airline"}))
	if len(es) != 3 {
		t.Fatalf("%d entries", len(es))
	}
	e := es[0]
	for _, want := range []string{"Industry practice for city taxi trips: Charge more in the busiest hours.", "Already in force · Not yours to set",
		"NYC Taxi and Limousine Commission sets it.", "Check peak charge: in force.", "https://www.uber.com/us/en/drive/driver-app/how-surge-works/"} {
		if !strings.Contains(e.Text, want) {
			t.Errorf("entry lacks %q:\n%s", want, e.Text)
		}
	}
	if e.Meta.Kind != KindPractice || !strings.HasPrefix(e.ID, "nyc_yellow#v2#practice#peak_pricing#") || len(e.Text) > askceap.MaxEntryText {
		t.Fatalf("entry %+v", e)
	}
	if err := askceap.CheckEntry(e, nil); err != nil {
		t.Fatalf("entry check: %v", err)
	}
}

func TestARecordOfAnOlderPickFormatIsPickedAgain(t *testing.T) {
	s, _, _ := newStore()
	in := taxiInput()
	if err := s.Write(context.Background(), &Record{Pick: Pick{Family: in.Family, State: in.State, Domain: Other, How: StateOther}}); err != nil {
		t.Fatal(err)
	}
	m := &fakeModel{reply: `{"domain":"city_taxi","columns":["fare_amount"]}`}
	step := &Step{Picker: &Picker{Model: m}, Checker: &Checker{Runner: &fakeRunner{rows: devHours()}, Sleep: noSleep}, Store: s}
	r, err := step.Run(context.Background(), in, nycInput(t), askceap.Meta{Family: in.Family})
	if err != nil || m.calls != 1 || r.Pick.Domain != "city_taxi" || r.Pick.Format != PickFormat {
		t.Fatalf("pick %+v, %d calls, %v", r.Pick, m.calls, err)
	}
}
