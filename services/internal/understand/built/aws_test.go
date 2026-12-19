package built

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/athena"
	athenatypes "github.com/aws/aws-sdk-go-v2/service/athena/types"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	s3types "github.com/aws/aws-sdk-go-v2/service/s3/types"

	"github.com/quannh0308/ceap/services/internal/platform/athenarun"
)

type fakeDoer struct {
	pages []string
	reqs  []*http.Request
	code  int
}

func (d *fakeDoer) Do(req *http.Request) (*http.Response, error) {
	d.reqs = append(d.reqs, req)
	body := d.pages[len(d.reqs)-1]
	return &http.Response{StatusCode: max(d.code, http.StatusOK), Body: io.NopCloser(strings.NewReader(body))}, nil
}

func testCreds() aws.CredentialsProvider {
	return credentials.NewStaticCredentialsProvider("AKID", "SECRET", "")
}

func TestListTablesReadsEveryPageSigned(t *testing.T) {
	d := &fakeDoer{pages: []string{`{"tables":[{"name":"ds_a"},{"name":"ds_a__cube"}],"continuationToken":"next"}`, `{"tables":[{"name":"actions"}]}`}}
	c := &S3Tables{HTTP: d, Credentials: testCreds(), Region: "us-east-1", Now: time.Now}
	arn := "arn:aws:s3tables:us-east-1:ACCOUNT:bucket/ceap-dev-tables"
	names, err := c.ListTables(t.Context(), arn)
	if err != nil || strings.Join(names, ",") != "ds_a,ds_a__cube,actions" {
		t.Fatalf("names %v, %v", names, err)
	}
	first, second := d.reqs[0], d.reqs[1]
	if first.URL.Host != "s3tables.us-east-1.amazonaws.com" || !strings.Contains(first.URL.EscapedPath(), "bucket%2Fceap-dev-tables") {
		t.Errorf("url %s", first.URL)
	}
	if first.URL.Query().Get("namespace") != "ceap" || second.URL.Query().Get("continuationToken") != "next" {
		t.Errorf("queries %s, %s", first.URL.RawQuery, second.URL.RawQuery)
	}
	if !strings.Contains(first.Header.Get("Authorization"), "/s3tables/aws4_request") {
		t.Errorf("not signed for s3tables: %q", first.Header.Get("Authorization"))
	}
}

func TestListTablesRefusalIsAnError(t *testing.T) {
	d := &fakeDoer{pages: []string{`{"message":"AccessDenied"}`}, code: http.StatusForbidden}
	c := &S3Tables{HTTP: d, Credentials: testCreds(), Region: "us-east-1", Now: time.Now}
	if _, err := c.ListTables(t.Context(), "arn"); err == nil || !strings.Contains(err.Error(), "403") {
		t.Fatalf("err %v", err)
	}
}

func TestSizeSQLReadsFilesAndSnapshotsOfEachTable(t *testing.T) {
	sql, err := SizeSQL([]string{"ds_a", "ds_a__cube"})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`FROM "ds_a$files"`, `FROM "ds_a$snapshots"`, `FROM "ds_a__cube$snapshots"`, "min_by("} {
		if !strings.Contains(sql, want) {
			t.Errorf("sql lacks %s", want)
		}
	}
	if strings.Count(sql, "UNION ALL") != 3 {
		t.Errorf("sql has %d unions", strings.Count(sql, "UNION ALL"))
	}
	if _, err := SizeSQL([]string{`ds_a" ; drop`}); err == nil {
		t.Error("an unsafe name made SQL")
	}
}

