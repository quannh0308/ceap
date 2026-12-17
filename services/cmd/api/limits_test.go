package main

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/glue"
	gluetypes "github.com/aws/aws-sdk-go-v2/service/glue/types"

	"github.com/quannh0308/ceap/services/internal/platform/gate"
	"github.com/quannh0308/ceap/services/internal/platform/org"
	"github.com/quannh0308/ceap/services/internal/platform/org/orgtest"
)

type fakeGlue struct {
	fakeGlueStarter
	runs  map[string]map[string]string
	class gluetypes.ExecutionClass
}

func (f *fakeGlue) GetJob(context.Context, *glue.GetJobInput, ...func(*glue.Options)) (*glue.GetJobOutput, error) {
	return &glue.GetJobOutput{Job: &gluetypes.Job{MaxCapacity: aws.Float64(2), Timeout: aws.Int32(30)}}, nil
}

func (f *fakeGlue) GetJobRun(_ context.Context, in *glue.GetJobRunInput, _ ...func(*glue.Options)) (*glue.GetJobRunOutput, error) {
	return &glue.GetJobRunOutput{JobRun: &gluetypes.JobRun{Arguments: f.runs[aws.ToString(in.RunId)], DPUSeconds: aws.Float64(360), ExecutionClass: f.class}}, nil
}

func (f *fakeGlue) StartJobRun(ctx context.Context, in *glue.StartJobRunInput, opts ...func(*glue.Options)) (*glue.StartJobRunOutput, error) {
	out, err := f.fakeGlueStarter.StartJobRun(ctx, in, opts...)
	f.runs["jr_"+in.Arguments["--programs_json"]] = in.Arguments
	return out, err
}

func limitedFixture(t *testing.T, glueLimit float64) (*limitedGlue, *fakeGlue, *orgtest.Records) {
	t.Helper()
	m := orgtest.Example()
	r := orgtest.NewRecords(m)
	u := m.Units["u_retail"]
	u.SetLimits(org.Limits{GlueUSDMonth: &glueLimit})
	m.Units["u_retail"] = u
	m.Owners["program|reviews-ask"] = org.Owner{Kind: "program", ID: "reviews-ask", Unit: "u_care"}
	m.Owners["program|fraud-ask"] = org.Owner{Kind: "program", ID: "fraud-ask", Unit: "u_fraud"}
	n := 0
	limits := &org.Limiter{Resolver: org.NewResolver(m, nil), Budgets: r, Now: time.Now, NewID: func() string { n++; return "res" + string(rune('0'+n)) }}
	f := &fakeGlue{runs: map[string]map[string]string{}}
	return newLimitedGlue(f, limits, nil), f, r
}

func TestScoresStartOncePerProgramWithItsUnit(t *testing.T) {
	l, f, r := limitedFixture(t, 1)
	programs := []json.RawMessage{json.RawMessage(`{"program":"reviews-ask"}`), json.RawMessage(`{"program":"fraud-ask"}`)}
	if err := l.StartScores(context.Background(), r, "ceap-dev-score", programs); err != nil {
		t.Fatal(err)
	}
	if len(f.jobs) != 2 || f.runs[`jr_[{"program":"reviews-ask"}]`]["--unit"] != "u_care" || f.runs[`jr_[{"program":"fraud-ask"}]`]["--unit"] != "u_fraud" {
		t.Fatalf("runs %+v", f.runs)
	}
	if f.runs[`jr_[{"program":"reviews-ask"}]`]["--reservation"] == "" {
		t.Fatal("a Glue start must carry its reservation")
	}
	b, _ := r.ReadBudgets(context.Background(), []string{"u_retail", "u_root"}, org.KindGlue, time.Now().UTC().Format(org.MonthLayout))
	if b["u_retail"].Reserved != 0.44 || b["u_root"].Reserved != 0.88 {
		t.Fatalf("reserved %+v", b)
	}
	if err := l.Settle(context.Background(), "ceap-dev-score", `jr_[{"program":"reviews-ask"}]`); err != nil {
		t.Fatal(err)
	}
	b, _ = r.ReadBudgets(context.Background(), []string{"u_retail"}, org.KindGlue, time.Now().UTC().Format(org.MonthLayout))
	if b["u_retail"].Reserved != 0 || b["u_retail"].Spent < 0.0439 || b["u_retail"].Spent > 0.0441 {
		t.Fatalf("settled %+v", b)
	}
}

