package dataset

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"testing/quick"
	"time"
)

type fakeMultipart struct {
	started   []string
	listed    []Part
	completed []Part
	aborted   []string
	err       error
}

func (f *fakeMultipart) StartUpload(_ context.Context, key string) (string, error) {
	f.started = append(f.started, key)
	return "up-1", f.err
}

func (f *fakeMultipart) PresignPart(_ context.Context, key, id string, part int, ttl time.Duration) (string, error) {
	return fmt.Sprintf("https://landing/%s?uploadId=%s&partNumber=%d&ttl=%s", key, id, part, ttl), f.err
}

func (f *fakeMultipart) ListParts(context.Context, string, string) ([]Part, error) {
	return f.listed, f.err
}

func (f *fakeMultipart) CompleteUpload(_ context.Context, _, _ string, parts []Part) error {
	f.completed = parts
	return f.err
}

func (f *fakeMultipart) AbortUpload(_ context.Context, key, _ string) error {
	f.aborted = append(f.aborted, key)
	return f.err
}

type fakeFailer struct{ reasons []string }

func (f *fakeFailer) FailPendingVersion(_ context.Context, _ string, _ int, reason string, _ time.Time) error {
	f.reasons = append(f.reasons, reason)
	return nil
}

const gib = int64(1) << 30

func TestPlanPartsKeepsWithinTenThousandParts(t *testing.T) {
	for _, c := range []struct {
		size     int64
		partSize int64
		parts    int
	}{
		{gib + 1, 64 << 20, 17},
		{6 * gib, 64 << 20, 96},
		{625 * gib, 64 << 20, 10_000},
		{625*gib + 1, 65 << 20, 9_847},
		{DefaultMaxBytes, 105 << 20, 9_987},
	} {
		partSize, parts := PlanParts(c.size)
		if partSize != c.partSize || parts != c.parts {
			t.Errorf("PlanParts(%d) = %d, %d; want %d, %d", c.size, partSize, parts, c.partSize, c.parts)
		}
	}
}

func TestPlanPartsCoversEveryByteOnce(t *testing.T) {
	property := func(raw uint64) bool {
		size := gib + 1 + int64(raw%uint64(DefaultMaxBytes-gib))
		partSize, parts := PlanParts(size)
		up := MultipartUpload{Size: size, PartSize: partSize, PartCount: parts}
		last := up.plannedSize(parts)
		return parts <= MaxParts && partSize%(1<<20) == 0 && partSize >= MinPartSize &&
			last > 0 && last <= partSize && int64(parts-1)*partSize+last == size
	}
	if err := quick.Check(property, &quick.Config{MaxCount: 2000}); err != nil {
		t.Fatal(err)
	}
}

func registration(size int64) Registration {
	return Registration{ID: "taxi_big", Format: FormatCSV, FileName: "trips.csv", Size: size}
}

func TestRegisterMultipartDatasetOpensTheUpload(t *testing.T) {
	repo, m := &fakeRepo{latest: &Dataset{Version: 2, Status: StatusReady}}, &fakeMultipart{}
	d, err := RegisterMultipartDataset(context.Background(), repo, m, registration(6*gib), DefaultMaxBytes, time.Unix(0, 0))
	if err != nil {
		t.Fatal(err)
	}
	want := MultipartUpload{ID: "up-1", Key: "uploads/taxi_big/3/trips.csv", Size: 6 * gib, PartSize: 64 << 20, PartCount: 96}
	if d.Version != 3 || d.Status != StatusPendingUpload || *d.Multipart != want || len(repo.written) != 1 || m.started[0] != want.Key {
		t.Fatalf("registered %+v %+v, written %d, started %v", d, d.Multipart, len(repo.written), m.started)
	}
}

func TestRegisterMultipartDatasetRefusesSizesOutsideTheRange(t *testing.T) {
	for _, size := range []int64{gib, 2 * gib} {
		_, err := RegisterMultipartDataset(context.Background(), &fakeRepo{}, &fakeMultipart{}, registration(size), 2*gib-1, time.Unix(0, 0))
		var field *FieldError
		if !errors.As(err, &field) || field.Field != "size" {
			t.Errorf("size %d: err = %v", size, err)
		}
	}
}

func TestRegisterMultipartDatasetAbortsWhenTheVersionIsTaken(t *testing.T) {
	m := &fakeMultipart{}
	_, err := RegisterMultipartDataset(context.Background(), &fakeRepo{putErr: ErrVersionTaken}, m, registration(2*gib), DefaultMaxBytes, time.Unix(0, 0))
	if !errors.Is(err, ErrVersionTaken) || len(m.aborted) != 1 {
		t.Fatalf("err = %v, aborted %v", err, m.aborted)
	}
}

func pendingRepo(size int64) *fakeRepo {
	partSize, parts := PlanParts(size)
	up := &MultipartUpload{ID: "up-1", Key: "uploads/taxi_big/1/trips.csv", Size: size, PartSize: partSize, PartCount: parts}
	return &fakeRepo{versions: map[int]Dataset{1: {ID: "taxi_big", Version: 1, Status: StatusPendingUpload, Multipart: up}}}
}

