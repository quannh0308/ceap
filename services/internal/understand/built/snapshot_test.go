package built

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/quannh0308/ceap/services/internal/understand/writeup"
)

type fakeFamilies map[string]Family

func (f fakeFamilies) Family(_ context.Context, id string) (Family, error) {
	fam, ok := f[id]
	if !ok {
		return Family{}, errors.New("no family")
	}
	return fam, nil
}

type fakeLister map[string][]string

func (f fakeLister) ListTables(_ context.Context, arn string) ([]string, error) {
	if arn == "" {
		return nil, errors.New("no bucket")
	}
	return f[arn], nil
}

type fixtureSizes struct {
	sizes  map[string]Size
	asked  [][]string
	failed bool
}

func (f *fixtureSizes) Sizes(_ context.Context, tables []string) (map[string]Size, error) {
	f.asked = append(f.asked, tables)
	if f.failed {
		return nil, errors.New("athena down")
	}
	return f.sizes, nil
}

type fakePrefixes map[string]int64

func (f fakePrefixes) PrefixBytes(_ context.Context, prefix string) (int64, error) {
	return f[prefix], nil
}

type fakeLedger struct {
	family  string
	day     time.Time
	storage map[string]StoreCost
}

func (l *fakeLedger) AddStorage(_ context.Context, family string, day time.Time, s map[string]StoreCost) error {
	l.family, l.day, l.storage = family, day, s
	return nil
}

type fixedCounter writeup.Count

func (c fixedCounter) Count(context.Context, Family) (writeup.Count, error) {
	return writeup.Count(c), nil
}

// nycSizes are the dev sizes of 19 Dec from the I0 fixture of nyc_yellow.
func nycSizes(t *testing.T) map[string]Size {
	t.Helper()
	raw, err := os.ReadFile("../writeup/testdata/nyc_yellow.json")
	if err != nil {
		t.Fatal(err)
	}
	var fx struct {
		Built struct {
			Tables []struct {
				Table string `json:"table"`
				Files int64  `json:"files"`
				Bytes int64  `json:"bytes"`
			} `json:"tables"`
		} `json:"built"`
	}
	if err := json.Unmarshal(raw, &fx); err != nil {
		t.Fatal(err)
	}
	out := map[string]Size{}
	for _, x := range fx.Built.Tables {
		out[x.Table] = Size{Files: x.Files, Bytes: x.Bytes}
	}
	return out
}

func nycSnapshots(t *testing.T, now time.Time) (*Snapshots, *fakeBlobs, *fakeLedger, *fixtureSizes) {
	t.Helper()
	blobs, ledger := &fakeBlobs{}, &fakeLedger{}
	sizes := &fixtureSizes{sizes: nycSizes(t)}
	s := &Snapshots{
		Families:    fakeFamilies{"nyc_yellow": nycFamily},
		Tables:      fakeLister{"tables": devNames(t), "personal": {"ds_card_history__profiles", "ds_bank_clients"}},
		TableBucket: "tables", PersonalBucket: "personal",
		Sizes:         sizes,
		Landing:       fakePrefixes{"imports/nyc_yellow/": 25088799742},
		LandingBucket: "landing",
		Blobs:         blobs,
		Counters:      []Counter{fixedCounter{Kind: CountKnowledge, Words: "knowledge entries", N: 87}, fixedCounter{Kind: CountModelRuns, Words: "model runs", N: 28}},
		Ledger:        ledger,
		Now:           func() time.Time { return now },
	}
	return s, blobs, ledger, sizes
}

func TestTheSnapshotOfNYCYellowReadsAsTheMock(t *testing.T) {
	now := time.Date(2026, 12, 19, 21, 0, 0, 0, time.UTC)
	s, _, ledger, sizes := nycSnapshots(t, now)
	if err := s.Write(t.Context(), "nyc_yellow"); err != nil {
		t.Fatal(err)
	}
	b, found, err := s.ReadBuilt(t.Context(), "nyc_yellow")
	if err != nil || !found {
		t.Fatalf("read %v, %v", found, err)
	}
	want := "Built 12 tables in S3 Tables (37.6 GB), 4 model finders, 1 tip model and 87 knowledge entries."
	if got := Sentence(b, now); got != want {
		t.Errorf("sentence\n got %q\nwant %q", got, want)
	}
	if len(sizes.asked) != 1 || len(sizes.asked[0]) != 12 {
		t.Errorf("size reads %v", sizes.asked)
	}
	if len(b.Stage) == 0 || ledger.family != "nyc_yellow" || !ledger.day.Equal(time.Date(2026, 12, 19, 0, 0, 0, 0, time.UTC)) {
		t.Errorf("stage %d, ledger %+v", len(b.Stage), ledger)
	}
	if c := ledger.storage["landing"]; c.GB < 23 || c.GB > 24 || ledger.storage["vectors"].GB <= 0 || ledger.storage["s3tables"].USD <= 0 {
		t.Errorf("storage %+v", ledger.storage)
	}
	fold := strings.Join(Fold(b, true), "\n")
	if strings.Contains(fold, "personal") {
		t.Errorf("a family with no personal tables shows them:\n%s", fold)
	}
	for _, w := range []string{"your rides, as loaded 24.77 GB, ds_nyc_yellow", "summary cube 0.19 GB", "landing files 25.09 GB (S3), s3://landing/imports/nyc_yellow/", "In CEAP's state table (DynamoDB): 28 model runs."} {
		if !strings.Contains(fold, w) {
			t.Errorf("fold lacks %q:\n%s", w, fold)
		}
	}
}

