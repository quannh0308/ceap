package source

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
)

type landed struct {
	files map[string][]byte
	err   error
}

func (l landed) ListObjectsV2(_ context.Context, in *s3.ListObjectsV2Input, _ ...func(*s3.Options)) (*s3.ListObjectsV2Output, error) {
	out := &s3.ListObjectsV2Output{}
	for k := range l.files {
		out.Contents = append(out.Contents, types.Object{Key: aws.String(aws.ToString(in.Prefix) + k)})
	}
	return out, l.err
}

func (l landed) GetObject(_ context.Context, in *s3.GetObjectInput, _ ...func(*s3.Options)) (*s3.GetObjectOutput, error) {
	for k, v := range l.files {
		if aws.ToString(in.Key) == DataPrefix("tlc", 1)+k {
			return &s3.GetObjectOutput{Body: io.NopCloser(bytes.NewReader(v))}, nil
		}
	}
	return nil, errors.New("no such key")
}

func TestVerifySHA256ReadsTheLandedFileOnce(t *testing.T) {
	body := []byte("VendorID,fare\n1,2.5\n")
	sum := sha256.Sum256(body)
	want := hex.EncodeToString(sum[:])
	ctx := context.Background()
	one := landed{files: map[string][]byte{"trips.csv": body}}
	if err := VerifySHA256(ctx, one, "l", "tlc", 1, want); err != nil {
		t.Fatal(err)
	}
	if err := VerifySHA256(ctx, one, "l", "tlc", 1, ""); err != nil {
		t.Fatalf("no SHA-256 given: %v", err)
	}
	if err := VerifySHA256(ctx, one, "l", "tlc", 1, "00"+want[2:]); !errors.Is(err, ErrChecksumMismatch) {
		t.Fatalf("wrong sum: %v", err)
	}
	two := landed{files: map[string][]byte{"a.csv": body, "b.csv": body}}
	if err := VerifySHA256(ctx, two, "l", "tlc", 1, want); !errors.Is(err, ErrChecksumMismatch) {
		t.Fatalf("two files: %v", err)
	}
	if err := VerifySHA256(ctx, landed{err: errors.New("denied")}, "l", "tlc", 1, want); err == nil {
		t.Fatal("list error")
	}
}
