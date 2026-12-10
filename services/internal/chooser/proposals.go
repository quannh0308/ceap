package chooser

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
)

const maxProposalLine = 1 << 20

var ErrProposalsMissing = errors.New("proposals_missing")

type ObjectAPI interface {
	PutObject(ctx context.Context, in *s3.PutObjectInput, opts ...func(*s3.Options)) (*s3.PutObjectOutput, error)
	GetObject(ctx context.Context, in *s3.GetObjectInput, opts ...func(*s3.Options)) (*s3.GetObjectOutput, error)
}

type ProposalFiles struct {
	client ObjectAPI
	bucket string
}

type proposalLine struct {
	GapID      string   `json:"gapId"`
	Subject    string   `json:"subject"`
	Field      string   `json:"field"`
	Kind       string   `json:"kind"`
	Note       string   `json:"note,omitempty"`
	Value      string   `json:"value,omitempty"`
	Source     string   `json:"source,omitempty"`
	Confidence *float64 `json:"confidence"`
	Choice     *Choice  `json:"choice,omitempty"`
	Arm        Arm      `json:"arm,omitempty"`
}

func NewProposalFiles(client ObjectAPI, bucket string) *ProposalFiles {
	return &ProposalFiles{client: client, bucket: bucket}
}

func ProposalsKey(runID, kind string) string {
	return fmt.Sprintf("runs/%s/proposals/%s.jsonl", runID, kind)
}

func (f *ProposalFiles) WriteProposalFile(ctx context.Context, runID, kind string, props []Proposal) error {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	for i := range props {
		p := &props[i]
		if err := enc.Encode(proposalLine(*p)); err != nil {
			return fmt.Errorf("encode proposal %s: %w", p.GapID, err)
		}
	}
	_, err := f.client.PutObject(ctx, &s3.PutObjectInput{
		Bucket: aws.String(f.bucket), Key: aws.String(ProposalsKey(runID, kind)),
		Body: bytes.NewReader(buf.Bytes()), ContentType: aws.String("application/x-ndjson"),
	})
	if err != nil {
		return fmt.Errorf("write %s proposals of run %s: %w: %w", kind, runID, ErrWriteFailed, err)
	}
	return nil
}

func (f *ProposalFiles) ReadProposalFile(ctx context.Context, runID, kind string) ([]Proposal, error) {
	out, err := f.client.GetObject(ctx, &s3.GetObjectInput{Bucket: aws.String(f.bucket), Key: aws.String(ProposalsKey(runID, kind))})
	var missing *types.NoSuchKey
	if errors.As(err, &missing) {
		return nil, fmt.Errorf("%s proposals of run %s: %w", kind, runID, ErrProposalsMissing)
	}
	if err != nil {
		return nil, fmt.Errorf("read %s proposals of run %s: %w", kind, runID, err)
	}
	defer out.Body.Close()
	return decodeProposals(out.Body)
}

func decodeProposals(r io.Reader) ([]Proposal, error) {
	var props []Proposal
	scan := bufio.NewScanner(r)
	scan.Buffer(make([]byte, 0, 64<<10), maxProposalLine)
	for scan.Scan() {
		var l proposalLine
		if err := json.Unmarshal(scan.Bytes(), &l); err != nil {
			return nil, fmt.Errorf("decode proposal line %d: %w", len(props)+1, err)
		}
		props = append(props, Proposal(l))
	}
	if err := scan.Err(); err != nil {
		return nil, fmt.Errorf("read proposals: %w", err)
	}
	return props, nil
}
