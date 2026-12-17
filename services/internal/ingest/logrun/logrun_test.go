package logrun

import (
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
	"github.com/aws/aws-sdk-go-v2/service/s3"

	"github.com/quannh0308/ceap/services/internal/ingest/estimate"
	"github.com/quannh0308/ceap/services/internal/ingest/source"
)

type fakeDB struct {
	items      map[string]map[string]types.AttributeValue
	batches    int
	unprocess  int
	failUpdate bool
}

func newDB() *fakeDB { return &fakeDB{items: map[string]map[string]types.AttributeValue{}} }

func keyOf(k map[string]types.AttributeValue) string { return readS(k, "pk") + "|" + readS(k, "sk") }

func (f *fakeDB) GetItem(_ context.Context, in *dynamodb.GetItemInput, _ ...func(*dynamodb.Options)) (*dynamodb.GetItemOutput, error) {
	return &dynamodb.GetItemOutput{Item: f.items[keyOf(in.Key)]}, nil
}

func (f *fakeDB) Query(_ context.Context, in *dynamodb.QueryInput, _ ...func(*dynamodb.Options)) (*dynamodb.QueryOutput, error) {
	pk := readS(in.ExpressionAttributeValues, ":pk")
	var out []map[string]types.AttributeValue
	for k, v := range f.items {
		if strings.HasPrefix(k, pk+"|") {
			out = append(out, v)
		}
	}
	return &dynamodb.QueryOutput{Items: out}, nil
}

func (f *fakeDB) UpdateItem(_ context.Context, in *dynamodb.UpdateItemInput, _ ...func(*dynamodb.Options)) (*dynamodb.UpdateItemOutput, error) {
	k := keyOf(in.Key)
	item := f.items[k]
	if item == nil {
		item = map[string]types.AttributeValue{"pk": in.Key["pk"], "sk": in.Key["sk"]}
	}
	expr := aws.ToString(in.UpdateExpression)
	switch {
	case strings.HasPrefix(expr, "ADD nextRun"):
		item["nextRun"] = n(readN(item, "nextRun") + 1)
	case strings.Contains(expr, "lastModified = :next"):
		cond := aws.ToString(in.ConditionExpression)
		if f.failUpdate || (cond == "attribute_not_exists(lastModified)" && readS(item, "lastModified") != "") ||
			(cond == "lastModified = :old" && readS(item, "lastModified") != readS(in.ExpressionAttributeValues, ":old")) {
			return nil, &types.ConditionalCheckFailedException{}
		}
		item["lastModified"], item["run"] = in.ExpressionAttributeValues[":next"], in.ExpressionAttributeValues[":run"]
	default:
		item["text"], item["count"] = in.ExpressionAttributeValues[":t"], in.ExpressionAttributeValues[":c"]
	}
	f.items[k] = item
	return &dynamodb.UpdateItemOutput{Attributes: item}, nil
}

func (f *fakeDB) BatchWriteItem(_ context.Context, in *dynamodb.BatchWriteItemInput, _ ...func(*dynamodb.Options)) (*dynamodb.BatchWriteItemOutput, error) {
	f.batches++
	for table, reqs := range in.RequestItems {
		if len(reqs) > batchSize {
			return nil, fmt.Errorf("batch of %d", len(reqs))
		}
		if f.unprocess > 0 {
			f.unprocess--
			for _, r := range reqs[1:] {
				f.apply(r)
			}
			return &dynamodb.BatchWriteItemOutput{UnprocessedItems: map[string][]types.WriteRequest{table: reqs[:1]}}, nil
		}
		for _, r := range reqs {
			f.apply(r)
		}
	}
	return &dynamodb.BatchWriteItemOutput{}, nil
}

func (f *fakeDB) apply(r types.WriteRequest) {
	if r.PutRequest != nil {
		f.items[keyOf(r.PutRequest.Item)] = r.PutRequest.Item
	}
	if r.DeleteRequest != nil {
		delete(f.items, keyOf(r.DeleteRequest.Key))
	}
}

type fakeS3 struct{ objects map[string][]byte }

func (f *fakeS3) GetObject(_ context.Context, in *s3.GetObjectInput, _ ...func(*s3.Options)) (*s3.GetObjectOutput, error) {
	body, ok := f.objects[aws.ToString(in.Key)]
	if !ok {
		return nil, errors.New("no such key " + aws.ToString(in.Key))
	}
	total := int64(len(body))
	if r := aws.ToString(in.Range); r == "bytes=-4" {
		body = body[len(body)-4:]
		return &s3.GetObjectOutput{Body: io.NopCloser(bytes.NewReader(body)), ContentLength: aws.Int64(4), ContentRange: aws.String(fmt.Sprintf("bytes %d-%d/%d", total-4, total-1, total))}, nil
	}
	return &s3.GetObjectOutput{Body: io.NopCloser(bytes.NewReader(body)), ContentLength: aws.Int64(total)}, nil
}

