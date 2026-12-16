package enrich

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/platform/app"
	"github.com/quannh0308/ceap/services/internal/platform/appkit/ragenrich"
	"github.com/quannh0308/ceap/services/internal/platform/llm"
)

const (
	RunIndexed       = "indexed"
	KeyProgram       = "program"
	KeyTextColumns   = "text_columns"
	KeySourceColumn  = "source_column"
	MaxIndexRows     = 50000
	maxDocumentChars = 20000
	IndexCallTimeout = 5 * time.Minute
	indexRowsSQL     = `SELECT DISTINCT CAST(%[1]s AS varchar) AS source, %[2]s
FROM %[3]s
WHERE _dataset_version = ? AND %[1]s IS NOT NULL
ORDER BY 1 LIMIT %[4]d`
)

var programPattern = regexp.MustCompile(`^[a-z][a-z0-9-]{2,39}$`)

type LatestReader interface {
	GetLatestDataset(ctx context.Context, id string) (dataset.Dataset, error)
}

// Indexer turns a reference dataset into passages in the rag-enrich app's index, as that app's index connector.
type Indexer struct {
	Rows     Querier
	Datasets LatestReader
	Profiles dataset.ProfileReader
	Apps     AppDeps
	Catalog  string
	Kinds    func(appID, name string) string
}

type source struct {
	table   string
	column  string
	texts   []string
	pii     []string
	version int
}

func (x Indexer) Handles(appID, name string) bool {
	return x.Kinds != nil && x.Kinds(appID, name) == app.ConnectorIndex
}

func (x Indexer) IndexSource(ctx context.Context, link *app.ConnectorLink, run app.ConnectorRun) app.ConnectorRun {
	src, err := x.readSource(ctx, link)
	if err != nil {
		run.Status, run.Reason = app.RunFailed, err.Error()
		return run
	}
	run.Version = src.version
	docs, err := x.readDocuments(ctx, src)
	if err != nil {
		run.Status, run.Reason = app.RunFailed, err.Error()
		return run
	}
	total, err := x.sendBatches(ctx, link, run.RunID, src, docs)
	if err != nil {
		run.Status, run.Reason = app.RunFailed, err.Error()
		return run
	}
	run.Status = RunIndexed
	run.Reason = fmt.Sprintf("%d sources indexed, %d unchanged, %d skipped, %d passages, %d tokens, $%.4f with %s",
		total.Indexed, total.Unchanged, total.Skipped, total.Passages, total.Tokens, total.CostUSD, total.EmbeddingModel)
	return run
}

func (x Indexer) readSource(ctx context.Context, link *app.ConnectorLink) (source, error) {
	if !programPattern.MatchString(link.Config[KeyProgram]) {
		return source{}, fmt.Errorf("config %s must name a program: %w", KeyProgram, ragenrich.ErrBadRequest)
	}
	ds, err := x.Datasets.GetLatestDataset(ctx, link.DatasetID)
	if err != nil {
		return source{}, fmt.Errorf("read dataset %s: %w", link.DatasetID, err)
	}
	if ds.Status != dataset.StatusReady {
		return source{}, fmt.Errorf("dataset %s version %d is %s, not READY: %w", ds.ID, ds.Version, ds.Status, ragenrich.ErrBadRequest)
	}
	cols, err := x.Profiles.ReadProfile(ctx, ds.ID, ds.Version)
	if err != nil {
		return source{}, fmt.Errorf("read columns of %s: %w", ds.ID, err)
	}
	src := source{table: ds.ID, version: ds.Version, pii: ds.Schema.PIIColumns, column: link.Config[KeySourceColumn]}
	if src.column == "" && len(ds.Schema.EntityKey) > 0 {
		src.column = ds.Schema.EntityKey[0]
	}
	src.texts = splitColumns(link.Config[KeyTextColumns])
	return src, checkSourceColumns(cols, src)
}

func splitColumns(v string) []string {
	var out []string
	for c := range strings.SplitSeq(v, ",") {
		if c = strings.TrimSpace(c); c != "" {
			out = append(out, c)
		}
	}
	return out
}

func checkSourceColumns(cols []dataset.ColumnProfile, src source) error {
	known := func(name string) bool {
		return columnPattern.MatchString(name) && slices.ContainsFunc(cols, func(c dataset.ColumnProfile) bool { return c.Name == name })
	}
	if len(src.texts) == 0 || !known(src.column) {
		return fmt.Errorf("config needs %s and a known %s: %w", KeyTextColumns, KeySourceColumn, ErrUnknownField)
	}
	for _, c := range src.texts {
		if !known(c) {
			return fmt.Errorf("text column %q: %w", c, ErrUnknownField)
		}
	}
	return nil
}

