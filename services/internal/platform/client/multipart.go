package client

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"slices"
	"sync"
	"time"

	"golang.org/x/sync/errgroup"

	"github.com/quannh0308/ceap/services/internal/platform/client/gen"
)

const (
	PartWorkers  = 4
	PartTries    = 5
	PartsPerCall = 100
	urlMargin    = time.Minute
	retryBase    = time.Second
)

var ErrPartFailed = errors.New("a part did not upload")

func (a *API) PresignParts(ctx context.Context, id string, version int, parts []int) (gen.UploadPartURLs, error) {
	resp, err := a.client.PresignUploadPartsWithResponse(ctx, id, gen.UploadPartsRequest{Version: version, PartNumbers: parts})
	if err != nil {
		return gen.UploadPartURLs{}, fmt.Errorf("sign parts of %s: %w", id, err)
	}
	if resp.JSON200 == nil {
		return gen.UploadPartURLs{}, fmt.Errorf("sign parts of %s: %w", id, pickError(resp.StatusCode(), resp.JSON400, resp.JSON404, resp.JSON409))
	}
	return *resp.JSON200, nil
}

func (a *API) FetchUpload(ctx context.Context, id string, version int) (gen.UploadState, error) {
	resp, err := a.client.GetUploadWithResponse(ctx, id, &gen.GetUploadParams{Version: version})
	if err != nil {
		return gen.UploadState{}, fmt.Errorf("read the upload of %s: %w", id, err)
	}
	if resp.JSON200 == nil {
		return gen.UploadState{}, fmt.Errorf("read the upload of %s: %w", id, pickError(resp.StatusCode(), resp.JSON404, resp.JSON409))
	}
	return *resp.JSON200, nil
}

func (a *API) CompleteUpload(ctx context.Context, id string, version int, parts []gen.UploadedPart) error {
	resp, err := a.client.CompleteUploadWithResponse(ctx, id, gen.UploadComplete{Version: version, Parts: parts})
	if err != nil {
		return fmt.Errorf("complete the upload of %s: %w", id, err)
	}
	if resp.JSON202 == nil {
		return fmt.Errorf("complete the upload of %s: %w", id, pickError(resp.StatusCode(), resp.JSON400, resp.JSON404, resp.JSON409))
	}
	return nil
}

func (a *API) AbortUpload(ctx context.Context, id string, version int) error {
	resp, err := a.client.AbortUploadWithResponse(ctx, id, &gen.AbortUploadParams{Version: version})
	if err != nil {
		return fmt.Errorf("cancel the upload of %s: %w", id, err)
	}
	if resp.StatusCode() != http.StatusNoContent {
		return fmt.Errorf("cancel the upload of %s: %w", id, pickError(resp.StatusCode(), resp.JSON404, resp.JSON409))
	}
	return nil
}

type PartAPI interface {
	PresignParts(ctx context.Context, id string, version int, parts []int) (gen.UploadPartURLs, error)
	FetchUpload(ctx context.Context, id string, version int) (gen.UploadState, error)
	CompleteUpload(ctx context.Context, id string, version int, parts []gen.UploadedPart) error
}

// PartUploader puts the parts of a file a few at a time, retries each part, renews URLs that expire,
// and resumes from the parts S3 already holds. Parts stream from the file, so memory stays flat.
type PartUploader struct {
	API      PartAPI
	Doer     gen.HttpRequestDoer
	Clock    Clock
	Workers  int
	Tries    int
	Progress func(done, total int)
}

type partURL struct {
	url     string
	expires time.Time
}

type partRun struct {
	u       PartUploader
	id      string
	version int
	up      gen.MultipartUpload
	file    io.ReaderAt

	mu      sync.Mutex
	signing sync.Mutex
	urls    map[int]partURL
	etags   map[int]string
}

func (u PartUploader) Upload(ctx context.Context, id string, version int, file io.ReaderAt) error {
	state, err := u.API.FetchUpload(ctx, id, version)
	if err != nil {
		return err
	}
	r := &partRun{u: u, id: id, version: version, up: state.Multipart, file: file, urls: map[int]partURL{}, etags: map[int]string{}}
	for _, p := range state.Parts {
		if p.Size != nil && *p.Size == r.size(p.Part) {
			r.etags[p.Part] = p.Etag
		}
	}
	var todo []int
	for n := 1; n <= r.up.PartCount; n++ {
		if _, ok := r.etags[n]; !ok {
			todo = append(todo, n)
		}
	}
	if err := r.putAll(ctx, todo); err != nil {
		return err
	}
	parts := make([]gen.UploadedPart, r.up.PartCount)
	for i := range parts {
		parts[i] = gen.UploadedPart{Part: i + 1, Etag: r.etags[i+1]}
	}
	return u.API.CompleteUpload(ctx, id, version, parts)
}

