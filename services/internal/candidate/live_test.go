package candidate

import (
	"context"
	"testing"
)

type memStore struct {
	put       map[string]Candidate
	champions map[string]string
}

func newMemStore() *memStore {
	return &memStore{put: map[string]Candidate{}, champions: map[string]string{}}
}

func (m *memStore) ReadBoard(context.Context, string) (Board, error) { return Board{}, nil }
func (m *memStore) PutCandidate(_ context.Context, c Candidate) error {
	m.put[c.ID] = c
	return nil
}
func (m *memStore) FreezeSet(context.Context, string, EvalSet) (bool, error) { return true, nil }
func (m *memStore) SetChampion(_ context.Context, _, kind, id, _ string) error {
	m.champions[kind] = id
	return nil
}

func liveBoard(status string) Board {
	return Board{
		Champions: map[string]string{KindFillMethod: "auto_fill:lookup_same_key"},
		Candidates: []Candidate{
			{Program: "p", Kind: KindFillMethod, ID: "auto_fill:lookup_same_key", Status: StatusChampion},
			{Program: "p", Kind: KindFillMethod, ID: "enrich:app:rag-enrich/grounded", Status: status},
		},
	}
}

func TestFindLivePair(t *testing.T) {
	tests := []struct {
		status string
		want   bool
	}{
		{StatusOfflinePassed, true}, {StatusLive, true}, {StatusOfflineFailed, false}, {StatusRejected, false}, {StatusScored, false},
	}
	for _, tt := range tests {
		pair, ok := liveBoard(tt.status).FindLivePair(KindFillMethod)
		if ok != tt.want {
			t.Fatalf("%s: got %v", tt.status, ok)
		}
		if ok && (pair.Champion != "auto_fill:lookup_same_key" || pair.Challenger != "enrich:app:rag-enrich/grounded") {
			t.Fatalf("pair %+v", pair)
		}
	}
	if _, ok := (Board{Champions: map[string]string{}}).FindLivePair(KindFillMethod); ok {
		t.Fatal("a board with no champion has no pair")
	}
}

func TestApplyLive(t *testing.T) {
	hold := ArmResult{Outcomes: 500, Successes: 50}
	tests := []struct {
		name               string
		champ, chal        ArmResult
		decision, status   string
		champion, oldState string
	}{
		{"too few outcomes", ArmResult{500, 100}, ArmResult{20, 19}, DecisionRunning, StatusLive, "auto_fill:lookup_same_key", ""},
		{"challenger wins", ArmResult{500, 100}, ArmResult{500, 400}, DecisionPromoted, StatusChampion, "enrich:app:rag-enrich/grounded", StatusRejected},
		{"challenger loses", ArmResult{500, 100}, ArmResult{500, 110}, DecisionRetired, StatusRejected, "auto_fill:lookup_same_key", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := newMemStore()
			s.champions[KindFillMethod] = "auto_fill:lookup_same_key"
			v, err := ApplyLive(context.Background(), s, liveBoard(StatusOfflinePassed), KindFillMethod, [3]ArmResult{tt.champ, tt.chal, hold}, "t")
			if err != nil {
				t.Fatal(err)
			}
			if v.Decision != tt.decision || s.put["enrich:app:rag-enrich/grounded"].Status != tt.status || s.champions[KindFillMethod] != tt.champion {
				t.Fatalf("verdict %+v, stored %+v, champion %s", v, s.put, s.champions)
			}
			if got := s.put["auto_fill:lookup_same_key"].Status; got != tt.oldState {
				t.Fatalf("old champion status %q", got)
			}
		})
	}
}

func TestApplyLiveWithoutAChallengerDoesNothing(t *testing.T) {
	s := newMemStore()
	v, err := ApplyLive(context.Background(), s, liveBoard(StatusOfflineFailed), KindFillMethod, [3]ArmResult{}, "t")
	if err != nil || v.Decision != "" || len(s.put) != 0 {
		t.Fatalf("verdict %+v err %v put %v", v, err, s.put)
	}
}

func TestRecordKeepsALiveOrRetiredStatus(t *testing.T) {
	for _, status := range []string{StatusLive, StatusRejected} {
		board := liveBoard(status)
		c := Candidate{Program: "p", Kind: KindFillMethod, ID: "enrich:app:rag-enrich/grounded", Scorecard: Scorecard{Rows: 50, Value: 0.99}}
		got, err := recordOne(context.Background(), newMemStore(), &board, c, "t")
		if err != nil || got.Status != status {
			t.Fatalf("%s: got %q err %v", status, got.Status, err)
		}
	}
}
