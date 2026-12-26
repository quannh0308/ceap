package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	lambdasvc "github.com/aws/aws-sdk-go-v2/service/lambda"
	"github.com/aws/aws-sdk-go-v2/service/servicequotas"

	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
	"github.com/quannh0308/ceap/services/internal/models/modelrecipe/runner"
	"github.com/quannh0308/ceap/services/internal/models/smslot"
	"github.com/quannh0308/ceap/services/internal/platform/prices"
)

const (
	envImages    = "CEAP_SM_IMAGES"
	envSubnets   = "CEAP_SM_SUBNETS"
	envGroups    = "CEAP_SM_SECURITY_GROUPS"
	envCode      = "CEAP_SM_CODE_URI"
	envCache     = "CEAP_SM_CACHE"
	envBroker    = "CEAP_SM_BROKER"
	envBucket    = "CEAP_ARTIFACTS_BUCKET"
	envStage     = "CEAP_STAGE"
	volumeGB     = 50
	gpuVolumeGB  = 100
	exportHours  = 0.5
	exportDPU    = 2
	glueDPUHour  = 0.44
	exportMinute = 60
	unpack       = "cd /tmp && python3 -m zipfile -e /opt/ml/input/data/code/*.zip c && cd c && python3 -m "
)

// Learner is how one learner trains on SageMaker: its entry, its pinned image and its instance types in order.
type Learner struct {
	Entry     string
	Image     string
	Instances []string
	Base      string
	GPU       bool
}

// Learners are the SageMaker learners by name; a fine-tune reads its base from the model cache, never the internet.
var Learners = map[string]Learner{
	mr.LearnerXGBoost:      {Entry: "ceap_jobs.deep.xgb", Image: "sagemaker-xgboost-3", Instances: []string{"ml.m5.xlarge"}},
	mr.LearnerEmbedXGBoost: {Entry: "ceap_jobs.deep.xgb", Image: "sagemaker-xgboost-3", Instances: []string{"ml.m5.xlarge"}},
	mr.LearnerEmbedKMeans:  {Entry: "ceap_jobs.deep.segments", Image: "sagemaker-xgboost-3", Instances: []string{"ml.m5.xlarge"}},
	mr.LearnerFinetune: {Entry: "ceap_jobs.deep.text", Image: "huggingface-training-gpu", Instances: []string{"ml.g5.xlarge", "ml.g4dn.xlarge"},
		Base: "distilroberta-base", GPU: true},
}

// TextSettings are the fine-tune's fixed settings; the judge step, not a search, decides whether it is any good.
var TextSettings = map[string]string{"lr": "5e-5", "batch": "32", "seed": "7"}

var (
	awsOnce  sync.Once
	awsCfg   aws.Config
	awsErr   error
	jobChars = regexp.MustCompile(`[^a-zA-Z0-9-]+`)
)

func loadAWS(ctx context.Context) (aws.Config, error) {
	awsOnce.Do(func() { awsCfg, awsErr = awsconfig.LoadDefaultConfig(ctx) })
	return awsCfg, awsErr
}

var quotaClient = func(ctx context.Context) (smslot.Quotas, error) {
	cfg, err := loadAWS(ctx)
	if err != nil {
		return nil, err
	}
	return servicequotas.NewFromConfig(cfg), nil
}

// roleOf asks the family role broker for the family's role, made or brought up to date for the recipe.
var roleOf = func(ctx context.Context, family, recipe string) (string, error) {
	cfg, err := loadAWS(ctx)
	if err != nil {
		return "", err
	}
	body, err := json.Marshal(map[string]any{"op": "ensure", "family": family, "recipes": []string{recipe}})
	if err != nil {
		return "", err
	}
	out, err := lambdasvc.NewFromConfig(cfg).Invoke(ctx, &lambdasvc.InvokeInput{FunctionName: aws.String(os.Getenv(envBroker)), Payload: body})
	if err != nil {
		return "", fmt.Errorf("ask the role broker: %w", err)
	}
	if out.FunctionError != nil {
		return "", fmt.Errorf("the role broker failed: %s", out.Payload)
	}
	var got struct {
		RoleArn string `json:"roleArn"`
	}
	if err := json.Unmarshal(out.Payload, &got); err != nil || got.RoleArn == "" {
		return "", fmt.Errorf("the role broker gave no role: %s", out.Payload)
	}
	return got.RoleArn, nil
}

