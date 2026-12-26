package recipefeatures

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/quannh0308/ceap/services/internal/models/registry"
)

// golden is what jobs/tests/serve/test_parity.py wrote from the batch serve job's own code.
type golden struct {
	Serving json.RawMessage            `json:"serving"`
	Trees   json.RawMessage            `json:"trees"`
	History map[string]json.RawMessage `json:"history"`
	Rows    []struct {
		Record   map[string]any      `json:"record"`
		Features map[string]*float64 `json:"features"`
		Score    float64             `json:"score"`
		Chance   float64             `json:"chance"`
	} `json:"rows"`
}

func readGolden(t *testing.T) (golden, Spec, *registry.Ensemble) {
	t.Helper()
	raw, err := os.ReadFile("testdata/parity.json")
	if err != nil {
		t.Fatal(err)
	}
	var g golden
	if err := json.Unmarshal(raw, &g); err != nil {
		t.Fatal(err)
	}
	spec, err := ReadSpec(g.Serving)
	if err != nil {
		t.Fatal(err)
	}
	e, err := registry.LoadEnsemble(bytes.NewReader(g.Trees))
	if err != nil {
		t.Fatal(err)
	}
	return g, spec, e
}

func TestAnEventBuildsTheBatchRowAndScoresItTheSame(t *testing.T) {
	g, spec, e := readGolden(t)
	if len(g.Rows) < 30 {
		t.Fatalf("the golden file holds %d rows", len(g.Rows))
	}
	worst := 0.0
	for _, r := range g.Rows {
		var hist *HistoryItem
		if raw, ok := g.History[r.Record["card"].(string)]; ok {
			var h HistoryItem
			if err := json.Unmarshal(raw, &h); err != nil {
				t.Fatal(err)
			}
			hist = &h
		}
		b := spec.Build(Inputs{Record: r.Record, History: hist})
		for name, want := range r.Features {
			got := b.Row[name]
			switch {
			case want == nil && !math.IsNaN(got):
				t.Fatalf("row %v: %s is %v in the event and missing in batch", r.Record["id"], name, got)
			case want != nil && math.Abs(got-*want) > 1e-9:
				t.Fatalf("row %v: %s is %v in the event and %v in batch", r.Record["id"], name, got, *want)
			}
		}
		score := e.Predict(b.Row)
		chance := spec.Calibrator.Chance(score)
		worst = math.Max(worst, math.Max(math.Abs(score-r.Score), math.Abs(chance-r.Chance)))
	}
	if worst > 1e-9 {
		t.Fatalf("the worst gap between event and batch is %g", worst)
	}
}

type objectsFake map[string][]byte

func (o objectsFake) Open(_ context.Context, key string) (io.ReadCloser, error) {
	b, ok := o[key]
	if !ok {
		return nil, errors.New("NoSuchKey: " + key)
	}
	return io.NopCloser(bytes.NewReader(b)), nil
}

type onlineFake struct{ history map[string]*HistoryItem }

func (onlineFake) Row(context.Context, string, string) (map[string]float64, error) { return nil, nil }
func (o onlineFake) History(_ context.Context, _, key string) (*HistoryItem, error) {
	return o.history[key], nil
}

func serverFor(t *testing.T, g golden, spec Spec) *Server {
	t.Helper()
	hist := map[string]*HistoryItem{}
	for k, raw := range g.History {
		var h HistoryItem
		if err := json.Unmarshal(raw, &h); err != nil {
			t.Fatal(err)
		}
		hist[k] = &h
	}
	return &Server{Objects: objectsFake{Key(spec.RecipeID, spec.ModelVersion): g.Serving, spec.Trees: g.Trees}, Online: onlineFake{history: hist}}
}

