package writeup

import (
	"context"
	"encoding/json"
	"testing"
	"time"
)

var writtenAt = time.Date(2026, 12, 19, 21, 5, 0, 0, time.UTC)

type memBlobs map[string][]byte

func (m memBlobs) PutBlob(_ context.Context, pk, sk string, body []byte, _ time.Time) error {
	m[pk+"|"+sk] = body
	return nil
}

func (m memBlobs) GetBlob(_ context.Context, pk, sk string) (body []byte, found bool, err error) {
	b, ok := m[pk+"|"+sk]
	return b, ok, nil
}

type fixedInputs struct{ in Inputs }

func (f fixedInputs) ReadInputs(context.Context, string) (Inputs, error) { return f.in, nil }

type fixedBuilt struct{ b Built }

func (f fixedBuilt) ReadBuilt(context.Context, string) (Built, bool, error) { return f.b, true, nil }

type fixedRuns struct{ r Runs }

func (f fixedRuns) ReadRuns(context.Context, string) (Runs, bool, error) { return f.r, true, nil }

type fixedCost struct{ c Cost }

func (f fixedCost) ReadCost(context.Context, string, time.Time) (Cost, error) { return f.c, nil }

func writerFor(t testing.TB, family string, conv *fakeConverser) (*Writer, memBlobs) {
	t.Helper()
	in, b, r, c := loadFixture(t, family)
	blobs := memBlobs{}
	w := &Writer{Inputs: fixedInputs{in}, Built: fixedBuilt{b}, Runs: fixedRuns{r}, Cost: fixedCost{c}, Blobs: blobs,
		Now: func() time.Time { return writtenAt }}
	if conv != nil {
		w.Conv, w.Model = conv, wordsModel
	}
	return w, blobs
}

func composeRead(t testing.TB, w *Writer, family string) Brief {
	t.Helper()
	if err := w.Compose(context.Background(), family); err != nil {
		t.Fatal(err)
	}
	b, found, err := w.ReadWrittenBrief(context.Background(), family)
	if err != nil || !found {
		t.Fatalf("%s: found %v, %v", family, found, err)
	}
	return b
}

func TestPrintTemplateBriefs(t *testing.T) {
	for _, fam := range proofFamilies {
		w, blobs := writerFor(t, fam, nil)
		b := composeRead(t, w, fam)
		out, _ := json.MarshalIndent(b, "", " ")
		t.Logf("%s\n%s", fam, out)
		var s Stored
		_ = json.Unmarshal(blobs[WriteupPrefix+fam+"|"+LatestSK], &s)
		d, _ := json.Marshal(s.Dropped)
		t.Logf("dropped %s", d)
	}
}
