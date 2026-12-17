package dataset

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
)

const (
	MinPartSize     = int64(64) << 20
	MaxParts        = 10_000
	MaxPartsPerCall = 100
	PartURLTTL      = time.Hour
	DefaultMaxBytes = int64(1) << 40
)

var ErrNoMultipart = errors.New("the version is not waiting for an upload in parts")

// MultipartUpload is an S3 multipart upload a version waits for: the key, the planned part size and count.
type MultipartUpload struct {
	ID        string
	Key       string
	Size      int64
	PartSize  int64
	PartCount int
}

// Part is one uploaded part, as the client reports it or as S3 lists it.
type Part struct {
	Number int
	ETag   string
	Size   int64
}

type PartURL struct {
	Number int
	URL    string
}

type Multipart interface {
	StartUpload(ctx context.Context, key string) (string, error)
	PresignPart(ctx context.Context, key, uploadID string, part int, ttl time.Duration) (string, error)
	ListParts(ctx context.Context, key, uploadID string) ([]Part, error)
	CompleteUpload(ctx context.Context, key, uploadID string, parts []Part) error
	AbortUpload(ctx context.Context, key, uploadID string) error
}

type PendingFailer interface {
	FailPendingVersion(ctx context.Context, id string, version int, reason string, now time.Time) error
}

// PlanParts is max(64 MiB, size/10,000) rounded up to a whole MiB, and the parts that size gives.
func PlanParts(size int64) (partSize int64, count int) {
	const mib = int64(1) << 20
	need := (size + MaxParts - 1) / MaxParts
	partSize = max(MinPartSize, (need+mib-1)/mib*mib)
	return partSize, int((size + partSize - 1) / partSize)
}

func (m MultipartUpload) plannedSize(part int) int64 {
	if part < m.PartCount {
		return m.PartSize
	}
	return m.Size - int64(m.PartCount-1)*m.PartSize
}

// RegisterMultipartDataset registers the next version of a dataset whose file is over 1 GiB and opens its S3 multipart upload.
func RegisterMultipartDataset(ctx context.Context, repo Repository, m Multipart, req Registration, maxBytes int64, now time.Time) (Dataset, error) {
	if err := ValidateRegistration(req); err != nil {
		return Dataset{}, err
	}
	if req.Size <= MaxUploadBytes || req.Size > maxBytes {
		return Dataset{}, &FieldError{Field: "size", Reason: fmt.Sprintf("an upload in parts takes more than %d and at most %d bytes", MaxUploadBytes, maxBytes)}
	}
	version, err := chooseNextVersion(ctx, repo, req.ID)
	if err != nil {
		return Dataset{}, err
	}
	key := UploadKey(req.ID, version, req.FileName)
	uploadID, err := m.StartUpload(ctx, key)
	if err != nil {
		return Dataset{}, fmt.Errorf("register dataset %s: %w", req.ID, err)
	}
	partSize, count := PlanParts(req.Size)
	d := Dataset{
		ID: req.ID, Version: version, Format: req.Format, FileName: req.FileName, Status: StatusPendingUpload,
		Table: TableName(req.ID), CreatedAt: now.UTC(), UpdatedAt: now.UTC(),
		Multipart: &MultipartUpload{ID: uploadID, Key: key, Size: req.Size, PartSize: partSize, PartCount: count},
	}
	if err := repo.PutDatasetVersion(ctx, d); err != nil {
		return Dataset{}, errors.Join(fmt.Errorf("register dataset %s: %w", req.ID, err), m.AbortUpload(ctx, key, uploadID))
	}
	return d, nil
}

func readPendingMultipart(ctx context.Context, repo Repository, id string, version int) (Dataset, error) {
	if err := ValidateDatasetID(id); err != nil {
		return Dataset{}, err
	}
	d, err := repo.GetDatasetVersion(ctx, id, version)
	if err != nil {
		return Dataset{}, fmt.Errorf("read the upload of %s version %d: %w", id, version, err)
	}
	if d.Status != StatusPendingUpload || d.Multipart == nil {
		return Dataset{}, &StatusError{ID: id, Version: version, Status: d.Status, Err: ErrNoMultipart}
	}
	return d, nil
}

