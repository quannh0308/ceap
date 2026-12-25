package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"

	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
	"github.com/quannh0308/ceap/services/internal/models/modelrecipe/recipetest"
	"github.com/quannh0308/ceap/services/internal/models/modelrecipe/runner"
	"github.com/quannh0308/ceap/services/internal/platform/app"
)

const (
	testAccount = "111122223333"
	testBucket  = "ceap-test-artifacts"
	testKey     = "arn:aws:kms:us-east-1:111122223333:key/abc"
	testImage   = "111122223333.dkr.ecr.us-east-1.amazonaws.com/owner/fit@sha256:" + "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
)

var (
	installA = AppInstall{App: "own-fit", SHA256: strings.Repeat("a", 64), Family: "fam-one"}
	installB = AppInstall{App: "own-fit", SHA256: strings.Repeat("b", 64), Family: "fam-two"}
	jobName  = regexp.MustCompile(`^[a-zA-Z0-9](-*[a-zA-Z0-9]){0,62}$`)
)

func testJob(i AppInstall) map[string]any {
	return AppTrainingJob(AppJobSpec{Stage: "test", Account: testAccount, Bucket: testBucket, KeyARN: testKey, Install: i, RunID: "run-1",
		Candidate: "app", Image: testImage, InstanceType: "ml.m5.xlarge", Channels: []string{"train", "test"}, Hours: 1})
}

func TestAppTrainingJobKeepsTheAppToItsInstall(t *testing.T) {
	job := testJob(installA)
	if err := CheckAppJob(job, testAccount, "test", testBucket, installA); err != nil {
		t.Fatalf("CEAP's own app job is refused: %v", err)
	}
	if job["EnableNetworkIsolation"] != true || job["RoleArn"] != "arn:aws:iam::111122223333:role/ceap/test/app/"+installA.ID() {
		t.Fatalf("job = %v", job)
	}
	if name := job["TrainingJobName"].(string); !jobName.MatchString(name) || !strings.HasPrefix(name, "ceap-test-app-") {
		t.Fatalf("job name %q", name)
	}
}

func TestCheckAppJobRefusals(t *testing.T) {
	cases := map[string]func(map[string]any){
		"network isolation":  func(j map[string]any) { j["EnableNetworkIsolation"] = false },
		"isolation; this":    func(j map[string]any) { delete(j, "EnableNetworkIsolation") },
		"VPC":                func(j map[string]any) { j["VpcConfig"] = map[string]any{"Subnets": []string{"s"}} },
		"own install's role": func(j map[string]any) { j["RoleArn"] = appRoleARN(testAccount, "test", installB) },
		"install's prefix": func(j map[string]any) {
			j["InputDataConfig"] = testJob(installB)["InputDataConfig"]
		},
		"writes only": func(j map[string]any) { j["OutputDataConfig"] = testJob(installB)["OutputDataConfig"] },
		"data key": func(j map[string]any) {
			j["OutputDataConfig"].(map[string]any)["KmsKeyId"] = ""
		},
		"CPU instance": func(j map[string]any) { j["ResourceConfig"].(map[string]any)["InstanceType"] = "ml.g5.2xlarge" },
	}
	for want, change := range cases {
		job := testJob(installA)
		change(job)
		err := CheckAppJob(job, testAccount, "test", testBucket, installA)
		var p *runner.BlockPermanent
		if !errors.As(err, &p) || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: err = %v", want, err)
		}
	}
}

func TestCheckAppJobReadsStateMachineJSON(t *testing.T) {
	raw, _ := json.Marshal(testJob(installA))
	var job map[string]any
	_ = json.Unmarshal(raw, &job)
	job["InputDataConfig"].([]any)[0].(map[string]any)["DataSource"].(map[string]any)["S3DataSource"].(map[string]any)["S3Uri"] = "s3://" + testBucket + "/lake/"
	if err := CheckAppJob(job, testAccount, "test", testBucket, installA); err == nil || !strings.Contains(err.Error(), "outside") {
		t.Fatalf("err = %v", err)
	}
}

