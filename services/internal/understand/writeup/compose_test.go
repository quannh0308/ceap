package writeup

import (
	"context"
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

func TestRawBankCodesReadInWordsOnce(t *testing.T) {
	got := plainTerms("Type VYDAJ is 60.1%; VYBER KARTOU and SANKC. UROK are rare, UROK is not.", withSourceCodes(nil))
	if want := "Type money out (VYDAJ) is 60.1%; card withdrawal (VYBER KARTOU) and penalty interest (SANKC. UROK) are rare, interest (UROK) is not."; got != want {
		t.Fatalf("got %q", got)
	}
}

func TestACaveatKeepsTheSentenceItQualifies(t *testing.T) {
	got, _, _ := baseText("Weekday rides by pickup borough: Manhattan 90.6%, Bronx 0.1%. By day trips are slowest in Manhattan, at 9.6 mph. This is taxi trip speed, not road speed.")
	if want := "Weekday rides by pickup borough: Manhattan 90.6%, Bronx 0.1%. By day trips are slowest in Manhattan, at 9.6 mph. This is taxi trip speed, not road speed."; got != want {
		t.Fatalf("got %q", got)
	}
}
