package main

import (
	"context"
	"fmt"
	"os"
	"strings"

	"github.com/aws/aws-sdk-go-v2/service/s3"

	"github.com/quannh0308/ceap/services/internal/models/endpoints"
	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
	"github.com/quannh0308/ceap/services/internal/models/modelrecipe/runner"
	"github.com/quannh0308/ceap/services/internal/models/smapi"
	"github.com/quannh0308/ceap/services/internal/platform/prices"
)

const (
	serveEntry   = "serve"
	serveMinutes = 120
	serveWorkers = 2
	// serveTransformHours bounds a network's CPU Batch Transform inside the serve job.
	serveTransformHours = 6
	transformInstance   = "ml.m5.xlarge"
	cpuInferenceImage   = "huggingface-inference-cpu"
)

// swapServing is the block runner's Swap: the score block of a champion SageMaker trained runs the batch serve job;
// every other block goes to swapBlock as before.
func swapServing(ctx context.Context, in *runner.BlockInput) (runner.Handler, bool, error) {
	if in.Block != mr.BlockScore || in.Version.Source == mr.SourceCode || in.Flow.ModelVersion <= 0 || in.Store() == nil {
		return swapBlock(ctx, in)
	}
	m, sm, err := sageMakerChampion(ctx, in.Store(), in.Flow.RecipeID, in.Flow.ModelVersion)
	if err != nil {
		return runner.Handler{}, false, err
	}
	if !sm {
		return swapBlock(ctx, in)
	}
	if err := ensureReady(ctx); err != nil {
		return runner.Handler{}, false, err
	}
	h, err := serveHandler(ctx, in, m)
	return h, err == nil, err
}

// trainingJobOf is what the serve job needs of the job that trained a version.
type trainingJobOf struct {
	HyperParameters map[string]string `json:"HyperParameters"`
	RoleArn         string            `json:"RoleArn"`
	ModelArtifacts  struct {
		S3ModelArtifacts string `json:"S3ModelArtifacts"`
	} `json:"ModelArtifacts"`
	VpcConfig struct {
		Subnets          []string `json:"Subnets"`
		SecurityGroupIDs []string `json:"SecurityGroupIds"`
	} `json:"VpcConfig"`
}

// describeTraining reads one training job; a test sets it.
var describeTraining = func(ctx context.Context, name string) (trainingJobOf, error) {
	var out trainingJobOf
	cfg, err := loadAWS(ctx)
	if err != nil {
		return out, err
	}
	err = smapi.SageMaker(cfg).Call(ctx, "DescribeTrainingJob", map[string]string{"TrainingJobName": name}, &out)
	return out, err
}

// servingCopy lays a network's archive out for the model server once; a test sets it.
var servingCopy = func(ctx context.Context, archive, prefix string) error {
	cfg, err := loadAWS(ctx)
	if err != nil {
		return err
	}
	return endpoints.EnsureServingCopy(ctx, s3.NewFromConfig(cfg), os.Getenv(envBucket), archive, prefix)
}

// ServeRequest is what the serve job reads: the version, the files its training job wrote, and the compiled recipe.
type ServeRequest struct {
	RecipeID      string   `json:"recipeId"`
	Family        string   `json:"family"`
	Stage         string   `json:"stage"`
	ModelVersion  int      `json:"modelVersion"`
	Learner       string   `json:"learner"`
	Manifest      string   `json:"manifest"`
	Trees         string   `json:"trees,omitempty"`
	CalibratorKey string   `json:"calibratorKey,omitempty"`
	ModelData     string   `json:"modelData,omitempty"`
	Role          string   `json:"role,omitempty"`
	Subnets       []string `json:"subnets,omitempty"`
	Groups        []string `json:"groups,omitempty"`
	CPUImage      string   `json:"cpuImage,omitempty"`
	Endpoint      string   `json:"endpoint,omitempty"`
	Compiled      any      `json:"compiled"`
	Origin        string   `json:"origin,omitempty"`
	DataVersion   int      `json:"dataVersion,omitempty"`
	TransformUSD  float64  `json:"transformUsdHour,omitempty"`
}

// jobNameOf is the name in a training job ARN.
func jobNameOf(arn string) string { return arn[strings.LastIndex(arn, "/")+1:] }

