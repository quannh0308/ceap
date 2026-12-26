package recipefeatures

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/quannh0308/ceap/services/internal/models/registry"
)

// ErrMismatch is a refusal because what would score the event is not the live version.
var ErrMismatch = errors.New("version mismatch")

// ErrNotServable is a version that cannot be served per event yet, with the reason in words.
var ErrNotServable = errors.New("not servable per event")

// Objects opens a stored object.
type Objects interface {
	Open(ctx context.Context, key string) (io.ReadCloser, error)
}

// Online reads a version's online feature items.
type Online interface {
	// Row is the stored features of the batch row with this entity key, or nil when batch scored no such row.
	Row(ctx context.Context, pk, entityKey string) (map[string]float64, error)
	// History is a history key's earlier rows, or nil.
	History(ctx context.Context, pk, key string) (*HistoryItem, error)
}

// Embedder embeds one masked value with the version's model.
type Embedder interface {
	Embed(ctx context.Context, e Embedding, value string) ([]float64, error)
}

// Endpoint scores one record on a SageMaker endpoint and says which version answered.
type Endpoint interface {
	Score(ctx context.Context, endpoint string, record map[string]any) (score, chance float64, served int, err error)
}

// Version is the live version the lane serves: its number, and where its files are.
type Version struct {
	RecipeID string
	Number   int
	Path     string
	Learner  string
	Endpoint string
}

// Scored is the event's score, chance and the row they came from.
type Scored struct {
	Score   float64
	Chance  float64
	Row     Row
	From    map[string]string
	Missing []string
	Served  int
	Words   string
}

// Server serves SageMaker versions per event. Specs and trees are cached by key.
type Server struct {
	Objects  Objects
	Online   Online
	Embedder Embedder
	Endpoint Endpoint

	mu    sync.Mutex
	specs map[string]Spec
	trees map[string]*registry.Ensemble
}

const maxCached = 16

// Serve scores one event with the live version, or refuses with both versions in words.
func (s *Server) Serve(ctx context.Context, v Version, unitKey string, record map[string]any, now time.Time) (Scored, error) {
	spec, err := s.spec(ctx, v)
	if err != nil {
		return Scored{}, err
	}
	if spec.RecipeID != v.RecipeID || spec.ModelVersion != v.Number {
		return Scored{}, fmt.Errorf("%w: the serving file of recipe %s holds model version %d of %s, but the live model is version %d; nothing was scored",
			ErrMismatch, v.RecipeID, spec.ModelVersion, spec.RecipeID, v.Number)
	}
	if spec.Endpoint != "" {
		return s.serveEndpoint(ctx, v, spec, record)
	}
	in, err := s.inputs(ctx, spec, unitKey, record, now)
	if err != nil {
		return Scored{}, err
	}
	e, err := s.ensemble(ctx, spec)
	if err != nil {
		return Scored{}, err
	}
	b := spec.Build(in)
	score := e.Predict(b.Row)
	return Scored{Score: score, Chance: spec.Calibrator.Chance(score), Row: b.Row, From: b.From, Missing: b.Missing, Served: v.Number,
		Words: fmt.Sprintf("model version %d scored the event from %s", v.Number, describeFrom(b, spec.EntityKey(record)))}, nil
}

func (s *Server) serveEndpoint(ctx context.Context, v Version, spec Spec, record map[string]any) (Scored, error) {
	if s.Endpoint == nil {
		return Scored{}, fmt.Errorf("%w: model version %d is a network, and this lane has no endpoint caller", ErrNotServable, v.Number)
	}
	score, chance, served, err := s.Endpoint.Score(ctx, spec.Endpoint, map[string]any{"text": JoinText(record, spec.Text)})
	if err != nil {
		return Scored{}, err
	}
	if served != v.Number {
		return Scored{}, fmt.Errorf("%w: the endpoint %s still serves model version %d, but the live model is version %d; nothing was scored",
			ErrMismatch, spec.Endpoint, served, v.Number)
	}
	return Scored{Score: score, Chance: chance, Served: served, Words: fmt.Sprintf("model version %d scored the event on endpoint %s", served, spec.Endpoint)}, nil
}