type actuals map[string]float64

func (a actuals) RecordActual(_ context.Context, pk, sk, step string, got gate.Actual) error {
	a[pk+sk+step] = got.USD
	return nil
}

func TestAStartReservesFromTheRunsOwnWorkersAndTimeout(t *testing.T) {
	l, f, r := limitedFixture(t, 10)
	a := actuals{}
	l.costs = a
	in := &glue.StartJobRunInput{JobName: aws.String("ceap-dev-gaps"), WorkerType: gluetypes.WorkerTypeG2x, NumberOfWorkers: aws.Int32(4), Timeout: aws.Int32(90),
		Arguments: map[string]string{"--unit": "u_care", "--programs_json": "x", costPKArg: "PROGRAM#p", costSKArg: "RUN#1", costStepArg: "gaps"}}
	if _, err := l.StartJobRun(context.Background(), in); err != nil {
		t.Fatal(err)
	}
	if aws.ToInt32(f.in.NumberOfWorkers) != 4 || f.in.Arguments["--reservation"] == "" {
		t.Fatalf("run %+v", f.in)
	}
	b, _ := r.ReadBudgets(context.Background(), []string{"u_care"}, org.KindGlue, time.Now().UTC().Format(org.MonthLayout))
	if b["u_care"].Reserved < 5.279 || b["u_care"].Reserved > 5.281 {
		t.Fatalf("4 G.2X workers for 90 minutes reserve 5.28 USD, not the job default: %+v", b)
	}
	if err := l.Settle(context.Background(), "ceap-dev-gaps", "jr_x"); err != nil || a["PROGRAM#pRUN#1gaps"] < 0.0439 || a["PROGRAM#pRUN#1gaps"] > 0.0441 {
		t.Fatalf("actual %+v %v", a, err)
	}
	f.class = gluetypes.ExecutionClassFlex
	if err := l.Settle(context.Background(), "ceap-dev-gaps", "jr_x"); err != nil || a["PROGRAM#pRUN#1gaps"] < 0.0289 || a["PROGRAM#pRUN#1gaps"] > 0.0291 {
		t.Fatalf("a Flex run settles at 0.29 per DPU hour: %+v %v", a, err)
	}
	if got := org.ReadStageGlueUSD(func(string) string { return "20" }); got != 20 || org.ReadStageGlueUSD(func(string) string { return "x" }) != 0 {
		t.Fatalf("stage limit %v", got)
	}
}

func TestAGlueStartOverItsLimitIsStopped(t *testing.T) {
	l, f, r := limitedFixture(t, 0.3)
	_, err := l.StartJobRun(context.Background(), &glue.StartJobRunInput{JobName: aws.String("ceap-dev-brain"), Arguments: map[string]string{"--unit": "u_care"}})
	var limit *org.LimitError
	if !errors.As(err, &limit) || limit.Unit != "u_retail" || len(f.jobs) != 0 {
		t.Fatalf("over limit: %v %v", err, f.jobs)
	}
	if err := l.StartScores(context.Background(), r, "ceap-dev-score", []json.RawMessage{json.RawMessage(`{"program":"reviews-ask"}`)}); err != nil {
		t.Fatalf("a score stopped by a limit is logged, not failed: %v", err)
	}
	f.err = errors.New("glue down")
	if _, err := l.StartJobRun(context.Background(), &glue.StartJobRunInput{JobName: aws.String("ceap-dev-brain"), Arguments: map[string]string{"--unit": "u_fraud"}}); err == nil {
		t.Fatal("want the start error")
	}
	if rs, _ := r.ListReservations(context.Background()); len(rs) != 0 {
		t.Fatalf("a failed start must release its reservation: %+v", rs)
	}
}
