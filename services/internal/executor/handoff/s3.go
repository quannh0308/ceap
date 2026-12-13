package handoff

import (
	"bytes"
	"context"
	"errors"
	"fmt"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/smithy-go"
)

type ObjectAPI interface {
	PutObject(ctx context.Context, in *s3.PutObjectInput, opts ...func(*s3.Options)) (*s3.PutObjectOutput, error)
}

type S3Files struct {
	Client ObjectAPI
	Bucket string
}

func (f S3Files) PutNew(ctx context.Context, key, contentType string, body []byte) (bool, error) {
	_, err := f.Client.PutObject(ctx, &s3.PutObjectInput{
		Bucket: aws.String(f.Bucket), Key: aws.String(key), Body: bytes.NewReader(body), ContentType: aws.String(contentType),
		IfNoneMatch: aws.String("*"),
	})
	var api smithy.APIError
	if errors.As(err, &api) && (api.ErrorCode() == "PreconditionFailed" || api.ErrorCode() == "ConditionalRequestConflict") {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("put %s: %w", key, err)
	}
	return true, nil
}
