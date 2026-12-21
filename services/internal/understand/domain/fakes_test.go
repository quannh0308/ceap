package domain

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/quannh0308/ceap/services/internal/understand/askceap"
	"github.com/quannh0308/ceap/services/internal/understand/cube"
)

type fakeModel struct {
	reply   string
	err     error
	calls   int
	prompts []string
}

func (f *fakeModel) Converse(_ context.Context, _, user string) (text string, cost float64, err error) {
	f.calls++
	f.prompts = append(f.prompts, user)
	return f.reply, 0.012, f.err
}

type fakeBudget struct {
	kinds    []string
	reserved float64
	settled  float64
	refuse   bool
}

func (b *fakeBudget) Reserve(_ context.Context, _, kind string, usd float64) (string, error) {
	if b.refuse {
		return "", errors.New("over the writeup budget")
	}
	b.kinds = append(b.kinds, kind)
	b.reserved += usd
	return "r" + strconv.Itoa(len(b.kinds)), nil
}

func (b *fakeBudget) Settle(_ context.Context, _ string, usd float64) error {
	b.settled += usd
	return nil
}

type fakeRunner struct {
	rows    [][]string
	scanned int64
	sqls    []string
	pending int
	err     error
}

func (r *fakeRunner) Start(_ context.Context, j askceap.Job) (string, error) {
	r.sqls = append(r.sqls, j.SQL)
	return "q" + strconv.Itoa(len(r.sqls)), r.err
}

func (r *fakeRunner) Poll(context.Context, string) (rows [][]string, scanned int64, done bool, err error) {
	if r.pending > 0 {
		r.pending--
		return nil, 0, false, nil
	}
	return r.rows, r.scanned, true, nil
}

type fakeBlobs struct{ items map[string][]byte }

func newBlobs() *fakeBlobs { return &fakeBlobs{items: map[string][]byte{}} }

func (b *fakeBlobs) PutBlob(_ context.Context, pk, sk string, body []byte, _ time.Time) error {
	b.items[pk+"|"+sk] = body
	return nil
}

func (b *fakeBlobs) GetBlob(_ context.Context, pk, sk string) (body []byte, found bool, err error) {
	body, found = b.items[pk+"|"+sk]
	return body, found, nil
}

type fakeKnowledge struct{ written []askceap.Entry }

func (k *fakeKnowledge) Retrieve(context.Context, string, []string, int) ([]askceap.Entry, error) {
	return nil, nil
}

func (k *fakeKnowledge) Write(_ context.Context, es []askceap.Entry) error {
	k.written = append(k.written, es...)
	return nil
}

type fakeRebuild struct{ families []string }

func (r *fakeRebuild) Compose(_ context.Context, family string) error {
	r.families = append(r.families, family)
	return nil
}

func noSleep(context.Context, time.Duration) error { return nil }

func taxiPlan() cube.Plan {
	return cube.Plan{Dataset: "nyc_yellow", Version: 2, Shape: cube.ShapeTrip, Time: "tpep_pickup_datetime", End: "tpep_dropoff_datetime",
		Place: "pu_location_id", Amount: "fare_amount", Distance: "trip_distance", Type: "payment_type"}
}

func taxiInput() *Input {
	return &Input{Family: "nyc_yellow", State: "2.3f9a1c07", Plans: []cube.Plan{taxiPlan()},
		Meanings: map[string]string{"fare_amount": "The base fare amount for the taxi ride.", "trip_distance": "The trip distance in miles."},
		Lookups:  []Lookup{{Dataset: "taxi_zones", Column: "borough", Values: []string{"Manhattan", "Queens", "Brooklyn", "Bronx", "EWR"}}}}
}

func taxiScope() *askceap.Scope {
	cubeTable := askceap.Table{Name: "ds_nyc_yellow__cube", Dataset: "nyc_yellow", Version: 2, Cube: true, Shape: cube.ShapeTrip, Noun: "rides",
		Measures: []string{"fare_amount", "trip_distance", "_duration"}, Amount: "fare_amount", Distance: "trip_distance",
		Units: map[string]string{"fare_amount": "dollars", "trip_distance": "miles", "_duration": "seconds"},
		Columns: []askceap.Column{{Name: "hour", Type: "int"}, {Name: "day_type", Type: "string", Values: []string{"weekday", "weekend"}},
			{Name: "place", Type: "string"}, {Name: "month", Type: "string"}}}
	cubeTable.Derived = askceap.DerivedFor(&cubeTable)
	return &askceap.Scope{Family: "nyc_yellow", Unit: "ops", Tables: []askceap.Table{cubeTable}}
}

type fixture struct {
	Asked struct {
		Role  string `json:"role"`
		Shape string `json:"shape"`
		Asked []struct {
			ID       string             `json:"id"`
			Strength string             `json:"strength"`
			Numbers  map[string]float64 `json:"numbers"`
		} `json:"asked"`
	} `json:"asked"`
	Practices []PracticeState `json:"practices"`
}

func readFixture(t *testing.T, family string) fixture {
	t.Helper()
	raw, err := os.ReadFile("../writeup/testdata/" + family + ".json")
	if err != nil {
		t.Fatal(err)
	}
	var f fixture
	if err := json.Unmarshal(raw, &f); err != nil {
		t.Fatal(err)
	}
	return f
}

func (f fixture) answers() []Answer {
	out := make([]Answer, 0, len(f.Asked.Asked))
	for _, a := range f.Asked.Asked {
		out = append(out, Answer{ID: a.ID, Strength: a.Strength, Numbers: a.Numbers})
	}
	return out
}

func (f fixture) role() cube.Role {
	r, _ := cube.PickRole(f.Asked.Shape, f.Asked.Role, cube.RolesShape)
	return r
}

func hourRow(hour int, rides, perMile, perMinute float64) []string {
	const miles = 1_000_000.0
	fare := perMile * miles
	seconds := fare * 60 / perMinute
	f := func(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }
	return []string{strconv.Itoa(hour), f(rides), f(fare), f(miles), f(fare), f(seconds), f(miles), f(seconds), f(rides)}
}
