package logrun

import (
	"context"
	"fmt"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"

	"github.com/quannh0308/ceap/services/internal/ingest/source"
)

// TemplateAttention is the template count above which a dataset usually lacks a mask.
const TemplateAttention = 20_000

// Committer records a READY run: the ledger, then the watermark, then the miner state the next run starts from.
type Committer struct {
	Store   Store
	Files   Unpacker
	Overlap time.Duration
	Now     func() time.Time
}

// Committed is what one commit wrote.
type Committed struct {
	Files     int    `json:"files"`
	Rewritten int    `json:"rewritten"`
	Expired   int    `json:"expired"`
	Templates int    `json:"templates"`
	Moved     bool   `json:"moved"`
	Attention string `json:"attention,omitempty"`
}

// Commit runs after the event rows of run r are READY. A crash between the ledger write and the watermark leaves
// file items with the old watermark, which is safe: the next run skips those files by their items.
func (c Committer) Commit(ctx context.Context, dataset string, run int) (Committed, error) {
	var m struct {
		LogFiles []source.LogFile `json:"logfiles"`
	}
	if err := c.Files.getJSON(ctx, source.ManifestKey(dataset, run), &m); err != nil {
		return Committed{}, err
	}
	now := c.Now()
	out := Committed{Files: len(m.LogFiles)}
	bm, err := c.Store.ReadBookmark(ctx, dataset)
	if err != nil {
		return out, err
	}
	if err := c.Store.PutFiles(ctx, dataset, run, m.LogFiles, now.Add(c.Overlap+ledgerSlack)); err != nil {
		return out, err
	}
	if err := c.moveWatermark(ctx, dataset, run, bm, m.LogFiles, &out); err != nil {
		return out, err
	}
	if err := c.keepState(ctx, dataset, run); err != nil {
		return out, err
	}
	if err := c.writeTemplates(ctx, dataset, run, &out); err != nil {
		return out, err
	}
	_, expired, err := c.Store.ReadLedger(ctx, dataset, now, c.Overlap)
	if err != nil {
		return out, err
	}
	out.Expired = len(expired)
	return out, c.Store.DeleteFiles(ctx, dataset, expired)
}

func (c Committer) moveWatermark(ctx context.Context, dataset string, run int, bm Bookmark, files []source.LogFile, out *Committed) error {
	next := bm.LastModified
	for _, f := range files {
		if f.Rewritten {
			out.Rewritten++
		}
		if f.LastModified.After(next) {
			next = f.LastModified
		}
	}
	if !next.After(bm.LastModified) {
		return nil
	}
	out.Moved = true
	return c.Store.MoveWatermark(ctx, dataset, bm, next, run)
}

func (c Committer) keepState(ctx context.Context, dataset string, run int) error {
	for _, name := range []string{"drain3.state", "columns.json"} {
		from := c.Files.Landing + "/" + RunPrefix(dataset, run) + name
		to := StatePrefix + dataset + "/" + name
		_, err := c.Files.S3.CopyObject(ctx, &s3.CopyObjectInput{Bucket: aws.String(c.Files.Landing), Key: aws.String(to), CopySource: aws.String(from),
			ExpectedBucketOwner: aws.String(c.Files.Account), ExpectedSourceBucketOwner: aws.String(c.Files.Account)})
		if err != nil {
			return fmt.Errorf("keep the miner state of %s run %d: %w", dataset, run, err)
		}
	}
	return nil
}

func (c Committer) writeTemplates(ctx context.Context, dataset string, run int, out *Committed) error {
	got := map[string]Template{}
	if err := c.Files.getJSON(ctx, RunPrefix(dataset, run)+"templates.json", &got); err != nil {
		return err
	}
	out.Templates = len(got)
	if out.Templates > TemplateAttention {
		out.Attention = fmt.Sprintf("%s has %d event types, above %d; usually a mask is missing for a variable part of its lines", dataset, out.Templates, TemplateAttention)
	}
	return c.Store.PutTemplates(ctx, dataset, run, got)
}

// StateURI is where a dataset's miner state lives between runs.
func StateURI(landing, dataset string) string {
	return "s3://" + landing + "/" + StatePrefix + dataset + "/drain3.state"
}
