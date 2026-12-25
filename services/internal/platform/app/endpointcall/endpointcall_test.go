package endpointcall

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/service/sagemakerruntime"

	"github.com/quannh0308/ceap/services/internal/platform/app"
)

type fakeEndpoint struct {
	reply func(rows []map[string]any) any
	err   error
	calls []string
	sent  [][]map[string]any
}

func (f *fakeEndpoint) InvokeEndpoint(_ context.Context, in *sagemakerruntime.InvokeEndpointInput, _ ...func(*sagemakerruntime.Options)) (*sagemakerruntime.InvokeEndpointOutput, error) {
	f.calls = append(f.calls, *in.EndpointName)
	if f.err != nil {
		return nil, f.err
	}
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

func scores(v float64) func(rows []map[string]any) any {
	return func(rows []map[string]any) any {
		out := make([]map[string]any, 0, len(rows))
		for _, r := range rows {
			out = append(out, map[string]any{HashedKey: r[HashedKey], "score": v})
		}
		return map[string]any{"scores": out}
	}
}

func TestIsCEAPEndpointComparesAsSageMakerDoes(t *testing.T) {
	for _, n := range []string{"ceap-dev-scorer", "CEAP-dev-scorer", "Ceap-x", " ceap-dev", "arn:aws:sagemaker:us-east-1:111122223333:endpoint/ceap-dev-scorer",
		"arn:aws:sagemaker:us-east-1:111122223333:endpoint/CEAP-dev", "arn:aws:sagemaker:us-east-1:111122223333:endpoint/ ceap-x"} {
		if !IsCEAPEndpoint(n) {
			t.Errorf("%q reads as an owner endpoint", n)
		}
	}
	for _, n := range []string{"owner-model", "my-ceap-model", "ceapmodel", "arn:aws:sagemaker:us-east-1:111122223333:endpoint/owner"} {
		if IsCEAPEndpoint(n) {
			t.Errorf("%q reads as a CEAP endpoint", n)
		}
	}
}

func TestCheckReplyRefusesWrongShapes(t *testing.T) {
	sent := []string{"a", "b"}
	cases := map[string]string{
		"not JSON":            `scores`,
		"not JSON with":       `[0.1, 0.2]`,
		"no scores list":      `{"predictions": [0.1, 0.2]}`,
		"scored 1 of 2":       `{"scores": [{"__h": "a", "score": 0.1}]}`,
		"was not sent once":   `{"scores": [{"__h": "a", "score": 0.1}, {"__h": "a", "score": 0.2}]}`,
		"score that is a num": `{"scores": [{"__h": "a", "score": "high"}, {"__h": "b", "score": 0.2}]}`,
	}
	for want, body := range cases {
		if _, err := CheckReply([]byte(body), sent); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: err = %v", want, err)
		}
	}
	got, err := CheckReply([]byte(`{"scores": [{"__h": "b", "score": 0.2}, {"__h": "a", "score": 0.1}]}`), sent)
	if err != nil || len(got) != 2 || got[0]["unitKey"] != "b" {
		t.Fatalf("got %v, %v", got, err)
	}
}

func TestProbeRefusesAndNamesTheReason(t *testing.T) {
	cases := map[string]*fakeEndpoint{
		"wrong shape":            {reply: func([]map[string]any) any { return []float64{0.1} }},
		"did not answer":         {err: errors.New("ValidationError: Endpoint owner-model not found")},
		"chance between 0 and 1": {reply: scores(7)},
	}
	for want, ep := range cases {
		err := Probe(context.Background(), ep, "owner-model", []string{"classify"}, []string{"x"})
		if !IsRefusal(err) || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: err = %v", want, err)
		}
	}
	if err := Probe(context.Background(), &fakeEndpoint{reply: scores(7)}, "owner-model", []string{"rank"}, nil); err != nil {
		t.Errorf("a rank score outside 0-1 is refused: %v", err)
	}
	ok := &fakeEndpoint{reply: scores(0.4)}
	if err := Probe(context.Background(), ok, "owner-model", []string{"classify"}, []string{"x", "y"}); err != nil {
		t.Fatal(err)
	}
	if len(ok.sent[0]) != ProbeRows || len(ok.sent[0][0]) != 3 || ok.sent[0][0]["x"] != 0.0 {
		t.Fatalf("probe rows = %v", ok.sent)
	}
}

func TestCallNeverReachesACEAPEndpoint(t *testing.T) {
	ep := &fakeEndpoint{reply: scores(0.1)}
	for _, n := range []string{"CEAP-dev-scorer", "arn:aws:sagemaker:us-east-1:111122223333:endpoint/ceap-dev-x"} {
		if _, err := Call(context.Background(), ep, n, []Row{{HashedKey: "a"}}); !IsRefusal(err) || !strings.Contains(err.Error(), "CEAP's own") {
			t.Errorf("%s: err = %v", n, err)
		}
	}
	if len(ep.calls) != 0 {
		t.Fatalf("CEAP endpoints were called: %v", ep.calls)
	}
}

func TestProbeBlocksChecksOnlyEndpointBlocks(t *testing.T) {
	ep := &fakeEndpoint{reply: func([]map[string]any) any { return map[string]any{"predictions": 1} }}
	blocks := []app.BlockApp{{Block: "select", Runtime: app.RuntimeGlue}, {Block: "score", Purposes: []string{"classify"}, Runtime: app.RuntimeSageMakerEndpoint,
		SageMaker: &app.SageMakerBlock{Endpoint: "owner-model"}}}
	if err := ProbeBlocks(context.Background(), ep, blocks, nil); !IsRefusal(err) || len(ep.calls) != 1 {
		t.Fatalf("err = %v, calls = %v", err, ep.calls)
	}
	if err := ProbeBlocks(context.Background(), ep, blocks[:1], nil); err != nil || len(ep.calls) != 1 {
		t.Fatalf("a glue block called an endpoint: %v %v", err, ep.calls)
	}
}

func TestSetDefaultReplacesTheClient(t *testing.T) {
	ep := &fakeEndpoint{}
	restore := SetDefault(ep)
	defer restore()
	if got, err := Default(context.Background()); err != nil || got != ep {
		t.Fatalf("Default = %v, %v", got, err)
	}
}
