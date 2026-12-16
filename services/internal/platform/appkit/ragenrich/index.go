package ragenrich

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/quannh0308/ceap/services/internal/platform/app"
	"github.com/quannh0308/ceap/services/internal/platform/appkit"
)

type docResult struct {
	unchanged, skipped bool
	passages, tokens   int
}

func IndexDocuments(ctx context.Context, deps Deps, req app.ChannelRequest) (app.ChannelReply, error) {
	var batch IndexBatch
	if err := decodeGap(req, &batch); err != nil {
		return appkit.FailReply(err), nil
	}
	if err := checkBatch(deps.Stage, &batch); err != nil {
		return appkit.FailReply(err), nil
	}
	if err := deps.Vectors.EnsureIndex(ctx, batch.Index); err != nil {
		return app.ChannelReply{}, fmt.Errorf("prepare index %s: %w", batch.Index, err)
	}
	results := make([]docResult, len(batch.Documents))
	err := runLimited(ctx, indexConcurrency, len(batch.Documents), func(ctx context.Context, i int) error {
		r, err := indexDocument(ctx, deps, &batch, batch.Documents[i])
		results[i] = r
		return err
	})
	if err != nil {
		return app.ChannelReply{}, fmt.Errorf("index %s: %w", batch.Index, err)
	}
	return appkit.SentReply(sumResults(deps.EmbedModel, results))
}

func checkBatch(stage string, b *IndexBatch) error {
	if err := checkIndex(stage, b.Index); err != nil {
		return err
	}
	if b.DatasetID == "" || len(b.Documents) == 0 || len(b.Documents) > MaxBatchDocs {
		return fmt.Errorf("a batch needs a dataset id and 1 to %d documents: %w", MaxBatchDocs, ErrBadRequest)
	}
	for _, d := range b.Documents {
		if d.SourceID == "" || len(d.SourceID) > maxSourceID {
			return fmt.Errorf("source id %q: %w", d.SourceID, ErrBadRequest)
		}
	}
	return nil
}

func indexDocument(ctx context.Context, deps Deps, b *IndexBatch, doc Document) (docResult, error) {
	chunks := ChunkText(doc.Text, MaxPassageTokens, OverlapTokens)
	if len(chunks) == 0 {
		return docResult{skipped: true}, nil
	}
	hash := HashContent(deps.EmbedModel, doc.Text)
	old, found, err := deps.Sources.GetSource(ctx, b.Index, doc.SourceID)
	if err != nil {
		return docResult{}, err
	}
	if found && old.ContentHash == hash {
		return docResult{unchanged: true}, nil
	}
	passages, tokens, err := embedChunks(ctx, deps, b, doc.SourceID, chunks)
	if err != nil {
		return docResult{}, err
	}
	if err := deps.Vectors.PutPassages(ctx, b.Index, passages); err != nil {
		return docResult{}, err
	}
	if stale := listStaleKeys(doc.SourceID, len(passages), old.Passages); len(stale) > 0 {
		if err := deps.Vectors.DeletePassages(ctx, b.Index, stale); err != nil {
			return docResult{}, err
		}
	}
	state := SourceState{
		Index: b.Index, SourceID: doc.SourceID, ContentHash: hash, Passages: len(passages),
		EmbeddingModel: deps.EmbedModel, DatasetVersion: b.DatasetVersion, IndexedAt: deps.Now().UTC(),
	}
	return docResult{passages: len(passages), tokens: tokens}, deps.Sources.PutSource(ctx, state)
}

func embedChunks(ctx context.Context, deps Deps, b *IndexBatch, sourceID string, chunks []Chunk) ([]Passage, int, error) {
	out := make([]Passage, len(chunks))
	tokens := 0
	for i, c := range chunks {
		e, err := deps.Embedder.Embed(ctx, c.Text)
		if err != nil {
			return nil, 0, fmt.Errorf("embed %s passage %d: %w", sourceID, i, err)
		}
		tokens += e.Tokens
		out[i] = Passage{
			Key: PassageKey(sourceID, i), SourceID: sourceID, DatasetID: b.DatasetID, DatasetVersion: b.DatasetVersion,
			Offset: c.Offset, Text: c.Text, Vector: e.Vector,
		}
	}
	return out, tokens, nil
}

func PassageKey(sourceID string, n int) string {
	return sourceID + "#" + strconv.Itoa(n)
}

func SourceOfKey(key string) string {
	i := strings.LastIndex(key, "#")
	if i < 0 {
		return key
	}
	return key[:i]
}

func listStaleKeys(sourceID string, kept, had int) []string {
	var out []string
	for n := kept; n < had; n++ {
		out = append(out, PassageKey(sourceID, n))
	}
	return out
}

func sumResults(model string, results []docResult) IndexResult {
	out := IndexResult{EmbeddingModel: model}
	for _, r := range results {
		switch {
		case r.skipped:
			out.Skipped++
		case r.unchanged:
			out.Unchanged++
		default:
			out.Indexed++
		}
		out.Passages += r.passages
		out.Tokens += r.tokens
	}
	out.CostUSD = CostUSD(model, out.Tokens, 0)
	return out
}
