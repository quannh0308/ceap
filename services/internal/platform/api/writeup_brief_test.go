package api

import (
	"context"
	"testing"
	"time"

	"github.com/quannh0308/ceap/services/internal/understand/writeup"
)

type briefInputs struct{ in writeup.Inputs }

func (b briefInputs) ReadInputs(context.Context, string) (writeup.Inputs, error) { return b.in, nil }

type briefBlobs map[string][]byte

func (m briefBlobs) PutBlob(_ context.Context, pk, sk string, body []byte, _ time.Time) error {
	m[pk+"|"+sk] = body
	return nil
}

func (m briefBlobs) GetBlob(_ context.Context, pk, sk string) (body []byte, found bool, err error) {
	b, ok := m[pk+"|"+sk]
	return b, ok, nil
}

func TestTheComposersBriefReadsInTheAPIsShape(t *testing.T) {
	source := &writeup.Source{URL: "https://example.com/peak", Title: "A city", Quote: "fares rise at peak", Read: "2026-12-19"}
	in := writeup.Inputs{Family: "rides", Name: "Rides", Role: "operator",
		Tables:    []writeup.Table{{Name: "rides", Noun: "ride", Rows: 1200, Version: 3, From: "2024-01-01", To: "2024-12-31"}},
		Domain:    writeup.Domain{ID: "city_taxi", State: writeup.DomainPicked, Title: "city taxi trips", From: []string{"fare columns"}},
		Story:     []writeup.Statement{{ID: "volume", Text: "Rides fell 5.0% from 2023 (1,000) to 2024 (950)."}},
		Practices: []writeup.Practice{{ID: "peak", Title: "Peak pricing", Lever: "set_price", Source: source, Data: writeup.DataInForce, Setter: writeup.SetterNotYou, SetterName: "City board"}},
		Actions:   []writeup.Action{{ID: "a1", Kind: "price_test", Mode: "letter", Lever: "set_price", Title: "Write to the board with a price test", Who: "the board", Rank: 1}}}
	w := &writeup.Writer{Inputs: briefInputs{in}, Blobs: briefBlobs{}, Now: func() time.Time { return time.Date(2026, 12, 19, 21, 5, 0, 0, time.UTC) }}
	if err := w.Compose(context.Background(), "rides"); err != nil {
		t.Fatal(err)
	}
	got, found, err := WrittenBriefs{Reader: w}.ReadWrittenBrief(context.Background(), "rides")
	if err != nil || !found {
		t.Fatalf("found %v, %v", found, err)
	}
	if got.Id != "rides" || got.Main.Version != 3 || got.Analysed.Domain.State != "picked" || len(got.Learnt) != 1 || len(got.Suggests) != 1 {
		t.Fatalf("%+v", got)
	}
	s := got.Suggests[0]
	if s.State == nil || s.State.Data != "in_force" || s.Source == nil || s.Source.Read.String() != "2026-12-19" || s.Who != "the City board" {
		t.Fatalf("suggestion %+v", s)
	}
}
