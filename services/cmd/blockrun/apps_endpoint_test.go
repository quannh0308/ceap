package main

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/service/sagemakerruntime"

	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
	"github.com/quannh0308/ceap/services/internal/models/modelrecipe/runner"
	"github.com/quannh0308/ceap/services/internal/platform/app"
)

// fakeEndpoint answers like an owner's endpoint: reply turns the rows it got into a reply body.
type fakeEndpoint struct {
	reply func(rows []map[string]any) any
	sent  [][]map[string]any
}

func (f *fakeEndpoint) InvokeEndpoint(_ context.Context, in *sagemakerruntime.InvokeEndpointInput, _ ...func(*sagemakerruntime.Options)) (*sagemakerruntime.InvokeEndpointOutput, error) {
	var req struct {
		Rows []map[string]any `json:"rows"`
	}
	if err := json.Unmarshal(in.Body, &req); err != nil {
		return nil, err
	}
	f.sent = append(f.sent, req.Rows)
	body, _ := json.Marshal(f.reply(req.Rows))
	return &sagemakerruntime.InvokeEndpointOutput{Body: body}, nil
}

func goodReply(rows []map[string]any) any {
	scores := make([]map[string]any, 0, len(rows))
	for _, r := range rows {
		scores = append(scores, map[string]any{HashedKey: r[HashedKey], "score": 0.25})
	}
	return map[string]any{"scores": scores}
}

func TestEndpointRowsSendOnlyDeclaredColumnsAndTheHash(t *testing.T) {
	rows := EndpointRows([]map[string]any{{"unitKey": "h1", "score": 0.9, "rows": 3, "zone": "z", "day": "d", "values": []any{1},
		"features": map[string]any{"amount": 12.0, "age": 3.0}}})
	if len(rows) != 1 || len(rows[0]) != 3 || rows[0][HashedKey] != "h1" || rows[0]["amount"] != 12.0 || rows[0]["age"] != 3.0 {
		t.Fatalf("rows = %v", rows)
	}
}

func TestCheckEndpointReplyRefusesWrongShapes(t *testing.T) {
	sent := []string{"a", "b"}
	cases := map[string]string{
		"not JSON":            `scores`,
		"no scores list":      `{"predictions": [0.1, 0.2]}`,
		"scored 1 of 2":       `{"scores": [{"__h": "a", "score": 0.1}]}`,
		"was not sent once":   `{"scores": [{"__h": "a", "score": 0.1}, {"__h": "a", "score": 0.2}]}`,
		"score that is a num": `{"scores": [{"__h": "a", "score": "high"}, {"__h": "b", "score": 0.2}]}`,
	}
	for want, body := range cases {
		if _, err := CheckEndpointReply([]byte(body), sent); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: err = %v", want, err)
		}
	}
	got, err := CheckEndpointReply([]byte(`{"scores": [{"__h": "b", "score": 0.2}, {"__h": "a", "score": 0.1}]}`), sent)
	if err != nil || len(got) != 2 || got[0]["unitKey"] != "b" {
		t.Fatalf("got %v, %v", got, err)
	}
}

func TestScoreThroughEndpointStopsAtTheContractCall(t *testing.T) {
	rows := make([]endpointRow, 250)
	for i := range rows {
		rows[i] = endpointRow{HashedKey: hashKey([]byte("s"), string(rune('a'+i%26))+strings.Repeat("x", i))}
	}
	bad := &fakeEndpoint{reply: func([]map[string]any) any { return []float64{0.1} }}
	if _, err := ScoreThroughEndpoint(context.Background(), bad, "owner-model", rows); err == nil || !strings.Contains(err.Error(), "wrong shape") {
		t.Fatalf("err = %v", err)
	}
	if len(bad.sent) != 1 || len(bad.sent[0]) != contractRows {
		t.Fatalf("a wrong endpoint got %d calls", len(bad.sent))
	}
	good := &fakeEndpoint{reply: goodReply}
	got, err := ScoreThroughEndpoint(context.Background(), good, "owner-model", rows)
	if err != nil || len(got) != 250 || len(good.sent) != 4 {
		t.Fatalf("got %d rows in %d calls: %v", len(got), len(good.sent), err)
	}
}

