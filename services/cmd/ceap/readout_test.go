package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/quannh0308/ceap/services/internal/platform/client/gen"
)

type fakeReadouts struct {
	readout gen.Readout
	err     error
	params  gen.GetProgramReadoutParams
}

func (f *fakeReadouts) FetchReadout(_ context.Context, _ string, params gen.GetProgramReadoutParams) (gen.Readout, []byte, error) {
	f.params = params
	body, _ := json.Marshal(f.readout)
	return f.readout, body, f.err
}

func sampleReadout() gen.Readout {
	auc, factor, per := 0.68, 0.1, 322.0
	r := gen.Readout{
		ProgramId: "review-request", Metric: "answered", Status: "ok", Window: gen.ReadoutWindow{From: "2026-11-11", To: "2026-12-08"},
		Uplift:        &gen.Uplift{Abs: 0.255, Ci95: []float64{0.222, 0.288}},
		Kinds:         []gen.KindStats{{Kind: "ask", Executed: 1640, SuccessRate: 0.322, AnswersPer1000: &per}},
		Autofill:      &gen.ReadoutAutofill{MaskedAccuracy: 0.94, Checked: 412, ExpectedCorrectRate: 0.88},
		Budget:        []gen.BudgetSpend{{Key: "asks_per_person_per_day", Used: 1640, Deferred: 180}},
		Replayed:      true,
		ReplayAuc:     &auc,
		OrganicFactor: &factor,
		Warnings:      []string{"holdout_drift"},
	}
	r.Arms.Treated, r.Arms.Holdout = gen.ArmStats{Outcomes: 1820, Successes: 528, Rate: 0.29}, gen.ArmStats{Outcomes: 201, Successes: 7, Rate: 0.035}
	return r
}

func TestPrintReadoutWritesOneLinePerFact(t *testing.T) {
	api := &fakeReadouts{readout: sampleReadout()}
	var stdout, stderr bytes.Buffer
	f := readoutFlags{from: "2026-11-11", to: "2026-12-08", args: []string{"review-request"}}
	if code := printReadout(context.Background(), api, f, &stdout, &stderr); code != 0 {
		t.Fatalf("code %d stderr %s", code, stderr.String())
	}
	for _, want := range []string{
		"arm treated 528/1820 rate 0.290", "arm holdout 7/201 rate 0.035", "uplift 0.255 ci95 [0.222, 0.288]",
		"kind ask executed 1640 success 0.322 answers/1000 322", "autofill masked accuracy 0.940 checked 412",
		"budget asks_per_person_per_day used 1640 deferred 180", "replayed auc 0.680 organic factor 0.10", "warning holdout_drift",
	} {
		if !strings.Contains(stdout.String(), want) {
			t.Fatalf("missing %q in\n%s", want, stdout.String())
		}
	}
	if api.params.From == nil || api.params.From.Format("2006-01-02") != "2026-11-11" {
		t.Fatalf("params %+v", api.params)
	}
}

func TestPrintReadoutExitCodes(t *testing.T) {
	small := sampleReadout()
	small.Status, small.Uplift = "insufficient_data", nil
	cases := []struct {
		name   string
		api    *fakeReadouts
		flags  readoutFlags
		code   int
		stdout string
	}{
		{"json body unchanged", &fakeReadouts{readout: sampleReadout()}, readoutFlags{asJSON: true}, 0, `"programId":"review-request"`},
		{"insufficient data", &fakeReadouts{readout: small}, readoutFlags{}, 2, "status insufficient_data"},
		{"insufficient data as json", &fakeReadouts{readout: small}, readoutFlags{asJSON: true}, 2, `"status":"insufficient_data"`},
		{"api error", &fakeReadouts{err: errors.New("boom")}, readoutFlags{}, 1, ""},
		{"bad day", &fakeReadouts{}, readoutFlags{to: "x"}, 2, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			tc.flags.args = []string{"review-request"}
			if code := printReadout(context.Background(), tc.api, tc.flags, &stdout, &stderr); code != tc.code || !strings.Contains(stdout.String(), tc.stdout) {
				t.Fatalf("code %d stdout %s", code, stdout.String())
			}
		})
	}
}

func TestRunReadoutRejectsMissingArguments(t *testing.T) {
	if code := runReadout(context.Background(), []string{"--stage", "dev"}); code != 2 {
		t.Fatalf("code %d", code)
	}
	if code := run(context.Background(), []string{"readout"}); code != 2 {
		t.Fatalf("code %d", code)
	}
}

func TestWriteReadoutShowsThreeArmsAndTheLiveCheck(t *testing.T) {
	var buf bytes.Buffer
	r := gen.Readout{}
	r.Arms.Challenger = &gen.ArmStats{Outcomes: 10, Successes: 4, Rate: 0.4}
	r.Live = &gen.LiveCheck{Challenger: "enrich:x", Decision: gen.LiveCheckDecisionRunning, Reason: "needs 100 outcomes per arm"}
	writeReadout(&buf, &r)
	for _, want := range []string{"arm champion", "arm challenger 4/10", "arm holdout", "live check of enrich:x: running"} {
		if !strings.Contains(buf.String(), want) {
			t.Fatalf("missing %q in %s", want, buf.String())
		}
	}
}
