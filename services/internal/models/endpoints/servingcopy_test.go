package endpoints

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
)

// memObjects is S3 in memory, multipart uploads included.
type memObjects struct {
	files map[string][]byte
	parts map[string][][]byte
}

func newObjects() *memObjects {
	return &memObjects{files: map[string][]byte{}, parts: map[string][][]byte{}}
}

func (m *memObjects) GetObject(_ context.Context, in *s3.GetObjectInput, _ ...func(*s3.Options)) (*s3.GetObjectOutput, error) {
	b, ok := m.files[*in.Bucket+"/"+*in.Key]
	if !ok {
		return nil, errors.New("NoSuchKey")
	}
	return &s3.GetObjectOutput{Body: io.NopCloser(bytes.NewReader(b))}, nil
}

func (m *memObjects) PutObject(_ context.Context, in *s3.PutObjectInput, _ ...func(*s3.Options)) (*s3.PutObjectOutput, error) {
	b, err := io.ReadAll(in.Body)
	m.files[*in.Bucket+"/"+*in.Key] = b
	return &s3.PutObjectOutput{}, err
}

func (m *memObjects) HeadObject(_ context.Context, in *s3.HeadObjectInput, _ ...func(*s3.Options)) (*s3.HeadObjectOutput, error) {
	if _, ok := m.files[*in.Bucket+"/"+*in.Key]; !ok {
		return nil, errors.New("NotFound")
	}
	return &s3.HeadObjectOutput{}, nil
}

func (m *memObjects) CreateMultipartUpload(_ context.Context, in *s3.CreateMultipartUploadInput, _ ...func(*s3.Options)) (*s3.CreateMultipartUploadOutput, error) {
	return &s3.CreateMultipartUploadOutput{UploadId: aws.String(*in.Key)}, nil
}

func (m *memObjects) UploadPart(_ context.Context, in *s3.UploadPartInput, _ ...func(*s3.Options)) (*s3.UploadPartOutput, error) {
	b, err := io.ReadAll(in.Body)
	m.parts[*in.UploadId] = append(m.parts[*in.UploadId], b)
	return &s3.UploadPartOutput{ETag: aws.String("e")}, err
}

func (m *memObjects) CompleteMultipartUpload(_ context.Context, in *s3.CompleteMultipartUploadInput, _ ...func(*s3.Options)) (*s3.CompleteMultipartUploadOutput, error) {
	m.files[*in.Bucket+"/"+*in.Key] = bytes.Join(m.parts[*in.UploadId], nil)
	return &s3.CompleteMultipartUploadOutput{}, nil
}

func (m *memObjects) AbortMultipartUpload(context.Context, *s3.AbortMultipartUploadInput, ...func(*s3.Options)) (*s3.AbortMultipartUploadOutput, error) {
	return &s3.AbortMultipartUploadOutput{}, nil
}

func archive(t *testing.T, files map[string][]byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(zw)
	for name, body := range files {
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: int64(len(body)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write(body); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func readArchive(t *testing.T, raw []byte) map[string][]byte {
	t.Helper()
	zr, err := gzip.NewReader(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	out := map[string][]byte{}
	tr := tar.NewReader(zr)
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return out
		}
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(tr)
		out[h.Name] = b
	}
}

func TestAServingCopyMovesTheManifestOutOfTheModelServersWayOnce(t *testing.T) {
	big := bytes.Repeat([]byte("w"), partBytes+10)
	objs := newObjects()
	objs.files["src/m/model.tar.gz"] = archive(t, map[string][]byte{"manifest.json": []byte(`{"textColumns":["a"]}`), "code/inference.py": []byte("x"),
		"./model.safetensors": big})
	prefix := ServingPrefix("fam", "rev", 2)
	if err := EnsureServingCopy(context.Background(), objs, "bkt", "s3://src/m/model.tar.gz", prefix); err != nil {
		t.Fatal(err)
	}
	got := readArchive(t, objs.files["bkt/"+prefix+ServingArchive])
	if _, ok := got["manifest.json"]; ok {
		t.Fatal("the archive's manifest.json must not reach the model server")
	}
	if string(got["ceap-manifest.json"]) != `{"textColumns":["a"]}` || !bytes.Equal(got["model.safetensors"], big) || string(got["code/inference.py"]) != "x" {
		t.Fatalf("files: %v", keys(got))
	}
	delete(objs.files, "src/m/model.tar.gz")
	if err := EnsureServingCopy(context.Background(), objs, "bkt", "s3://src/m/model.tar.gz", prefix); err != nil {
		t.Fatalf("a whole copy is not made again: %v", err)
	}
}

func TestAnArchiveWithAPathOutsideItselfIsRefused(t *testing.T) {
	objs := newObjects()
	objs.files["src/m.tar.gz"] = archive(t, map[string][]byte{"../escape": []byte("x")})
	err := EnsureServingCopy(context.Background(), objs, "bkt", "s3://src/m.tar.gz", "p/")
	if err == nil || !strings.Contains(err.Error(), "outside itself") {
		t.Fatalf("got %v", err)
	}
}

func keys(m map[string][]byte) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}
