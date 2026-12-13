package chooser

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
)

const DefaultBatchSize = 500

var ErrBadBatch = errors.New("bad_batch")

// Batch is one file of up to the batch size actions of one kind, executed by one executor call.
type Batch struct {
	Kind string `json:"kind"`
	Key  string `json:"key"`
	Size int    `json:"size"`
}

type batchLine struct {
	ActionID string `json:"actionId"`
}

func BatchKey(runID, kind string, n int) string {
	return fmt.Sprintf("runs/%s/batches/%s-%06d.jsonl", runID, kind, n)
}

func ManifestKey(runID string) string { return fmt.Sprintf("runs/%s/batches/manifest.json", runID) }

func SplitBatches(total, size int) [][2]int {
	if size < 1 {
		size = DefaultBatchSize
	}
	var spans [][2]int
	for start := 0; start < total; start += size {
		spans = append(spans, [2]int{start, min(start+size, total)})
	}
	return spans
}

func (f *ProposalFiles) WriteIDBatches(ctx context.Context, runID, kind string, ids []string, size int) ([]Batch, error) {
	lines := make([]any, len(ids))
	for i, id := range ids {
		lines[i] = batchLine{ActionID: id}
	}
	return f.writeBatches(ctx, runID, kind, lines, size)
}

func (f *ProposalFiles) WriteProposalBatches(ctx context.Context, runID, kind string, props []Proposal, size int) ([]Batch, error) {
	lines := make([]any, len(props))
	for i := range props {
		lines[i] = proposalLine(props[i])
	}
	return f.writeBatches(ctx, runID, kind, lines, size)
}

func (f *ProposalFiles) writeBatches(ctx context.Context, runID, kind string, lines []any, size int) ([]Batch, error) {
	var batches []Batch
	for n, span := range SplitBatches(len(lines), size) {
		var buf bytes.Buffer
		enc := json.NewEncoder(&buf)
		for _, l := range lines[span[0]:span[1]] {
			if err := enc.Encode(l); err != nil {
				return nil, fmt.Errorf("encode %s batch %d of run %s: %w", kind, n, runID, err)
			}
		}
		b := Batch{Kind: kind, Key: BatchKey(runID, kind, n), Size: span[1] - span[0]}
		if err := f.put(ctx, b.Key, buf.Bytes(), "application/x-ndjson"); err != nil {
			return nil, err
		}
		batches = append(batches, b)
	}
	return batches, nil
}

func (f *ProposalFiles) WriteManifest(ctx context.Context, runID string, batches []Batch) error {
	if batches == nil {
		batches = []Batch{}
	}
	body, err := json.Marshal(batches)
	if err != nil {
		return fmt.Errorf("encode the batch manifest of run %s: %w", runID, err)
	}
	return f.put(ctx, ManifestKey(runID), body, "application/json")
}

func (f *ProposalFiles) put(ctx context.Context, key string, body []byte, contentType string) error {
	_, err := f.client.PutObject(ctx, &s3.PutObjectInput{
		Bucket: aws.String(f.bucket), Key: aws.String(key), Body: bytes.NewReader(body), ContentType: aws.String(contentType),
	})
	if err != nil {
		return fmt.Errorf("write %s: %w: %w", key, ErrWriteFailed, err)
	}
	return nil
}

func (f *ProposalFiles) ReadProposalBatch(ctx context.Context, key string) ([]Proposal, error) {
	body, err := f.read(ctx, key)
	if err != nil {
		return nil, err
	}
	return decodeProposals(bytes.NewReader(body))
}

func (f *ProposalFiles) ReadIDBatch(ctx context.Context, key string) ([]string, error) {
	body, err := f.read(ctx, key)
	if err != nil {
		return nil, err
	}
	var ids []string
	scan := bufio.NewScanner(bytes.NewReader(body))
	for scan.Scan() {
		var l batchLine
		if err := json.Unmarshal(scan.Bytes(), &l); err != nil || l.ActionID == "" {
			return nil, fmt.Errorf("batch %s line %d: %w", key, len(ids)+1, ErrBadBatch)
		}
		ids = append(ids, l.ActionID)
	}
	return ids, nil
}

func (f *ProposalFiles) read(ctx context.Context, key string) ([]byte, error) {
	out, err := f.client.GetObject(ctx, &s3.GetObjectInput{Bucket: aws.String(f.bucket), Key: aws.String(key)})
	if err != nil {
		return nil, fmt.Errorf("read batch %s: %w", key, err)
	}
	defer out.Body.Close()
	var buf bytes.Buffer
	if _, err := buf.ReadFrom(out.Body); err != nil {
		return nil, fmt.Errorf("read batch %s: %w", key, err)
	}
	return buf.Bytes(), nil
}