func TestTheServerScoresTheLiveVersionAndRefusesAnother(t *testing.T) {
	g, spec, _ := readGolden(t)
	s := serverFor(t, g, spec)
	r := g.Rows[0]
	got, err := s.Serve(context.Background(), Version{RecipeID: spec.RecipeID, Number: spec.ModelVersion}, "u1", r.Record, time.Now())
	if err != nil || math.Abs(got.Chance-r.Chance) > 1e-9 || got.Served != spec.ModelVersion {
		t.Fatalf("got %+v err %v, want chance %v", got, err, r.Chance)
	}
	planted := strings.Replace(string(g.Serving), `"modelVersion": 3`, `"modelVersion": 2`, 1)
	s.Objects.(objectsFake)[Key(spec.RecipeID, spec.ModelVersion)] = []byte(planted)
	s.specs = nil
	_, err = s.Serve(context.Background(), Version{RecipeID: spec.RecipeID, Number: spec.ModelVersion}, "u1", r.Record, time.Now())
	if !errors.Is(err, ErrMismatch) || !strings.Contains(err.Error(), "model version 2") || !strings.Contains(err.Error(), "live model is version 3") {
		t.Fatalf("a planted mismatch must be refused with both versions, got %v", err)
	}
	_, err = s.Serve(context.Background(), Version{RecipeID: spec.RecipeID, Number: 9}, "u1", r.Record, time.Now())
	if !errors.Is(err, ErrNotServable) || !strings.Contains(err.Error(), "no serving file yet") {
		t.Fatalf("a version with no serving file must say so, got %v", err)
	}
}

type endpointFake struct{ served int }

func (e endpointFake) Score(context.Context, string, map[string]any) (score, chance float64, served int, err error) {
	return 0.7, 0.6, e.served, nil
}

func TestAnEndpointServingAnotherVersionIsRefused(t *testing.T) {
	spec := `{"version":1,"recipeId":"r1","modelVersion":4,"learner":"finetune","backend":"sagemaker","features":[],"text":["body"],` +
		`"calibrator":{},"online":"x","endpoint":"ceap-dev-r1"}`
	s := &Server{Objects: objectsFake{Key("r1", 4): []byte(spec)}, Endpoint: endpointFake{served: 3}}
	_, err := s.Serve(context.Background(), Version{RecipeID: "r1", Number: 4}, "u", map[string]any{"body": "hi"}, time.Now())
	if !errors.Is(err, ErrMismatch) || !strings.Contains(err.Error(), "still serves model version 3") {
		t.Fatalf("got %v", err)
	}
	s = &Server{Objects: objectsFake{Key("r1", 4): []byte(spec)}, Endpoint: endpointFake{served: 4}}
	got, err := s.Serve(context.Background(), Version{RecipeID: "r1", Number: 4}, "u", map[string]any{"body": "hi"}, time.Now())
	if err != nil || got.Chance != 0.6 || got.Score != 0.7 {
		t.Fatalf("got %+v %v", got, err)
	}
}

func TestHistoryCountsTheWindowsAsSparkDoes(t *testing.T) {
	h := &History{Key: "card", Amounts: []string{"Amt"}, Distinct: []string{"m"}, Windows: []int{1, 7}}
	before := 100.0
	item := &HistoryItem{Before: &before, Rows: []HistoryRow{
		{T: DAY * 10, Amounts: map[string]float64{"Amt": 5}, Distinct: map[string]string{"m": "a"}},
		{T: DAY*10 + 3600, Distinct: map[string]string{"m": "a"}},
		{T: DAY * 4, Amounts: map[string]float64{"Amt": 2}, Distinct: map[string]string{"m": "b"}},
		{T: DAY * 11},
	}}
	f := h.Features(item, DAY*11)
	if f["h_n_1d"] != 2 || f["h_n_7d"] != 3 || f["h_sum_amt_7d"] != 7 || f["h_sum_amt_1d"] != 5 || f["h_distinct_m_1d"] != 1 {
		t.Fatalf("the windows end one second before the event and drop rows at its time: %v", f)
	}
	if math.Abs(f["h_days_since_prev"]-(DAY-3600)/DAY) > 1e-12 {
		t.Fatalf("days since prev: %v", f["h_days_since_prev"])
	}
	empty := h.Features(nil, DAY)
	if empty["h_n_7d"] != 0 || !math.IsNaN(empty["h_sum_amt_7d"]) || !math.IsNaN(empty["h_days_since_prev"]) || empty["h_distinct_m_1d"] != 0 {
		t.Fatalf("a new key has no history: %v", empty)
	}
	f = h.Features(&HistoryItem{Before: &before}, DAY*30)
	if f["h_days_since_prev"] != (DAY*30-100)/DAY {
		t.Fatalf("the newest time before the kept rows counts: %v", f["h_days_since_prev"])
	}
}

