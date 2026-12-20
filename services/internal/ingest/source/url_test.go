package source

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
)

type fixedResolver []netip.Addr

func (r fixedResolver) LookupNetIP(context.Context, string, string) ([]netip.Addr, error) {
	return r, nil
}

func TestIsPublicRefusesEveryInternalRange(t *testing.T) {
	for _, a := range []string{"10.1.2.3", "172.16.0.1", "192.168.1.1", "127.0.0.1", "169.254.1.1", "100.64.0.1", "::1", "fe80::1", "fd00::1", "0.0.0.0", "::ffff:10.0.0.1", "224.0.0.1"} {
		if IsPublic(netip.MustParseAddr(a)) {
			t.Errorf("%s is public", a)
		}
	}
	for _, a := range []string{"8.8.8.8", "13.32.1.1", "2600:9000::1"} {
		if !IsPublic(netip.MustParseAddr(a)) {
			t.Errorf("%s is not public", a)
		}
	}
}

func TestSafeDialerRefusesAPrivateAnswer(t *testing.T) {
	d := SafeDialer{Resolver: fixedResolver{netip.MustParseAddr("8.8.8.8"), netip.MustParseAddr("10.0.0.5")}, Dialer: &net.Dialer{Timeout: time.Millisecond}}
	if _, err := d.DialContext(context.Background(), "tcp", "files.example.com:443"); !errors.Is(err, ErrPrivateAddress) {
		t.Fatalf("err %v", err)
	}
	if _, err := (SafeDialer{Resolver: fixedResolver{}, Dialer: &net.Dialer{}}).DialContext(context.Background(), "tcp", "x:443"); err == nil || !strings.Contains(err.Error(), "no address") {
		t.Fatalf("empty %v", err)
	}
	if _, err := d.DialContext(context.Background(), "tcp", "no-port"); err == nil {
		t.Fatal("want split error")
	}
}

func TestSafeClientRefusesLoopbackAndPlainRedirects(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://example.com/a.csv", http.StatusFound)
	}))
	defer srv.Close()
	transport, _ := srv.Client().Transport.(*http.Transport)
	safe := NewSafeClient(net.DefaultResolver, transport.Clone())
	if _, err := HeadURL(context.Background(), safe, srv.URL+"/a.csv"); !errors.Is(err, ErrPrivateAddress) {
		t.Fatalf("loopback %v", err)
	}
	if _, err := HeadURL(context.Background(), srv.Client(), "http://example.com/a.csv"); !errors.Is(err, ErrNotHTTPS) {
		t.Fatalf("http %v", err)
	}
	check := safe.CheckRedirect
	req, _ := http.NewRequest(http.MethodGet, "http://example.com", http.NoBody)
	if err := check(req, nil); !errors.Is(err, ErrNotHTTPS) {
		t.Fatalf("redirect %v", err)
	}
	if err := check(req, make([]*http.Request, 4)); err == nil || !strings.Contains(err.Error(), "redirects") {
		t.Fatalf("redirects %v", err)
	}
	req.URL.Scheme = "https"
	if err := check(req, nil); err != nil {
		t.Fatal(err)
	}
}

var content = bytes.Repeat([]byte("ab,c\n"), 1000)

func newFileServer(etag string, ranges bool) *httptest.Server {
	return httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/missing.csv" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("ETag", etag)
		if !ranges {
			w.Header().Set("Accept-Ranges", "none")
			if r.Method == http.MethodHead {
				return
			}
			_, _ = w.Write(content)
			return
		}
		http.ServeContent(w, r, "trips.csv", time.Date(2024, 3, 21, 0, 0, 0, 0, time.UTC), bytes.NewReader(content))
	}))
}

func TestHeadURLReadsLengthRangesAndETag(t *testing.T) {
	srv := newFileServer(`"v1"`, true)
	defer srv.Close()
	r, err := HeadURL(context.Background(), srv.Client(), srv.URL+"/trip-data/trips.csv")
	if err != nil || r.Length != int64(len(content)) || !r.Ranges || r.ETag != `"v1"` || r.LastModified == "" {
		t.Fatalf("remote %+v %v", r, err)
	}
	if _, err := HeadURL(context.Background(), srv.Client(), srv.URL+"/missing.csv"); !errors.Is(err, ErrURLStatus) {
		t.Fatalf("missing %v", err)
	}
	plain := newFileServer(`"v1"`, false)
	defer plain.Close()
	if r, err := HeadURL(context.Background(), plain.Client(), plain.URL+"/a.csv"); err != nil || r.Ranges {
		t.Fatalf("plain %+v %v", r, err)
	}
}