// network is the private subnets and security group every CEAP SageMaker job runs in.
func network() (subnets, groups []string, err error) {
	subnets, groups = splitList(os.Getenv(envSubnets)), splitList(os.Getenv(envGroups))
	if len(subnets) == 0 || len(groups) == 0 {
		return nil, nil, permanent("the SageMaker network is not set up on this stage, so no SageMaker job starts")
	}
	return subnets, groups, nil
}

func splitList(s string) []string {
	out := []string{}
	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func imageOf(key string) (string, error) {
	images := map[string]any{}
	if err := json.Unmarshal([]byte(os.Getenv(envImages)), &images); err != nil {
		return "", permanent("the pinned SageMaker images are not set on this stage")
	}
	uri, _ := images[key].(string)
	if !strings.Contains(uri, "@sha256:") {
		return "", permanent("the image %s has no pinned digest", key)
	}
	return uri, nil
}

// RunPrefix is where one train run's SageMaker files live: the export, each candidate's scores and checkpoints.
func RunPrefix(family, runID string) string { return fmt.Sprintf("sagemaker/%s/%s", family, runID) }

// JobName is a training job's name: the stage, the run and the candidate, within SageMaker's 63 characters.
func JobName(stage, runID, candidate string) string {
	name := jobChars.ReplaceAllString(fmt.Sprintf("ceap-%s-%s-%s", stage, runID, candidate), "-")
	if len(name) > 63 {
		name = name[:63]
	}
	return strings.TrimRight(name, "-")
}

func channel(name, uri string) map[string]any {
	return map[string]any{"ChannelName": name, "DataSource": map[string]any{"S3DataSource": map[string]any{
		"S3DataType": "S3Prefix", "S3Uri": uri, "S3DataDistributionType": "FullyReplicated"}}}
}

// mediaRefusal is why a fine-tune cannot learn from the recipe's inputs today, nil when it can.
func mediaRefusal(kinds []string) error {
	for _, k := range kinds {
		if k == mr.InputImage || k == mr.InputVideo {
			return permanent("a fine-tune of %s inputs is not built yet in milestone 51", k)
		}
	}
	return nil
}

// TrainingJob is the CreateTrainingJob request of one candidate, as the state machine's SageMaker task takes it.
type TrainingJob struct {
	Name, Image, Role, Instance, Bucket, Prefix, Code, Cache string
	Learner                                                  Learner
	Spot                                                     bool
	Hours                                                    float64
	Subnets, Groups                                          []string
	Hyper                                                    map[string]string
	Tags                                                     map[string]string
}

func (j TrainingJob) Request(candidate string) map[string]any {
	base := fmt.Sprintf("s3://%s/%s", j.Bucket, j.Prefix)
	inputs := []any{channel("code", j.Code), channel("manifest", base+"/target/manifest.json")}
	for _, w := range []string{"train", "calibration", "test"} {
		inputs = append(inputs, channel(w, fmt.Sprintf("%s/target/window=%s/", base, w)))
	}
	if j.Learner.Base != "" {
		inputs = append(inputs, channel("base", strings.TrimRight(j.Cache, "/")+"/"+j.Learner.Base+"/"))
	}
	seconds := int(j.Hours*3600) * 2
	volume := volumeGB
	if j.Learner.GPU {
		volume = gpuVolumeGB
	}
	tags := []any{}
	for k, v := range j.Tags {
		tags = append(tags, map[string]any{"Key": k, "Value": v})
	}
	req := map[string]any{
		"TrainingJobName": j.Name,
		"AlgorithmSpecification": map[string]any{"TrainingImage": j.Image, "TrainingInputMode": "File",
			"ContainerEntrypoint": []string{"bash", "-c"}, "ContainerArguments": []string{unpack + j.Learner.Entry}},
		"RoleArn":                               j.Role,
		"InputDataConfig":                       inputs,
		"OutputDataConfig":                      map[string]any{"S3OutputPath": fmt.Sprintf("%s/candidates/%s/output/", base, candidate)},
		"ResourceConfig":                        map[string]any{"InstanceType": j.Instance, "InstanceCount": 1, "VolumeSizeInGB": volume},
		"VpcConfig":                             map[string]any{"Subnets": j.Subnets, "SecurityGroupIds": j.Groups},
		"StoppingCondition":                     map[string]any{"MaxRuntimeInSeconds": seconds},
		"HyperParameters":                       j.Hyper,
		"Tags":                                  tags,
		"EnableNetworkIsolation":                false,
		"EnableInterContainerTrafficEncryption": false,
		"CheckpointConfig":                      map[string]any{"S3Uri": fmt.Sprintf("%s/candidates/%s/checkpoints/", base, candidate)},
	}
	if j.Spot {
		req["EnableManagedSpotTraining"] = true
		req["StoppingCondition"] = map[string]any{"MaxRuntimeInSeconds": seconds, "MaxWaitTimeInSeconds": seconds * 2}
	}
	return req
}

// preflight is everything a candidate needs before any spend: the learner, the network, a pinned image, a machine
// that holds the data and a quota above 0; a missing one refuses the candidate with the reason.
func preflight(ctx context.Context, b *runner.BlockInput, c mr.Candidate) (l Learner, image string, capacity smslot.Capacity, size memorySize, err error) {
	l, ok := Learners[c.Learner]
	if !ok {
		return l, "", capacity, size, permanent("SageMaker has no %s learner", c.Learner)
	}
	if l.GPU {
		if refused := mediaRefusal(b.Recipe.InputKindsOf()); refused != nil {
			return l, "", capacity, size, refused
		}
	}
	if b.Recipe.Family == "" {
		return l, "", capacity, size, permanent("the recipe has no family, so no SageMaker role can hold its data")
	}
	if image, err = imageOf(l.Image); err != nil {
		return l, "", capacity, size, err
	}
	instances, sized := l.Instances, ""
	if !l.GPU {
		rows, values, classes := trainSize(ctx, b)
		size.Classes = classes
		if instances, size.Need, err = fittingMachines(rows, values, classes); err != nil {
			return l, "", capacity, size, err
		}
		sized = fmt.Sprintf("the training data needs about %s of memory, so it needs %s or larger; ", gbWords(size.Need), instances[0])
	}
	quotas, err := quotaClient(ctx)
	if err != nil {
		return l, "", capacity, size, err
	}
	capacity, err = smslot.PickCapacity(ctx, quotas, instances, true)
	if errors.Is(err, smslot.ErrNoQuota) {
		return l, "", capacity, size, permanent("%s%s", sized, strings.TrimPrefix(err.Error(), smslot.ErrNoQuota.Error()+": "))
	}
	if err != nil {
		return l, "", capacity, size, transient(err)
	}
	return l, image, capacity, size, nil
}

// newModelOf is the model version this train run makes, as its data block numbered it; a candidate's files go under
// that number, never the live champion's, so two versions trained under one champion keep their own files. Files
// already stored under a champion's number stay where they are; serving reads a version through its job's out folder.
var newModelOf = func(ctx context.Context, b *runner.BlockInput) (int, error) {
	data, err := blockDeps().carried(ctx, b, mr.BlockData)
	if err != nil {
		return 0, err
	}
	n := intOf(data.Data["newModel"])
	if n <= 0 {
		return 0, permanent("the data block of run %s names no new model version", b.Flow.RunID)
	}
	return n, nil
}

// sageMakerCandidate checks one candidate before any spend, asks the broker for its family role and builds its job.
func sageMakerCandidate(b *runner.BlockInput, c mr.Candidate, t runner.CandidateTask, hours float64) (runner.CandidateTask, error) {
	ctx := context.Background()
	subnets, groups, err := network()
	if err != nil {
		return t, err
	}
	l, image, capacity, size, err := preflight(ctx, b, c)
	if err != nil {
		return t, err
	}
	family := b.Recipe.Family
	role, err := roleOf(ctx, family, b.Flow.RecipeID)
	if err != nil {
		return t, transient(err)
	}
	version, err := newModelOf(ctx, b)
	if err != nil {
		return t, err
	}
	prefix, bucket, stage := RunPrefix(family, b.Flow.RunID), os.Getenv(envBucket), os.Getenv(envStage)
	hyper := map[string]string{"bucket": bucket, "out": fmt.Sprintf("%s/candidates/%s", prefix, c.ID),
		"model": fmt.Sprintf("models/%s/%d/%s", b.Flow.RecipeID, version, c.ID)}
	if size.Need > 0 {
		hyper["memoryGb"] = fmt.Sprintf("%.2f", float64(size.Need)/gib)
		hyper["machineGb"] = fmt.Sprint(machineGiB(capacity.Instance))
		if size.Classes > 0 {
			hyper["classes"] = fmt.Sprint(size.Classes)
		}
	}
	if l.GPU {
		maps.Copy(hyper, TextSettings)
	}
	job := TrainingJob{Name: JobName(stage, b.Flow.RunID, c.ID), Image: image, Role: role, Instance: capacity.Instance,
		Bucket: bucket, Prefix: prefix, Code: os.Getenv(envCode), Cache: os.Getenv(envCache), Learner: l, Spot: capacity.Spot, Hours: hours,
		Subnets: subnets, Groups: groups, Hyper: hyper,
		Tags: map[string]string{"ceap:stage": stage, "ceap:family": family, "ceap:recipe": b.Flow.RecipeID, "ceap:run": b.Flow.RunID}}
	t.Task, t.Pool, t.Job = TaskSageMakerTrain, capacity.Pool, job.Request(c.ID)
	t.USD = prices.SageMakerUSD(capacity.Instance, 1, hours)
	return t, nil
}

// exportPlan is the window export every SageMaker candidate of a run reads: its estimate and its recipe job arguments.
func exportPlan(b *runner.BlockInput) (gate *runner.Gate, args map[string]string) {
	features := b.Recipe.Features()
	if features == nil {
		features = []mr.Feature{}
	}
	inputs, _ := json.Marshal(features)
	args = map[string]string{"--entry": "export", "--family": b.Recipe.Family, "--inputs": string(inputs),
		"--output_key": fmt.Sprintf("executions/%s/train/export.json", b.Flow.RunID)}
	return &runner.Gate{USD: exportHours * exportDPU * glueDPUHour, Minutes: exportMinute, Step: "recipe train export"}, args
}

func slotHolder(req *runner.TaskInput) string { return req.Input.RunID + "/" + req.Candidate.ID }

func slotPool(req *runner.TaskInput) (string, error) {
	if req.Candidate == nil || req.Candidate.Pool == "" {
		return "", permanent("the slot task got no SageMaker pool")
	}
	return req.Candidate.Pool, nil
}

// takeSageMakerSlot leases one account-wide SageMaker slot of the candidate's pool, or says the pool is busy.
func takeSageMakerSlot(ctx context.Context, req *runner.TaskInput) (map[string]any, error) {
	pool, err := slotPool(req)
	if err != nil {
		return nil, err
	}
	quotas, err := quotaClient(ctx)
	if err != nil {
		return nil, err
	}
	limit, err := smslot.ReadLimit(ctx, quotas, pool)
	if err != nil {
		return nil, err
	}
	until := time.Now().Add(time.Duration(max(req.Candidate.Minutes, 1))*2*time.Minute + smslot.LeaseSlack)
	n, err := smslot.Take(ctx, req.Store(), pool, limit, slotHolder(req), until)
	if errors.Is(err, smslot.ErrFull) && reclaimLeases(ctx, req.Store(), pool) == nil {
		n, err = smslot.Take(ctx, req.Store(), pool, limit, slotHolder(req), until)
	}
	if err == nil {
		err = req.Store().NoteSageMakerPool(ctx, pool)
	}
	switch {
	case errors.Is(err, smslot.ErrFull):
		return nil, &runner.SlotsBusy{}
	case errors.Is(err, smslot.ErrNoQuota):
		return nil, permanent("%v", err)
	case err != nil:
		return nil, err
	}
	return map[string]any{"pool": pool, "slot": n, "limit": limit, "until": until.UTC().Format(time.RFC3339)}, nil
}

// flowRunning reads recipe flow executions; nil when the stage names no execution prefix.
var flowRunning runner.Executions

// reclaimLeases ends, at once, each lease of a full pool whose holder run is no longer running under any recipe flow, so a
// run that was aborted, timed out or failed does not keep its SageMaker slot until its lease runs out.
func reclaimLeases(ctx context.Context, st *mr.Store, pool string) error {
	if flowRunning == nil {
		return errors.New("no execution reader")
	}
	slots, err := st.SageMakerSlots(ctx, pool)
	if err != nil {
		return err
	}
	for _, sl := range slots {
		run, _, _ := strings.Cut(sl.Holder, "/")
		live, err := flowRunning.Running(ctx, "", run)
		if err != nil {
			return err
		}
		if !live {
			if err := st.ReleaseSageMakerSlot(ctx, pool, sl.N, sl.Holder); err != nil {
				return err
			}
		}
	}
	return nil
}

// releaseSageMakerSlot ends the candidate's slot lease; slots another holder took are left alone.
func releaseSageMakerSlot(ctx context.Context, req *runner.TaskInput) (map[string]any, error) {
	pool, err := slotPool(req)
	if err != nil {
		return nil, err
	}
	quotas, err := quotaClient(ctx)
	if err != nil {
		return nil, err
	}
	limit, err := smslot.ReadLimit(ctx, quotas, pool)
	if err != nil {
		return nil, err
	}
	for n := 1; n <= limit; n++ {
		if err := smslot.Release(ctx, req.Store(), pool, n, slotHolder(req)); err != nil {
			return nil, err
		}
	}
	return map[string]any{"pool": pool, "released": true}, nil
}
