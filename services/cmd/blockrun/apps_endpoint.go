package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/sagemakerruntime"

	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
	"github.com/quannh0308/ceap/services/internal/models/modelrecipe/runner"
	"github.com/quannh0308/ceap/services/internal/platform/app"
)

const (
	// HashedKey is the only key an endpoint sees: a salted hash of the unit key, fresh for each run.
	HashedKey        = "__h"
	endpointBatch    = 100
	contractRows     = 5
	endpointMaxBytes = 5 << 20
	jsonType         = "application/json"
)

// endpointAPI is the one SageMaker call CEAP makes on an app's endpoint; it never creates, updates or deletes one.
type endpointAPI interface {
	InvokeEndpoint(ctx context.Context, in *sagemakerruntime.InvokeEndpointInput, opts ...func(*sagemakerruntime.Options)) (*sagemakerruntime.InvokeEndpointOutput, error)
}

func newEndpointClient(cfg aws.Config) endpointAPI { return sagemakerruntime.NewFromConfig(cfg) }

// endpointRow is what an endpoint gets for one unit: the hashed key and the declared feature columns, nothing else.
type endpointRow map[string]any

type endpointRequest struct {
	Rows []endpointRow `json:"rows"`
}

type endpointReply struct {
	Scores []map[string]any `json:"scores"`
}

// EndpointRows turns a hashed copy into the endpoint's rows: only the unit's declared feature columns and its hashed
// key, never CEAP's score, its history counts, a place or a time.
func EndpointRows(units []map[string]any) []endpointRow {
	rows := make([]endpointRow, 0, len(units))
	for _, u := range units {
		row := endpointRow{}
		if f, ok := u["features"].(map[string]any); ok {
			for k, v := range f {
				if k != HashedKey {
					row[k] = v
				}
			}
		}
		row[HashedKey] = u["unitKey"]
		rows = append(rows, row)
	}
	return rows
}

// CheckEndpointReply is the reply contract: JSON with a scores list holding exactly one finite number per sent key,
// each under the same hashed key. It returns the rows in the score contract's shape for CheckScoreRows.
func CheckEndpointReply(raw []byte, sent []string) ([]map[string]any, error) {
	var r endpointReply
	if err := json.Unmarshal(raw, &r); err != nil {
		return nil, fmt.Errorf("the reply is not JSON with a scores list: %w", err)
	}
	if r.Scores == nil {
		return nil, fmt.Errorf("the reply has no scores list; it must be {\"scores\": [{\"%s\": ..., \"score\": ...}]}", HashedKey)
	}
	if len(r.Scores) != len(sent) {
		return nil, fmt.Errorf("the reply scored %d of %d rows sent", len(r.Scores), len(sent))
	}
	out := make([]map[string]any, 0, len(r.Scores))
	seen := map[string]bool{}
	for i, s := range r.Scores {
		key, _ := s[HashedKey].(string)
		if !slices.Contains(sent, key) || seen[key] {
			return nil, fmt.Errorf("reply row %d names a %s that was not sent once", i+1, HashedKey)
		}
		seen[key] = true
		v, ok := s["score"].(float64)
		if !ok || math.IsNaN(v) || math.IsInf(v, 0) {
			return nil, fmt.Errorf("reply row %d has no score that is a number", i+1)
		}
		out = append(out, map[string]any{"unitKey": key, "score": v})
	}
	return out, nil
}

// callEndpoint sends one batch and checks the reply against the contract.
func callEndpoint(ctx context.Context, api endpointAPI, endpoint string, rows []endpointRow) ([]map[string]any, error) {
	body, err := json.Marshal(endpointRequest{Rows: rows})
	if err != nil {
		return nil, err
	}
	if len(body) > endpointMaxBytes {
		return nil, permanent("a batch of %d rows is over 5 MB; the endpoint gets fewer columns or smaller values", len(rows))
	}
	resp, err := api.InvokeEndpoint(ctx, &sagemakerruntime.InvokeEndpointInput{EndpointName: aws.String(endpoint), Body: body,
		ContentType: aws.String(jsonType), Accept: aws.String(jsonType)})
	if err != nil {
		return nil, permanent("the endpoint %s did not answer: %v", endpoint, err)
	}
	sent := make([]string, 0, len(rows))
	for _, r := range rows {
		k, _ := r[HashedKey].(string)
		sent = append(sent, k)
	}
	got, err := CheckEndpointReply(resp.Body, sent)
	if err != nil {
		return nil, permanent("the endpoint %s replied in the wrong shape: %v", endpoint, err)
	}
	return got, nil
}

// ScoreThroughEndpoint makes the contract call on the first few rows, refusing the app on a wrong reply before any
// more rows are sent, then scores the rest in batches.
func ScoreThroughEndpoint(ctx context.Context, api endpointAPI, endpoint string, rows []endpointRow) ([]map[string]any, error) {
	first := min(contractRows, len(rows))
	out, err := callEndpoint(ctx, api, endpoint, rows[:first])
	if err != nil {
		return nil, err
	}
	for start := first; start < len(rows); start += endpointBatch {
		got, err := callEndpoint(ctx, api, endpoint, rows[start:min(start+endpointBatch, len(rows))])
		if err != nil {
			return nil, err
		}
		out = append(out, got...)
	}
	return out, nil
}