func TestParseSizesKeepsWhatOnlyRetainedSnapshotsHold(t *testing.T) {
	got, err := ParseSizes([][]string{
		{"feat", "files", "19", "9099633047"}, {"feat", "snapshots", "7", "63213871671"},
		{"base", "files", "144", "100"}, {"base", "snapshots", "5", "90"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if got["feat"] != (Size{Files: 19, Bytes: 9099633047, Retained: 54114238624}) || got["base"].Retained != 0 {
		t.Errorf("sizes %+v", got)
	}
	for _, bad := range [][]string{{"x", "files", "1"}, {"x", "files", "a", "1"}} {
		if _, err := ParseSizes([][]string{bad}); err == nil {
			t.Errorf("%v parsed", bad)
		}
	}
}

type fakeAthena struct {
	sql  string
	rows [][]string
	fail bool
}

func (f *fakeAthena) StartQueryExecution(_ context.Context, in *athena.StartQueryExecutionInput, _ ...func(*athena.Options)) (*athena.StartQueryExecutionOutput, error) {
	f.sql = aws.ToString(in.QueryString)
	return &athena.StartQueryExecutionOutput{QueryExecutionId: aws.String("q1")}, nil
}

func (f *fakeAthena) GetQueryExecution(context.Context, *athena.GetQueryExecutionInput, ...func(*athena.Options)) (*athena.GetQueryExecutionOutput, error) {
	state := athenatypes.QueryExecutionStateSucceeded
	if f.fail {
		state = athenatypes.QueryExecutionStateFailed
	}
	return &athena.GetQueryExecutionOutput{QueryExecution: &athenatypes.QueryExecution{
		Status: &athenatypes.QueryExecutionStatus{State: state}, Statistics: &athenatypes.QueryExecutionStatistics{DataScannedInBytes: aws.Int64(1)}}}, nil
}

func (f *fakeAthena) GetQueryResults(context.Context, *athena.GetQueryResultsInput, ...func(*athena.Options)) (*athena.GetQueryResultsOutput, error) {
	var rows []athenatypes.Row
	for _, r := range append([][]string{{"t", "k", "n", "b"}}, f.rows...) {
		var row athenatypes.Row
		for _, v := range r {
			row.Data = append(row.Data, athenatypes.Datum{VarCharValue: aws.String(v)})
		}
		rows = append(rows, row)
	}
	return &athena.GetQueryResultsOutput{ResultSet: &athenatypes.ResultSet{Rows: rows}}, nil
}

func noSleep(context.Context, time.Duration) error { return nil }

func TestAthenaSizesRunsOneQuery(t *testing.T) {
	f := &fakeAthena{rows: [][]string{{"ds_a", "files", "2", "50"}, {"ds_a", "snapshots", "3", "80"}}}
	a := AthenaSizes{Runner: athenarun.Runner{Client: f, Sleep: noSleep, Polls: 3}, Workgroup: "wg", Catalog: "cat"}
	got, err := a.Sizes(t.Context(), []string{"ds_a"})
	if err != nil || got["ds_a"] != (Size{Files: 2, Bytes: 50, Retained: 30}) {
		t.Fatalf("sizes %+v, %v", got, err)
	}
	none, err := a.Sizes(t.Context(), nil)
	if err != nil || len(none) != 0 {
		t.Errorf("no tables read %v, %v", none, err)
	}
	f.fail = true
	if _, err := a.Sizes(t.Context(), []string{"ds_a"}); err == nil {
		t.Error("a failed query gave sizes")
	}
}

type fakeS3 struct {
	pages map[string][][]int64
	fail  bool
}

func (f *fakeS3) ListObjectsV2(_ context.Context, in *s3.ListObjectsV2Input, _ ...func(*s3.Options)) (*s3.ListObjectsV2Output, error) {
	if f.fail {
		return nil, errors.New("denied")
	}
	pages := f.pages[aws.ToString(in.Prefix)]
	i := 0
	if in.ContinuationToken != nil {
		if _, err := fmt.Sscan(aws.ToString(in.ContinuationToken), &i); err != nil {
			return nil, err
		}
	}
	out := &s3.ListObjectsV2Output{}
	if i < len(pages) {
		for _, n := range pages[i] {
			out.Contents = append(out.Contents, s3types.Object{Size: aws.Int64(n)})
		}
	}
	if i+1 < len(pages) {
		out.IsTruncated, out.NextContinuationToken = aws.Bool(true), aws.String(fmt.Sprint(i+1))
	}
	return out, nil
}

func TestPrefixBytesSumsEveryPage(t *testing.T) {
	f := &fakeS3{pages: map[string][][]int64{"imports/a/": {{1, 2}, {3}}}}
	p := S3Prefixes{Client: f, Bucket: "landing"}
	if n, err := p.PrefixBytes(t.Context(), "imports/a/"); err != nil || n != 6 {
		t.Errorf("bytes %d, %v", n, err)
	}
	f.fail = true
	if _, err := p.PrefixBytes(t.Context(), "imports/a/"); err == nil {
		t.Error("a refused list gave bytes")
	}
}
