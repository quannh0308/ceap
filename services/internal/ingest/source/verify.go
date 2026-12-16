package source

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
)

var ErrChecksumMismatch = errors.New("the imported file does not have the SHA-256 the person gave")

// ObjectReader lists and reads landed objects; the verify Lambda runs under the ingest role, the only role that reads them.
type ObjectReader interface {
	ListObjectsV2(ctx context.Context, in *s3.ListObjectsV2Input, opts ...func(*s3.Options)) (*s3.ListObjectsV2Output, error)
	GetObject(ctx context.Context, in *s3.GetObjectInput, opts ...func(*s3.Options)) (*s3.GetObjectOutput, error)
}

// VerifySHA256 reads the landed file of a URL import once and compares its SHA-256 with the one the person gave.
func VerifySHA256(ctx context.Context, objects ObjectReader, landing, dataset string, version int, want string) error {
	if want == "" {
		return nil
	}
	prefix := DataPrefix(dataset, version)
	list, err := objects.ListObjectsV2(ctx, &s3.ListObjectsV2Input{Bucket: aws.String(landing), Prefix: aws.String(prefix), MaxKeys: aws.Int32(2)})
	if err != nil {
		return fmt.Errorf("list %s: %w", prefix, err)
	}
	if len(list.Contents) != 1 {
		return fmt.Errorf("%s holds %d files, a URL import lands one: %w", prefix, len(list.Contents), ErrChecksumMismatch)
	}
	key := aws.ToString(list.Contents[0].Key)
	got, err := objects.GetObject(ctx, &s3.GetObjectInput{Bucket: aws.String(landing), Key: aws.String(key)})
	if err != nil {
		return fmt.Errorf("read %s: %w", key, err)
	}
	defer got.Body.Close()
	h := sha256.New()
	if _, err := io.Copy(h, got.Body); err != nil {
		return fmt.Errorf("read %s: %w", key, err)
	}
	if sum := hex.EncodeToString(h.Sum(nil)); sum != want {
		return fmt.Errorf("%s has SHA-256 %s, not %s: %w", key, sum, want, ErrChecksumMismatch)
	}
	return nil
}
