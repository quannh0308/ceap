// Command uploadproof is a test Lambda for the upload in parts: it generates a large CSV as it reads and sends it
// through the CEAP API, so no data file exists on any host. It runs only when a person invokes it on a dev stage.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"time"

	"github.com/aws/aws-lambda-go/lambda"

	"github.com/quannh0308/ceap/services/internal/platform/client"
	"github.com/quannh0308/ceap/services/internal/platform/client/gen"
)

const (
	header     = "trip_id,pickup_day,zone,vendor,passengers,distance_km,fare,tip,payment,note\n"
	rowWidth   = 200
	abortParts = 2
)

var errBadEvent = errors.New("the event needs apiUrl, token, id and bytes")

type event struct {
	APIURL string `json:"apiUrl"`
	Token  string `json:"token"`
	ID     string `json:"id"`
	Bytes  int64  `json:"bytes"`
	Abort  bool   `json:"abort"`
}

type result struct {
	ID        string  `json:"id"`
	Version   int     `json:"version"`
	Bytes     int64   `json:"bytes"`
	Rows      int64   `json:"rows"`
	PartSize  int64   `json:"partSize"`
	PartCount int     `json:"partCount"`
	Seconds   float64 `json:"seconds"`
	Held      int     `json:"heldBeforeAbort,omitempty"`
	After     string  `json:"afterAbort,omitempty"`
}

// trips is a CSV of fixed-width rows made from the row number, read at any offset without holding the file.
type trips struct{ rows int64 }

func newTrips(atLeast int64) trips {
	return trips{rows: (atLeast - int64(len(header)) + rowWidth - 1) / rowWidth}
}

func (t trips) size() int64 { return int64(len(header)) + t.rows*rowWidth }

func (t trips) ReadAt(p []byte, off int64) (int, error) {
	if off >= t.size() {
		return 0, io.EOF
	}
	row := make([]byte, 0, rowWidth)
	n := 0
	for n < len(p) && off < t.size() {
		if off < int64(len(header)) {
			c := copy(p[n:], header[off:])
			n, off = n+c, off+int64(c)
			continue
		}
		i, at := (off-int64(len(header)))/rowWidth, (off-int64(len(header)))%rowWidth
		row = appendRow(row[:0], i)
		c := copy(p[n:], row[at:])
		n, off = n+c, off+int64(c)
	}
	if n < len(p) {
		return n, io.EOF
	}
	return n, nil
}

var payments = []string{"card", "cash", "app_", "none"}

func appendRow(b []byte, i int64) []byte {
	h := uint64(i)*0x9E3779B97F4A7C15 + 0x632BE59BD9B4E019
	day := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC).AddDate(0, 0, int(i%365))
	b = appendPadded(b, uint64(i), 12)
	b = append(b, ',')
	b = day.AppendFormat(b, "2006-01-02")
	b = append(b, ',')
	b = appendPadded(b, h%265, 3)
	b = append(b, ',')
	b = appendPadded(b, h>>8%3+1, 1)
	b = append(b, ',')
	b = appendPadded(b, h>>12%6+1, 1)
	b = append(b, ',')
	b = appendCents(b, h>>16%5000, 5)
	b = append(b, ',')
	b = appendCents(b, h>>28%20000, 6)
	b = append(b, ',')
	b = appendCents(b, h>>40%3000, 5)
	b = append(b, ',')
	b = append(b, payments[h>>52%4]...)
	b = append(b, ',')
	for len(b) < rowWidth-1 {
		b = append(b, 'a'+byte((uint64(len(b))+h)%26))
	}
	return append(b, '\n')
}

func appendPadded(b []byte, v uint64, width int) []byte {
	s := strconv.FormatUint(v, 10)
	for range width - len(s) {
		b = append(b, '0')
	}
	return append(b, s...)
}

func appendCents(b []byte, cents uint64, width int) []byte {
	b = appendPadded(b, cents/100, width-3)
	b = append(b, '.')
	return appendPadded(b, cents%100, 2)
}

type clock struct{}

func (clock) Now() time.Time { return time.Now() }

func (clock) Sleep(ctx context.Context, d time.Duration) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(d):
		return nil
	}
}

func handle(ctx context.Context, e event) (result, error) {
	if e.APIURL == "" || e.Token == "" || e.ID == "" || e.Bytes < 1 {
		return result{}, errBadEvent
	}
	api, err := client.NewAPI(http.DefaultClient, e.APIURL, e.Token)
	if err != nil {
		return result{}, err
	}
	file := newTrips(e.Bytes)
	size := file.size()
	started := time.Now()
	reg, err := api.RegisterDataset(ctx, gen.DatasetRegistration{Id: e.ID, Format: gen.Csv, FileName: "trips.csv", Size: &size})
	if err != nil {
		return result{}, err
	}
	if reg.Multipart == nil {
		return result{}, fmt.Errorf("dataset %s version %d: the API did not open an upload in parts", e.ID, reg.Version)
	}
	out := result{ID: e.ID, Version: reg.Version, Bytes: size, Rows: file.rows, PartSize: reg.Multipart.PartSize, PartCount: reg.Multipart.PartCount}
	if e.Abort {
		return abortAfterParts(ctx, api, http.DefaultClient, out, file)
	}
	u := client.PartUploader{API: api, Doer: http.DefaultClient, Clock: clock{}, Workers: client.PartWorkers, Tries: client.PartTries}
	if err := u.Upload(ctx, e.ID, reg.Version, file); err != nil {
		return out, err
	}
	out.Seconds = time.Since(started).Seconds()
	return out, nil
}

// abortAfterParts puts the first parts, checks S3 holds them, cancels the upload and reads it again.
func abortAfterParts(ctx context.Context, api *client.API, doer gen.HttpRequestDoer, out result, file trips) (result, error) {
	numbers := make([]int, abortParts)
	for i := range numbers {
		numbers[i] = i + 1
	}
	signed, err := api.PresignParts(ctx, out.ID, out.Version, numbers)
	if err != nil {
		return out, err
	}
	for _, s := range signed.Urls {
		body := io.NewSectionReader(file, int64(s.Part-1)*out.PartSize, out.PartSize)
		req, err := http.NewRequestWithContext(ctx, http.MethodPut, s.Url, body)
		if err != nil {
			return out, err
		}
		req.ContentLength = out.PartSize
		resp, err := doer.Do(req)
		if err != nil {
			return out, err
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return out, fmt.Errorf("put part %d: status %d", s.Part, resp.StatusCode)
		}
	}
	state, err := api.FetchUpload(ctx, out.ID, out.Version)
	if err != nil {
		return out, err
	}
	out.Held = len(state.Parts)
	if err := api.AbortUpload(ctx, out.ID, out.Version); err != nil {
		return out, err
	}
	_, err = api.FetchUpload(ctx, out.ID, out.Version)
	out.After = fmt.Sprint(err)
	return out, nil
}

func main() { lambda.Start(handle) }