func (s *Server) inputs(ctx context.Context, spec Spec, unitKey string, record map[string]any, now time.Time) (Inputs, error) {
	in := Inputs{Record: record, Now: now}
	var err error
	if in.Stored, err = s.storedRow(ctx, spec, record); err != nil {
		return in, err
	}
	if spec.History != nil && spec.History.Key != "" && needs(spec.Features, "h_") {
		if in.History, err = s.Online.History(ctx, spec.Online, historyKey(spec, unitKey, record)); err != nil {
			return in, err
		}
	}
	in.Embedding, err = s.embedding(ctx, spec, record)
	return in, err
}

// storedRow is the batch row the event names, for a version with stored features. Those features describe one scored
// row (an order, say), not its unit, so the row must be named and found; otherwise the event is refused rather than
// scored from another row's values.
func (s *Server) storedRow(ctx context.Context, spec Spec, record map[string]any) (map[string]float64, error) {
	if len(spec.Stored) == 0 {
		return nil, nil
	}
	if spec.StoredBy != StoredByEntity {
		return nil, fmt.Errorf("%w: model version %d keeps %s per unit from its last batch row, so an event cannot get the score batch gave "+
			"each row; the next batch score of this version keeps them per scored row; nothing was scored", ErrNotServable, spec.ModelVersion, plural(len(spec.Stored), "stored feature"))
	}
	key := spec.EntityKey(record)
	if key == "" {
		return nil, fmt.Errorf("%w: model version %d reads %s from the batch row the event names, and the event's record names no row: "+
			"it has no entityKey%s; nothing was scored", ErrNotServable, spec.ModelVersion, plural(len(spec.Stored), "feature"), spec.keyColumnsWords())
	}
	row, err := s.Online.Row(ctx, spec.Online, key)
	if err != nil {
		return nil, err
	}
	if row == nil {
		return nil, fmt.Errorf("%w: model version %d has no batch row for entity %s; it reads %s from the row batch scored, and a new "+
			"row gets them from the next batch score; nothing was scored", ErrNotServable, spec.ModelVersion, key, plural(len(spec.Stored), "feature"))
	}
	return row, nil
}

// EntityKey is the batch row an event names: its entityKey field, else the values of the data's own key columns, each
// cast to text as the serve job cast it and joined by EntitySep. "" means the event names no row.
func (s Spec) EntityKey(record map[string]any) string {
	if k, _ := record["entityKey"].(string); k != "" {
		return k
	}
	if len(s.EntityColumns) == 0 {
		return ""
	}
	parts := make([]string, len(s.EntityColumns))
	for i, c := range s.EntityColumns {
		v, ok := SparkText(record[c.Name], c.Type)
		if !ok {
			return ""
		}
		parts[i] = v
	}
	return strings.Join(parts, EntitySep)
}

func (s Spec) keyColumnsWords() string {
	if len(s.EntityColumns) == 0 {
		return ""
	}
	names := make([]string, len(s.EntityColumns))
	for i, c := range s.EntityColumns {
		names[i] = c.Name
	}
	return " and no value for " + strings.Join(names, ", ")
}

// historyKey is the event's history key value, as the batch keyed its items; with none, the unit's key.
func historyKey(spec Spec, unitKey string, record map[string]any) string {
	if raw, ok := record[spec.History.Key]; ok && raw != nil {
		k, _ := SparkText(raw, "string")
		return k
	}
	return unitKey
}

func (s *Server) embedding(ctx context.Context, spec Spec, record map[string]any) ([]float64, error) {
	if spec.Embedding == nil || !needs(spec.Features, spec.Embedding.Prefix) {
		return nil, nil
	}
	if s.Embedder == nil {
		return nil, fmt.Errorf("%w: model version %d reads an embedding of %s, and this lane has no embedder", ErrNotServable, spec.ModelVersion, spec.Embedding.Column)
	}
	value, _ := record[spec.Embedding.Column].(string)
	return s.Embedder.Embed(ctx, *spec.Embedding, value)
}

func needs(features []string, prefix string) bool {
	return slices.ContainsFunc(features, func(f string) bool { return strings.HasPrefix(f, prefix) })
}