func (f *fakeS3) PutObject(_ context.Context, in *s3.PutObjectInput, _ ...func(*s3.Options)) (*s3.PutObjectOutput, error) {
	body, _ := io.ReadAll(in.Body)
	f.objects[aws.ToString(in.Key)] = body
	return &s3.PutObjectOutput{}, nil
}

func (f *fakeS3) CopyObject(_ context.Context, in *s3.CopyObjectInput, _ ...func(*s3.Options)) (*s3.CopyObjectOutput, error) {
	from := strings.TrimPrefix(aws.ToString(in.CopySource), "land/")
	f.objects[aws.ToString(in.Key)] = f.objects[from]
	return &s3.CopyObjectOutput{}, nil
}

func gz(t *testing.T, text string) []byte {
	t.Helper()
	var b bytes.Buffer
	w := gzip.NewWriter(&b)
	_, _ = w.Write([]byte(text))
	_ = w.Close()
	return b.Bytes()
}

func lines(n int) string {
	var b strings.Builder
	for i := range n {
		fmt.Fprintf(&b, "081109 203518 %d INFO dfs.DataNode: Receiving block blk_%d\n", i, i)
	}
	return b.String()
}

func manifest(t *testing.T, s3f *fakeS3, run int, files map[string][]byte, logs []source.LogFile) {
	t.Helper()
	var objs []source.Object
	var uris []string
	for name, body := range files {
		key := source.DataPrefix("logs_a", run) + name
		s3f.objects[key] = body
		objs = append(objs, source.Object{Key: "src/" + name, Size: int64(len(body))})
		uris = append(uris, "s3://land/"+key)
	}
	sort.Strings(uris)
	raw, _ := json.Marshal(map[string]any{"objects": objs, "files": uris, "logfiles": logs})
	s3f.objects[source.ManifestKey("logs_a", run)] = raw
}

func unpacker(s3f *fakeS3, part int64) Unpacker {
	return Unpacker{S3: s3f, Landing: "land", Account: "1", TempDir: "", ArchiveMax: 1 << 20, PartBytes: part,
		Rate: estimate.Rates{RowsPerWorkerSecond: 20000, TargetHours: 2, MaxWorkers: 10}}
}

func TestUnpackCutsArchivesIntoGzipPartsAndCountsLines(t *testing.T) {
	s3f := &fakeS3{objects: map[string][]byte{}}
	var zbuf bytes.Buffer
	zw := zip.NewWriter(&zbuf)
	w, _ := zw.Create("HDFS.log")
	_, _ = w.Write([]byte(lines(1000)))
	c, _ := zw.Create("preprocessed/anomaly_label.csv")
	_, _ = c.Write([]byte("a,b\n"))
	_ = zw.Close()
	manifest(t, s3f, 1, map[string][]byte{"HDFS_v1.zip": zbuf.Bytes(), "small.log.gz": gz(t, lines(10)), "plain.log": []byte(lines(5))}, nil)
	in, err := unpacker(s3f, 20_000).Unpack(context.Background(), "logs_a", 1)
	if err != nil {
		t.Fatal(err)
	}
	if in.Unpacked != 1 || in.Parts < 3 {
		t.Fatalf("unpacked %d into %d parts", in.Unpacked, in.Parts)
	}
	total := countPartLines(t, s3f, in.Files, 20_000)
	if total != 1000 || in.Lines < 1010 || in.Lines > 1020 {
		t.Fatalf("parts hold %d lines, the estimate is %d", total, in.Lines)
	}
	if len(in.Files) != in.Parts+2 || in.Estimate.Workers < 2 {
		t.Fatalf("input %+v", in)
	}
	if _, ok := s3f.objects["logwork/logs_a/1/_input.json"]; !ok {
		t.Fatal("no input file")
	}
}

func TestUnpackRefusesAnArchiveOverTheCap(t *testing.T) {
	s3f := &fakeS3{objects: map[string][]byte{}}
	manifest(t, s3f, 1, map[string][]byte{"big.tar.gz": bytes.Repeat([]byte("x"), 2<<20)}, nil)
	_, err := unpacker(s3f, PartBytes).Unpack(context.Background(), "logs_a", 1)
	if !errors.Is(err, ErrArchiveTooLarge) || !strings.Contains(err.Error(), "big.tar.gz") {
		t.Fatalf("got %v", err)
	}
}

func committer(db *fakeDB, s3f *fakeS3, now time.Time) Committer {
	return Committer{Store: Store{Client: db, Table: "t"}, Files: unpacker(s3f, PartBytes), Overlap: time.Hour, Now: func() time.Time { return now }}
}

func runFiles(n int, at time.Time) []source.LogFile {
	out := make([]source.LogFile, n)
	for i := range out {
		out[i] = source.LogFile{Key: fmt.Sprintf("logs/f%03d.gz", i), ETag: "e", LastModified: at.Add(time.Duration(i) * time.Second)}
	}
	return out
}

func stage(s3f *fakeS3, run int) {
	p := RunPrefix("logs_a", run)
	s3f.objects[p+"drain3.state"] = []byte("state")
	s3f.objects[p+"columns.json"] = []byte(`{"keys":[]}`)
	s3f.objects[p+"templates.json"] = []byte(`{"t1":{"text":"a <NUM>","count":3},"other":{"text":"other","count":0}}`)
}

