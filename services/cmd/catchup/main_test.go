package main

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
	awslambda "github.com/aws/aws-sdk-go-v2/service/lambda"
	"github.com/aws/aws-sdk-go-v2/service/sfn"
	sfntypes "github.com/aws/aws-sdk-go-v2/service/sfn/types"

	"github.com/quannh0308/ceap/services/internal/platform/org"
	"github.com/quannh0308/ceap/services/internal/understand/finders"
)

var day = time.Date(2026, 12, 19, 4, 0, 0, 0, time.UTC)

type fakeDeps struct {
	cands   []finders.Candidate
	done    map[string]bool
	ingest  bool
	running bool
	left    float64
	started []finders.Candidate
}

func (f *fakeDeps) deps() Deps {
	return Deps{
		Candidates: func(context.Context) ([]finders.Candidate, error) { return f.cands, nil },
		HasRuns:    func(_ context.Context, id string, _ int, _ string) (bool, error) { return f.done[id], nil },
		Running:    func(context.Context, string) (bool, error) { return f.running, nil },
		Ingesting:  func(context.Context) (bool, error) { return f.ingest, nil },
		BudgetLeft: func(context.Context) (float64, error) { return f.left, nil },
		Start: func(_ context.Context, c finders.Candidate) (string, error) {
			f.started = append(f.started, c)
			return "arn:" + c.Dataset, nil
		},
	}
}

func devCandidates() []finders.Candidate {
	return []finders.Candidate{
		{Family: "nyc_yellow", Dataset: "nyc_yellow", Version: 2, Cube: finders.CubeBuilt, Loaded: day.Add(-48 * time.Hour)},
		{Family: "tlc_yellow", Dataset: "tlc_yellow", Version: 2, Cube: finders.CubeBuilt, Loaded: day.Add(-24 * time.Hour)},
		{Family: "telco", Dataset: "telco_subscribers", Version: 1, Cube: finders.CubeNone, Loaded: day.Add(-time.Hour)},
		{Family: "card_history", Dataset: "card_history", Version: 8, Cube: finders.CubeBuilt, Loaded: day.Add(-12 * time.Hour)},
		{Family: "cube_taxi_probe", Dataset: "cube_taxi_probe", Version: 2, Cube: finders.CubeBuilt, Loaded: day},
		{Family: "tlc_slice", Dataset: "tlc_slice", Version: 2, Cube: finders.CubeBuilt, Loaded: day},
	}
}

func TestTheNewestBuiltVersionWithNoRunStartsAlone(t *testing.T) {
	f := &fakeDeps{cands: devCandidates(), done: map[string]bool{"card_history": true, "tlc_slice": true}, left: 60}
	res, err := f.deps().Run(context.Background(), Event{CatchUp: "daily"})
	if err != nil {
		t.Fatal(err)
	}
	if len(f.started) != 1 || f.started[0].Dataset != "tlc_yellow" || res.Started != "arn:tlc_yellow" {
		t.Fatalf("started %+v, result %+v", f.started, res)
	}
	if len(res.Waiting) != 1 || res.Waiting[0] != "telco_subscribers version 1: no cube yet; the hourly sweep builds it" {
		t.Fatalf("waiting %q", res.Waiting)
	}
}

func TestASliceIsUnderstoodAndAProbeIsNot(t *testing.T) {
	f := &fakeDeps{cands: devCandidates(), done: map[string]bool{}, left: 60}
	if _, err := f.deps().Run(context.Background(), Event{CatchUp: "daily"}); err != nil || len(f.started) != 1 || f.started[0].Dataset != "tlc_slice" {
		t.Fatalf("the newest slice starts before older versions and the probe never does: %+v %v", f.started, err)
	}
}

func TestNothingStartsWhenEveryVersionRan(t *testing.T) {
	f := &fakeDeps{cands: append(devCandidates()[:2], devCandidates()[4:]...), done: map[string]bool{"nyc_yellow": true, "tlc_yellow": true, "tlc_slice": true}, left: 60}
	res, err := f.deps().Run(context.Background(), Event{})
	if err != nil || len(f.started) != 0 || res.Stopped != "every story version has its model run" {
		t.Fatalf("result %+v, started %+v, err %v", res, f.started, err)
	}
}