func TestPlanURLSplitsRangedFilesAndStreamsTheRest(t *testing.T) {
	p, err := PlanURL(Remote{URL: "https://x.net/trip-data/yellow_2024-01.parquet", Length: 3*URLPartSize + 1, Ranges: true, ETag: `"e"`}, "tlc", 2)
	if err != nil || len(p.Items) != 4 || p.Completes[0].Parts != 4 || p.Items[3].Size != 1 || p.Items[0].Dest != "imports/tlc/2/data/yellow_2024-01.parquet" {
		t.Fatalf("plan %+v %v", p, err)
	}
	big, _ := PlanURL(Remote{URL: "https://x.net/a.csv", Length: URLMaxBytes, Ranges: true}, "d", 1)
	if len(big.Items) > MaxParts {
		t.Fatalf("%d parts", len(big.Items))
	}
	stream, _ := PlanURL(Remote{URL: "https://x.net/a.csv.gz", Length: 9, LastModified: "Thu"}, "d", 1)
	if len(stream.Items) != 1 || stream.Items[0].Op != "urlstream" || stream.Items[0].Since != "Thu" || len(stream.Completes) != 0 {
		t.Fatalf("stream %+v", stream)
	}
	if _, err := PlanURL(Remote{URL: "https://x.net/a.json", Length: 1}, "d", 1); !errors.Is(err, ErrNoObjects) {
		t.Fatalf("json %v", err)
	}
	if _, err := PlanURL(Remote{URL: "https://x.net/a.csv", Length: URLMaxBytes + 1}, "d", 1); !errors.Is(err, ErrURLTooLarge) {
		t.Fatalf("large %v", err)
	}
}

type fakeParts struct {
	parts    map[int32][]byte
	complete *s3.CompleteMultipartUploadInput
	aborted  bool
	err      error
}

func (f *fakeParts) CreateMultipartUpload(context.Context, *s3.CreateMultipartUploadInput, ...func(*s3.Options)) (*s3.CreateMultipartUploadOutput, error) {
	return &s3.CreateMultipartUploadOutput{UploadId: aws.String("u")}, nil
}

func (f *fakeParts) UploadPart(_ context.Context, in *s3.UploadPartInput, _ ...func(*s3.Options)) (*s3.UploadPartOutput, error) {
	body, _ := io.ReadAll(in.Body)
	f.parts[aws.ToInt32(in.PartNumber)] = body
	return &s3.UploadPartOutput{ETag: aws.String("p")}, f.err
}

func (f *fakeParts) CompleteMultipartUpload(_ context.Context, in *s3.CompleteMultipartUploadInput, _ ...func(*s3.Options)) (*s3.CompleteMultipartUploadOutput, error) {
	f.complete = in
	return &s3.CompleteMultipartUploadOutput{}, nil
}

func (f *fakeParts) AbortMultipartUpload(context.Context, *s3.AbortMultipartUploadInput, ...func(*s3.Options)) (*s3.AbortMultipartUploadOutput, error) {
	f.aborted = true
	return &s3.AbortMultipartUploadOutput{}, nil
}

