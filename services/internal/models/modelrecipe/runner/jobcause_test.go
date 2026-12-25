package runner

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
	"github.com/quannh0308/ceap/services/internal/models/modelrecipe/plain"
)

const glueTimeout = `{"AllocatedCapacity":2,"Id":"jr_b62cecac","JobName":"ceap-dev-recipe","JobRunState":"TIMEOUT","Timeout":30,"WorkerType":"G.1X","NumberOfWorkers":2,"ExecutionTime":1802}`

func failedRun(t *testing.T, cause string) (*rig, mr.FlowInput) {
	t.Helper()
	t.Setenv("AWS_REGION", "us-east-1")
	t.Setenv(envGlueLogGroup, "/aws-glue/jobs/ceap-dev-glue-role/ceap-dev-glue-us-east-1/error")
	g := newRig(t)
	ctx := context.Background()
	rec := mr.Recipe{Schema: mr.Schema, RecipeID: "rides-airport", Family: "rides", Table: "rides", Purpose: mr.PurposeClassify}
	if err := g.store.PutVersion(ctx, rec, mr.Version{Version: 1, MadeBy: "owner", MadeHow: "person"}); err != nil {
		t.Fatal(err)
	}
	in := mr.FlowInput{RecipeID: rec.RecipeID, RecipeVersion: 1, Flow: mr.FlowTrain, Mode: mr.ModeRun, RunID: "r-9", Trigger: mr.TriggerManual}
	if _, err := g.store.StartRun(ctx, in, mr.Pointer{}); err != nil {
		t.Fatal(err)
	}
	for _, b := range []string{mr.BlockData, mr.BlockFeatures, mr.BlockTarget} {
		if err := g.store.SetBlock(ctx, in, b, mr.BlockState{State: mr.RunPassed}); err != nil {
			t.Fatal(err)
		}
	}
	raw, _ := json.Marshal(map[string]string{"Error": "States.TaskFailed", "Cause": cause})
	if _, err := g.r.Handle(ctx, Request{Op: OpFinish, Input: in, Execution: "x", State: mr.RunFailed, Error: raw}); err != nil {
		t.Fatal(err)
	}
	return g, in
}

func TestAnExportThatHitItsTimeLimitFailsItsStepWithTheLimitAndItsLog(t *testing.T) {
	g, in := failedRun(t, glueTimeout)
	run, err := g.store.JoinedRun(context.Background(), in.RecipeID, in.Flow, in.RunID)
	if err != nil {
		t.Fatal(err)
	}
	want := "The train step stopped: the Glue job ceap-dev-recipe ran past its 30-minute time limit, so the step stopped."
	if got := plain.Failure(run.Error); got != want {
		t.Fatalf("run error reads %q", got)
	}
	st, ok := run.Blocks[mr.BlockTrain]
	if !ok || st.State != mr.RunFailed || plain.Failure(st.Sentence) != want {
		t.Fatalf("want a failed train record with the cause, got %+v", st)
	}
	logs := st.RanOf().Logs
	if len(logs) != 1 || logs[0].URL != "https://us-east-1.console.aws.amazon.com/cloudwatch/home?region=us-east-1#logsV2:log-groups/log-group/$252Faws-glue$252Fjobs$252Fceap-dev-glue-role$252Fceap-dev-glue-us-east-1$252Ferror/log-events/jr_b62cecac" {
		t.Fatalf("want the Glue run's own log stream, got %+v", logs)
	}
}

func TestATrainingJobThatRanPastItsLimitNamesTheLimitAndItsOwnStream(t *testing.T) {
	cause := `{"SdkResponseMetadata":null,"TrainingJobName":"ceap-dev-r-1-xgboost-sagemaker","TrainingJobStatus":"Stopped","SecondaryStatus":"MaxRuntimeExceeded","StoppingCondition":{"MaxRuntimeInSeconds":144},"TrainingStartTime":1798224850879}`
	g, in := failedRun(t, cause)
	run, _ := g.store.JoinedRun(context.Background(), in.RecipeID, in.Flow, in.RunID)
	if !strings.Contains(plain.Failure(run.Error), "ran past its time limit of 2 minutes") {
		t.Fatalf("got %q", plain.Failure(run.Error))
	}
	logs := run.Blocks[mr.BlockTrain].RanOf().Logs
	if len(logs) != 1 || !strings.HasSuffix(logs[0].URL, "$252Faws$252Fsagemaker$252FTrainingJobs/log-events/ceap-dev-r-1-xgboost-sagemaker$252Falgo-1-1798224850") {
		t.Fatalf("got %+v", logs)
	}
}

func TestAMemoryFailureSaysTheMachineWasTooSmallWithBothSizes(t *testing.T) {
	words, _, ok := jobCause(json.RawMessage(`{"Cause":"{\"TrainingJobName\":\"j\",\"FailureReason\":\"ClientError: Please use an instance type with more memory\",\"ResourceConfig\":{\"InstanceType\":\"ml.m5.xlarge\"},\"HyperParameters\":{\"memoryGb\":\"10.46\",\"machineGb\":\"16\"}}"}`))
	if !ok || words != "the machine was too small: the SageMaker training job j ran on ml.m5.xlarge, which has 16 GB, and CEAP had estimated it needs about 10.46 GB, but the data it read needed more memory than that machine has" {
		t.Fatalf("got %q %v", words, ok)
	}
	if _, _, ok := jobCause(json.RawMessage(`{"Error":"x","Cause":"IndexError: list index out of range"}`)); ok {
		t.Fatal("a raw error is not a job's description")
	}
}
