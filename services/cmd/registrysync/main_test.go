package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"

	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
)

// groupNamePattern is SageMaker's rule for NameContains, which refuses a trailing dash.
var groupNamePattern = regexp.MustCompile(`^[a-zA-Z0-9](-*[a-zA-Z0-9]){0,62}$`)

// fakeAPI answers the SageMaker JSON calls the sync makes, keeping packages in memory.
type fakeAPI struct {
	groups map[string]string
	pkgs   map[string]map[string]any
	calls  []string
}

func (f *fakeAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	op := strings.TrimPrefix(r.Header.Get("X-Amz-Target"), "SageMaker.")
	if !strings.Contains(r.Header.Get("Authorization"), "/sagemaker/aws4_request") {
		http.Error(w, `{"__type":"MissingAuthenticationToken","message":"unsigned"}`, http.StatusForbidden)
		return
	}
	f.calls = append(f.calls, op)
	var in map[string]any
	_ = json.NewDecoder(r.Body).Decode(&in)
	out, ok := f.answer(op, in)
	if !ok {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"__type":"com.amazonaws.sagemaker#ValidationException","message":"does not exist"}`))
		return
	}
	_ = json.NewEncoder(w).Encode(out)
}

func TestSageMakerClientRoundTrip(t *testing.T) {
	api := &fakeAPI{groups: map[string]string{}, pkgs: map[string]map[string]any{}}
	srv := httptest.NewServer(api)
	defer srv.Close()
	c := newSageMaker(aws.Config{Region: "us-east-1", Credentials: credentials.NewStaticCredentialsProvider("AK", "SK", "")})
	c.url = srv.URL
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
	if p.Version != 7 || p.Status != mr.Approved || p.Description != "ceap set Approved: x" || p.ModelDataURL != "s3://b/model.tar.gz" || p.ModifiedAt.Year() != 2025 {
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

func TestTheTrainingJobGivesItsArchiveAndImage(t *testing.T) {
	srv := httptest.NewServer(&fakeAPI{groups: map[string]string{}, pkgs: map[string]map[string]any{}})
	defer srv.Close()
	c := newSageMaker(aws.Config{Region: "us-east-1", Credentials: credentials.NewStaticCredentialsProvider("AK", "SK", "")})
	c.url = srv.URL
	url, image, err := c.TrainingJob(context.Background(), "arn:aws:sagemaker:us-east-1:1:training-job/ceap-dev-j1")
	if err != nil || url != "s3://b/ceap-dev-j1/output/model.tar.gz" || image != "img@sha256:7" {
		t.Fatal(url, image, err)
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
		if !ok {
			return nil, false
		}
		out["ModelPackageGroupDescription"] = d
	case "CreateModelPackageGroup":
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
		arn := "arn:aws:sagemaker:us-east-1:1:model-package/" + in["ModelPackageGroupName"].(string) + "/1"
		in["ModelPackageArn"], in["LastModifiedTime"] = arn, 1.7669e9
		f.pkgs[arn] = in
		out["ModelPackageArn"] = arn
	case "DescribeModelPackage":
		out = f.pkgs[in["ModelPackageName"].(string)]
	case "DescribeTrainingJob":
		out["ModelArtifacts"] = map[string]any{"S3ModelArtifacts": "s3://b/" + in["TrainingJobName"].(string) + "/output/model.tar.gz"}
		out["AlgorithmSpecification"] = map[string]any{"TrainingImage": "img@sha256:7"}
	case "UpdateModelPackage":
		p := f.pkgs[in["ModelPackageArn"].(string)]
		p["ModelApprovalStatus"], p["ApprovalDescription"] = in["ModelApprovalStatus"], in["ApprovalDescription"]
	}
	return out
}