func TestValuesReadAsSparkCastsThem(t *testing.T) {
	cases := []struct {
		raw  any
		kind string
		want string
	}{
		{5.0, "bigint", "5"}, {"7", "int", "7"}, {1.0, "double", "1.0"}, {12500000.0, "double", "1.25E7"}, {0.0001, "double", "1.0E-4"},
		{0.5, "double", "0.5"}, {true, "boolean", "true"}, {"2026-03-01T10:00:00Z", "timestamp", "2026-03-01 10:00:00"}, {"x", "string", "x"},
		{3.0, "string", "3"},
	}
	for _, c := range cases {
		if got, ok := SparkText(c.raw, c.kind); !ok || got != c.want {
			t.Errorf("SparkText(%v, %s) = %q, want %q", c.raw, c.kind, got, c.want)
		}
	}
	if _, ok := SparkText(nil, "string"); ok {
		t.Fatal("a null has no text")
	}
}

func TestTheCalibratorReadsAsNumpyInterp(t *testing.T) {
	c := Calibrator{X: []float64{0.1, 0.5, 0.9}, Y: []float64{0.2, 0.4, 0.8}}
	for in, want := range map[float64]float64{0: 0.2, 0.1: 0.2, 0.3: 0.3, 0.5: 0.4, 0.7: 0.6, 1: 0.8} {
		if got := c.Chance(in); math.Abs(got-want) > 1e-15 {
			t.Errorf("Chance(%v) = %v, want %v", in, got, want)
		}
	}
	if got := (Calibrator{}).Chance(0.3); got != 0.3 {
		t.Fatalf("with no blocks the chance is the score, got %v", got)
	}
}

func TestASpecThatCannotBuildAFeatureIsRefused(t *testing.T) {
	_, err := ReadSpec([]byte(`{"version":1,"modelVersion":1,"features":["r_x"],"trees":"t","calibrator":{}}`))
	if err == nil || !strings.Contains(err.Error(), "r_x") {
		t.Fatalf("got %v", err)
	}
	if got := VariantVersion("v12-blue"); got != 12 {
		t.Fatalf("variant v12-blue serves 12, got %d", got)
	}
}

type rowsFake map[string]map[string]float64

func (r rowsFake) Row(_ context.Context, _, key string) (map[string]float64, error) {
	return r[key], nil
}
func (rowsFake) History(context.Context, string, string) (*HistoryItem, error) { return nil, nil }

// storedSpec is the golden version as an event label serves it: every feature from the scored row's stored features.
func storedSpec(t *testing.T, g golden, spec Spec, by string) (*Server, rowsFake) {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(g.Serving, &m); err != nil {
		t.Fatal(err)
	}
	m["stored"], m["storedBy"] = spec.Features, by
	for _, k := range []string{"numbers", "categories", "codes", "time", "history"} {
		delete(m, k)
	}
	raw, _ := json.Marshal(m)
	rows := rowsFake{}
	for i, r := range g.Rows {
		row := map[string]float64{}
		for name, v := range r.Features {
			if v != nil {
				row[name] = *v
			}
		}
		rows[fmt.Sprintf("order-%d", i)] = row
	}
	return &Server{Objects: objectsFake{Key(spec.RecipeID, spec.ModelVersion): raw, spec.Trees: g.Trees}, Online: rows}, rows
}

