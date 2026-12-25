package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"

	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
)

// metadataValuePattern is SageMaker's rule for a customer metadata value, which refuses a semicolon among others.
var metadataValuePattern = regexp.MustCompile(`^[\p{L}\p{Z}\p{N}_.:/=+\-@]{1,256}$`)

func metadataValid(in map[string]any) bool {
	meta, _ := in["CustomerMetadataProperties"].(map[string]any)
	for _, v := range meta {
		if s, _ := v.(string); !metadataValuePattern.MatchString(s) {
			return false
		}
	}
	return true
}

// groupNamePattern is SageMaker's rule for NameContains, which refuses a trailing dash.
var groupNamePattern = regexp.MustCompile(`^[a-zA-Z0-9](-*[a-zA-Z0-9]){0,62}$`)

// fakeAPI answers the SageMaker JSON calls the sync makes, keeping packages in memory.
type fakeAPI struct {
	groups map[string]string
	pkgs   map[string]map[string]any
	tokens map[string]string
	calls  []string
	// raced makes the next group describe miss, as when another run creates the group in between.
	raced bool
	// throttle is how many next calls SageMaker throttles.
	throttle int
}

func (f *fakeAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	op := strings.TrimPrefix(r.Header.Get("X-Amz-Target"), "SageMaker.")
	if !strings.Contains(r.Header.Get("Authorization"), "/sagemaker/aws4_request") {
		http.Error(w, `{"__type":"MissingAuthenticationToken","message":"unsigned"}`, http.StatusForbidden)
		return
	}
	f.calls = append(f.calls, op)
	if f.throttle > 0 {
		f.throttle--
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"__type":"ThrottlingException","message":"Rate exceeded"}`))
		return
	}
	var in map[string]any
	_ = json.NewDecoder(r.Body).Decode(&in)
	if op == "CreateModelPackage" && strings.Contains(fmt.Sprint(in["InferenceSpecification"]), "/gone/") {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"__type":"ValidationException","message":"Access denied for bucket: b, object key: gone/model.tar.gz. Please check if your S3 object exists and has proper permissions for SageMaker."}`))
		return
	}
	ok := metadataValid(in)
	var out map[string]any
	if ok {
		out, ok = f.answer(op, in)
	}
	if !ok {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"__type":"com.amazonaws.sagemaker#ValidationException","message":"does not exist"}`))
		return
	}
	_ = json.NewEncoder(w).Encode(out)
}

func TestSageMakerClientRoundTrip(t *testing.T) {
	api := &fakeAPI{groups: map[string]string{}, pkgs: map[string]map[string]any{}, tokens: map[string]string{}}
	srv := httptest.NewServer(api)
	defer srv.Close()
	c := newSageMaker(aws.Config{Region: "us-east-1", Credentials: credentials.NewStaticCredentialsProvider("AK", "SK", "")})
	c.url = srv.URL
	c.sleep = func(time.Duration) {}
	ctx := context.Background()
	if err := c.EnsureGroup(ctx, "ceap-dev-any", "any"); err != nil {
		t.Fatal(err)
	}
	if err := c.EnsureGroup(ctx, "ceap-dev-any", "any"); err != nil {
		t.Fatal(err)
	}
	if rid, err := c.GroupRecipe(ctx, "ceap-dev-any"); err != nil || rid != "any" {
		t.Fatalf("recipe %q %v", rid, err)
	}
	arn, err := c.Create(ctx, mr.PackageSpec{Group: "ceap-dev-any", RecipeID: "any", Version: 7, Image: "img@sha256:1", ModelDataURL: "s3://b/model.tar.gz", Status: mr.Approved, Description: "ceap set Approved: x"})
	if err != nil || arn == "" {
		t.Fatal(arn, err)
	}
	pkgs, err := c.List(ctx, "ceap-dev-any")
	if err != nil || len(pkgs) != 1 {
		t.Fatal(pkgs, err)
	}
	p := pkgs[0]
	if p.Version != 7 || p.Status != mr.Approved || p.Description != "ceap set Approved:" || p.ModelDataURL != "s3://b/model.tar.gz" || p.ModifiedAt.Year() != 2025 {
		t.Fatalf("package %+v", p)
	}
	if got := strings.Join(api.calls, ","); strings.Count(got, "CreateModelPackageGroup") != 1 {
		t.Fatalf("calls %s", got)
	}
	groups, err := c.ListGroups(ctx, "ceap-dev-")
	if err != nil || len(groups) != 1 {
		t.Fatal(groups, err)
	}
	err = c.call(ctx, "DescribeModelPackageGroup", map[string]any{"ModelPackageGroupName": "nope"}, nil)
	if err == nil || !strings.Contains(err.Error(), "ValidationException: does not exist") {
		t.Fatal(err)
	}
}

func TestAThrottledCallIsTriedAgain(t *testing.T) {
	api := &fakeAPI{groups: map[string]string{"ceap-dev-any": groupWords + "any"}, pkgs: map[string]map[string]any{}, tokens: map[string]string{}, throttle: 2}
	srv := httptest.NewServer(api)
	defer srv.Close()
	c := newSageMaker(aws.Config{Region: "us-east-1", Credentials: credentials.NewStaticCredentialsProvider("AK", "SK", "")})
	c.url = srv.URL
	c.sleep = func(time.Duration) {}
	if rid, err := c.GroupRecipe(context.Background(), "ceap-dev-any"); err != nil || rid != "any" || len(api.calls) != 3 {
		t.Fatalf("recipe %q after %d calls: %v", rid, len(api.calls), err)
	}
}

func TestTheMarkSurvivesAnUpdateThatKeepsTheStatus(t *testing.T) {
	api := &fakeAPI{groups: map[string]string{}, pkgs: map[string]map[string]any{}, tokens: map[string]string{}}
	srv := httptest.NewServer(api)
	defer srv.Close()
	c := newSageMaker(aws.Config{Region: "us-east-1", Credentials: credentials.NewStaticCredentialsProvider("AK", "SK", "")})
	c.url = srv.URL
	c.sleep = func(time.Duration) {}
	ctx := context.Background()
	if _, err := c.Create(ctx, mr.PackageSpec{Group: "ceap-dev-any", RecipeID: "any", Version: 2, Image: "img", ModelDataURL: "s3://b/model.tar.gz", Status: mr.Approved, Description: "ceap set Approved: version 2 is live."}); err != nil {
		t.Fatal(err)
	}
	pkgs, err := c.List(ctx, "ceap-dev-any")
	if err != nil || len(pkgs) != 1 || pkgs[0].Description != "ceap set Approved:" || pkgs[0].Version != 2 {
		t.Fatalf("packages %+v (%v)", pkgs, err)
	}
}

func TestAnUnreadableArchiveReadsAsSuch(t *testing.T) {
	srv := httptest.NewServer(&fakeAPI{groups: map[string]string{}, pkgs: map[string]map[string]any{}, tokens: map[string]string{}})
	defer srv.Close()
	c := newSageMaker(aws.Config{Region: "us-east-1", Credentials: credentials.NewStaticCredentialsProvider("AK", "SK", "")})
	c.url = srv.URL
	c.sleep = func(time.Duration) {}
	_, err := c.Create(context.Background(), mr.PackageSpec{Group: "ceap-dev-any", RecipeID: "any", Version: 1, Image: "img", ModelDataURL: "s3://b/gone/model.tar.gz", Status: mr.Approved})
	if !errors.Is(err, mr.ErrArchiveUnreadable) {
		t.Fatalf("got %v", err)
	}
}

func TestTheTrainingJobGivesItsArchiveAndImage(t *testing.T) {
	srv := httptest.NewServer(&fakeAPI{groups: map[string]string{}, pkgs: map[string]map[string]any{}, tokens: map[string]string{}})
	defer srv.Close()
	c := newSageMaker(aws.Config{Region: "us-east-1", Credentials: credentials.NewStaticCredentialsProvider("AK", "SK", "")})
	c.url = srv.URL
	c.sleep = func(time.Duration) {}
	url, image, err := c.TrainingJob(context.Background(), "arn:aws:sagemaker:us-east-1:1:training-job/ceap-dev-j1")
	if err != nil || url != "s3://b/ceap-dev-j1/output/model.tar.gz" || image != "img@sha256:7" {
		t.Fatal(url, image, err)
	}
}

func TestTwoRunsAtOnceMakeOneGroupAndOnePackage(t *testing.T) {
	api := &fakeAPI{groups: map[string]string{}, pkgs: map[string]map[string]any{}, tokens: map[string]string{}}
	srv := httptest.NewServer(api)
	defer srv.Close()
	c := newSageMaker(aws.Config{Region: "us-east-1", Credentials: credentials.NewStaticCredentialsProvider("AK", "SK", "")})
	c.url = srv.URL
	c.sleep = func(time.Duration) {}
	ctx := context.Background()
	if err := c.EnsureGroup(ctx, "ceap-dev-any", "any"); err != nil {
		t.Fatal(err)
	}
	api.raced = true
	if err := c.EnsureGroup(ctx, "ceap-dev-any", "any"); err != nil {
		t.Fatalf("a group the other run made must count as made: %v", err)
	}
	spec := mr.PackageSpec{Group: "ceap-dev-any", RecipeID: "any", Version: 3, Image: "img@sha256:1", ModelDataURL: "s3://b/model.tar.gz", Status: mr.Approved, Description: "ceap set Approved: x"}
	first, err := c.Create(ctx, spec)
	if err != nil {
		t.Fatal(err)
	}
	second, err := c.Create(ctx, spec)
	if err != nil || second != first || len(api.pkgs) != 1 {
		t.Fatalf("%s %s %d %v", first, second, len(api.pkgs), err)
	}
	spec.Version = 4
	if third, err := c.Create(ctx, spec); err != nil || third == first || len(api.pkgs) != 2 {
		t.Fatalf("another version is another package: %s %d %v", third, len(api.pkgs), err)
	}
}

type countSync struct{ one, all int }

func (c *countSync) Sync(context.Context, string) (mr.SyncReport, error) {
	c.one++
	return mr.SyncReport{}, nil
}

func (c *countSync) SyncAll(context.Context) ([]mr.SyncReport, error) {
	c.all++
	return nil, nil
}

func TestHandleRoutesTheRequest(t *testing.T) {
	c := &countSync{}
	ctx := context.Background()
	_, _ = handle(ctx, c, mr.SyncRequest{RecipeID: "x", Move: "MOVE#1"})
	_, _ = handle(ctx, c, mr.SyncRequest{Check: "daily"})
	if _, err := handle(ctx, c, mr.SyncRequest{}); err == nil || c.one != 1 || c.all != 1 {
		t.Fatalf("%+v %v", c, err)
	}
}

func (f *fakeAPI) answer(op string, in map[string]any) (map[string]any, bool) {
	out := map[string]any{}
	switch op {
	case "DescribeModelPackageGroup":
		d, ok := f.groups[in["ModelPackageGroupName"].(string)]
		if !ok || f.raced {
			f.raced = false
			return nil, false
		}
		out["ModelPackageGroupDescription"] = d
	case "CreateModelPackageGroup":
		if _, ok := f.groups[in["ModelPackageGroupName"].(string)]; ok {
			return nil, false
		}
		f.groups[in["ModelPackageGroupName"].(string)] = in["ModelPackageGroupDescription"].(string)
	case "ListModelPackageGroups":
		if !groupNamePattern.MatchString(in["NameContains"].(string)) {
			return nil, false
		}
		var list []map[string]string
		for g := range f.groups {
			list = append(list, map[string]string{"ModelPackageGroupName": g})
		}
		out["ModelPackageGroupSummaryList"] = list
	default:
		return f.answerPackages(op, in), true
	}
	return out, true
}

// answerPackages answers the calls on packages and training jobs.
func (f *fakeAPI) answerPackages(op string, in map[string]any) map[string]any {
	out := map[string]any{}
	switch op {
	case "ListModelPackages":
		var list []map[string]string
		for arn := range f.pkgs {
			list = append(list, map[string]string{"ModelPackageArn": arn})
		}
		out["ModelPackageSummaryList"] = list
	case "CreateModelPackage":
		out["ModelPackageArn"] = f.createPackage(in)
	case "DescribeModelPackage":
		out = f.pkgs[in["ModelPackageName"].(string)]
	case "DescribeTrainingJob":
		out["ModelArtifacts"] = map[string]any{"S3ModelArtifacts": "s3://b/" + in["TrainingJobName"].(string) + "/output/model.tar.gz"}
		out["AlgorithmSpecification"] = map[string]any{"TrainingImage": "img@sha256:7"}
	case "UpdateModelPackage":
		p := f.pkgs[in["ModelPackageArn"].(string)]
		if p["ModelApprovalStatus"] != in["ModelApprovalStatus"] {
			p["ApprovalDescription"] = in["ApprovalDescription"]
		}
		p["ModelApprovalStatus"] = in["ModelApprovalStatus"]
		meta, _ := p["CustomerMetadataProperties"].(map[string]any)
		if meta == nil {
			meta = map[string]any{}
		}
		add, _ := in["CustomerMetadataProperties"].(map[string]any)
		for k, v := range add {
			meta[k] = v
		}
		p["CustomerMetadataProperties"] = meta
	}
	return out
}

// createPackage keeps one package per client token, as SageMaker does for a repeated create.
func (f *fakeAPI) createPackage(in map[string]any) string {
	if arn, ok := f.tokens[in["ClientToken"].(string)]; ok {
		return arn
	}
	arn := fmt.Sprintf("arn:aws:sagemaker:us-east-1:1:model-package/%s/%d", in["ModelPackageGroupName"], len(f.pkgs)+1)
	f.tokens[in["ClientToken"].(string)] = arn
	in["ModelPackageArn"], in["LastModifiedTime"] = arn, 1.7669e9
	f.pkgs[arn] = in
	return arn
}

// flaky drops the connection or answers 500 for its first tries, then passes on to the fake API.
type flaky struct {
	api   *fakeAPI
	drops int
	fails int
	tries int
}

func (f *flaky) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.tries++
	if f.drops > 0 {
		f.drops--
		conn, _, err := w.(http.Hijacker).Hijack()
		if err == nil {
			_ = conn.Close()
		}
		return
	}
	if f.fails > 0 {
		f.fails--
		http.Error(w, `{"__type":"InternalFailure","message":"try again"}`, http.StatusInternalServerError)
		return
	}
	f.api.ServeHTTP(w, r)
}

func TestADroppedConnectionAndAServerErrorAreTriedAgain(t *testing.T) {
	f := &flaky{api: &fakeAPI{groups: map[string]string{"ceap-dev-any": groupWords + "any"}, pkgs: map[string]map[string]any{}, tokens: map[string]string{}}, drops: 1, fails: 1}
	srv := httptest.NewServer(f)
	defer srv.Close()
	c := newSageMaker(aws.Config{Region: "us-east-1", Credentials: credentials.NewStaticCredentialsProvider("AK", "SK", "")})
	c.url = srv.URL
	var waits []time.Duration
	c.sleep = func(d time.Duration) { waits = append(waits, d) }
	groups, err := c.ListGroups(context.Background(), "ceap-dev-")
	if err != nil || len(groups) != 1 || f.tries != 3 || len(waits) != 2 || waits[0] < 500*time.Millisecond || waits[1] > 3*time.Second {
		t.Fatalf("groups %v after %d tries, waits %v: %v", groups, f.tries, waits, err)
	}
	f.tries = 0
	if _, err := c.GroupRecipe(context.Background(), "missing"); err == nil || f.tries != 1 {
		t.Fatalf("a refused call was tried %d times: %v", f.tries, err)
	}
	f.drops = callAttempts
	if _, err := c.ListGroups(context.Background(), "ceap-dev-"); !errors.Is(err, errTransport) {
		t.Fatalf("a call that never got an answer reads %v", err)
	}
}