// buildServeRequest finds a version's files from the job that trained it: the candidate's own output folder, which
// no later run writes, and the run's export manifest beside it.
func buildServeRequest(ctx context.Context, in *runner.BlockInput, m mr.Model) (ServeRequest, error) {
	if m.JobArn == "" {
		return ServeRequest{}, permanent("model version %d names no training job, so its files cannot be found", m.Version)
	}
	job, err := describeTraining(ctx, jobNameOf(m.JobArn))
	if err != nil {
		return ServeRequest{}, fmt.Errorf("read the training job of model version %d: %w", m.Version, err)
	}
	out := strings.TrimSuffix(job.HyperParameters["out"], "/")
	run, _, ok := strings.Cut(out, "/candidates/")
	if !ok {
		return ServeRequest{}, permanent("the training job of model version %d wrote to %q, which is not a candidate folder", m.Version, out)
	}
	c, err := mr.Compile(in.Recipe)
	if err != nil {
		return ServeRequest{}, permanent("compile the recipe: %v", err)
	}
	stage := os.Getenv(envStage)
	req := ServeRequest{RecipeID: in.Flow.RecipeID, Family: in.Recipe.Family, Stage: stage, ModelVersion: m.Version, Learner: m.Learner,
		Manifest: run + "/target/manifest.json", Compiled: c, Origin: in.Flow.Origin, DataVersion: m.DataVersion}
	switch m.Learner {
	case mr.LearnerXGBoost:
		req.Trees, req.CalibratorKey = out+"/model/trees.json", out+"/model/calibrator.json"
	case mr.LearnerFinetune:
		image, err := imageOf(cpuInferenceImage)
		if err != nil {
			return ServeRequest{}, err
		}
		prefix := endpoints.ServingPrefix(in.Recipe.Family, in.Flow.RecipeID, m.Version)
		if err := servingCopy(ctx, job.ModelArtifacts.S3ModelArtifacts, prefix); err != nil {
			return ServeRequest{}, fmt.Errorf("lay out the model of version %d for serving: %w", m.Version, err)
		}
		req.ModelData, req.Role, req.CPUImage = "s3://"+os.Getenv(envBucket)+"/"+prefix+endpoints.ServingArchive, job.RoleArn, image
		req.Subnets, req.Groups = job.VpcConfig.Subnets, job.VpcConfig.SecurityGroupIDs
		req.Endpoint = endpoints.Name(stage, in.Flow.RecipeID)
		req.TransformUSD = prices.SageMakerUSD(transformInstance, 1, 1)
	default:
		return ServeRequest{}, permanent("a SageMaker %s version is not served in batch yet; xgboost and finetune versions are", m.Learner)
	}
	return req, nil
}

func serveRequestKey(runID string) string {
	return fmt.Sprintf("executions/%s/%s/serve-request.json", runID, mr.BlockScore)
}

// serveUSD is the serve job's largest cost: its Glue workers for its timeout, and a network's transform hours.
func serveUSD(learner string) float64 {
	usd := float64(serveWorkers) * glueDPUHour * float64(serveMinutes) / 60
	if learner == mr.LearnerFinetune {
		usd += prices.SageMakerUSD(transformInstance, 1, serveTransformHours)
	}
	return usd
}

func serveHandler(ctx context.Context, in *runner.BlockInput, m mr.Model) (runner.Handler, error) {
	if _, err := in.Side("champion"); err != nil {
		return runner.Handler{}, err
	}
	req, err := buildServeRequest(ctx, in, m)
	if err != nil {
		return runner.Handler{}, err
	}
	key := serveRequestKey(in.Flow.RunID)
	if err := world.Lake.PutJSON(ctx, key, req); err != nil {
		return runner.Handler{}, err
	}
	minutes := serveMinutes
	if m.Learner == mr.LearnerFinetune {
		minutes += serveTransformHours * 60
	}
	return runner.Handler{Kind: runner.KindGlue, Job: recipeJobName(), USD: serveUSD(m.Learner), Minutes: minutes,
		Args: map[string]string{"--entry": serveEntry, "--serve_request": key}, Collect: collectServe}, nil
}

// ServeTable is where the serve job writes a SageMaker version's batch scores.
func ServeTable(family, recipeID string) string { return lakeTable(family, "serve", recipeID) }

// collectServe reads the scores the serve job wrote, as the score block reads a Glue version's.
func collectServe(ctx context.Context, b *runner.BlockInput) (runner.Output, error) {
	s, err := scoreSageMaker(ctx, b, mr.Model{Version: b.Flow.ModelVersion})
	if err != nil {
		return runner.Output{}, err
	}
	return scoredOutput(ctx, b, s)
}
