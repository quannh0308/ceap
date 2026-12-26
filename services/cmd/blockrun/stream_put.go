package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	s3types "github.com/aws/aws-sdk-go-v2/service/s3/types"
)

// streamPartBytes is the one buffer a streamed copy holds: S3 takes parts of 5 MiB or more, and 16 MiB keeps a 2 GiB
// file at 128 parts, far under the 10,000 a multipart upload allows.
const streamPartBytes = 16 << 20

type partPutter interface {
	PutObject(ctx context.Context, in *s3.PutObjectInput, opts ...func(*s3.Options)) (*s3.PutObjectOutput, error)
	CreateMultipartUpload(ctx context.Context, in *s3.CreateMultipartUploadInput, opts ...func(*s3.Options)) (*s3.CreateMultipartUploadOutput, error)
	UploadPart(ctx context.Context, in *s3.UploadPartInput, opts ...func(*s3.Options)) (*s3.UploadPartOutput, error)
	CompleteMultipartUpload(ctx context.Context, in *s3.CompleteMultipartUploadInput, opts ...func(*s3.Options)) (*s3.CompleteMultipartUploadOutput, error)
	AbortMultipartUpload(ctx context.Context, in *s3.AbortMultipartUploadInput, opts ...func(*s3.Options)) (*s3.AbortMultipartUploadOutput, error)
}

// streamPut copies r to bucket/key holding at most one part in memory: one PutObject when r ends inside the first
// part, else a multipart upload that is aborted if any part fails. It returns the bytes written.
func streamPut(ctx context.Context, api partPutter, bucket, key string, r io.Reader) (int64, error) {
	r = cutSource{r}
	buf := make([]byte, streamPartBytes)
	n, err := io.ReadFull(r, buf)
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		_, perr := api.PutObject(ctx, &s3.PutObjectInput{Bucket: aws.String(bucket), Key: aws.String(key), Body: bytes.NewReader(buf[:n])})
		return int64(n), perr
	}
	if err != nil {
		return 0, err
	}
	up, err := api.CreateMultipartUpload(ctx, &s3.CreateMultipartUploadInput{Bucket: aws.String(bucket), Key: aws.String(key)})
	if err != nil {
		return 0, err
	}
	total, err := uploadParts(ctx, api, bucket, key, up.UploadId, r, buf, n)
	if err != nil {
		_, _ = api.AbortMultipartUpload(ctx, &s3.AbortMultipartUploadInput{Bucket: aws.String(bucket), Key: aws.String(key), UploadId: up.UploadId})
		return 0, err
	}
	return total, nil
}

func uploadParts(ctx context.Context, api partPutter, bucket, key string, id *string, r io.Reader, buf []byte, n int) (int64, error) {
	var parts []s3types.CompletedPart
	var total int64
	for number := int32(1); n > 0; number++ {
		out, err := api.UploadPart(ctx, &s3.UploadPartInput{Bucket: aws.String(bucket), Key: aws.String(key), UploadId: id,
			PartNumber: aws.Int32(number), Body: bytes.NewReader(buf[:n])})
		if err != nil {
			return 0, fmt.Errorf("upload part %d of %s: %w", number, key, err)
		}
		parts = append(parts, s3types.CompletedPart{ETag: out.ETag, PartNumber: aws.Int32(number)})
		total += int64(n)
		var rerr error
		n, rerr = io.ReadFull(r, buf)
		if rerr != nil && !errors.Is(rerr, io.EOF) && !errors.Is(rerr, io.ErrUnexpectedEOF) {
			return 0, rerr
		}
	}
	_, err := api.CompleteMultipartUpload(ctx, &s3.CompleteMultipartUploadInput{Bucket: aws.String(bucket), Key: aws.String(key), UploadId: id,
		MultipartUpload: &s3types.CompletedMultipartUpload{Parts: parts}})
	return total, err
}

// errSourceCut is a source that stopped inside its data, as a truncated archive does.
var errSourceCut = errors.New("the source ended inside its data")

// cutSource keeps a source's own io.ErrUnexpectedEOF apart from the one io.ReadFull returns for a short last part, so
// a truncated archive fails the copy instead of being written as a whole file.
type cutSource struct{ r io.Reader }

func (c cutSource) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	if errors.Is(err, io.ErrUnexpectedEOF) {
		err = errSourceCut
	}
	return n, err
}