func TestAppRolePolicyScopesToOneInstall(t *testing.T) {
	doc, err := AppRolePolicy(testAccount, "us-east-1", testBucket, testKey, testImage, installA)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"app-runs/" + installA.ID() + "/*", "kms:EncryptionContext:aws:s3:arn", "repository/owner/fit", `"kms:ViaService":"s3.us-east-1.amazonaws.com"`, `"arn:aws:s3:::` + testBucket + `"`} {
		if !strings.Contains(doc, want) {
			t.Errorf("policy lacks %q: %s", want, doc)
		}
	}
	if strings.Contains(doc, installB.ID()) || strings.Contains(doc, `"s3:*"`) || strings.Contains(doc, testBucket+"/*") {
		t.Errorf("policy reaches past the install: %s", doc)
	}
	if _, err := AppRolePolicy(testAccount, "us-east-1", testBucket, testKey, "public.ecr.aws/x:latest", installA); err == nil {
		t.Error("an image not pinned by digest is accepted")
	}
}

type fakeRoles struct {
	calls []string
	made  time.Time
}

func (f *fakeRoles) EnsureRole(_ context.Context, path, name, trust, boundary, policy string) (time.Time, error) {
	f.calls = append(f.calls, path+name+"|"+boundary)
	if !strings.Contains(trust, "sagemaker.amazonaws.com") || !strings.Contains(policy, name) {
		return time.Time{}, errors.New("bad role documents")
	}
	return f.made, nil
}

func TestAnInstallRoleWaitsUntilItIsOldEnoughForItsFirstJob(t *testing.T) {
	var waited []time.Duration
	oldSettle, oldClock := settle, clock
	now := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	settle = func(_ context.Context, d time.Duration) error { waited = append(waited, d); return nil }
	clock = func() time.Time { return now }
	defer func() { settle, clock = oldSettle, oldClock }()
	// A role made now, one a retried run finds made 5 s ago, and one made an hour ago.
	for _, made := range []time.Time{now, now.Add(-5 * time.Second), now.Add(-time.Hour)} {
		lake := useAppFakes(t, &fakeRoles{made: made}, &fakeCopier{objects: []string{"sagemaker/fam-one/run-1/target/window=train/part-0.parquet"}}, nil)
		putBundle(t, lake, installA, app.BlockApp{Block: "train", Purposes: []string{"classify"}, Runtime: app.RuntimeSageMaker,
			SageMaker: &app.SageMakerBlock{Image: testImage, InstanceType: "ml.m5.xlarge"}})
		if _, err := runAppSageMaker(context.Background(), trainTask(installA, map[string]string{"train": "sagemaker/fam-one/run-1/target/window=train/"})); err != nil {
			t.Fatal(err)
		}
	}
	if len(waited) != 2 || waited[0] != appRoleSettle || waited[1] != appRoleSettle-5*time.Second {
		t.Fatalf("waits = %v", waited)
	}
}

type fakeCopier struct {
	keys    []string
	objects []string
}

func (f *fakeCopier) ListObjectsV2(_ context.Context, in *s3.ListObjectsV2Input, _ ...func(*s3.Options)) (*s3.ListObjectsV2Output, error) {
	out := &s3.ListObjectsV2Output{}
	for _, k := range f.objects {
		if strings.HasPrefix(k, *in.Prefix) {
			out.Contents = append(out.Contents, types.Object{Key: aws.String(k)})
		}
	}
	return out, nil
}

func (f *fakeCopier) CopyObject(_ context.Context, in *s3.CopyObjectInput, _ ...func(*s3.Options)) (*s3.CopyObjectOutput, error) {
	f.keys = append(f.keys, *in.Key)
	return &s3.CopyObjectOutput{}, nil
}

func useAppFakes(t *testing.T, roles roleAPI, objects objectCopier, invoke endpointAPI) *fakeLake {
	t.Helper()
	oldWorld, oldClients := world, appClients
	lake := &fakeLake{s3: &recipetest.S3{}}
	world = &World{Lake: lake, Now: func() time.Time { return testNow }}
	appClients = &appAWS{roles: roles, objects: objects, invoke: invoke, account: testAccount, region: "us-east-1"}
	t.Setenv("CEAP_STAGE", "test")
	t.Setenv("CEAP_ARTIFACTS_BUCKET", testBucket)
	t.Setenv("CEAP_DATA_KEY_ARN", testKey)
	t.Setenv("CEAP_APP_BOUNDARY_ARN", "arn:aws:iam::111122223333:policy/ceap-test-app-boundary")
	t.Cleanup(func() { world, appClients = oldWorld, oldClients })
	return lake
}

