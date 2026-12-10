package chooser

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/google/go-cmp/cmp"
)

type fakeObjects struct {
	objects map[string][]byte
	putErr  error
	getErr  error
}

func (f *fakeObjects) PutObject(_ context.Context, in *s3.PutObjectInput, _ ...func(*s3.Options)) (*s3.PutObjectOutput, error) {
	if f.putErr != nil {
		return nil, f.putErr
	}
	body, _ := io.ReadAll(in.Body)
	f.objects[aws.ToString(in.Bucket)+"/"+aws.ToString(in.Key)] = body
	return &s3.PutObjectOutput{}, nil
}

func (f *fakeObjects) GetObject(_ context.Context, in *s3.GetObjectInput, _ ...func(*s3.Options)) (*s3.GetObjectOutput, error) {
	if f.getErr != nil {
		return nil, f.getErr
	}
	body, ok := f.objects[aws.ToString(in.Bucket)+"/"+aws.ToString(in.Key)]
	if !ok {
		return nil, &types.NoSuchKey{}
	}
	return &s3.GetObjectOutput{Body: io.NopCloser(bytes.NewReader(body))}, nil
}

func TestProposalFilesRoundTrip(t *testing.T) {
	fake := &fakeObjects{objects: map[string][]byte{}}
	files := NewProposalFiles(fake, "artifacts")
	props := []Proposal{
		{GapID: "g1", Subject: "1", Field: "description", Kind: "auto_fill", Value: "BOX", Source: "lookup_same_key:12 rows", Confidence: confidence(0.9231)},
		{GapID: "g2", Subject: "2", Field: "description", Kind: "auto_fill", Note: "n"},
	}
	if err := files.WriteProposalFile(context.Background(), testRun.RunID, "auto_fill", props); err != nil {
		t.Fatal(err)
	}
	key := "artifacts/runs/" + testRun.RunID + "/proposals/auto_fill.jsonl"
	if strings.Count(string(fake.objects[key]), "\n") != 2 {
		t.Fatalf("file %s = %q", key, fake.objects[key])
	}
	got, err := files.ReadProposalFile(context.Background(), testRun.RunID, "auto_fill")
	if err != nil {
		t.Fatal(err)
	}
	if diff := cmp.Diff(props, got); diff != "" {
		t.Fatalf("proposals (-want +got):\n%s", diff)
	}
}

func TestProposalFilesErrors(t *testing.T) {
	files := NewProposalFiles(&fakeObjects{objects: map[string][]byte{}}, "b")
	if _, err := files.ReadProposalFile(context.Background(), "r", "auto_fill"); !errors.Is(err, ErrProposalsMissing) {
		t.Fatalf("missing: %v", err)
	}
	broken := NewProposalFiles(&fakeObjects{putErr: errors.New("down"), getErr: errors.New("down")}, "b")
	if err := broken.WriteProposalFile(context.Background(), "r", "auto_fill", nil); !errors.Is(err, ErrWriteFailed) {
		t.Fatalf("put: %v", err)
	}
	if _, err := broken.ReadProposalFile(context.Background(), "r", "auto_fill"); err == nil || errors.Is(err, ErrProposalsMissing) {
		t.Fatalf("get: %v", err)
	}
	bad := &fakeObjects{objects: map[string][]byte{"b/" + ProposalsKey("r", "auto_fill"): []byte("{not json\n")}}
	if _, err := NewProposalFiles(bad, "b").ReadProposalFile(context.Background(), "r", "auto_fill"); err == nil {
		t.Fatal("a broken line should fail")
	}
}
