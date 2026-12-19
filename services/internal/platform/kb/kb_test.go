package kb

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"

	"github.com/quannh0308/ceap/services/internal/understand/askceap"
)

type fakeHTTP struct {
	reqs   []*http.Request
	bodies []string
	codes  []int
	reply  string
}

func (f *fakeHTTP) Do(r *http.Request) (*http.Response, error) {
	b, _ := io.ReadAll(r.Body)
	f.reqs, f.bodies = append(f.reqs, r), append(f.bodies, string(b))
	code := http.StatusOK
	if len(f.codes) > 0 {
		code, f.codes = f.codes[0], f.codes[1:]
	}
	return &http.Response{StatusCode: code, Body: io.NopCloser(strings.NewReader(f.reply))}, nil
}

func client(f *fakeHTTP) *Client {
	return &Client{HTTP: f, Credentials: aws.NewCredentialsCache(credentials.NewStaticCredentialsProvider("AKID", "SECRET", "")), Region: "us-east-1",
		KB: "KB12345678", DataSource: "DS12345678", Now: func() time.Time { return time.Date(2026, 12, 19, 0, 0, 0, 0, time.UTC) }}
}

func TestRetrieveFiltersOnTheDatasetsInTheStoreAndReadsTheMetadata(t *testing.T) {
	f := &fakeHTTP{reply: `{"retrievalResults":[{"content":{"text":"Column fare"},"metadata":{"dataset":"rides","version":4,"kind":"column","read":["rides","zones"]}}]}`}
	got, err := client(f).Retrieve(context.Background(), "fares", []string{"rides", "zones"}, 12)
	if err != nil || len(got) != 1 || got[0].Meta.Version != 4 || strings.Join(got[0].Meta.Read, ",") != "rides,zones" {
		t.Fatalf("%+v %v", got, err)
	}
	r := f.reqs[0]
	if r.URL.String() != "https://bedrock-agent-runtime.us-east-1.amazonaws.com/knowledgebases/KB12345678/retrieve" || !strings.Contains(r.Header.Get("Authorization"), "/bedrock/aws4_request") {
		t.Fatalf("%s %s", r.URL, r.Header.Get("Authorization"))
	}
	if !strings.Contains(f.bodies[0], `"filter":{"in":{"key":"dataset","value":["rides","zones"]}}`) || !strings.Contains(f.bodies[0], `"numberOfResults":12`) {
		t.Fatalf("body %s", f.bodies[0])
	}
}

func TestWriteSendsPagesOf10AndRetriesAThrottledPage(t *testing.T) {
	f := &fakeHTTP{codes: []int{http.StatusTooManyRequests, http.StatusAccepted, http.StatusAccepted}, reply: `{}`}
	var es []askceap.Entry
	for range 15 {
		es = append(es, askceap.Entry{ID: "e", Text: "t", Meta: askceap.Meta{Dataset: "rides", Read: []string{"rides"}, Version: 2, Kind: "column"}})
	}
	if err := client(f).Write(context.Background(), es); err != nil || len(f.reqs) != 3 {
		t.Fatalf("%v %d", err, len(f.reqs))
	}
	var body struct {
		Documents []map[string]any `json:"documents"`
	}
	_ = json.Unmarshal([]byte(f.bodies[1]), &body)
	if len(body.Documents) != 10 || !strings.Contains(f.bodies[1], `"stringListValue":["rides"]`) || !strings.Contains(f.bodies[1], `"numberValue":2`) || f.reqs[1].Method != http.MethodPut {
		t.Fatalf("page %s", f.bodies[1])
	}
}

func TestDeleteAndPendingReadDocumentsById(t *testing.T) {
	f := &fakeHTTP{reply: `{"documentDetails":[{"status":"INDEXED"},{"status":"IN_PROGRESS"},{"status":"FAILED"}]}`}
	c := client(f)
	if err := c.Delete(context.Background(), []string{"a", "b"}); err != nil || !strings.HasSuffix(f.reqs[0].URL.Path, "/documents/deleteDocuments") {
		t.Fatalf("%v %s", err, f.reqs[0].URL.Path)
	}
	pending, failed, err := c.Pending(context.Background(), []string{"a", "b", "c"})
	if err != nil || pending != 1 || failed != 1 {
		t.Fatalf("%d %d %v", pending, failed, err)
	}
	f.codes = []int{http.StatusForbidden}
	if err := c.Delete(context.Background(), []string{"a"}); err == nil {
		t.Fatal("a refused call must surface")
	}
}
