package readout

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/service/s3"

	"github.com/quannh0308/ceap/services/internal/act/chooser"
	"github.com/quannh0308/ceap/services/internal/platform/store"
)

type fakeApprovals struct {
	run   store.Run
	found bool
	err   error
}

func (f fakeApprovals) FindApproval(context.Context, string, int) (store.Run, bool, error) {
	return f.run, f.found, f.err
}

type fakeConfigs struct{ cfg store.ExecutorConfig }

func (f fakeConfigs) GetExecutorConfig(context.Context, string, string) (store.ExecutorConfig, error) {
	return f.cfg, nil
}

type fakeObjects struct {
	body string
	keys []string
}

func (f *fakeObjects) GetObject(_ context.Context, in *s3.GetObjectInput, _ ...func(*s3.Options)) (*s3.GetObjectOutput, error) {
	f.keys = append(f.keys, *in.Key)
	if f.body == "" {
		return nil, errors.New("no such key")
	}
	return &s3.GetObjectOutput{Body: io.NopCloser(strings.NewReader(f.body))}, nil
}

func TestReadExtrasTakesMaskedChecksAndTheReplayModel(t *testing.T) {
	masked := []chooser.MaskedCheck{{Field: "description", Filled: 10, Correct: 9}}
	run := store.Run{Preview: &chooser.Preview{Autofill: &chooser.AutofillSummary{Masked: masked}, Enrich: &chooser.EnrichSummary{Masked: masked}}}
	objects := &fakeObjects{body: `{"auc": 0.68, "weight": -1}`}
	e := ExtrasReader{
		Runs: fakeApprovals{run: run, found: true}, Objects: objects, Bucket: "b",
		Configs: fakeConfigs{store.ExecutorConfig{Replay: store.Replay{Enabled: true, OrganicFactor: 0.1}}},
	}
	x, err := e.ReadExtras(context.Background(), "review-request", 1)
	if err != nil || len(x.Masked) != 1 || len(x.EnrichMasked) != 1 || x.OrganicFactor != 0.1 || *x.ReplayAUC != 0.68 {
		t.Fatalf("extras %+v, err %v", x, err)
	}
	if objects.keys[0] != "replay/review-request/model.json" {
		t.Fatalf("keys %v", objects.keys)
	}
}

func TestReadExtrasWithoutReplayOrModel(t *testing.T) {
	on := fakeConfigs{store.ExecutorConfig{Replay: store.Replay{Enabled: true}}}
	cases := []struct {
		name    string
		configs fakeConfigs
		body    string
	}{
		{"replay off", fakeConfigs{}, `{"auc": 0.7}`},
		{"no model", on, ""},
		{"bad model", on, "not json"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := ExtrasReader{Runs: fakeApprovals{}, Configs: tc.configs, Objects: &fakeObjects{body: tc.body}}
			x, err := e.ReadExtras(context.Background(), "p-1", 1)
			if err != nil || x.ReplayAUC != nil || x.Masked != nil {
				t.Fatalf("extras %+v, err %v", x, err)
			}
		})
	}
	failing := ExtrasReader{Runs: fakeApprovals{err: errors.New("boom")}}
	if _, err := failing.ReadExtras(context.Background(), "p-1", 1); err == nil {
		t.Fatal("want an error")
	}
}
