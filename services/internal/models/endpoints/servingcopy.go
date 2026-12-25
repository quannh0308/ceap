package endpoints

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"path"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	s3types "github.com/aws/aws-sdk-go-v2/service/s3/types"
)

const (
	// partBytes is the size of each part of a large file's upload.
	partBytes = 32 << 20
	// doneMarker is written last, so a copy cut off half way is made again.
	doneMarker = ".ceap-complete"
	// archiveManifest is the training job's own manifest; the model server reads a file of that name as its own, so
	// the serving copy keeps it as servedManifest.
	archiveManifest = "manifest.json"
	servedManifest  = "ceap-manifest.json"
)

// ObjectAPI is the part of S3 the serving copy uses.
type ObjectAPI interface {
	GetObject(ctx context.Context, in *s3.GetObjectInput, opts ...func(*s3.Options)) (*s3.GetObjectOutput, error)
	PutObject(ctx context.Context, in *s3.PutObjectInput, opts ...func(*s3.Options)) (*s3.PutObjectOutput, error)
	HeadObject(ctx context.Context, in *s3.HeadObjectInput, opts ...func(*s3.Options)) (*s3.HeadObjectOutput, error)
	CreateMultipartUpload(ctx context.Context, in *s3.CreateMultipartUploadInput, opts ...func(*s3.Options)) (*s3.CreateMultipartUploadOutput, error)
	UploadPart(ctx context.Context, in *s3.UploadPartInput, opts ...func(*s3.Options)) (*s3.UploadPartOutput, error)
	CompleteMultipartUpload(ctx context.Context, in *s3.CompleteMultipartUploadInput, opts ...func(*s3.Options)) (*s3.CompleteMultipartUploadOutput, error)
	AbortMultipartUpload(ctx context.Context, in *s3.AbortMultipartUploadInput, opts ...func(*s3.Options)) (*s3.AbortMultipartUploadOutput, error)
}

// ServingPrefix is where a network version's model archive is laid out, uncompressed, for the model server. It sits
// under the family's own SageMaker prefix, which the family role reads.
func ServingPrefix(family, recipeID string, version int) string {
	return fmt.Sprintf("sagemaker/%s/serving/%s/v%d/", family, recipeID, version)
}

// EnsureServingCopy lays a model archive out under prefix once: every file as it is, but the archive's manifest.json
// as ceap-manifest.json, since the inference image's model server takes a manifest.json for its own and stops. A
// copy that is already whole is left as it is.
func EnsureServingCopy(ctx context.Context, objects ObjectAPI, bucket, archiveURI, prefix string) error {
	if _, err := objects.HeadObject(ctx, &s3.HeadObjectInput{Bucket: aws.String(bucket), Key: aws.String(prefix + doneMarker)}); err == nil {
		return nil
	}
	srcBucket, srcKey, ok := strings.Cut(strings.TrimPrefix(archiveURI, "s3://"), "/")
	if !ok {
		return fmt.Errorf("the model archive %q is not an S3 URI", archiveURI)
	}
	out, err := objects.GetObject(ctx, &s3.GetObjectInput{Bucket: aws.String(srcBucket), Key: aws.String(srcKey)})
	if err != nil {
		return fmt.Errorf("read the model archive %s: %w", archiveURI, err)
	}
	defer out.Body.Close()
	files, err := copyFiles(ctx, objects, bucket, prefix, out.Body)
	if err != nil {
		return fmt.Errorf("lay out the model archive %s: %w", archiveURI, err)
	}
	_, err = objects.PutObject(ctx, &s3.PutObjectInput{Bucket: aws.String(bucket), Key: aws.String(prefix + doneMarker), Body: strings.NewReader(fmt.Sprint(files))})
	return err
}

// copyFiles writes each regular file of a gzip tar archive under prefix and says how many it wrote.
func copyFiles(ctx context.Context, objects ObjectAPI, bucket, prefix string, body io.Reader) (int, error) {
	zr, err := gzip.NewReader(body)
	if err != nil {
		return 0, fmt.Errorf("not gzip: %w", err)
	}
	tr := tar.NewReader(zr)
	files := 0
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return files, err
		}
		if h.Typeflag != tar.TypeReg {
			continue
		}
		name, err := servedName(h.Name)
		if err != nil {
			return files, err
		}
		if err := upload(ctx, objects, bucket, prefix+name, tr, h.Size); err != nil {
			return files, err
		}
		files++
	}
	if files == 0 {
		return 0, errors.New("the archive holds no file")
	}
	return files, nil
}

// servedName is where one archive file goes in the copy; a path outside the archive is refused.
func servedName(raw string) (string, error) {
	name := path.Clean(strings.TrimPrefix(raw, "./"))
	if strings.HasPrefix(name, "..") || path.IsAbs(name) {
		return "", fmt.Errorf("the archive holds a path outside itself: %s", raw)
	}
	if name == archiveManifest {
		return servedManifest, nil
	}
	return name, nil
}

// upload writes one file of known size: in one put when small, else in parts.
func upload(ctx context.Context, objects ObjectAPI, bucket, key string, r io.Reader, size int64) error {
	if size <= partBytes {
		body, err := io.ReadAll(io.LimitReader(r, size))
		if err != nil {
			return err
		}
		_, err = objects.PutObject(ctx, &s3.PutObjectInput{Bucket: aws.String(bucket), Key: aws.String(key), Body: bytes.NewReader(body)})
		return err
	}
	up, err := objects.CreateMultipartUpload(ctx, &s3.CreateMultipartUploadInput{Bucket: aws.String(bucket), Key: aws.String(key)})
	if err != nil {
		return err
	}
	parts, err := uploadParts(ctx, objects, bucket, key, aws.ToString(up.UploadId), io.LimitReader(r, size))
	if err != nil {
		_, _ = objects.AbortMultipartUpload(ctx, &s3.AbortMultipartUploadInput{Bucket: aws.String(bucket), Key: aws.String(key), UploadId: up.UploadId})
		return err
	}
	_, err = objects.CompleteMultipartUpload(ctx, &s3.CompleteMultipartUploadInput{Bucket: aws.String(bucket), Key: aws.String(key), UploadId: up.UploadId,
		MultipartUpload: &s3types.CompletedMultipartUpload{Parts: parts}})
	return err
}

func uploadParts(ctx context.Context, objects ObjectAPI, bucket, key, id string, r io.Reader) ([]s3types.CompletedPart, error) {
	var parts []s3types.CompletedPart
	buf := make([]byte, partBytes)
	for n := int32(1); ; n++ {
		got, err := io.ReadFull(r, buf)
		if got > 0 {
			out, perr := objects.UploadPart(ctx, &s3.UploadPartInput{Bucket: aws.String(bucket), Key: aws.String(key), UploadId: aws.String(id),
				PartNumber: aws.Int32(n), Body: bytes.NewReader(buf[:got])})
			if perr != nil {
				return nil, perr
			}
			parts = append(parts, s3types.CompletedPart{ETag: out.ETag, PartNumber: aws.Int32(n)})
		}
		if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
			return parts, nil
		}
		if err != nil {
			return nil, err
		}
	}
}