func TestCommitWritesMoreThan100FilesInBatchesThenMovesTheWatermark(t *testing.T) {
	db, s3f := newDB(), &fakeS3{objects: map[string][]byte{}}
	at := time.Date(2026, 12, 17, 8, 0, 0, 0, time.UTC)
	files := runFiles(130, at)
	manifest(t, s3f, 1, nil, files)
	stage(s3f, 1)
	db.unprocess = 1
	got, err := committer(db, s3f, at).Commit(context.Background(), "logs_a", 1)
	if err != nil {
		t.Fatal(err)
	}
	if got.Files != 130 || !got.Moved || got.Templates != 2 || db.batches < 7 {
		t.Fatalf("commit %+v after %d batches", got, db.batches)
	}
	seen, _, _ := Store{Client: db, Table: "t"}.ReadLedger(context.Background(), "logs_a", at, time.Hour)
	bm, _ := Store{Client: db, Table: "t"}.ReadBookmark(context.Background(), "logs_a")
	if len(seen) != 130 || !bm.LastModified.Equal(at.Add(129*time.Second)) || bm.Run != 1 {
		t.Fatalf("ledger %d, bookmark %+v", len(seen), bm)
	}
	if string(s3f.objects["logstate/logs_a/drain3.state"]) != "state" {
		t.Fatal("the miner state was not kept")
	}
}

func TestACrashBetweenTheLedgerAndTheWatermarkIsSafe(t *testing.T) {
	db, s3f := newDB(), &fakeS3{objects: map[string][]byte{}}
	at := time.Date(2026, 12, 17, 8, 0, 0, 0, time.UTC)
	manifest(t, s3f, 1, nil, runFiles(3, at))
	stage(s3f, 1)
	db.failUpdate = true
	if _, err := committer(db, s3f, at).Commit(context.Background(), "logs_a", 1); err == nil {
		t.Fatal("the commit did not fail")
	}
	db.failUpdate = false
	st := Store{Client: db, Table: "t"}
	bm, _ := st.ReadBookmark(context.Background(), "logs_a")
	seen, _, _ := st.ReadLedger(context.Background(), "logs_a", at, time.Hour)
	objs := []source.Object{{Key: "logs/f000.gz", ETag: "e", LastModified: at}, {Key: "logs/new.gz", ETag: "e", LastModified: at.Add(time.Minute)}}
	kept, _ := source.FilterNew(objs, source.LogFilter{Since: bm.LastModified.Add(-time.Hour), Seen: seen})
	if !bm.LastModified.IsZero() || len(kept) != 1 || kept[0].Key != "logs/new.gz" {
		t.Fatalf("bookmark %+v kept %+v", bm, kept)
	}
}

func TestARerunKeepsTheWatermarkAndExpiredEntriesGo(t *testing.T) {
	db, s3f := newDB(), &fakeS3{objects: map[string][]byte{}}
	at := time.Date(2026, 12, 17, 8, 0, 0, 0, time.UTC)
	manifest(t, s3f, 1, nil, runFiles(2, at))
	stage(s3f, 1)
	c := committer(db, s3f, at)
	if _, err := c.Commit(context.Background(), "logs_a", 1); err != nil {
		t.Fatal(err)
	}
	again, err := c.Commit(context.Background(), "logs_a", 1)
	if err != nil || again.Moved {
		t.Fatalf("rerun %+v %v", again, err)
	}
	c.Now = func() time.Time { return at.Add(3 * 24 * time.Hour) }
	manifest(t, s3f, 2, nil, []source.LogFile{{Key: "logs/late.gz", ETag: "e", LastModified: at.Add(-time.Minute)}})
	stage(s3f, 2)
	got, err := c.Commit(context.Background(), "logs_a", 2)
	if err != nil || got.Expired != 2 || got.Moved {
		t.Fatalf("commit %+v %v", got, err)
	}
}

func TestTakeRunCountsUp(t *testing.T) {
	st := Store{Client: newDB(), Table: "t"}
	a, _ := st.TakeRun(context.Background(), "logs_a")
	b, _ := st.TakeRun(context.Background(), "logs_a")
	if a != 1 || b != 2 {
		t.Fatalf("runs %d %d", a, b)
	}
}

func countPartLines(t *testing.T, s3f *fakeS3, files []string, limit int) int {
	t.Helper()
	total := 0
	for _, f := range files {
		key := strings.TrimPrefix(f, "s3://land/")
		if !strings.HasPrefix(key, "logwork/logs_a/1/in/") {
			continue
		}
		r, err := gzip.NewReader(bytes.NewReader(s3f.objects[key]))
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(r)
		if len(body) > limit+200 || !strings.HasSuffix(string(body), "\n") || !strings.Contains(key, "HDFS.log.part-") {
			t.Fatalf("part %s has %d bytes", key, len(body))
		}
		total += strings.Count(string(body), "\n")
	}
	return total
}
