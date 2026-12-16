package ragenrich

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/quannh0308/ceap/services/internal/platform/app"
	"github.com/quannh0308/ceap/services/internal/platform/appkit"
	"github.com/quannh0308/ceap/services/internal/platform/llm"
)

const (
	AppID            = "rag-enrich"
	KindIndex        = "index"
	KindPurge        = "purge"
	KindEnrich       = "enrich"
	Dimension        = 256
	MaxPassageTokens = 800
	OverlapTokens    = 80
	MaxBatchDocs     = 200
	DefaultTopK      = 5
	MaxTopK          = 20
	maxSourceID      = 512
	indexConcurrency = 8
	tokensPer1K      = 1000
	costScale        = 1e8
)

var (
	ErrBadIndex   = errors.New("the index name does not belong to this stage")
	ErrBadRequest = errors.New("the request does not match the rag-enrich contract")
	indexPattern  = regexp.MustCompile(`^ceap-[a-z0-9]{2,8}-[a-z0-9][a-z0-9-]{1,50}$`)
	pricesPer1K   = map[string][2]float64{
		"amazon.titan-embed-text-v2:0": {0.00002, 0},
		"amazon.nova-lite-v1:0":        {0.00006, 0.00024},
	}
)

type Document struct {
	SourceID string `json:"sourceId"`
	Text     string `json:"text"`
}

type IndexBatch struct {
	Index          string     `json:"index"`
	DatasetID      string     `json:"datasetId"`
	DatasetVersion int        `json:"datasetVersion"`
	Documents      []Document `json:"documents"`
}

type IndexResult struct {
	Indexed        int     `json:"indexed"`
	Unchanged      int     `json:"unchanged"`
	Skipped        int     `json:"skipped"`
	Passages       int     `json:"passages"`
	Tokens         int     `json:"tokens"`
	CostUSD        float64 `json:"costUsd"`
	EmbeddingModel string  `json:"embeddingModel"`
}

type Embedding struct {
	Vector []float32
	Tokens int
}

type Embedder interface {
	Embed(ctx context.Context, text string) (Embedding, error)
}

// Passage is one chunk of a reference document as the vector index holds it.
type Passage struct {
	Key            string
	SourceID       string
	DatasetID      string
	DatasetVersion int
	Offset         int
	Text           string
	Vector         []float32
	Score          float64
}

type Exclude struct {
	DatasetID string `json:"datasetId"`
	SourceID  string `json:"sourceId"`
}

// Scope limits retrieval to one subject's passages, minus the masked check's excluded source.
type Scope struct {
	SourceID string
	Exclude  *Exclude
}

func (s Scope) Keeps(p Passage) bool {
	if s.SourceID != "" && p.SourceID != s.SourceID {
		return false
	}
	return s.Exclude == nil || p.DatasetID != s.Exclude.DatasetID || p.SourceID != s.Exclude.SourceID
}

type VectorStore interface {
	EnsureIndex(ctx context.Context, index string) error
	PutPassages(ctx context.Context, index string, passages []Passage) error
	DeletePassages(ctx context.Context, index string, keys []string) error
	QueryPassages(ctx context.Context, index string, vector []float32, topK int, scope Scope) ([]Passage, error)
	DeleteIndexes(ctx context.Context, prefix string) (int, error)
}

// SourceState is what the index remembers about one source so a rerun skips unchanged text.
type SourceState struct {
	Index          string
	SourceID       string
	ContentHash    string
	Passages       int
	EmbeddingModel string
	DatasetVersion int
	IndexedAt      time.Time
}

type SourceStore interface {
	GetSource(ctx context.Context, index, sourceID string) (SourceState, bool, error)
	PutSource(ctx context.Context, s SourceState) error
}

type Deps struct {
	Embedder   Embedder
	Model      llm.Converser
	Vectors    VectorStore
	Sources    SourceStore
	Stage      string
	EmbedModel string
	TextModel  string
	TopK       int
	Now        func() time.Time
}

func Act(ctx context.Context, deps Deps, req app.ChannelRequest) (app.ChannelReply, error) {
	switch req.Kind {
	case KindIndex:
		return IndexDocuments(ctx, deps, req)
	case KindEnrich:
		return FillGap(ctx, deps, req)
	case KindPurge:
		n, err := deps.Vectors.DeleteIndexes(ctx, indexPrefix(deps.Stage))
		if err != nil {
			return app.ChannelReply{}, fmt.Errorf("purge indexes: %w", err)
		}
		return appkit.SentReply(map[string]int{"deletedIndexes": n})
	}
	return appkit.FailReply(fmt.Errorf("kind %q: %w", req.Kind, ErrBadRequest)), nil
}

func indexPrefix(stage string) string { return "ceap-" + stage + "-" }

func checkIndex(stage, index string) error {
	if !indexPattern.MatchString(index) || !strings.HasPrefix(index, indexPrefix(stage)) {
		return fmt.Errorf("index %q: %w", index, ErrBadIndex)
	}
	return nil
}

func decodeGap(req app.ChannelRequest, out any) error {
	raw, err := json.Marshal(req.Gap)
	if err != nil {
		return fmt.Errorf("encode gap: %w", err)
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return fmt.Errorf("%w: %w", ErrBadRequest, err)
	}
	return nil
}

func CostUSD(model string, in, out int) float64 {
	p := pricesPer1K[model]
	usd := float64(in)/tokensPer1K*p[0] + float64(out)/tokensPer1K*p[1]
	return math.Round(usd*costScale) / costScale
}

func runLimited(ctx context.Context, limit, count int, fn func(ctx context.Context, i int) error) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	sem := make(chan struct{}, limit)
	errs := make([]error, count)
	var wg sync.WaitGroup
	for i := range count {
		sem <- struct{}{}
		wg.Go(func() {
			defer func() { <-sem }()
			if errs[i] = fn(ctx, i); errs[i] != nil {
				cancel()
			}
		})
	}
	wg.Wait()
	return errors.Join(errs...)
}