func TestTheCatchUpStopsAndSaysWhy(t *testing.T) {
	cases := map[string]fakeDeps{
		"a data load is running; the catch-up waits for the next pass":                        {ingest: true, left: 60},
		"a model run is in progress; it starts the next version when it ends":                 {running: true, left: 60},
		"24.99 USD of the data jobs limit is left this month; the catch-up keeps 20 USD free": {left: 24.99},
	}
	for want, f := range cases {
		f.cands = devCandidates()
		res, err := f.deps().Run(context.Background(), Event{})
		if err != nil || res.Stopped != want || len(f.started) != 0 {
			t.Errorf("result %+v err %v, want %q", res, err, want)
		}
	}
}

func TestACubeThatFailedOrIsBuildingWaits(t *testing.T) {
	f := &fakeDeps{left: 60, cands: []finders.Candidate{
		{Dataset: "a", Version: 1, Cube: "failed", Loaded: day},
		{Dataset: "b", Version: 3, Cube: finders.CubeBuilding, Loaded: day},
	}}
	res, _ := f.deps().Run(context.Background(), Event{})
	if len(f.started) != 0 || strings.Join(res.Waiting, "|") != "a version 1: its cube failed; it waits for a new cube|b version 3: its cube is being built" {
		t.Fatalf("waiting %q", res.Waiting)
	}
}

type fakeLambda struct {
	payload []byte
	fail    bool
	body    string
}

func (f *fakeLambda) Invoke(_ context.Context, in *awslambda.InvokeInput, _ ...func(*awslambda.Options)) (*awslambda.InvokeOutput, error) {
	f.payload = in.Payload
	out := &awslambda.InvokeOutput{Payload: []byte(f.body)}
	if f.fail {
		out.FunctionError = aws.String("Unhandled")
	}
	return out, nil
}

type fakeSfn struct {
	running []string
	start   *sfn.StartExecutionInput
	exists  bool
}

func (f *fakeSfn) ListExecutions(_ context.Context, in *sfn.ListExecutionsInput, _ ...func(*sfn.Options)) (*sfn.ListExecutionsOutput, error) {
	if in.StatusFilter != sfntypes.ExecutionStatusRunning {
		return nil, errors.New("only running executions are read")
	}
	out := &sfn.ListExecutionsOutput{}
	if aws.ToString(in.StateMachineArn) != "arn:m" {
		return out, nil
	}
	for _, a := range f.running {
		out.Executions = append(out.Executions, sfntypes.ExecutionListItem{ExecutionArn: aws.String(a)})
	}
	return out, nil
}

func (f *fakeSfn) StartExecution(_ context.Context, in *sfn.StartExecutionInput, _ ...func(*sfn.Options)) (*sfn.StartExecutionOutput, error) {
	f.start = in
	if f.exists {
		return nil, &sfntypes.ExecutionAlreadyExists{Message: aws.String("exists")}
	}
	return &sfn.StartExecutionOutput{ExecutionArn: aws.String("arn:exec/" + aws.ToString(in.Name))}, nil
}

type fakeBudgets struct{ org.BudgetStore }

func (fakeBudgets) ReadBudgets(_ context.Context, units []string, kind, month string) (map[string]org.Budget, error) {
	if units[0] != org.RootUnit || kind != org.KindGlue || month != "2026-12" {
		return nil, errors.New("unexpected budget read")
	}
	return map[string]org.Budget{org.RootUnit: {Spent: 21.5, Reserved: 3}}, nil
}

func testEnv() Env {
	return Env{Table: "ceap-dev-state", API: "ceap-dev-api", Machine: "arn:m", Ingest: "arn:i", StageUSD: 60}
}

