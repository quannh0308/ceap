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

// ServingPrefix is where a network version's serving archive is written. It sits under the family's own SageMaker
// prefix, which the family role reads.
func ServingPrefix(family, recipeID string, version int) string {
	return fmt.Sprintf("sagemaker/%s/serving/%s/v%d/", family, recipeID, version)
}

// ServingArchive is the serving archive's key under its prefix.
const ServingArchive = "model.tar.gz"

// EnsureServingCopy writes the version's serving archive once: the training archive's files as they are, but its
// manifest.json as ceap-manifest.json, since the inference image's model server takes a manifest.json for its own
// and stops. Batch Transform reads only a compressed archive, so the copy is one too. A whole copy is left as it is.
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
	pr, pw := io.Pipe()
	files := make(chan int, 1)
	go func() {
		n, err := rewrite(out.Body, pw)
		files <- n
		pw.CloseWithError(err)
	}()
	if err := uploadStream(ctx, objects, bucket, prefix+ServingArchive, pr); err != nil {
		_ = pr.CloseWithError(err)
		return fmt.Errorf("lay out the model archive %s: %w", archiveURI, err)
	}
	_, err = objects.PutObject(ctx, &s3.PutObjectInput{Bucket: aws.String(bucket), Key: aws.String(prefix + doneMarker), Body: strings.NewReader(fmt.Sprint(<-files))})
	return err
}

// rewrite copies each regular file of a gzip tar archive into a new gzip tar archive under its served name.
func rewrite(src io.Reader, dst io.Writer) (int, error) {
	zr, err := gzip.NewReader(src)
	if err != nil {
		return 0, fmt.Errorf("not gzip: %w", err)
	}
	zw := gzip.NewWriter(dst)
	tw := tar.NewWriter(zw)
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
		n, err := copyEntry(tw, tr, h)
		if err != nil {
			return files, err
		}
		files += n
	}
	if files == 0 {
		return 0, errors.New("the archive holds no file")
	}
	if err := tw.Close(); err != nil {
		return files, err
	}
	return files, zw.Close()
}

// copyEntry copies one file or folder entry under its served name and says whether it was a file; others are skipped.
func copyEntry(tw *tar.Writer, tr io.Reader, h *tar.Header) (int, error) {
	if h.Typeflag != tar.TypeReg && h.Typeflag != tar.TypeDir {
		return 0, nil
	}
	name, err := servedName(h.Name)
	if err != nil {
		return 0, err
	}
	if err := tw.WriteHeader(&tar.Header{Name: name, Mode: h.Mode, Size: h.Size, Typeflag: h.Typeflag, ModTime: h.ModTime}); err != nil {
		return 0, err
	}
	if _, err := io.Copy(tw, tr); err != nil {
		return 0, err
	}
	if h.Typeflag == tar.TypeReg {
		return 1, nil
	}
	return 0, nil
}

// servedName is where one archive entry goes in the copy; a path outside the archive is refused.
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

// uploadStream writes a stream of unknown size in parts.
func uploadStream(ctx context.Context, objects ObjectAPI, bucket, key string, r io.Reader) error {
	up, err := objects.CreateMultipartUpload(ctx, &s3.CreateMultipartUploadInput{Bucket: aws.String(bucket), Key: aws.String(key)})
	if err != nil {
		return err
	}
	parts, err := uploadParts(ctx, objects, bucket, key, aws.ToString(up.UploadId), r)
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