func (x Indexer) readDocuments(ctx context.Context, src source) ([]ragenrich.Document, error) {
	parts := make([]string, len(src.texts))
	for i, c := range src.texts {
		parts[i] = "CAST(" + quoteIdentifier(c) + " AS varchar)"
	}
	t := quoteIdentifier(x.Catalog) + `."ceap".` + quoteIdentifier("ds_"+src.table)
	sql := fmt.Sprintf(indexRowsSQL, quoteIdentifier(src.column), strings.Join(parts, ", "), t, MaxIndexRows)
	rows, err := queryRows(ctx, x.Rows, sql, []string{strconv.Itoa(src.version)})
	if err != nil {
		return nil, fmt.Errorf("read the text of %s: %w", src.table, err)
	}
	return BuildDocuments(rows, src.texts, src.pii), nil
}

func BuildDocuments(rows [][]string, texts, pii []string) []ragenrich.Document {
	bySource := map[string][]string{}
	for _, row := range rows {
		if len(row) == 0 || row[0] == "" {
			continue
		}
		if text := buildText(row[1:], texts, pii); text != "" && !slices.Contains(bySource[row[0]], text) {
			bySource[row[0]] = append(bySource[row[0]], text)
		}
	}
	out := make([]ragenrich.Document, 0, len(bySource))
	for _, id := range slices.Sorted(maps.Keys(bySource)) {
		out = append(out, ragenrich.Document{SourceID: id, Text: llm.CleanText(strings.Join(bySource[id], "\n"), maxDocumentChars)})
	}
	return out
}

func buildText(values, texts, pii []string) string {
	var lines []string
	for i, c := range texts {
		if i >= len(values) || slices.Contains(pii, c) || strings.TrimSpace(values[i]) == "" {
			continue
		}
		v := ScrubText(strings.TrimSpace(values[i]))
		if len(texts) > 1 {
			v = c + ": " + v
		}
		lines = append(lines, v)
	}
	return strings.Join(lines, "\n")
}

func (x Indexer) sendBatches(ctx context.Context, link *app.ConnectorLink, runID string, src source, docs []ragenrich.Document) (ragenrich.IndexResult, error) {
	var total ragenrich.IndexResult
	key, err := x.Apps.Secrets.GetSecret(ctx, app.SigningKeyName(x.Apps.Stage, link.AppID))
	if err != nil {
		return total, fmt.Errorf("read signing key: %w", err)
	}
	d := app.Dispatcher{Invoker: x.Apps.Invoker, Target: link.Target, Key: key, Timeout: IndexCallTimeout, Sleep: x.Apps.Sleep}
	for n, start := 0, 0; start < len(docs); n, start = n+1, start+ragenrich.MaxBatchDocs {
		batch := ragenrich.IndexBatch{
			Index: IndexName(x.Apps.Stage, link.Config[KeyProgram]), DatasetID: src.table, DatasetVersion: src.version,
			Documents: docs[start:min(start+ragenrich.MaxBatchDocs, len(docs))],
		}
		res, err := sendBatch(ctx, d, fmt.Sprintf("%s-%d", runID, n), batch)
		if err != nil {
			return total, err
		}
		total = addIndexResult(total, res)
	}
	return total, nil
}

func sendBatch(ctx context.Context, d app.Dispatcher, actionID string, batch ragenrich.IndexBatch) (ragenrich.IndexResult, error) {
	var res ragenrich.IndexResult
	reply, err := CallApp(ctx, d, actionID, ragenrich.KindIndex, batch)
	if err != nil {
		return res, fmt.Errorf("index batch %s: %w", actionID, err)
	}
	if reply.Status != app.StatusSent {
		return res, fmt.Errorf("index batch %s replied %s %s: %w", actionID, reply.Status, reply.Result, app.ErrBadReply)
	}
	if err := json.Unmarshal(reply.Result, &res); err != nil {
		return res, fmt.Errorf("index batch %s: %w: %w", actionID, app.ErrBadReply, err)
	}
	return res, nil
}

func addIndexResult(a, b ragenrich.IndexResult) ragenrich.IndexResult {
	a.Indexed += b.Indexed
	a.Unchanged += b.Unchanged
	a.Skipped += b.Skipped
	a.Passages += b.Passages
	a.Tokens += b.Tokens
	a.CostUSD += b.CostUSD
	a.EmbeddingModel = b.EmbeddingModel
	return a
}