func TestTheSnapshotIsWrittenAtMostOnceADay(t *testing.T) {
	now := time.Date(2026, 12, 19, 21, 0, 0, 0, time.UTC)
	s, blobs, _, sizes := nycSnapshots(t, now)
	for range 2 {
		if err := s.Write(t.Context(), "nyc_yellow"); err != nil {
			t.Fatal(err)
		}
	}
	if blobs.puts != 1 || len(sizes.asked) != 1 {
		t.Errorf("%d writes, %d size reads", blobs.puts, len(sizes.asked))
	}
	s.Now = func() time.Time { return now.Add(4 * time.Hour) }
	if err := s.Write(t.Context(), "nyc_yellow"); err != nil || blobs.puts != 2 {
		t.Errorf("next day %d writes, %v", blobs.puts, err)
	}
}

func TestASnapshotIsWrittenAgainTheSameDayWhenANewTableLands(t *testing.T) {
	now := time.Date(2026, 12, 19, 21, 0, 0, 0, time.UTC)
	s, blobs, _, _ := nycSnapshots(t, now)
	if err := s.Write(t.Context(), "nyc_yellow"); err != nil {
		t.Fatal(err)
	}
	lister := s.Tables.(fakeLister)
	lister["tables"] = append(slices.Clone(lister["tables"]), "ds_nyc_yellow__score_taxi_fare")
	if err := s.Write(t.Context(), "nyc_yellow"); err != nil || blobs.puts != 2 {
		t.Errorf("%d writes after a new table, %v", blobs.puts, err)
	}
}

func TestASnapshotThatCannotBeReadIsNotWritten(t *testing.T) {
	now := time.Date(2026, 12, 19, 21, 0, 0, 0, time.UTC)
	s, blobs, _, sizes := nycSnapshots(t, now)
	sizes.failed = true
	if err := s.Write(t.Context(), "nyc_yellow"); err == nil || blobs.puts != 0 {
		t.Errorf("err %v, %d writes", err, blobs.puts)
	}
	sizes.failed = false
	s.PersonalBucket = ""
	if err := s.Write(t.Context(), "nyc_yellow"); err == nil {
		t.Error("a failed list wrote a snapshot")
	}
	if err := s.Write(t.Context(), "nobody"); err == nil {
		t.Error("an unknown family wrote a snapshot")
	}
	blobs.fail = true
	if _, _, err := s.ReadBuilt(t.Context(), "nyc_yellow"); err == nil {
		t.Error("a failed read gave a snapshot")
	}
}

func TestPersonalTablesShowByCountOnly(t *testing.T) {
	now := time.Date(2026, 12, 19, 21, 0, 0, 0, time.UTC)
	s, _, _, _ := nycSnapshots(t, now)
	s.Families = fakeFamilies{"card_history": {ID: "card_history", Datasets: []Dataset{{ID: "card_history", Version: 8}, {ID: "card_episodes", Version: 2}}}}
	if err := s.Write(t.Context(), "card_history"); err != nil {
		t.Fatal(err)
	}
	b, _, _ := s.ReadBuilt(t.Context(), "card_history")
	var personal []writeup.BuiltItem
	for _, it := range b.Items {
		if it.Store == StorePersonal {
			personal = append(personal, it)
		}
	}
	if len(personal) != 1 || personal[0].Bytes != 0 || !strings.HasPrefix(personal[0].Purpose, "1 personal table,") {
		t.Errorf("personal %+v", personal)
	}
	if strings.Contains(strings.Join(Fold(b, false), " "), "ds_card_history__profiles") {
		t.Error("the owner's fold names a personal table")
	}
}

func TestStorageAddsEachStoresGigabytesAndDailyCost(t *testing.T) {
	b := writeup.Built{Items: []writeup.BuiltItem{
		{Store: StoreTables, Bytes: 1 << 30, Retained: 1 << 30, USDMonth: 0.053},
		{Store: StoreLanding, Bytes: 1 << 30, USDMonth: 0.023},
		{Store: "Glue"},
	}}
	got := Storage(b)
	if got["s3tables"].GB != 2 || got["landing"].GB != 1 || len(got) != 2 {
		t.Errorf("storage %+v", got)
	}
	if d := got["s3tables"].USD - 0.053/daysInMonth; d > 1e-9 || d < -1e-9 {
		t.Errorf("daily usd %v", got["s3tables"].USD)
	}
}

func TestASnapshotOfAnOlderFormatIsWrittenAgainTheSameDay(t *testing.T) {
	now := time.Date(2026, 12, 19, 21, 0, 0, 0, time.UTC)
	s, blobs, _, _ := nycSnapshots(t, now)
	old, err := json.Marshal(writeup.Built{Family: "nyc_yellow", ReadAt: now})
	if err != nil {
		t.Fatal(err)
	}
	if err := blobs.PutBlob(t.Context(), writeup.BuiltPrefix+"nyc_yellow", writeup.SnapshotSK, old, now); err != nil {
		t.Fatal(err)
	}
	if err := s.Write(t.Context(), "nyc_yellow"); err != nil || blobs.puts != 2 {
		t.Errorf("%d writes over an older format, %v", blobs.puts, err)
	}
}
