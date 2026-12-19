package store

import (
	"context"
	"testing"
	"time"
)

type mapBlobs map[string][]byte

func (m mapBlobs) PutBlob(_ context.Context, pk, sk string, body []byte, _ time.Time) error {
	m[pk+"/"+sk] = body
	return nil
}

func (m mapBlobs) GetBlob(_ context.Context, pk, sk string) (body []byte, found bool, err error) {
	b, ok := m[pk+"/"+sk]
	return b, ok, nil
}

func TestAPeakFeePolicyIsKeptPerFamily(t *testing.T) {
	m, ctx := mapBlobs{}, context.Background()
	s := NewPolicies(m)
	if _, ok, err := s.GetPeakFee(ctx, "nyc_yellow"); ok || err != nil {
		t.Fatalf("found a policy before one was set: %v", err)
	}
	if err := s.PutPeakFee(ctx, "nyc_yellow", []byte(`{"amount":2}`), time.Unix(1, 0)); err != nil {
		t.Fatal(err)
	}
	if body, ok, err := s.GetPeakFee(ctx, "nyc_yellow"); !ok || err != nil || string(body) != `{"amount":2}` || m["POLICY#nyc_yellow/PEAK_FEE"] == nil {
		t.Fatalf("get %s %v %v %v", body, ok, err, m)
	}
	if _, ok, _ := s.GetPeakFee(ctx, "card_history"); ok {
		t.Fatal("one family's policy read as another's")
	}
}
