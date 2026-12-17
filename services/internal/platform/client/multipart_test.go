package client

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/quannh0308/ceap/services/internal/platform/client/gen"
)

type syncClock struct {
	mu     sync.Mutex
	now    time.Time
	sleeps []time.Duration
}

func (c *syncClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *syncClock) Sleep(_ context.Context, d time.Duration) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.sleeps = append(c.sleeps, d)
	return nil
}

type fakePartAPI struct {
	mu        sync.Mutex
	state     gen.UploadState
	signed    [][]int
	expires   time.Time
	completed []gen.UploadedPart
}

func (f *fakePartAPI) PresignParts(_ context.Context, _ string, _ int, parts []int) (gen.UploadPartURLs, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.signed = append(f.signed, parts)
	out := gen.UploadPartURLs{ExpiresAt: f.expires}
	for _, n := range parts {
		out.Urls = append(out.Urls, gen.UploadPartURL{Part: n, Url: fmt.Sprintf("https://landing/part?n=%d&sig=%d", n, len(f.signed))})
	}
	return out, nil
}

func (f *fakePartAPI) FetchUpload(context.Context, string, int) (gen.UploadState, error) {
	return f.state, nil
}

func (f *fakePartAPI) CompleteUpload(_ context.Context, _ string, _ int, parts []gen.UploadedPart) error {
	f.completed = parts
	return nil
}

// fakeS3 answers part PUTs: it keeps each body and fails the first tries of some parts with a status.
type fakeS3 struct {
	mu       sync.Mutex
	fail     map[int][]int
	bodies   map[int][]byte
	urls     map[int][]string
	inFlight int
	peak     int
}

func (s *fakeS3) Do(req *http.Request) (*http.Response, error) {
	n, _ := strconv.Atoi(req.URL.Query().Get("n"))
	s.mu.Lock()
	s.inFlight++
	s.peak = max(s.peak, s.inFlight)
	s.urls[n] = append(s.urls[n], req.URL.String())
	var status int
	if len(s.fail[n]) > 0 {
		status, s.fail[n] = s.fail[n][0], s.fail[n][1:]
	}
	s.mu.Unlock()
	body, _ := io.ReadAll(req.Body)
	time.Sleep(time.Millisecond)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.inFlight--
	if status != 0 {
		return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader("no")), Header: http.Header{}}, nil
	}
	if int64(len(body)) != req.ContentLength {
		return nil, fmt.Errorf("part %d sent %d bytes, length %d", n, len(body), req.ContentLength)
	}
	s.bodies[n] = body
	h := http.Header{}
	h.Set("ETag", fmt.Sprintf(`"etag-%d"`, n))
	return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader("")), Header: h}, nil
}

func newFakeS3() *fakeS3 {
	return &fakeS3{fail: map[int][]int{}, bodies: map[int][]byte{}, urls: map[int][]string{}}
}

func testFile(size int) []byte {
	b := make([]byte, size)
	for i := range b {
		b[i] = byte(i % 251)
	}
	return b
}

func newUpload(file []byte, partSize int64, held ...gen.UploadedPart) *fakePartAPI {
	count := int((int64(len(file)) + partSize - 1) / partSize)
	up := gen.MultipartUpload{UploadId: "up", Key: "uploads/big/1/big.csv", Size: int64(len(file)), PartSize: partSize, PartCount: count}
	return &fakePartAPI{state: gen.UploadState{Id: "big", Version: 1, Multipart: up, Parts: held}, expires: time.Date(2026, 12, 17, 7, 0, 0, 0, time.UTC)}
}

func run(t *testing.T, api *fakePartAPI, s3 *fakeS3, file []byte) (*syncClock, error) {
	t.Helper()
	clock := &syncClock{now: time.Date(2026, 12, 17, 6, 0, 0, 0, time.UTC)}
	u := PartUploader{API: api, Doer: s3, Clock: clock, Workers: PartWorkers, Tries: PartTries}
	return clock, u.Upload(context.Background(), "big", 1, bytes.NewReader(file))
}