func TestTheAWSCallsReadAndStartWhatTheyShould(t *testing.T) {
	lam := &fakeLambda{body: `[{"family":"telco","dataset":"telco_subscribers","version":1,"cube":"built","cubeAt":"2026-12-19T13:48:47Z","loaded":"2026-12-18T10:00:00Z"}]`}
	machines := &fakeSfn{running: []string{"arn:self"}}
	var asked *dynamodb.QueryInput
	query := func(_ context.Context, in *dynamodb.QueryInput, _ ...func(*dynamodb.Options)) (*dynamodb.QueryOutput, error) {
		asked = in
		return &dynamodb.QueryOutput{Count: 0}, nil
	}
	d := buildDeps(testEnv(), Clients{Lambda: lam, Machine: machines, Budgets: fakeBudgets{}, Now: func() time.Time { return day }, Query: query})
	res, err := d.Run(context.Background(), Event{CatchUp: "next", After: "arn:self"})
	if err != nil {
		t.Fatal(err)
	}
	if string(lam.payload) != `{"understandCandidates":"catch-up"}` {
		t.Fatalf("candidates payload %s", lam.payload)
	}
	sk := asked.ExpressionAttributeValues[":sk"].(*types.AttributeValueMemberS).Value
	if pk := asked.ExpressionAttributeValues[":pk"].(*types.AttributeValueMemberS).Value; pk != "MODELRUN#telco_subscribers" || sk != "VERSION#000001#" {
		t.Fatalf("runs read %s %s", pk, sk)
	}
	if since := asked.ExpressionAttributeValues[":since"].(*types.AttributeValueMemberS).Value; since != "2026-12-19T13:48:47Z" || aws.ToString(asked.FilterExpression) != "#at >= :since" {
		t.Fatalf("only runs on the current cube count: %s %s", since, aws.ToString(asked.FilterExpression))
	}
	if aws.ToString(machines.start.Name) != "catchup-telco_subscribers-v1-20261219134847" || res.Started != "arn:exec/catchup-telco_subscribers-v1-20261219134847" {
		t.Fatalf("start %+v result %+v", machines.start, res)
	}
	var input struct {
		Detail  finders.Candidate `json:"detail"`
		CatchUp bool              `json:"catchUp"`
	}
	if err := json.Unmarshal([]byte(aws.ToString(machines.start.Input)), &input); err != nil || !input.CatchUp || input.Detail.Dataset != "telco_subscribers" || input.Detail.Family != "telco" {
		t.Fatalf("input %s", aws.ToString(machines.start.Input))
	}
}

func TestASecondPassOnTheSameCubeStartsNothing(t *testing.T) {
	lam := &fakeLambda{body: `[{"family":"t","dataset":"tlc_slice","version":2,"cube":"built","cubeAt":"2026-12-19T19:45:23Z"}]`}
	query := func(context.Context, *dynamodb.QueryInput, ...func(*dynamodb.Options)) (*dynamodb.QueryOutput, error) {
		return &dynamodb.QueryOutput{}, nil
	}
	d := buildDeps(testEnv(), Clients{Lambda: lam, Machine: &fakeSfn{exists: true}, Budgets: fakeBudgets{}, Now: func() time.Time { return day }, Query: query})
	res, err := d.Run(context.Background(), Event{CatchUp: "daily"})
	if err != nil || res.Started != "" || !strings.Contains(res.Stopped, "another pass already ran") {
		t.Fatalf("result %+v %v", res, err)
	}
}

func TestARunWithNoCubeTimeIsNamedByTheClock(t *testing.T) {
	if got := runName(finders.Candidate{Dataset: "tlc.slice", Version: 2}, day); got != "catchup-tlc-slice-v2-1797652800" {
		t.Fatalf("name %s", got)
	}
}

func TestOtherRunsAndLowBudgetAreRead(t *testing.T) {
	machines := &fakeSfn{running: []string{"arn:other"}}
	d := buildDeps(testEnv(), Clients{Machine: machines, Budgets: fakeBudgets{}, Now: func() time.Time { return day }})
	if on, err := d.Running(context.Background(), "arn:self"); err != nil || !on {
		t.Fatalf("another running execution should hold the pass: %v %v", on, err)
	}
	if left, err := d.BudgetLeft(context.Background()); err != nil || left != 35.5 {
		t.Fatalf("left %v %v", left, err)
	}
}

func TestAFailedAPICallIsAnError(t *testing.T) {
	d := buildDeps(testEnv(), Clients{Lambda: &fakeLambda{fail: true, body: `{"errorMessage":"boom"}`}})
	if _, err := d.Candidates(context.Background()); err == nil || !strings.Contains(err.Error(), "boom") {
		t.Fatalf("err %v", err)
	}
}

func TestTheEnvironmentIsRequired(t *testing.T) {
	if _, err := readEnv(func(string) string { return "" }); err == nil {
		t.Fatal("an empty environment should not start")
	}
	vals := map[string]string{"CEAP_TABLE_NAME": "t", "CEAP_API_FUNCTION": "a", "CEAP_UNDERSTAND_MACHINE": "m", "CEAP_INGEST_MACHINE": "i", "CEAP_DATA_JOBS_USD": "60"}
	if e, err := readEnv(func(k string) string { return vals[k] }); err != nil || e.StageUSD != 60 {
		t.Fatalf("env %+v %v", e, err)
	}
}
