package source

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
)

// Fetcher moves URL bytes into landing parts; the HTTP client refuses private addresses.
type Fetcher struct {
	HTTP    *http.Client
	S3      PartUploader
	Landing string
	Account string
}

// PartUploader is the part of the S3 client a URL copy writes with.
type PartUploader interface {
	CreateMultipartUpload(ctx context.Context, in *s3.CreateMultipartUploadInput, opts ...func(*s3.Options)) (*s3.CreateMultipartUploadOutput, error)
	UploadPart(ctx context.Context, in *s3.UploadPartInput, opts ...func(*s3.Options)) (*s3.UploadPartOutput, error)
	CompleteMultipartUpload(ctx context.Context, in *s3.CompleteMultipartUploadInput, opts ...func(*s3.Options)) (*s3.CompleteMultipartUploadOutput, error)
	AbortMultipartUpload(ctx context.Context, in *s3.AbortMultipartUploadInput, opts ...func(*s3.Options)) (*s3.AbortMultipartUploadOutput, error)
}

func (f Fetcher) get(ctx context.Context, it Item, rng string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, it.Key, http.NoBody)
	if err != nil {
		return nil, fmt.Errorf("get %s: %w", it.Key, err)
	}
	if rng != "" {
		req.Header.Set("Range", rng)
	}
	if it.ETag != "" {
		req.Header.Set("If-Match", it.ETag)
	} else if it.Since != "" {
		req.Header.Set("If-Unmodified-Since", it.Since)
	}
	resp, err := f.HTTP.Do(req)
	if err != nil {
		return nil, fmt.Errorf("get %s %s: %w", it.Key, rng, err)
	}
	want := http.StatusOK
	if rng != "" {
		want = http.StatusPartialContent
	}
	if resp.StatusCode == http.StatusPreconditionFailed || (it.ETag != "" && resp.Header.Get("ETag") != "" && resp.Header.Get("ETag") != it.ETag) {
		_ = resp.Body.Close()
		return nil, fmt.Errorf("%w: %s", ErrSourceChanged, it.Key)
	}
	if resp.StatusCode != want {
		_ = resp.Body.Close()
		return nil, fmt.Errorf("%w: get %s %s answered %d", ErrURLStatus, it.Key, rng, resp.StatusCode)
	}
	return resp, nil
}

// CopyPart fetches one byte range and writes it as one part with its checksum.
func (f Fetcher) CopyPart(ctx context.Context, it Item) error {
	ctx, cancel := context.WithTimeout(ctx, partFetchTimeout)
	defer cancel()
	resp, err := f.get(ctx, it, it.Range)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, it.Size+1))
	if err != nil {
		return fmt.Errorf("read %s %s: %w", it.Key, it.Range, err)
	}
	if int64(len(body)) != it.Size {
		return fmt.Errorf("%w: %s %s gave %d bytes, want %d", ErrPartMissing, it.Key, it.Range, len(body), it.Size)
	}
	_, err = f.S3.UploadPart(ctx, &s3.UploadPartInput{Bucket: aws.String(f.Landing), Key: aws.String(it.Dest), UploadId: aws.String(it.UploadID),
		PartNumber: aws.Int32(int32(it.Part)), Body: bytes.NewReader(body), ChecksumAlgorithm: types.ChecksumAlgorithmCrc64nvme, ExpectedBucketOwner: aws.String(f.Account)})
	if err != nil {
		return fmt.Errorf("write part %d of %s: %w", it.Part, it.Dest, err)
	}
	return nil
}

// Stream copies a file from a server with no ranges in order, at most StreamMaxBytes, holding one part in memory.
func (f Fetcher) Stream(ctx context.Context, it Item) error {
	resp, err := f.get(ctx, it, "")
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	up, err := f.S3.CreateMultipartUpload(ctx, &s3.CreateMultipartUploadInput{Bucket: aws.String(f.Landing), Key: aws.String(it.Dest),
		ChecksumAlgorithm: types.ChecksumAlgorithmCrc64nvme, ChecksumType: types.ChecksumTypeFullObject, ExpectedBucketOwner: aws.String(f.Account)})
	if err != nil {
		return fmt.Errorf("open the upload of %s: %w", it.Dest, err)
	}
	parts, err := f.streamParts(ctx, resp.Body, it, aws.ToString(up.UploadId))
	if err == nil {
		_, err = f.S3.CompleteMultipartUpload(ctx, &s3.CompleteMultipartUploadInput{Bucket: aws.String(f.Landing), Key: aws.String(it.Dest), UploadId: up.UploadId,
			MultipartUpload: &types.CompletedMultipartUpload{Parts: parts}, ChecksumType: types.ChecksumTypeFullObject, ExpectedBucketOwner: aws.String(f.Account)})
	}
	if err != nil {
		_, abortErr := f.S3.AbortMultipartUpload(ctx, &s3.AbortMultipartUploadInput{Bucket: aws.String(f.Landing), Key: aws.String(it.Dest), UploadId: up.UploadId})
		return errors.Join(fmt.Errorf("stream %s: %w", it.Key, err), abortErr)
	}
	return nil
}

func (f Fetcher) streamParts(ctx context.Context, body io.Reader, it Item, uploadID string) ([]types.CompletedPart, error) {
	var parts []types.CompletedPart
	buf := make([]byte, URLPartSize)
	var total int64
	for n := int32(1); ; n++ {
		read, err := io.ReadFull(body, buf)
		if read == 0 && len(parts) > 0 {
			return parts, nil
		}
		if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) && !errors.Is(err, io.EOF) {
			return nil, fmt.Errorf("read part %d: %w", n, err)
		}
		if total += int64(read); total > StreamMaxBytes {
			return nil, fmt.Errorf("%w: a server with no ranges may send at most %d bytes", ErrURLTooLarge, StreamMaxBytes)
		}
		out, upErr := f.S3.UploadPart(ctx, &s3.UploadPartInput{Bucket: aws.String(f.Landing), Key: aws.String(it.Dest), UploadId: aws.String(uploadID), PartNumber: aws.Int32(n),
			Body: bytes.NewReader(buf[:read]), ChecksumAlgorithm: types.ChecksumAlgorithmCrc64nvme, ExpectedBucketOwner: aws.String(f.Account)})
		if upErr != nil {
			return nil, fmt.Errorf("write part %d: %w", n, upErr)
		}
		parts = append(parts, types.CompletedPart{PartNumber: aws.Int32(n), ETag: out.ETag, ChecksumCRC64NVME: out.ChecksumCRC64NVME})
		if err != nil {
			return parts, nil
		}
	}
}