// PresignParts signs one UploadPart URL per part number, at most 100 per call, each valid for an hour.
func PresignParts(ctx context.Context, repo Repository, m Multipart, id string, version int, numbers []int, now time.Time) ([]PartURL, time.Time, error) {
	if len(numbers) == 0 || len(numbers) > MaxPartsPerCall {
		return nil, time.Time{}, &FieldError{Field: "partNumbers", Reason: fmt.Sprintf("must hold 1 to %d part numbers", MaxPartsPerCall)}
	}
	d, err := readPendingMultipart(ctx, repo, id, version)
	if err != nil {
		return nil, time.Time{}, err
	}
	urls := make([]PartURL, 0, len(numbers))
	for _, n := range numbers {
		if n < 1 || n > d.Multipart.PartCount {
			return nil, time.Time{}, &FieldError{Field: "partNumbers", Reason: fmt.Sprintf("part %d is not between 1 and %d", n, d.Multipart.PartCount)}
		}
		url, err := m.PresignPart(ctx, d.Multipart.Key, d.Multipart.ID, n, PartURLTTL)
		if err != nil {
			return nil, time.Time{}, fmt.Errorf("sign part %d of %s version %d: %w", n, id, version, err)
		}
		urls = append(urls, PartURL{Number: n, URL: url})
	}
	return urls, now.Add(PartURLTTL).UTC(), nil
}

// ReadUploadedParts lists the parts S3 holds, so a client that restarts uploads only the missing ones.
func ReadUploadedParts(ctx context.Context, repo Repository, m Multipart, id string, version int) (Dataset, []Part, error) {
	d, err := readPendingMultipart(ctx, repo, id, version)
	if err != nil {
		return Dataset{}, nil, err
	}
	parts, err := m.ListParts(ctx, d.Multipart.Key, d.Multipart.ID)
	if err != nil {
		return Dataset{}, nil, fmt.Errorf("list the parts of %s version %d: %w", id, version, err)
	}
	return d, parts, nil
}

// CompleteMultipart checks the client's parts 1 to n against ListParts and completes the upload with the client's list.
func CompleteMultipart(ctx context.Context, repo Repository, m Multipart, id string, version int, parts []Part) error {
	d, listed, err := ReadUploadedParts(ctx, repo, m, id, version)
	if err != nil {
		return err
	}
	if err := checkParts(*d.Multipart, parts, listed); err != nil {
		return err
	}
	if err := m.CompleteUpload(ctx, d.Multipart.Key, d.Multipart.ID, parts); err != nil {
		return fmt.Errorf("complete the upload of %s version %d: %w", id, version, err)
	}
	return nil
}

func checkParts(up MultipartUpload, sent, listed []Part) error {
	if len(sent) != up.PartCount {
		return &FieldError{Field: "parts", Reason: fmt.Sprintf("must list parts 1 to %d, got %d", up.PartCount, len(sent))}
	}
	held := make(map[int]Part, len(listed))
	for _, p := range listed {
		held[p.Number] = p
	}
	for i, p := range sent {
		want := i + 1
		got, ok := held[want]
		switch {
		case p.Number != want:
			return &FieldError{Field: "parts", Reason: fmt.Sprintf("entry %d is part %d, want part %d", i+1, p.Number, want)}
		case !ok:
			return &FieldError{Field: "parts", Reason: fmt.Sprintf("part %d is not uploaded", want)}
		case got.Size != up.plannedSize(want):
			return &FieldError{Field: "parts", Reason: fmt.Sprintf("part %d has %d bytes, want %d", want, got.Size, up.plannedSize(want))}
		case trimETag(got.ETag) != trimETag(p.ETag):
			return &FieldError{Field: "parts", Reason: fmt.Sprintf("part %d has ETag %s in S3, not %s", want, got.ETag, p.ETag)}
		}
	}
	return nil
}

func trimETag(s string) string { return strings.Trim(s, `"`) }

// AbortMultipart drops the uploaded parts and fails the version, so the next upload takes a new version.
func AbortMultipart(ctx context.Context, repo Repository, m Multipart, f PendingFailer, id string, version int, now time.Time) error {
	d, err := readPendingMultipart(ctx, repo, id, version)
	if err != nil {
		return err
	}
	if err := m.AbortUpload(ctx, d.Multipart.Key, d.Multipart.ID); err != nil {
		return fmt.Errorf("abort the upload of %s version %d: %w", id, version, err)
	}
	return f.FailPendingVersion(ctx, id, version, "the upload was cancelled", now)
}