func TestPartUploaderPutsEveryPartFourAtATimeAndCompletesInOrder(t *testing.T) {
	file := testFile(1000)
	api, s3 := newUpload(file, 64), newFakeS3()
	var seen []int
	clock := &syncClock{now: time.Date(2026, 12, 17, 6, 0, 0, 0, time.UTC)}
	var mu sync.Mutex
	u := PartUploader{API: api, Doer: s3, Clock: clock, Workers: PartWorkers, Tries: PartTries,
		Progress: func(done, _ int) { mu.Lock(); seen = append(seen, done); mu.Unlock() }}
	if err := u.Upload(context.Background(), "big", 1, bytes.NewReader(file)); err != nil {
		t.Fatal(err)
	}
	var joined []byte
	for n := 1; n <= 16; n++ {
		joined = append(joined, s3.bodies[n]...)
	}
	if !bytes.Equal(joined, file) || len(s3.bodies[16]) != 40 {
		t.Fatalf("the parts do not join to the file: %d bytes, last %d", len(joined), len(s3.bodies[16]))
	}
	if s3.peak > PartWorkers || s3.peak < 2 {
		t.Fatalf("%d parts in flight at once, want 2 to %d", s3.peak, PartWorkers)
	}
	if len(api.completed) != 16 || api.completed[15] != (gen.UploadedPart{Part: 16, Etag: `"etag-16"`}) || len(seen) != 16 {
		t.Fatalf("completed %+v, progress %v", api.completed, seen)
	}
	if len(api.signed) != 1 || len(api.signed[0]) != 16 {
		t.Fatalf("signed %v, want one call for all 16 parts", api.signed)
	}
}

func TestPartUploaderSignsAtMostAHundredPartsPerCall(t *testing.T) {
	file := testFile(250)
	api := newUpload(file, 1)
	if _, err := run(t, api, newFakeS3(), file); err != nil {
		t.Fatal(err)
	}
	for _, batch := range api.signed {
		if len(batch) > PartsPerCall {
			t.Fatalf("a call signed %d parts", len(batch))
		}
	}
}

func TestPartUploaderRetriesAFailedPartWithBackoff(t *testing.T) {
	file := testFile(300)
	api, s3 := newUpload(file, 100), newFakeS3()
	s3.fail[2] = []int{500, 503}
	clock, err := run(t, api, s3, file)
	if err != nil {
		t.Fatal(err)
	}
	if len(s3.urls[2]) != 3 || len(clock.sleeps) != 2 || clock.sleeps[0] < 500*time.Millisecond || clock.sleeps[1] < time.Second {
		t.Fatalf("part 2 tries %d, sleeps %v", len(s3.urls[2]), clock.sleeps)
	}
	if len(api.completed) != 3 {
		t.Fatalf("completed %+v", api.completed)
	}
}

func TestPartUploaderRenewsARefusedURL(t *testing.T) {
	file := testFile(300)
	api, s3 := newUpload(file, 100), newFakeS3()
	s3.fail[3] = []int{http.StatusForbidden}
	if _, err := run(t, api, s3, file); err != nil {
		t.Fatal(err)
	}
	if len(api.signed) != 2 || api.signed[1][0] != 3 || s3.urls[3][0] == s3.urls[3][1] {
		t.Fatalf("signed %v, part 3 urls %v", api.signed, s3.urls[3])
	}
}

func TestPartUploaderRenewsURLsThatAreAboutToExpire(t *testing.T) {
	file := testFile(300)
	api, s3 := newUpload(file, 100), newFakeS3()
	api.expires = time.Date(2026, 12, 17, 6, 0, 30, 0, time.UTC)
	if _, err := run(t, api, s3, file); err != nil {
		t.Fatal(err)
	}
	if len(api.signed) != 3 {
		t.Fatalf("signed %v, want a fresh URL per part when each expires within a minute", api.signed)
	}
}

func TestPartUploaderResumesFromThePartsS3Holds(t *testing.T) {
	file := testFile(300)
	size := int64(100)
	short := int64(99)
	api, s3 := newUpload(file, 100, gen.UploadedPart{Part: 1, Etag: `"held-1"`, Size: &size}, gen.UploadedPart{Part: 2, Etag: `"short-2"`, Size: &short}), newFakeS3()
	if _, err := run(t, api, s3, file); err != nil {
		t.Fatal(err)
	}
	if _, put := s3.bodies[1]; put || len(s3.bodies) != 2 {
		t.Fatalf("put parts %v, want only 2 and 3", len(s3.bodies))
	}
	if api.completed[0].Etag != `"held-1"` || api.completed[1].Etag != `"etag-2"` {
		t.Fatalf("completed %+v", api.completed)
	}
}

func TestPartUploaderStopsAfterFiveTriesWithoutCompleting(t *testing.T) {
	file := testFile(300)
	api, s3 := newUpload(file, 100), newFakeS3()
	s3.fail[1] = []int{500, 500, 500, 500, 500}
	_, err := run(t, api, s3, file)
	if !errors.Is(err, ErrPartFailed) || !strings.Contains(err.Error(), "part 1 of big after 5 tries") || api.completed != nil {
		t.Fatalf("err = %v, completed %v", err, api.completed)
	}
}