// describeFrom says where the row's values came from, in words: "3 features from the event's record and 1 feature
// with no value (r_days_since_prev)".
func describeFrom(b Built, entity string) string {
	count := map[string]int{}
	for _, f := range b.From {
		if f != "" {
			count[f]++
		}
	}
	where := map[string]string{
		"record":    "from the event's record",
		"stored":    "from the batch row of entity " + entity,
		"history":   "from the history item",
		"embedding": "from the embedding",
	}
	keys := make([]string, 0, len(count))
	for k := range count {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys)+1)
	for _, k := range keys {
		parts = append(parts, plural(count[k], "feature")+" "+cmpOr(where[k], "from the "+k))
	}
	if len(b.Missing) > 0 {
		parts = append(parts, fmt.Sprintf("%s with no value (%s)", plural(len(b.Missing), "feature"), strings.Join(b.Missing, ", ")))
	}
	if len(parts) == 0 {
		return "no features"
	}
	if len(parts) == 1 {
		return parts[0]
	}
	return strings.Join(parts[:len(parts)-1], ", ") + " and " + parts[len(parts)-1]
}

func plural(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return fmt.Sprintf("%d %ss", n, noun)
}

func cmpOr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func (s *Server) spec(ctx context.Context, v Version) (Spec, error) {
	key := Key(v.RecipeID, v.Number)
	s.mu.Lock()
	cached, ok := s.specs[key]
	s.mu.Unlock()
	if ok {
		return cached, nil
	}
	body, err := s.Objects.Open(ctx, key)
	if err != nil {
		return Spec{}, fmt.Errorf("%w: model version %d of %s has no serving file yet (%w); a batch score of this version writes it", ErrNotServable, v.Number, v.RecipeID, err)
	}
	defer body.Close()
	raw, err := io.ReadAll(body)
	if err != nil {
		return Spec{}, err
	}
	spec, err := ReadSpec(raw)
	if err != nil {
		return Spec{}, fmt.Errorf("%w: %w", ErrNotServable, err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.specs == nil || len(s.specs) >= maxCached {
		s.specs = map[string]Spec{}
	}
	s.specs[key] = spec
	return spec, nil
}

func (s *Server) ensemble(ctx context.Context, spec Spec) (*registry.Ensemble, error) {
	s.mu.Lock()
	cached := s.trees[spec.Trees]
	s.mu.Unlock()
	if cached != nil {
		return cached, nil
	}
	body, err := s.Objects.Open(ctx, spec.Trees)
	if err != nil {
		return nil, fmt.Errorf("open the trees of model version %d: %w", spec.ModelVersion, err)
	}
	defer body.Close()
	e, err := registry.LoadEnsemble(body)
	if err != nil {
		return nil, fmt.Errorf("%w: the trees of model version %d: %w", ErrNotServable, spec.ModelVersion, err)
	}
	if !sameSet(e.Features, spec.Features) {
		return nil, fmt.Errorf("%w: the trees of model version %d read %d features and its serving file builds %d other ones", ErrMismatch,
			spec.ModelVersion, len(e.Features), len(spec.Features))
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.trees == nil || len(s.trees) >= maxCached {
		s.trees = map[string]*registry.Ensemble{}
	}
	s.trees[spec.Trees] = e
	return e, nil
}

func sameSet(a, b []string) bool {
	x, y := slices.Clone(a), slices.Clone(b)
	slices.Sort(x)
	slices.Sort(y)
	return slices.Equal(x, y)
}

// TextSep joins a network's text columns, as deep/infer.py and the serve job join them.
const TextSep = "\n"

// JoinText is the one text a network reads from a record: each column in order, a missing or null one as "".
func JoinText(record map[string]any, columns []string) string {
	parts := make([]string, len(columns))
	for i, c := range columns {
		switch v := record[c].(type) {
		case nil:
		case string:
			parts[i] = v
		default:
			parts[i] = fmt.Sprint(v)
		}
	}
	return strings.Join(parts, TextSep)
}

// ReadHistory reads a stored history item.
func ReadHistory(raw string) (*HistoryItem, error) {
	var h HistoryItem
	if err := json.Unmarshal([]byte(raw), &h); err != nil {
		return nil, fmt.Errorf("a stored history item is not JSON: %w", err)
	}
	return &h, nil
}

// Finite says whether a score is a number.
func Finite(v float64) bool { return !math.IsNaN(v) && !math.IsInf(v, 0) }