func TestFetcherCopiesARangeAndRefusesAChangedFile(t *testing.T) {
	srv := newFileServer(`"v1"`, true)
	defer srv.Close()
	up := &fakeParts{parts: map[int32][]byte{}}
	f := Fetcher{HTTP: srv.Client(), S3: up, Landing: "l", Account: "a"}
	it := Item{Op: "urlpart", Key: srv.URL + "/trips.csv", ETag: `"v1"`, Dest: "d", Size: 10, Part: 2, Range: "bytes=10-19", UploadID: "u"}
	if err := f.CopyPart(context.Background(), it); err != nil || !bytes.Equal(up.parts[2], content[10:20]) {
		t.Fatalf("part %q %v", up.parts[2], err)
	}
	it.ETag = `"v0"`
	if err := f.CopyPart(context.Background(), it); !errors.Is(err, ErrSourceChanged) {
		t.Fatalf("changed %v", err)
	}
	it.ETag, it.Since, it.Size = "", "Thu, 21 Mar 2024 00:00:00 GMT", 11
	if err := f.CopyPart(context.Background(), it); !errors.Is(err, ErrPartMissing) {
		t.Fatalf("short %v", err)
	}
	it.Size, up.err = 10, errors.New("slow down")
	if err := f.CopyPart(context.Background(), it); err == nil || !strings.Contains(err.Error(), "write part 2") {
		t.Fatalf("write %v", err)
	}
	it.Key = srv.URL + "/missing.csv"
	if err := f.CopyPart(context.Background(), it); !errors.Is(err, ErrURLStatus) {
		t.Fatalf("missing %v", err)
	}
}

func TestFetcherStreamsAFileWithNoRanges(t *testing.T) {
	srv := newFileServer(`"v1"`, false)
	defer srv.Close()
	up := &fakeParts{parts: map[int32][]byte{}}
	f := Fetcher{HTTP: srv.Client(), S3: up}
	if err := f.Stream(context.Background(), Item{Key: srv.URL + "/a.csv", ETag: `"v1"`, Dest: "d"}); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(up.parts[1], content) || len(up.complete.MultipartUpload.Parts) != 1 {
		t.Fatalf("parts %d complete %+v", len(up.parts), up.complete)
	}
	up.err = errors.New("slow down")
	if err := f.Stream(context.Background(), Item{Key: srv.URL + "/a.csv", Dest: "d"}); err == nil || !up.aborted {
		t.Fatalf("abort %v %v", err, up.aborted)
	}
	if err := f.Stream(context.Background(), Item{Key: srv.URL + "/a.csv", ETag: `"v0"`, Dest: "d"}); !errors.Is(err, ErrSourceChanged) {
		t.Fatalf("changed %v", err)
	}
}

func TestCopierRoutesURLItemsAndChecksAURL(t *testing.T) {
	srv := newFileServer(`"v1"`, false)
	defer srv.Close()
	f := newFake()
	up := &fakeParts{parts: map[int32][]byte{}}
	c := newCopier(f)
	c.Fetch = &Fetcher{HTTP: srv.Client(), S3: up}
	web := Source{ID: "tlc", Kind: KindURL, URL: srv.URL + "/trips.csv"}
	got := c.CheckAccess(context.Background(), web)
	if !got.OK || !strings.Contains(got.Problems[0], "no byte ranges") {
		t.Fatalf("check %+v", got)
	}
	listing, err := c.ListSource(context.Background(), web, "tlc", 1)
	if err != nil || listing.Items != 1 || listing.Format != "csv" || listing.Objects != 1 {
		t.Fatalf("listing %+v %v", listing, err)
	}
	if err := c.CopyItems(context.Background(), web, []Item{{Op: "urlstream", Key: web.URL, ETag: `"v1"`, Dest: "imports/tlc/1/data/trips.csv"}}); err != nil || len(up.parts) != 1 {
		t.Fatalf("stream %v", err)
	}
	f.landed["imports/tlc/1/data/trips.csv"] = int64(len(content))
	up.parts = map[int32][]byte{}
	if err := c.CopyItems(context.Background(), web, []Item{{Op: "urlstream", Key: web.URL, Dest: "imports/tlc/1/data/trips.csv", Size: int64(len(content))}}); err != nil || len(up.parts) != 0 {
		t.Fatalf("a landed stream is not copied again: %v", err)
	}
	if err := c.CopyItems(context.Background(), web, []Item{{Op: "urlpart", Key: srv.URL + "/missing.csv"}}); !errors.Is(err, ErrURLStatus) {
		t.Fatalf("part %v", err)
	}
	if got := c.CheckAccess(context.Background(), Source{Kind: KindURL, URL: srv.URL + "/missing.csv"}); got.OK {
		t.Fatalf("missing %+v", got)
	}
	if _, err := c.ListSource(context.Background(), Source{Kind: KindURL, URL: srv.URL + "/missing.csv"}, "tlc", 1); err == nil {
		t.Fatal("want head error")
	}
}