func TestPresignPartsSignsAtMostAHundredForAnHour(t *testing.T) {
	now := time.Date(2026, 12, 17, 6, 0, 0, 0, time.UTC)
	urls, expires, err := PresignParts(context.Background(), pendingRepo(6*gib), &fakeMultipart{}, "taxi_big", 1, []int{1, 96}, now)
	if err != nil {
		t.Fatal(err)
	}
	if len(urls) != 2 || urls[1].Number != 96 || !strings.Contains(urls[1].URL, "partNumber=96&ttl=1h0m0s") || !expires.Equal(now.Add(time.Hour)) {
		t.Fatalf("urls %+v, expires %v", urls, expires)
	}
	many := make([]int, 101)
	for i := range many {
		many[i] = 1
	}
	for _, numbers := range [][]int{nil, many, {0}, {97}} {
		_, _, err := PresignParts(context.Background(), pendingRepo(6*gib), &fakeMultipart{}, "taxi_big", 1, numbers, now)
		var field *FieldError
		if !errors.As(err, &field) || field.Field != "partNumbers" {
			t.Errorf("%v: err = %v", numbers, err)
		}
	}
}

func TestPresignPartsRefusesAVersionThatIsNotWaiting(t *testing.T) {
	repo := &fakeRepo{versions: map[int]Dataset{1: {ID: "taxi_big", Version: 1, Status: StatusIngesting}}}
	_, _, err := PresignParts(context.Background(), repo, &fakeMultipart{}, "taxi_big", 1, []int{1}, time.Unix(0, 0))
	if !errors.Is(err, ErrNoMultipart) {
		t.Fatalf("err = %v", err)
	}
}

func uploadedParts(size int64) []Part {
	partSize, count := PlanParts(size)
	parts := make([]Part, count)
	for i := range parts {
		parts[i] = Part{Number: i + 1, ETag: fmt.Sprintf(`"etag-%d"`, i+1), Size: partSize}
	}
	parts[count-1].Size = size - int64(count-1)*partSize
	return parts
}

func TestCompleteMultipartChecksTheClientListAgainstListParts(t *testing.T) {
	size := 2*gib + 5
	sent := uploadedParts(size)
	for i := range sent {
		sent[i].ETag = strings.Trim(sent[i].ETag, `"`)
	}
	m := &fakeMultipart{listed: uploadedParts(size)}
	if err := CompleteMultipart(context.Background(), pendingRepo(size), m, "taxi_big", 1, sent); err != nil {
		t.Fatal(err)
	}
	if len(m.completed) != 33 || m.completed[32].ETag != "etag-33" {
		t.Fatalf("completed %+v", m.completed)
	}
}

func TestCompleteMultipartRefusesAMissingAShortOrAChangedPart(t *testing.T) {
	size := 2*gib + 5
	cases := map[string]struct {
		edit func(sent, listed []Part) ([]Part, []Part)
		want string
	}{
		"missing in S3": {func(s, l []Part) ([]Part, []Part) { return s, l[1:] }, "part 1 is not uploaded"},
		"short part":    {func(s, l []Part) ([]Part, []Part) { l[4].Size--; return s, l }, "part 5 has 67108863 bytes, want 67108864"},
		"wrong etag":    {func(s, l []Part) ([]Part, []Part) { s[7].ETag = `"other"`; return s, l }, `part 8 has ETag "etag-8" in S3, not "other"`},
		"short list":    {func(s, l []Part) ([]Part, []Part) { return s[:32], l }, "must list parts 1 to 33, got 32"},
		"out of order":  {func(s, l []Part) ([]Part, []Part) { s[0], s[1] = s[1], s[0]; return s, l }, "entry 1 is part 2, want part 1"},
	}
	for name, c := range cases {
		sent, listed := c.edit(uploadedParts(size), uploadedParts(size))
		m := &fakeMultipart{listed: listed}
		err := CompleteMultipart(context.Background(), pendingRepo(size), m, "taxi_big", 1, sent)
		var field *FieldError
		if !errors.As(err, &field) || field.Reason != c.want || m.completed != nil {
			t.Errorf("%s: err = %v, completed %v", name, err, m.completed != nil)
		}
	}
}

func TestReadUploadedPartsListsWhatS3Holds(t *testing.T) {
	listed := uploadedParts(6 * gib)[:10]
	d, parts, err := ReadUploadedParts(context.Background(), pendingRepo(6*gib), &fakeMultipart{listed: listed}, "taxi_big", 1)
	if err != nil || len(parts) != 10 || d.Multipart.PartCount != 96 {
		t.Fatalf("parts %d, %+v, err %v", len(parts), d.Multipart, err)
	}
}

func TestAbortMultipartDropsThePartsAndFailsTheVersion(t *testing.T) {
	m, f := &fakeMultipart{}, &fakeFailer{}
	if err := AbortMultipart(context.Background(), pendingRepo(6*gib), m, f, "taxi_big", 1, time.Unix(0, 0)); err != nil {
		t.Fatal(err)
	}
	if len(m.aborted) != 1 || len(f.reasons) != 1 || f.reasons[0] != "the upload was cancelled" {
		t.Fatalf("aborted %v, reasons %v", m.aborted, f.reasons)
	}
	boom := errors.New("boom")
	if err := AbortMultipart(context.Background(), pendingRepo(6*gib), &fakeMultipart{err: boom}, &fakeFailer{}, "taxi_big", 1, time.Unix(0, 0)); !errors.Is(err, boom) {
		t.Fatalf("err = %v", err)
	}
}