func putBundle(t *testing.T, lake *fakeLake, i AppInstall, blocks ...app.BlockApp) {
	t.Helper()
	b := app.BlockBundle{App: i.App, Version: "1.0.0", SHA256: i.SHA256, Family: i.Family, Blocks: blocks}
	if err := lake.PutJSON(context.Background(), app.BundleRecordKey(i.App, i.SHA256), b); err != nil {
		t.Fatal(err)
	}
}

func trainTask(i AppInstall, channels map[string]string) *runner.TaskInput {
	return &runner.TaskInput{Request: runner.Request{Op: runner.OpTask, Task: TaskAppSageMaker, Input: mr.FlowInput{RunID: "run-1"},
		Candidate: &runner.CandidateTask{ID: "app", Job: map[string]any{"app": i.App, "sha256": i.SHA256, "family": i.Family, "hours": 1.0, "channels": channels}}}}
}

func TestRunAppSageMakerPreparesTheJob(t *testing.T) {
	roles, copier := &fakeRoles{}, &fakeCopier{objects: []string{"sagemaker/fam-one/run-1/target/window=train/part-0.parquet",
		"sagemaker/fam-one/run-1/target/window=train/part-1.parquet", "sagemaker/fam-one/run-1/target/window=test/part-0.parquet"}}
	lake := useAppFakes(t, roles, copier, nil)
	putBundle(t, lake, installA, app.BlockApp{Block: "train", Purposes: []string{"classify"}, Runtime: app.RuntimeSageMaker,
		SageMaker: &app.SageMakerBlock{Image: testImage, InstanceType: "ml.m5.xlarge"}})
	out, err := runAppSageMaker(context.Background(), trainTask(installA, map[string]string{"train": "sagemaker/fam-one/run-1/target/window=train/",
		"manifest": "sagemaker/fam-one/run-1/target/manifest.json"}))
	if err != nil {
		t.Fatal(err)
	}
	if len(roles.calls) != 1 || roles.calls[0] != "/ceap/test/app/"+installA.ID()+"|arn:aws:iam::111122223333:policy/ceap-test-app-boundary" {
		t.Fatalf("roles = %v", roles.calls)
	}
	in := "app-runs/" + installA.ID() + "/run-1/app/input/"
	want := in + "manifest/manifest.json," + in + "train/part-0.parquet," + in + "train/part-1.parquet"
	if strings.Join(copier.keys, ",") != want {
		t.Fatalf("copies = %v", copier.keys)
	}
	if job := out["job"].(map[string]any); job["EnableNetworkIsolation"] != true {
		t.Fatalf("job = %v", job)
	}
}

func TestRunAppSageMakerRefusals(t *testing.T) {
	lake := useAppFakes(t, &fakeRoles{}, &fakeCopier{}, nil)
	putBundle(t, lake, installA, app.BlockApp{Block: "score", Purposes: []string{"classify"}, Runtime: app.RuntimeSageMakerEndpoint,
		SageMaker: &app.SageMakerBlock{Endpoint: "owner-model"}})
	other := installA
	other.Family = "fam-two"
	cases := map[string]*runner.TaskInput{
		"does not fill the train block": trainTask(installA, map[string]string{"train": "sagemaker/fam-one/x.parquet"}),
		"uploaded to fam-two":           trainTask(other, map[string]string{"train": "sagemaker/fam-one/x.parquet"}),
		"at least one channel":          trainTask(installA, nil),
		"outside app-runs/":             trainTask(installA, map[string]string{"train": "app-runs/other-install/x"}),
	}
	for want, task := range cases {
		if _, err := runAppSageMaker(context.Background(), task); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: err = %v", want, err)
		}
	}
}

