package pin

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

type memStore struct{ items map[string][]byte }

func (m *memStore) PutPin(_ context.Context, id string, body []byte, _ time.Time) error {
	if _, ok := m.items[id]; ok {
		return ErrExists
	}
	m.items[id] = body
	return nil
}

func (m *memStore) GetPin(_ context.Context, id string) (body []byte, found bool, err error) {
	body, found = m.items[id]
	return body, found, nil
}

type memObjects map[string][]byte

func (m memObjects) PutObject(_ context.Context, key string, body []byte) error {
	m[key] = body
	return nil
}

func (m memObjects) GetObject(_ context.Context, key string) ([]byte, error) { return m[key], nil }

type fakeRunner struct {
	ran  []string
	rows [][]string
}

func (f *fakeRunner) RunQueryID(_ context.Context, sql string) (rows [][]string, queryID string, err error) {
	f.ran = append(f.ran, sql)
	if strings.Contains(sql, "$snapshots") {
		return [][]string{{"777"}}, "q-snap", nil
	}
	return f.rows, fmt.Sprintf("q-%d", len(f.ran)), nil
}

func newWriter() (*Writer, *memStore, memObjects, *fakeRunner) {
	s, o, r := &memStore{items: map[string][]byte{}}, memObjects{}, &fakeRunner{rows: [][]string{{"99441"}}}
	at := time.Date(2026, 12, 15, 20, 0, 0, 0, time.UTC)
	return &Writer{Store: s, Objects: o, Runner: r, Now: func() time.Time { return at }, Personal: []string{"email"}}, s, o, r
}

func TestEachKindHashesWhatMakesTheNumber(t *testing.T) {
	reads := []Read{{Dataset: "orders", Version: 1, Snapshot: "5"}}
	sqlPin := Pin{Kind: KindSQL, SQL: "SELECT count(*) FROM \"ds_orders\"", Reads: reads}
	moved := sqlPin
	moved.Reads = []Read{{Dataset: "orders", Version: 1, Snapshot: "6"}}
	timed := sqlPin
	timed.RanAt = time.Now()
	if Hash(&sqlPin) == Hash(&moved) || Hash(&sqlPin) != Hash(&timed) {
		t.Fatal("a sql pin hashes its SQL and snapshots, never its run time")
	}
	job := Pin{Kind: KindJob, Job: "profile", RunID: "orders@1", Output: "rows", Reads: reads}
	other := job
	other.Output = "columns"
	again := job
	again.Value = valueOf(53)
	if Hash(&job) == Hash(&again) {
		t.Fatal("a job pin with a new value must get a new id")
	}
	if Hash(&job) == Hash(&other) || len(Hash(&job)) != 64 {
		t.Fatal("a job pin hashes its output name")
	}
	d1 := Pin{Kind: KindDerived, Formula: "a / b", Inputs: []string{"x", "y"}}
	d2 := Pin{Kind: KindDerived, Formula: "a / b", Inputs: []string{"y", "x"}}
	if Hash(&d1) == Hash(&d2) || Hash(&d1) == Hash(&sqlPin) {
		t.Fatal("a derived pin hashes its formula and the order of its inputs")
	}
}

func TestASecondWriteOfOnePinFails(t *testing.T) {
	w, s, _, _ := newWriter()
	p, err := w.Job(context.Background(), "Rows", "ingest", "orders@1", "rows", nil, nil, 10)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.PutPin(context.Background(), p.ID, []byte("{}"), time.Now()); !errors.Is(err, ErrExists) {
		t.Fatalf("second write = %v", err)
	}
	again, err := w.Job(context.Background(), "Rows", "ingest", "orders@1", "rows", nil, nil, 10)
	if err != nil || again.ID != p.ID || Number(&again) != 10 {
		t.Fatalf("the writer reads the stored pin back: %+v %v", again, err)
	}
}

func TestALargeResultGoesToTheObjectStore(t *testing.T) {
	w, s, o, r := newWriter()
	r.rows = make([][]string, 3000)
	for i := range r.rows {
		r.rows[i] = []string{fmt.Sprintf("state-%04d", i), "12345"}
	}
	p, err := w.Run(context.Background(), "Orders by state", `SELECT a, count(*) FROM "ds_orders" GROUP BY 1`, []Read{{Dataset: "orders", Version: 1}})
	if err != nil {
		t.Fatal(err)
	}
	if len(s.items[p.ID]) > MaxInline || !strings.Contains(string(s.items[p.ID]), `"rows":3000`) {
		t.Fatalf("item %d bytes: %s", len(s.items[p.ID]), s.items[p.ID][:200])
	}
	if len(o[SpillKey(p.ID)]) == 0 || SpillKey(p.ID) != "pins/"+p.ID+".json" {
		t.Fatal("the result is in the object store under pins/")
	}
	back, err := w.Read(context.Background(), p.ID)
	if err != nil || len(back.Result) != 3000 || back.Spilled.Size != len(o[SpillKey(p.ID)]) {
		t.Fatalf("read back %d rows: %v", len(back.Result), err)
	}
}