func (r *partRun) size(part int) int64 {
	if part < r.up.PartCount {
		return r.up.PartSize
	}
	return r.up.Size - int64(r.up.PartCount-1)*r.up.PartSize
}

func (r *partRun) putAll(ctx context.Context, todo []int) error {
	jobs := make(chan int, len(todo))
	for _, n := range todo {
		jobs <- n
	}
	close(jobs)
	g, ctx := errgroup.WithContext(ctx)
	for range max(1, r.u.Workers) {
		g.Go(func() error {
			for n := range jobs {
				if err := r.putWithRetry(ctx, n); err != nil {
					return err
				}
				r.report()
			}
			return nil
		})
	}
	return g.Wait()
}

func (r *partRun) report() {
	if r.u.Progress == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.u.Progress(len(r.etags), r.up.PartCount)
}

func (r *partRun) putWithRetry(ctx context.Context, n int) error {
	var last error
	var refused string
	for try := range max(1, r.u.Tries) {
		if try > 0 {
			wait := retryBase << (try - 1)
			if err := r.u.Clock.Sleep(ctx, wait/2+rand.N(wait)); err != nil {
				return err
			}
		}
		url, err := r.readURL(ctx, n, refused)
		if err != nil {
			return err
		}
		etag, err := r.put(ctx, n, url)
		if err == nil {
			r.mu.Lock()
			r.etags[n] = etag
			r.mu.Unlock()
			return nil
		}
		last, refused = err, ""
		if errors.Is(err, errExpired) {
			refused = url
		}
	}
	return fmt.Errorf("%w: part %d of %s after %d tries: %w", ErrPartFailed, n, r.id, max(1, r.u.Tries), last)
}

var errExpired = errors.New("the part URL is refused")

// readURL takes the part's signed URL, signing the next 100 missing parts when it has none, the one it has
// was refused, or it is about to expire. One signing runs at a time, so parallel parts share one call.
func (r *partRun) readURL(ctx context.Context, n int, refused string) (string, error) {
	if url, ok := r.cachedURL(n, refused); ok {
		return url, nil
	}
	r.signing.Lock()
	defer r.signing.Unlock()
	if url, ok := r.cachedURL(n, refused); ok {
		return url, nil
	}
	signed, err := r.u.API.PresignParts(ctx, r.id, r.version, r.nextBatch(n))
	if err != nil {
		return "", err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, s := range signed.Urls {
		r.urls[s.Part] = partURL{url: s.Url, expires: signed.ExpiresAt}
	}
	got, ok := r.urls[n]
	if !ok {
		return "", fmt.Errorf("sign part %d of %s: the API returned no URL for it", n, r.id)
	}
	return got.url, nil
}

func (r *partRun) cachedURL(n int, refused string) (string, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	got, ok := r.urls[n]
	return got.url, ok && got.url != refused && r.u.Clock.Now().Add(urlMargin).Before(got.expires)
}

// nextBatch is part n and the first missing parts that hold no valid URL, at most 100 in all.
func (r *partRun) nextBatch(n int) []int {
	r.mu.Lock()
	defer r.mu.Unlock()
	batch := []int{n}
	for m := 1; m <= r.up.PartCount && len(batch) < PartsPerCall; m++ {
		_, done := r.etags[m]
		got, signed := r.urls[m]
		if m != n && !done && (!signed || !r.u.Clock.Now().Add(urlMargin).Before(got.expires)) {
			batch = append(batch, m)
		}
	}
	slices.Sort(batch)
	return batch
}

func (r *partRun) put(ctx context.Context, n int, url string) (string, error) {
	size := r.size(n)
	body := io.NewSectionReader(r.file, int64(n-1)*r.up.PartSize, size)
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, url, body)
	if err != nil {
		return "", fmt.Errorf("put part %d: %w", n, err)
	}
	req.ContentLength = size
	resp, err := r.u.Doer.Do(req)
	if err != nil {
		return "", fmt.Errorf("put part %d: %w", n, err)
	}
	defer resp.Body.Close()
	detail, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
	switch {
	case resp.StatusCode == http.StatusForbidden:
		return "", fmt.Errorf("put part %d: %w: %s", n, errExpired, detail)
	case resp.StatusCode/100 != 2:
		return "", fmt.Errorf("put part %d: %w %d: %s", n, ErrUnexpectedStatus, resp.StatusCode, detail)
	case resp.Header.Get("ETag") == "":
		return "", fmt.Errorf("put part %d: S3 sent no ETag", n)
	}
	return resp.Header.Get("ETag"), nil
}