func TestEnsureRoleReconcilesAnExistingRole(t *testing.T) {
	var actions []string
	exists := true
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		actions = append(actions, r.Form.Get("Action"))
		if r.Header.Get("Authorization") == "" || r.Form.Get("Version") != iamVersion {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if r.Form.Get("Action") == "CreateRole" && exists {
			w.WriteHeader(http.StatusConflict)
			_, _ = w.Write([]byte(`<ErrorResponse><Error><Code>EntityAlreadyExists</Code><Message>exists</Message></Error></ErrorResponse>`))
			return
		}
		if r.Form.Get("Action") == "CreateRole" && r.Form.Get("PermissionsBoundary") == "" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if r.Form.Get("Action") == "GetRole" {
			_, _ = w.Write([]byte(`<GetRoleResponse><GetRoleResult><Role><CreateDate>2026-12-25T12:00:03Z</CreateDate></Role></GetRoleResult></GetRoleResponse>`))
		}
	}))
	defer srv.Close()
	cfg := aws.Config{Region: "us-east-1", Credentials: credentials.NewStaticCredentialsProvider("AKID", "SECRET", "")}
	s := &signedIAM{cfg: cfg, http: srv.Client(), url: srv.URL}
	made, err := s.EnsureRole(context.Background(), "/ceap/test/app/", "own-fit-aaaaaaaaaaaa", "{}", "arn:b", "{}")
	if err != nil || !made.Equal(time.Date(2026, 12, 25, 12, 0, 3, 0, time.UTC)) {
		t.Fatalf("an existing role: made %v, %v", made, err)
	}
	if strings.Join(actions, ",") != "CreateRole,GetRole,PutRolePolicy" {
		t.Fatalf("actions = %v", actions)
	}
	exists = false
	srv.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`<ErrorResponse><Error><Code>AccessDenied</Code><Message>no boundary</Message></Error></ErrorResponse>`))
	})
	_, err = s.EnsureRole(context.Background(), "/ceap/test/app/", "x", "{}", "arn:b", "{}")
	var e *iamCallError
	if !errors.As(err, &e) || e.Code != "AccessDenied" {
		t.Fatalf("err = %v", err)
	}
}

func TestAppJobNamesDifferPerInstallRunAndCandidate(t *testing.T) {
	names := map[string]bool{}
	for _, i := range []AppInstall{installA, installB} {
		for _, run := range []string{"r1", "r2"} {
			for _, c := range []string{"app", "app-2"} {
				names[appJobName("test", i, run, c)] = true
			}
		}
	}
	if len(names) != 8 {
		t.Fatalf("names collide: %v", names)
	}
}

func TestRunAppSageMakerRefusesAnEmptyWindow(t *testing.T) {
	lake := useAppFakes(t, &fakeRoles{}, &fakeCopier{}, nil)
	putBundle(t, lake, installA, app.BlockApp{Block: "train", Purposes: []string{"classify"}, Runtime: app.RuntimeSageMaker,
		SageMaker: &app.SageMakerBlock{Image: testImage, InstanceType: "ml.m5.xlarge"}})
	_, err := runAppSageMaker(context.Background(), trainTask(installA, map[string]string{"train": "sagemaker/fam-one/run-1/target/window=train/"}))
	if err == nil || !strings.Contains(err.Error(), "holds no file") {
		t.Fatalf("err = %v", err)
	}
}

func TestAppCandidateReadsTheRunsWindowExport(t *testing.T) {
	b := &runner.BlockInput{Recipe: mr.Recipe{Family: "fam-one"}, Flow: mr.FlowInput{RunID: "run-9"}}
	ba := app.BlockApp{SageMaker: &app.SageMakerBlock{Image: testImage, InstanceType: "ml.m5.xlarge"}}
	c := appCandidate(b, ba, &mr.AppRef{App: "own-fit", SHA256: installA.SHA256}, 2)
	if c.Task != TaskAppSageMaker || c.Minutes != 120 || c.USD <= 0 {
		t.Fatalf("candidate = %+v", c)
	}
	task := &runner.TaskInput{Request: runner.Request{Candidate: &c}}
	a, err := readAppTaskArgs(task)
	if err != nil || a.Family != "fam-one" || a.Channels["test"] != "sagemaker/fam-one/run-9/target/window=test/" || len(a.Channels) != 4 {
		t.Fatalf("args = %+v, %v", a, err)
	}
}

func TestTheSameBundleInTwoFamiliesIsTwoInstalls(t *testing.T) {
	one, two := installA, installA
	two.Family = "fam-two"
	if one.ID() == two.ID() || !strings.HasPrefix(one.ID(), "own-fit-") || len(one.ID()) != len("own-fit-")+12 {
		t.Fatalf("ids %q and %q", one.ID(), two.ID())
	}
}