func TestThePinWriterRefusesPersonalValuesAndUnstableSQL(t *testing.T) {
	refused := []string{
		`SELECT email, count(*) FROM "ds_people" GROUP BY 1`,
		`SELECT max("email") FROM "ds_people"`,
		`SELECT count(*) FROM "ds_people" WHERE day = current_date`,
		`SELECT count(*), now() FROM "ds_people"`,
		`SELECT count(*) FROM "ds_people" WHERE rand() < 0.1`,
		`SELECT random() FROM "ds_people"`,
		`SELECT current_timestamp`,
		`DELETE FROM "ds_people"`,
		`SELECT 1; DROP TABLE x`,
	}
	for _, sql := range refused {
		if err := Check(sql, []string{"email"}); !errors.Is(err, ErrRefused) {
			t.Errorf("%s: %v", sql, err)
		}
	}
	allowed := []string{
		`SELECT count(DISTINCT email), approx_distinct("email") FROM "ds_people"`,
		`SELECT count(*) FROM "ds_people" WHERE note = 'now() is fine in text'`,
	}
	for _, sql := range allowed {
		if err := Check(sql, []string{"email"}); err != nil {
			t.Errorf("%s: %v", sql, err)
		}
	}
	w, s, _, _ := newWriter()
	if _, err := w.Run(context.Background(), "x", refused[0], nil); !errors.Is(err, ErrRefused) || len(s.items) != 0 {
		t.Fatal("a refused pin is never stored")
	}
}

func TestRunPinsTheSnapshotAndRerunReadsIt(t *testing.T) {
	w, _, _, r := newWriter()
	sql := `SELECT count(*) FROM (SELECT * FROM "ds_orders" WHERE _dataset_version = 1) a`
	p, err := w.Run(context.Background(), "Orders", sql, []Read{{Dataset: "orders", Version: 1}})
	if err != nil {
		t.Fatal(err)
	}
	if p.Reads[0].Snapshot != "777" || p.QueryID == "" || Number(&p) != 99441 {
		t.Fatalf("pin %+v", p)
	}
	got, err := w.Rerun(context.Background(), p.ID)
	if err != nil || !got.Same || !strings.Contains(got.SQL, "FOR VERSION AS OF 777") || got.Pinned[0][0] != "99441" || got.QueryID == "" {
		t.Fatalf("rerun %+v %v", got, err)
	}
	if last := r.ran[len(r.ran)-1]; !strings.Contains(last, `"ds_orders" FOR VERSION AS OF 777 WHERE`) {
		t.Fatal(last)
	}
	r.rows = [][]string{{"99440"}}
	if got, _ := w.Rerun(context.Background(), p.ID); got.Same || got.Rows[0][0] != "99440" {
		t.Fatal("a changed result is not the same")
	}
}

func TestRerunRefusesAWriteStatementAndNonSQLPins(t *testing.T) {
	w, s, _, r := newWriter()
	bad := Pin{Kind: KindSQL, SQL: `INSERT INTO "ds_orders" VALUES (1)`}
	bad.ID = Hash(&bad)
	body, _, _ := Encode(&bad)
	s.items[bad.ID] = body
	if _, err := w.Rerun(context.Background(), bad.ID); !errors.Is(err, ErrRefused) || len(r.ran) != 0 {
		t.Fatalf("write statement: %v, ran %v", err, r.ran)
	}
	job, _ := w.Job(context.Background(), "Rows", "ingest", "orders@1", "rows", nil, nil, 1)
	if _, err := w.Rerun(context.Background(), job.ID); !errors.Is(err, ErrNotSQL) {
		t.Fatal(err)
	}
	if _, err := w.Read(context.Background(), "missing"); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
}

var expiry = regexp.MustCompile(`(?i)expire_snapshots|expireSnapshots|history\.expire|icebergSnapshotManagement['"]?\s*[:,]\s*\{\s*['"]?status['"]?\s*:\s*['"]enabled`)

func readTree(t *testing.T, dir string) map[string][]byte {
	t.Helper()
	out := map[string][]byte{}
	err := filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || d.Type()&os.ModeSymlink != 0 {
			return err
		}
		body, err := os.ReadFile(path)
		out[path] = body
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestNoJobOrTablePropertyExpiresSnapshots(t *testing.T) {
	root := filepath.Join("..", "..", "..", "..")
	found := 0
	for _, dir := range []string{"jobs/src", "jobs/glue", "infra/lib"} {
		for path, body := range readTree(t, filepath.Join(root, dir)) {
			found++
			if expiry.Match(body) {
				t.Errorf("%s expires snapshots that a pin may read", path)
			}
		}
	}
	body, err := os.ReadFile(filepath.Join(root, "infra", "lib", "ingest-workflow.ts"))
	if err != nil || !strings.Contains(string(body), "Type: 'icebergSnapshotManagement'") || !strings.Contains(string(body), "Status: 'disabled'") {
		t.Fatal("the ingest workflow turns off S3 Tables snapshot expiry on each dataset table")
	}
	if found < 10 {
		t.Fatalf("read only %d files", found)
	}
}
