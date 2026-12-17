package business

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/prove/readout"
)

type memoryStore struct {
	items map[string]Stored
	err   error
}

func (m *memoryStore) ReadQuestions(_ context.Context, id string) (Stored, bool, error) {
	s, ok := m.items[id]
	return s, ok, nil
}

func (m *memoryStore) WriteQuestions(_ context.Context, s Stored) error {
	if m.err != nil {
		return m.err
	}
	m.items[s.Dataset] = s
	return nil
}

func TestIsCurrentComparesEveryReadWithTheReadyVersion(t *testing.T) {
	versions := fakeVersions{"orders": {ready("orders", 2, "order_id")}, "reviews": {ready("reviews", 3, "review_id")}}
	cases := []struct {
		name  string
		reads []Read
		want  bool
	}{
		{"all current", []Read{{"orders", 2}, {"reviews", 3}}, true},
		{"a joined table moved on", []Read{{"orders", 2}, {"reviews", 2}}, false},
		{"a table is gone", []Read{{"orders", 2}, {"gone", 1}}, false},
		{"never mined", nil, false},
	}
	for _, c := range cases {
		got, err := IsCurrent(context.Background(), versions, Stored{Dataset: "orders", Result: Result{Reads: c.reads}})
		if err != nil || got != c.want {
			t.Errorf("%s: got %v, err %v", c.name, got, err)
		}
	}
}

func TestMineAndStoreWritesTheMinedResult(t *testing.T) {
	g := shopGroup()
	versions := fakeVersions{"orders": {ready("orders", 1, "order_id")}}
	s := Sources{Versions: versions, Profiles: fakeProfiles{"orders": g.Tables[0].Columns}}
	st := &memoryStore{items: map[string]Stored{}}
	now := time.Date(2026, 12, 14, 0, 0, 0, 0, time.UTC)
	got, err := MineAndStore(context.Background(), s, fakeRunner{rows: map[string][]readout.Row{}}, nil, st, "orders", func() time.Time { return now })
	if err != nil || st.items["orders"].MinedAt != now || len(got.Result.Reads) != 1 {
		t.Fatalf("got %+v, err %v", got, err)
	}
	st.err = errors.New("down")
	if _, err := MineAndStore(context.Background(), s, fakeRunner{}, nil, st, "orders", func() time.Time { return now }); err == nil {
		t.Fatal("want store error")
	}
	if _, err := MineAndStore(context.Background(), s, fakeRunner{}, nil, st, "missing", func() time.Time { return now }); !errors.Is(err, ErrNoReadyVersion) {
		t.Fatalf("err = %v", err)
	}
	if _, err := MineAndStore(context.Background(), s, fakeRunner{err: errors.New("athena")}, []dataset.Dataset{}, st, "orders", func() time.Time { return now }); err == nil {
		t.Fatal("want query error")
	}
}

type rawMemory struct {
	body []byte
	at   time.Time
	err  error
}

func (r *rawMemory) PutQuestions(_ context.Context, _ string, body []byte, at time.Time) error {
	r.body, r.at = body, at
	return r.err
}

func (r *rawMemory) GetQuestions(_ context.Context, _ string) (body []byte, at time.Time, found bool, err error) {
	return r.body, r.at, r.body != nil, r.err
}

func TestJSONStoreRoundTrip(t *testing.T) {
	raw := &rawMemory{}
	j := JSONStore{Raw: raw}
	if _, ok, err := j.ReadQuestions(context.Background(), "o"); ok || err != nil {
		t.Fatalf("empty ok=%v err=%v", ok, err)
	}
	in := Stored{Dataset: "o", MinedAt: time.Unix(5, 0).UTC(), Result: Result{Probes: 2, Reads: []Read{{"o", 1}},
		Questions: []Fact{{Kind: "repeat", Chart: []Bar{{"2", 3}}}}}}
	if err := j.WriteQuestions(context.Background(), in); err != nil {
		t.Fatal(err)
	}
	got, ok, err := j.ReadQuestions(context.Background(), "o")
	if err != nil || !ok || got.Result.Probes != 2 || got.Result.Questions[0].Chart[0].Value != 3 || !got.MinedAt.Equal(in.MinedAt) {
		t.Fatalf("got %+v ok=%v err=%v", got, ok, err)
	}
	raw.body = []byte("{")
	if _, _, err := j.ReadQuestions(context.Background(), "o"); err == nil {
		t.Fatal("want decode error")
	}
}
