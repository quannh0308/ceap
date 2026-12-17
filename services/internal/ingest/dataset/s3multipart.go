package dataset

import (
	"context"
	"fmt"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	v4 "github.com/aws/aws-sdk-go-v2/aws/signer/v4"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
)

type MultipartAPI interface {
	CreateMultipartUpload(ctx context.Context, in *s3.CreateMultipartUploadInput, opts ...func(*s3.Options)) (*s3.CreateMultipartUploadOutput, error)
	ListParts(ctx context.Context, in *s3.ListPartsInput, opts ...func(*s3.Options)) (*s3.ListPartsOutput, error)
	CompleteMultipartUpload(ctx context.Context, in *s3.CompleteMultipartUploadInput, opts ...func(*s3.Options)) (*s3.CompleteMultipartUploadOutput, error)
	AbortMultipartUpload(ctx context.Context, in *s3.AbortMultipartUploadInput, opts ...func(*s3.Options)) (*s3.AbortMultipartUploadOutput, error)
}

type PartPresigner interface {
	PresignUploadPart(ctx context.Context, in *s3.UploadPartInput, opts ...func(*s3.PresignOptions)) (*v4.PresignedHTTPRequest, error)
}

// S3Multipart runs multipart uploads on the landing bucket; S3 keeps a full-object CRC64NVME of the result.
type S3Multipart struct {
	S3      MultipartAPI
	Presign PartPresigner
	Bucket  string
}

func (m S3Multipart) StartUpload(ctx context.Context, key string) (string, error) {
	out, err := m.S3.CreateMultipartUpload(ctx, &s3.CreateMultipartUploadInput{Bucket: aws.String(m.Bucket), Key: aws.String(key)})
	if err != nil {
		return "", fmt.Errorf("open the upload of %s: %w", key, err)
	}
	return aws.ToString(out.UploadId), nil
}

func (m S3Multipart) PresignPart(ctx context.Context, key, uploadID string, part int, ttl time.Duration) (string, error) {
	req, err := m.Presign.PresignUploadPart(ctx, &s3.UploadPartInput{
		Bucket: aws.String(m.Bucket), Key: aws.String(key), UploadId: aws.String(uploadID), PartNumber: aws.Int32(int32(part)),
	}, s3.WithPresignExpires(ttl))
	if err != nil {
		return "", fmt.Errorf("sign part %d of %s: %w", part, key, err)
	}
	return req.URL, nil
}

func (m S3Multipart) ListParts(ctx context.Context, key, uploadID string) ([]Part, error) {
	in := &s3.ListPartsInput{Bucket: aws.String(m.Bucket), Key: aws.String(key), UploadId: aws.String(uploadID), MaxParts: aws.Int32(1000)}
	var parts []Part
	for {
		out, err := m.S3.ListParts(ctx, in)
		if err != nil {
			return nil, fmt.Errorf("list the parts of %s: %w", key, err)
		}
		for _, p := range out.Parts {
			parts = append(parts, Part{Number: int(aws.ToInt32(p.PartNumber)), ETag: aws.ToString(p.ETag), Size: aws.ToInt64(p.Size)})
		}
		if !aws.ToBool(out.IsTruncated) {
			return parts, nil
		}
		in.PartNumberMarker = out.NextPartNumberMarker
	}
}

func (m S3Multipart) CompleteUpload(ctx context.Context, key, uploadID string, parts []Part) error {
	done := make([]types.CompletedPart, len(parts))
	for i, p := range parts {
		done[i] = types.CompletedPart{PartNumber: aws.Int32(int32(p.Number)), ETag: aws.String(p.ETag)}
	}
	_, err := m.S3.CompleteMultipartUpload(ctx, &s3.CompleteMultipartUploadInput{
		Bucket: aws.String(m.Bucket), Key: aws.String(key), UploadId: aws.String(uploadID),
		MultipartUpload: &types.CompletedMultipartUpload{Parts: done},
	})
	if err != nil {
		return fmt.Errorf("complete the upload of %s: %w", key, err)
	}
	return nil
}

func (m S3Multipart) AbortUpload(ctx context.Context, key, uploadID string) error {
	_, err := m.S3.AbortMultipartUpload(ctx, &s3.AbortMultipartUploadInput{Bucket: aws.String(m.Bucket), Key: aws.String(key), UploadId: aws.String(uploadID)})
	if err != nil {
		return fmt.Errorf("abort the upload of %s: %w", key, err)
	}
	return nil
}
