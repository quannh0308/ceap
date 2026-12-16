package ragenrich

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"math"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/bedrockruntime"
	"github.com/aws/aws-sdk-go-v2/service/bedrockruntime/types"

	"github.com/quannh0308/ceap/services/internal/platform/app"
)

var errBoom = errors.New("boom")

type fakeEmbedder struct {
	mu    sync.Mutex
	texts []string
	err   error
}

func (f *fakeEmbedder) Embed(_ context.Context, text string) (Embedding, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return Embedding{}, f.err
	}
	f.texts = append(f.texts, text)
	return Embedding{Vector: buildVector(text), Tokens: EstimateTokens(text)}, nil
}

func (f *fakeEmbedder) calls() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.texts)
}

func buildVector(text string) []float32 {
	v := make([]float32, Dimension)
	words := strings.FieldsFunc(strings.ToLower(text), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
	for _, w := range words {
		sum := sha256.Sum256([]byte(w))
		v[int(sum[0])%Dimension]++
	}
	return v
}

type memVectors struct {
	mu      sync.Mutex
	indexes map[string]map[string]Passage
	queried []Scope
	err     error
}

func newMemVectors() *memVectors { return &memVectors{indexes: map[string]map[string]Passage{}} }

func (m *memVectors) EnsureIndex(_ context.Context, index string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.err != nil {
		return m.err
	}
	if m.indexes[index] == nil {
		m.indexes[index] = map[string]Passage{}
	}
	return nil
}

func (m *memVectors) PutPassages(_ context.Context, index string, passages []Passage) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, p := range passages {
		m.indexes[index][p.Key] = p
	}
	return nil
}

func (m *memVectors) DeletePassages(_ context.Context, index string, keys []string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, k := range keys {
		delete(m.indexes[index], k)
	}
	return nil
}

func (m *memVectors) QueryPassages(_ context.Context, index string, vector []float32, topK int, scope Scope) ([]Passage, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.err != nil {
		return nil, m.err
	}
	m.queried = append(m.queried, scope)
	var out []Passage
	for _, p := range m.indexes[index] {
		if !scope.Keeps(p) {
			continue
		}
		p.Score = cosine(vector, p.Vector)
		out = append(out, p)
	}
	slices.SortFunc(out, func(a, b Passage) int {
		if a.Score != b.Score {
			return int(math.Copysign(1, b.Score-a.Score))
		}
		return strings.Compare(a.Key, b.Key)
	})
	return out[:min(topK, len(out))], nil
}

func (m *memVectors) DeleteIndexes(_ context.Context, prefix string) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	n := 0
	for name := range m.indexes {
		if strings.HasPrefix(name, prefix) {
			delete(m.indexes, name)
			n++
		}
	}
	return n, m.err
}

func cosine(a, b []float32) float64 {
	var dot, na, nb float64
	for i := range a {
		dot += float64(a[i]) * float64(b[i])
		na += float64(a[i]) * float64(a[i])
		nb += float64(b[i]) * float64(b[i])
	}
	if na == 0 || nb == 0 {
		return 0
	}
	return dot / math.Sqrt(na*nb)
}

type memSources struct {
	mu    sync.Mutex
	items map[string]SourceState
	err   error
}

func newMemSources() *memSources { return &memSources{items: map[string]SourceState{}} }

func (m *memSources) GetSource(_ context.Context, index, sourceID string) (SourceState, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, ok := m.items[index+"|"+sourceID]
	return s, ok, m.err
}

func (m *memSources) PutSource(_ context.Context, s SourceState) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.items[s.Index+"|"+s.SourceID] = s
	return nil
}

type fakeModel struct {
	reply   string
	prompts []string
	systems []string
	err     error
}

func (f *fakeModel) Converse(_ context.Context, in *bedrockruntime.ConverseInput, _ ...func(*bedrockruntime.Options)) (*bedrockruntime.ConverseOutput, error) {
	for _, c := range in.System {
		if t, ok := c.(*types.SystemContentBlockMemberText); ok {
			f.systems = append(f.systems, t.Value)
		}
	}
	for _, c := range in.Messages[0].Content {
		if t, ok := c.(*types.ContentBlockMemberText); ok {
			f.prompts = append(f.prompts, t.Value)
		}
	}
	if f.err != nil {
		return nil, f.err
	}
	return &bedrockruntime.ConverseOutput{
		Output: &types.ConverseOutputMemberMessage{Value: types.Message{Content: []types.ContentBlock{&types.ContentBlockMemberText{Value: f.reply}}}},
		Usage:  &types.TokenUsage{InputTokens: aws.Int32(1000), OutputTokens: aws.Int32(40)},
	}, nil
}

type world struct {
	embed   *fakeEmbedder
	vectors *memVectors
	sources *memSources
	model   *fakeModel
}

func newWorld() *world {
	return &world{embed: &fakeEmbedder{}, vectors: newMemVectors(), sources: newMemSources(), model: &fakeModel{}}
}

func (w *world) deps() Deps {
	return Deps{
		Embedder: w.embed, Model: w.model, Vectors: w.vectors, Sources: w.sources, Stage: "dev",
		EmbedModel: "amazon.titan-embed-text-v2:0", TextModel: "amazon.nova-lite-v1:0", TopK: 3,
		Now: func() time.Time { return time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC) },
	}
}

func buildRequest(kind string, gap any) app.ChannelRequest {
	raw, _ := json.Marshal(gap)
	var m map[string]any
	_ = json.Unmarshal(raw, &m)
	return app.ChannelRequest{Contract: app.Contract, ActionID: "a1", Kind: kind, Gap: m}
}

func readResult[T any](t *testing.T, reply app.ChannelReply) T {
	t.Helper()
	var out T
	if err := json.Unmarshal(reply.Result, &out); err != nil {
		t.Fatalf("result %s: %v", reply.Result, err)
	}
	return out
}