// endpointHandler scores a block's hashed copy through the app's endpoint and writes the reply where a Glue app
// writes its output, so the score contract check, the holdout trial and promote apply to it unchanged.
func endpointHandler(_ *runner.BlockInput, b app.BlockBundle, ba app.BlockApp, collect func(context.Context, *runner.BlockInput) (runner.Output, error)) runner.Handler {
	return runner.Handler{Kind: runner.KindLambda, Run: func(ctx context.Context, in *runner.BlockInput) (runner.Output, error) {
		if ba.SageMaker == nil || ba.SageMaker.Endpoint == "" {
			return runner.Output{}, permanent("the app %s names no endpoint", b.App)
		}
		if err := appClients.ready(ctx); err != nil {
			return runner.Output{}, err
		}
		var cp appCopy
		if err := world.Lake.GetJSON(ctx, appInKey(in.Flow.RunID, in.Block), &cp); err != nil {
			return runner.Output{}, transient(err)
		}
		started := time.Now()
		rows, err := ScoreThroughEndpoint(ctx, appClients.invoke, ba.SageMaker.Endpoint, EndpointRows(cp.Units))
		if err != nil {
			return runner.Output{}, err
		}
		out := appOut{Rows: rows, Report: map[string]any{"endpoint": ba.SageMaker.Endpoint}, Seconds: time.Since(started).Seconds()}
		if err := world.Lake.PutJSON(ctx, appOutKey(in.Flow.RunID, in.Block), out); err != nil {
			return runner.Output{}, transient(err)
		}
		return collect(ctx, in)
	}}
}

// endpointProbe is an install-time contract call: the app, its bundle, the family it was uploaded to and the
// columns the family's recipe declares.
type endpointProbe struct {
	App     string   `json:"app"`
	SHA256  string   `json:"sha256"`
	Family  string   `json:"family"`
	Purpose string   `json:"purpose"`
	Columns []string `json:"columns"`
}

// ProbeRows are the contract call's rows: each declared column at 0 under a fresh hashed key.
func ProbeRows(columns []string) ([]endpointRow, error) {
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return nil, err
	}
	rows := make([]endpointRow, 0, contractRows)
	for i := range contractRows {
		row := endpointRow{HashedKey: hashKey(salt, fmt.Sprintf("probe-%d", i))}
		for _, c := range columns {
			row[c] = 0.0
		}
		rows = append(rows, row)
	}
	return rows, nil
}

func readEndpointProbe(t *runner.TaskInput) (endpointProbe, error) {
	var p endpointProbe
	if t.Candidate == nil {
		return p, permanent("an endpoint check names no app")
	}
	raw, _ := json.Marshal(t.Candidate.Job)
	if err := json.Unmarshal(raw, &p); err != nil || p.App == "" || len(p.SHA256) < 12 || p.Family == "" {
		return p, permanent("an endpoint check names its app, bundle and family")
	}
	return p, nil
}

// runAppEndpoint is the install-time contract call of an endpoint app: it sends probe rows with the declared columns
// and refuses the app when the reply is not one finite score per hashed key, or not a chance for a classify recipe.
func runAppEndpoint(ctx context.Context, t *runner.TaskInput) (map[string]any, error) {
	p, err := readEndpointProbe(t)
	if err != nil {
		return nil, err
	}
	if err := ensureReady(ctx); err != nil {
		return nil, err
	}
	if err := appClients.ready(ctx); err != nil {
		return nil, err
	}
	var b app.BlockBundle
	if err := world.Lake.GetJSON(ctx, app.BundleRecordKey(p.App, p.SHA256), &b); err != nil {
		return nil, permanent("no bundle %s %s was uploaded: %v", p.App, p.SHA256[:12], err)
	}
	if b.Family != p.Family {
		return nil, permanent("the bundle %s was uploaded to %s, not to %s", p.App, b.Family, p.Family)
	}
	ba, ok := b.FindBlock(mr.BlockScore, p.Purpose)
	if !ok || ba.Runtime != app.RuntimeSageMakerEndpoint || ba.SageMaker == nil {
		return nil, permanent("the app %s does not fill the score block with an endpoint for a %s recipe", p.App, p.Purpose)
	}
	rows, err := ProbeRows(p.Columns)
	if err != nil {
		return nil, err
	}
	got, err := callEndpoint(ctx, appClients.invoke, ba.SageMaker.Endpoint, rows)
	if err != nil {
		return nil, err
	}
	known := map[string]string{}
	for _, r := range rows {
		k := r[HashedKey].(string)
		known[k] = k
	}
	if _, _, err := CheckScoreRows(got, known, p.Purpose); err != nil {
		return nil, err
	}
	return map[string]any{"contract": "passed", "endpoint": ba.SageMaker.Endpoint, "rows": len(rows)}, nil
}