func TestListSourcePlansEveryFileOfAURLList(t *testing.T) {
	srv := newFileServer(`"v1"`, true)
	defer srv.Close()
	f := newFake()
	c := newCopier(f)
	c.Fetch = &Fetcher{HTTP: srv.Client(), S3: &fakeParts{parts: map[int32][]byte{}}}
	web := Source{ID: "tlc", Kind: KindURL, URLs: []string{srv.URL + "/a/2015-01.parquet", srv.URL + "/a/2015-02.parquet"}}
	listing, err := c.ListSource(context.Background(), web, "tlc", 1)
	if err != nil || listing.Objects != 2 || listing.Format != "parquet" || listing.Completes != 2 {
		t.Fatalf("listing %+v %v", listing, err)
	}
	manifest := f.written["imports/tlc/1/_manifest.json"]
	for _, want := range []string{`"files":["s3://landing/imports/tlc/1/data/2015-01.parquet","s3://landing/imports/tlc/1/data/2015-02.parquet"]`, `2015-02.parquet","size"`} {
		if !strings.Contains(manifest, want) {
			t.Fatalf("manifest %s lacks %s", manifest, want)
		}
	}
	mixed := Source{Kind: KindURL, URLs: []string{srv.URL + "/a.parquet", srv.URL + "/b.csv"}}
	if _, err := c.ListSource(context.Background(), mixed, "tlc", 1); !errors.Is(err, ErrMixed) {
		t.Fatalf("mixed %v", err)
	}
}

func TestValidateSourceChecksAURLList(t *testing.T) {
	base := Source{ID: "tlc", Kind: KindURL, Target: TargetIngest}
	many := make([]string, MaxURLs+1)
	for i := range many {
		many[i] = fmt.Sprintf("https://files.example.com/%d.parquet", i)
	}
	for _, tc := range []struct {
		reason string
		edit   func(*Source)
	}{
		{"not both", func(s *Source) {
			s.URL, s.URLs = "https://x.example.com/a.csv", []string{"https://x.example.com/b.csv"}
		}},
		{"at most 1000", func(s *Source) { s.URLs = many }},
		{"one url only", func(s *Source) { s.URLs, s.SHA256 = []string{"https://x.example.com/b.csv"}, strings.Repeat("0", 64) }},
		{"named a.csv", func(s *Source) { s.URLs = []string{"https://x.example.com/1/a.csv", "https://x.example.com/2/a.csv"} }},
		{"https", func(s *Source) { s.URLs = []string{"https://x.example.com/a.csv", "http://x.example.com/b.csv"} }},
	} {
		s := base
		tc.edit(&s)
		if _, err := ValidateSource(s, Stage{}); err == nil || !strings.Contains(err.Error(), tc.reason) {
			t.Errorf("%s: %v", tc.reason, err)
		}
	}
	ok := base
	ok.URLs = many[:3]
	if _, err := ValidateSource(ok, Stage{}); err != nil {
		t.Fatal(err)
	}
}

func TestPlanURLKeepsTheNameOfALinkThatRedirectsToAHash(t *testing.T) {
	r := Remote{URL: "https://cdn.example.net/xet/2f8bba66?sig=1", Asked: "https://example.net/data/part-00.parquet", Length: 9}
	p, err := PlanURL(r, "card", 1)
	if err != nil || len(p.Items) != 1 || p.Items[0].Key != r.URL || !strings.HasSuffix(p.Items[0].Dest, "/part-00.parquet") {
		t.Fatalf("plan %+v %v", p, err)
	}
	if r.FileName() != "part-00.parquet" || (Remote{URL: "https://x.net/a.csv"}).FileName() != "a.csv" {
		t.Fatalf("names %s", r.FileName())
	}
	if _, err := PlanURL(Remote{URL: "https://cdn.example.net/2f8b", Asked: "https://example.net/download?id=3", Length: 1}, "d", 1); !errors.Is(err, ErrNoObjects) {
		t.Fatalf("no name %v", err)
	}
}