func TestEachScoredRowOfOneUnitGetsItsOwnBatchScore(t *testing.T) {
	g, spec, _ := readGolden(t)
	s, _ := storedSpec(t, g, spec, StoredByEntity)
	v := Version{RecipeID: spec.RecipeID, Number: spec.ModelVersion}
	distinct := map[float64]bool{}
	for i, r := range g.Rows {
		got, err := s.Serve(context.Background(), v, "the-same-customer", map[string]any{"entityKey": fmt.Sprintf("order-%d", i)}, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		if math.Abs(got.Score-r.Score) > 1e-9 || math.Abs(got.Chance-r.Chance) > 1e-9 {
			t.Fatalf("order-%d scored %v in the event and %v in batch", i, got.Score, r.Score)
		}
		if !strings.Contains(got.Words, "from the batch row of entity order-") || strings.Contains(got.Words, "nothing") {
			t.Fatalf("words %q", got.Words)
		}
		distinct[got.Score] = true
	}
	if len(distinct) < 2 {
		t.Fatalf("rows of one unit must keep their own scores, got %d distinct", len(distinct))
	}
}

func TestAnEventThatCannotNameItsScoredRowIsRefused(t *testing.T) {
	g, spec, _ := readGolden(t)
	v := Version{RecipeID: spec.RecipeID, Number: spec.ModelVersion}
	s, _ := storedSpec(t, g, spec, StoredByEntity)
	for record, want := range map[string]string{"": "has no entityKey", "order-x": "no batch row for entity order-x"} {
		rec := map[string]any{}
		if record != "" {
			rec["entityKey"] = record
		}
		_, err := s.Serve(context.Background(), v, "u", rec, time.Now())
		if !errors.Is(err, ErrNotServable) || !strings.Contains(err.Error(), want) || !strings.Contains(err.Error(), "nothing was scored") {
			t.Fatalf("record %q: got %v", record, err)
		}
	}
	s, _ = storedSpec(t, g, spec, "")
	_, err := s.Serve(context.Background(), v, "u", map[string]any{"entityKey": "order-0"}, time.Now())
	if !errors.Is(err, ErrNotServable) || !strings.Contains(err.Error(), "per unit from its last batch row") {
		t.Fatalf("a serving file with per-unit stored features must be refused, got %v", err)
	}
}

func TestTheWordsNameEachSourceAndTheEmptyFeatures(t *testing.T) {
	b := Built{From: map[string]string{"r_a": "record", "r_b": "record", "r_c": "stored", "r_d": ""}, Missing: []string{"r_d"}}
	got := describeFrom(b, "507248")
	want := "2 features from the event's record, 1 feature from the batch row of entity 507248 and 1 feature with no value (r_d)"
	if got != want {
		t.Fatalf("got %q", got)
	}
}

func TestAnEventMayNameItsRowByTheDataKeyColumns(t *testing.T) {
	g, spec, _ := readGolden(t)
	s, rows := storedSpec(t, g, spec, StoredByEntity)
	var m map[string]any
	raw := s.Objects.(objectsFake)[Key(spec.RecipeID, spec.ModelVersion)]
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	m["entityColumns"] = []map[string]string{{"column": "shop", "type": "string"}, {"column": "order_no", "type": "bigint"}}
	raw, _ = json.Marshal(m)
	s.Objects.(objectsFake)[Key(spec.RecipeID, spec.ModelVersion)] = raw
	rows["north|7"] = rows["order-0"]
	v := Version{RecipeID: spec.RecipeID, Number: spec.ModelVersion}
	got, err := s.Serve(context.Background(), v, "u", map[string]any{"shop": "north", "order_no": 7.0}, time.Now())
	if err != nil || math.Abs(got.Score-g.Rows[0].Score) > 1e-9 || !strings.Contains(got.Words, "entity north|7") {
		t.Fatalf("got %+v %v", got, err)
	}
	m["entityColumns"] = []map[string]string{{"column": "shop", "type": "string"}, {"column": "weight", "type": "double"}, {"column": "day", "type": "date"}}
	raw, _ = json.Marshal(m)
	s.Objects.(objectsFake)[Key(spec.RecipeID, spec.ModelVersion)] = raw
	s.specs = nil
	rows["north|7.0|2026-01-02"] = rows["order-0"]
	got, err = s.Serve(context.Background(), v, "u", map[string]any{"shop": "north", "weight": 7.0, "day": "2026-01-02T00:00:00Z"}, time.Now())
	if err != nil || !strings.Contains(got.Words, "entity north|7.0|2026-01-02") {
		t.Fatalf("each key value is cast to text as Spark casts its column's type (a double 7 reads 7.0, a date its day): %+v %v", got, err)
	}
	_, err = s.Serve(context.Background(), v, "u", map[string]any{"shop": "north"}, time.Now())
	if !errors.Is(err, ErrNotServable) || !strings.Contains(err.Error(), "no entityKey and no value for shop, weight, day") {
		t.Fatalf("a record missing a key column must be refused in words, got %v", err)
	}
}
