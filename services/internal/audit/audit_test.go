package audit

import (
	"bytes"
	"context"
	"errors"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"
)

type fakeStore struct {
	items map[string][]byte
	units map[string]string
}

func newFakeStore() *fakeStore {
	return &fakeStore{items: map[string][]byte{}, units: map[string]string{}}
}

func (f *fakeStore) PutEntry(_ context.Context, pk, sk string, body []byte, unit string, _ time.Time) error {
	key := pk + "|" + sk
	if _, ok := f.items[key]; ok {
		return ErrExists
	}
	f.items[key], f.units[key] = body, unit
	return nil
}

func (f *fakeStore) ListUnitEntries(context.Context, []string, string, int) (bodies [][]byte, last string, err error) {
	return nil, "", nil
}

func (f *fakeStore) ListEntries(_ context.Context, pk, before string, limit int) (bodies [][]byte, last string, err error) {
	keys := make([]string, 0, len(f.items))
	for k := range f.items {
		sk := strings.TrimPrefix(k, pk+"|")
		if strings.HasPrefix(k, pk+"|") && (before == "" || sk < before) {
			keys = append(keys, sk)
		}
	}
	sort.Sort(sort.Reverse(sort.StringSlice(keys)))
	if len(keys) > limit {
		keys = keys[:limit]
		last = keys[limit-1]
	}
	out := make([][]byte, 0, len(keys))
	for _, k := range keys {
		out = append(out, f.items[pk+"|"+k])
	}
	return out, last, nil
}

var t0 = time.Date(2026, 12, 15, 14, 9, 0, 0, time.UTC)

func newTrail(s Store) Trail {
	return Trail{Store: s, Account: "dev", Now: func() time.Time { return t0 }, Random: bytes.NewReader(bytes.Repeat([]byte{7}, 64))}
}

func TestRecordWritesOnceWithUnitAndKey(t *testing.T) {
	s := newFakeStore()
	tr := newTrail(s)
	e, err := tr.Record(context.Background(), Entry{Actor: "sub-1", ActorKind: ActorPerson, Verb: "accept", Object: Object{Kind: "proposal", ID: "cut-bad-reviews"}})
	if err != nil {
		t.Fatal(err)
	}
	if e.Unit != RootUnit || e.ID == "" || !e.At.Equal(t0) || e.Pins == nil {
		t.Fatalf("entry %+v", e)
	}
	key := "AUDIT#dev|" + SortKey(e.At, e.ID)
	if _, ok := s.items[key]; !ok || s.units[key] != RootUnit {
		t.Fatalf("stored keys %v", s.items)
	}
	again := e
	if _, err := tr.Record(context.Background(), again); !errors.Is(err, ErrExists) {
		t.Fatalf("second write of the same key: %v", err)
	}
}

func TestSortKeysOrderByTime(t *testing.T) {
	a := SortKey(t0, "a")
	b := SortKey(t0.Add(time.Millisecond), "a")
	c := SortKey(t0.Add(time.Second), "a")
	if a >= b || b >= c || !strings.HasPrefix(a, "T#2026-12-15T14:09:00.000000000Z#") {
		t.Fatalf("keys %s %s %s", a, b, c)
	}
}

func TestLegacyIDIsStable(t *testing.T) {
	if a, b := LegacyID(t0, "proposal x 0"), LegacyID(t0, "proposal x 0"); a != b || LegacyID(t0, "a") == LegacyID(t0, "b") {
		t.Fatal("legacy ids must be stable per source and differ between sources")
	}
}

func TestListPagesNewestFirst(t *testing.T) {
	s := newFakeStore()
	tr := newTrail(s)
	for i := range 3 {
		at := t0.Add(time.Duration(i) * time.Minute)
		if _, err := tr.Record(context.Background(), Entry{ID: LegacyID(at, "x"), At: at, Verb: "accept"}); err != nil {
			t.Fatal(err)
		}
	}
	page, next, err := tr.List(context.Background(), "", 2)
	if err != nil || len(page) != 2 || next == "" || !page[0].At.After(page[1].At) {
		t.Fatalf("page %+v next %q err %v", page, next, err)
	}
	rest, last, err := tr.List(context.Background(), next, 2)
	if err != nil || len(rest) != 1 || last != "" {
		t.Fatalf("rest %+v %q %v", rest, last, err)
	}
	if _, _, err := tr.List(context.Background(), "nope", 2); !errors.Is(err, ErrBadCursor) {
		t.Fatalf("bad cursor: %v", err)
	}
}

func TestRecordFailsWhenNoRandom(t *testing.T) {
	tr := Trail{Store: newFakeStore(), Account: "dev", Now: func() time.Time { return t0 }, Random: bytes.NewReader(nil)}
	if _, err := tr.Record(context.Background(), Entry{Verb: "accept"}); err == nil {
		t.Fatal("want an error")
	}
}

func TestDescribeAfter(t *testing.T) {
	now := t0.AddDate(0, 0, 20)
	cases := []struct {
		name string
		e    Entry
		o    Outcome
		kind string
		text string
	}{
		{"holdout", Entry{Verb: "start"}, Outcome{Holdout: &Uplift{Abs: 0.855, Low: 0.79, High: 0.92, From: "2026-11-17", To: "2026-12-15", Pin: "p1"}}, AfterReadout, "Uplift +85.5 points (95% interval +79.0 to +92.0 points) against the control group"},
		{"change", Entry{Verb: "accept"}, Outcome{Change: &Uplift{Abs: 0.02, Low: -0.01, High: 0.05, From: "a", To: "b"}}, AfterReadout, "before and after, not a test"},
		{"outcomes", Entry{Verb: "start"}, Outcome{Outcomes: "646 orders asked"}, AfterOutcomes, "They cannot show the effect"},
		{"model early", Entry{Verb: "promote", At: now.AddDate(0, 0, -3)}, Outcome{}, AfterHealth, "shows on"},
		{"model late", Entry{Verb: "retire", At: t0}, Outcome{}, AfterHealth, "Not monitored yet"},
		{"model health", Entry{Verb: "retire", At: t0}, Outcome{Health: "Healthy after 14 days."}, AfterHealth, "Healthy"},
		{"none", Entry{Verb: "share"}, Outcome{}, AfterNone, "Nothing yet"},
	}
	for _, c := range cases {
		got := DescribeAfter(c.e, c.o, now)
		if got.Kind != c.kind || !strings.Contains(got.Text, c.text) {
			t.Errorf("%s: %+v", c.name, got)
		}
	}
	if got := DescribeAfter(cases[0].e, cases[0].o, now); !slices.Contains(got.Pins, "p1") {
		t.Errorf("pins %v", got.Pins)
	}
}
