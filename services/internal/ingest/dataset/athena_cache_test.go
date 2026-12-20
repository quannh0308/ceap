package dataset

import (
	"context"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/service/athena"
	"github.com/aws/aws-sdk-go-v2/service/athena/types"
	"github.com/google/go-cmp/cmp"
)

var succeededOnce = []types.QueryExecutionState{types.QueryExecutionStateSucceeded}

func TestAthenaProfileReaderCachesAReadProfileForTenMinutes(t *testing.T) {
	fake := &fakeAthena{states: succeededOnce, pages: append(twoPages(), twoPages()...)}
	r := NewAthenaProfileReader(fake, "w", "c", noSleep)
	at := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	r.now = func() time.Time { return at }
	first, err := r.ReadProfile(context.Background(), "online_retail", 3)
	if err != nil {
		t.Fatal(err)
	}
	at = at.Add(9 * time.Minute)
	second, err := r.ReadProfile(context.Background(), "online_retail", 3)
	if err != nil || fake.page != 2 {
		t.Fatalf("err = %v pages read = %d, want the cached copy", err, fake.page)
	}
	if diff := cmp.Diff(first, second); diff != "" {
		t.Fatal(diff)
	}
	at = at.Add(2 * time.Minute)
	if _, err := r.ReadProfile(context.Background(), "online_retail", 3); err != nil || fake.page != 4 {
		t.Fatalf("err = %v pages read = %d, want a new query after ten minutes", err, fake.page)
	}
}

func TestAthenaProfileReaderDoesNotCacheAnEmptyProfile(t *testing.T) {
	empty := func() *athena.GetQueryResultsOutput {
		return &athena.GetQueryResultsOutput{ResultSet: &types.ResultSet{}}
	}
	fake := &fakeAthena{states: succeededOnce, pages: []*athena.GetQueryResultsOutput{empty(), empty()}}
	r := NewAthenaProfileReader(fake, "w", "c", noSleep)
	for range 2 {
		if _, err := r.ReadProfile(context.Background(), "online_retail", 1); err != nil {
			t.Fatal(err)
		}
	}
	if fake.page != 2 {
		t.Fatalf("pages read = %d, want 2", fake.page)
	}
}

func TestAthenaProfileReaderKeysTheCacheByVersion(t *testing.T) {
	fake := &fakeAthena{states: succeededOnce, pages: append(twoPages(), twoPages()...)}
	r := NewAthenaProfileReader(fake, "w", "c", noSleep)
	for _, v := range []int{1, 2} {
		if _, err := r.ReadProfile(context.Background(), "online_retail", v); err != nil {
			t.Fatal(err)
		}
	}
	if fake.page != 4 {
		t.Fatalf("pages read = %d, want one query per version", fake.page)
	}
}

type memKeep map[string][]byte

func (m memKeep) GetBlob(_ context.Context, pk, sk string) (body []byte, found bool, err error) {
	b, ok := m[pk+"/"+sk]
	return b, ok, nil
}

func (m memKeep) PutBlob(_ context.Context, pk, sk string, body []byte, _ time.Time) error {
	m[pk+"/"+sk] = body
	return nil
}

func TestAKeptProfileSparesANewReaderTheQueryForAnHour(t *testing.T) {
	keep := memKeep{}
	at := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	reader := func(fake *fakeAthena) *AthenaProfileReader {
		r := NewAthenaProfileReader(fake, "w", "c", noSleep)
		r.Keep, r.now = keep, func() time.Time { return at }
		return r
	}
	first, err := reader(&fakeAthena{states: succeededOnce, pages: twoPages()}).ReadProfile(context.Background(), "fin_account", 2)
	if err != nil {
		t.Fatal(err)
	}
	at = at.Add(50 * time.Minute)
	fresh := &fakeAthena{states: succeededOnce, pages: twoPages()}
	second, err := reader(fresh).ReadProfile(context.Background(), "fin_account", 2)
	if err != nil || fresh.page != 0 {
		t.Fatalf("err = %v pages read = %d, want the kept copy", err, fresh.page)
	}
	if diff := cmp.Diff(first, second); diff != "" {
		t.Fatal(diff)
	}
	at = at.Add(20 * time.Minute)
	late := &fakeAthena{states: succeededOnce, pages: twoPages()}
	if _, err := reader(late).ReadProfile(context.Background(), "fin_account", 2); err != nil || late.page != 2 {
		t.Fatalf("err = %v pages read = %d, want a new query after an hour", err, late.page)
	}
}
