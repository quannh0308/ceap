package phase0

import (
	"bufio"
	"encoding/json"
	"math"
	"os"
	"testing"

	"github.com/quannh0308/ceap/services/internal/models/registry"
)

type parityRow struct {
	Row   map[string]*float64 `json:"row"`
	Score float64             `json:"score"`
}

func loadEnsemble(t *testing.T, path string) *registry.Ensemble {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	e, err := registry.LoadEnsemble(f)
	if err != nil {
		t.Fatal(err)
	}
	return e
}

func readLines(t *testing.T, path string, each func([]byte)) {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	scan := bufio.NewScanner(f)
	scan.Buffer(make([]byte, 1<<20), 1<<20)
	for scan.Scan() {
		each(scan.Bytes())
	}
	if err := scan.Err(); err != nil {
		t.Fatal(err)
	}
}

func toValues(row map[string]*float64) map[string]float64 {
	out := map[string]float64{}
	for k, v := range row {
		if v != nil {
			out[k] = *v
		}
	}
	return out
}

func TestSageMakerTreesMatchBooster(t *testing.T) {
	trees, rows := os.Getenv("CEAP_P0_TREES"), os.Getenv("CEAP_P0_ROWS")
	if trees == "" || rows == "" {
		t.Skip("phase 0 parity runs only with CEAP_P0_TREES and CEAP_P0_ROWS")
	}
	e := loadEnsemble(t, trees)
	worst, n := 0.0, 0
	readLines(t, rows, func(line []byte) {
		var r parityRow
		if err := json.Unmarshal(line, &r); err != nil {
			t.Fatal(err)
		}
		worst = math.Max(worst, math.Abs(e.Predict(toValues(r.Row))-r.Score))
		n++
	})
	t.Logf("rows=%d worst=%.3g", n, worst)
	if n < 1000 || worst > 1e-5 {
		t.Fatalf("rows=%d worst=%.3g, want 1000 rows within 1e-5", n, worst)
	}
}

func TestScoreTestRows(t *testing.T) {
	trees, rows, out := os.Getenv("CEAP_P0_SCORE_TREES"), os.Getenv("CEAP_P0_TEST_ROWS"), os.Getenv("CEAP_P0_OUT")
	if trees == "" || rows == "" || out == "" {
		t.Skip("phase 0 scoring runs only with CEAP_P0_SCORE_TREES, CEAP_P0_TEST_ROWS and CEAP_P0_OUT")
	}
	e := loadEnsemble(t, trees)
	f, err := os.Create(out)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	w := bufio.NewWriter(f)
	readLines(t, rows, func(line []byte) {
		var r map[string]*float64
		if err := json.Unmarshal(line, &r); err != nil {
			t.Fatal(err)
		}
		label := r["label"]
		delete(r, "label")
		b, _ := json.Marshal(map[string]float64{"label": *label, "score": e.Predict(toValues(r))})
		_, _ = w.Write(append(b, '\n'))
	})
	if err := w.Flush(); err != nil {
		t.Fatal(err)
	}
}
