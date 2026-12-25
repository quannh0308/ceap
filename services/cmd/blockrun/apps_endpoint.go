package main

import (
	"context"
	"encoding/json"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/sagemakerruntime"

	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
	"github.com/quannh0308/ceap/services/internal/models/modelrecipe/runner"
	"github.com/quannh0308/ceap/services/internal/platform/app"
	"github.com/quannh0308/ceap/services/internal/platform/app/endpointcall"
)

const endpointBatch = 100

// endpointAPI is the one SageMaker call CEAP makes on an app's endpoint; it never creates, updates or deletes one.
type endpointAPI = endpointcall.API

func newEndpointClient(cfg aws.Config) endpointAPI { return sagemakerruntime.NewFromConfig(cfg) }

// EndpointRows turns a hashed copy into the endpoint's rows: only the unit's declared feature columns and its hashed
// key, never CEAP's score, its history counts, or the unit's own place and time fields.
func EndpointRows(units []map[string]any) []endpointcall.Row {
	rows := make([]endpointcall.Row, 0, len(units))
	for _, u := range units {
		row := endpointcall.Row{}
		if f, ok := u["features"].(map[string]any); ok {
			for k, v := range f {
				if k != endpointcall.HashedKey {
					row[k] = v
				}
			}
		}
		row[endpointcall.HashedKey] = u["unitKey"]
		rows = append(rows, row)
	}
	return rows
}

func callEndpoint(ctx context.Context, api endpointAPI, endpoint string, rows []endpointcall.Row) ([]map[string]any, error) {
	got, err := endpointcall.Call(ctx, api, endpoint, rows)
	if err != nil {
		return nil, permanent("%v", err)
	}
	return got, nil
}

// ScoreThroughEndpoint makes the contract call on the first few rows, refusing the app on a wrong reply before any
// more rows are sent, then scores the rest in batches.
func ScoreThroughEndpoint(ctx context.Context, api endpointAPI, endpoint string, rows []endpointcall.Row) ([]map[string]any, error) {
	first := min(endpointcall.ProbeRows, len(rows))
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

// endpointProbe is a contract call by hand: the app, its bundle, the family it was uploaded to and the columns to send.
type endpointProbe struct {
	App     string   `json:"app"`
	SHA256  string   `json:"sha256"`
	Family  string   `json:"family"`
	Purpose string   `json:"purpose"`
	Columns []string `json:"columns"`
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

// runAppEndpoint runs the same contract call upload and every recipe save run, for an operator re-checking an
// installed app's endpoint.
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
	if err := endpointcall.Probe(ctx, appClients.invoke, ba.SageMaker.Endpoint, []string{p.Purpose}, p.Columns); err != nil {
		return nil, permanent("%v", err)
	}
	return map[string]any{"contract": "passed", "endpoint": ba.SageMaker.Endpoint, "rows": endpointcall.ProbeRows}, nil
}