func scoreApp(endpoint string) app.BlockApp {
	return app.BlockApp{Block: mr.BlockScore, Purposes: []string{mr.PurposeClassify}, Runtime: app.RuntimeSageMakerEndpoint,
		SageMaker: &app.SageMakerBlock{Endpoint: endpoint}, Cost: app.StageCost{RowsPerWorkerSecond: 100}}
}

func TestEndpointHandlerWritesTheAppOutputForTheScoreCheck(t *testing.T) {
	ep := &fakeEndpoint{reply: goodReply}
	lake := useAppFakes(t, nil, nil, ep)
	in := &runner.BlockInput{Block: mr.BlockScore, Flow: mr.FlowInput{RunID: "run-2"}}
	cp := appCopy{Units: []map[string]any{{"unitKey": "h1", "score": 0.5, "features": map[string]any{"x": 1.0}}, {"unitKey": "h2", "features": map[string]any{"x": 2.0}}}}
	if err := lake.PutJSON(context.Background(), appInKey("run-2", mr.BlockScore), cp); err != nil {
		t.Fatal(err)
	}
	collected := false
	h := endpointHandler(in, app.BlockBundle{App: "owner-score"}, scoreApp("owner-model"), func(ctx context.Context, in *runner.BlockInput) (runner.Output, error) {
		var out appOut
		if err := world.Lake.GetJSON(ctx, appOutKey(in.Flow.RunID, in.Block), &out); err != nil {
			return runner.Output{}, err
		}
		scores, _, err := CheckScoreRows(out.Rows, map[string]string{"h1": "u1", "h2": "u2"}, mr.PurposeClassify)
		collected = err == nil && scores["u1"] == 0.25 && scores["u2"] == 0.25
		return runner.Output{}, err
	})
	if h.Kind != runner.KindLambda {
		t.Fatalf("kind = %s", h.Kind)
	}
	if _, err := h.Run(context.Background(), in); err != nil || !collected {
		t.Fatalf("err = %v, collected = %v", err, collected)
	}
	if _, has := ep.sent[0][0]["score"]; has {
		t.Fatal("the endpoint saw CEAP's score")
	}
}

func probeTask(i AppInstall) *runner.TaskInput {
	return &runner.TaskInput{Request: runner.Request{Op: runner.OpTask, Task: TaskAppEndpoint, Candidate: &runner.CandidateTask{ID: "probe",
		Job: map[string]any{"app": i.App, "sha256": i.SHA256, "family": i.Family, "purpose": mr.PurposeClassify, "columns": []string{"x", "y"}}}}}
}

func TestRunAppEndpointIsTheInstallContractCall(t *testing.T) {
	cases := map[string]func([]map[string]any) any{
		"":            goodReply,
		"wrong shape": func([]map[string]any) any { return map[string]any{"predictions": []float64{0.1}} },
		"chance between 0 and 1": func(rows []map[string]any) any {
			r := goodReply(rows).(map[string]any)
			r["scores"].([]map[string]any)[0]["score"] = 7.0
			return r
		},
		"was not sent once": func(rows []map[string]any) any {
			r := goodReply(rows).(map[string]any)
			r["scores"].([]map[string]any)[0][HashedKey] = "zz"
			return r
		},
	}
	for want, reply := range cases {
		ep := &fakeEndpoint{reply: reply}
		lake := useAppFakes(t, nil, nil, ep)
		putBundle(t, lake, installA, scoreApp("owner-model"))
		out, err := runAppEndpoint(context.Background(), probeTask(installA))
		if want == "" {
			if err != nil || out["contract"] != "passed" || len(ep.sent[0][0]) != 3 {
				t.Fatalf("a correct endpoint: %v, %v, sent %v", out, err, ep.sent)
			}
			continue
		}
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: err = %v", want, err)
		}
	}
}
