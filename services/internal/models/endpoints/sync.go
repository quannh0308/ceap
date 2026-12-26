package endpoints

import (
	"context"
	"errors"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/quannh0308/ceap/services/internal/act/program"
	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
	"github.com/quannh0308/ceap/services/internal/models/smapi"
	"github.com/quannh0308/ceap/services/internal/platform/prices"
)

// API is one AWS JSON-protocol service; *smapi.Client is one.
type API interface {
	Call(ctx context.Context, op string, in, out any) error
}

// Recipes reads the live pointer, recipe versions and model items.
type Recipes interface {
	GetLive(ctx context.Context, recipeID string) (mr.Live, error)
	GetVersion(ctx context.Context, recipeID string, n int) (mr.Version, error)
	GetModel(ctx context.Context, recipeID string, n int) (mr.Model, error)
}

// State keeps each recipe's endpoint record and lists the recipes with a live pointer.
type State interface {
	Get(ctx context.Context, recipeID string) (Record, error)
	Put(ctx context.Context, r Record) error
	LiveRecipes(ctx context.Context) ([]string, error)
	OwnerUnit(ctx context.Context, family string) (string, error)
}

// Gate reserves and settles endpoint hours against the stage compute budget.
type Gate interface {
	Reserve(ctx context.Context, unit, step string, usd float64, minutes int, recipeID string) (string, error)
	Settle(ctx context.Context, reservation string, usd float64, step, recipeID string) error
}

// Quotas reads how many instances of a type the account's endpoints may run.
type Quotas interface {
	EndpointQuota(ctx context.Context, instance string) (int, error)
}

// Network is where a CEAP endpoint's containers run.
type Network struct {
	Subnets []string
	Groups  []string
}

// Syncer brings one recipe's endpoint in line with its LIVE pointer.
type Syncer struct {
	SM, Scaling, Alarms API
	Recipes             Recipes
	State               State
	Gate                Gate
	Quotas              Quotas
	Objects             ObjectAPI
	Bucket              string
	Stage               string
	Image               string
	Network             Network
	Now                 func() time.Time
}

// Record is what the endpoints Lambda last did for one recipe's endpoint.
type Record struct {
	RecipeID     string    `dynamodbav:"recipeId"`
	Endpoint     string    `dynamodbav:"endpoint"`
	Family       string    `dynamodbav:"family,omitempty"`
	Serving      int       `dynamodbav:"serving,omitempty"`
	Want         int       `dynamodbav:"want,omitempty"`
	UpdatingTo   int       `dynamodbav:"updatingTo,omitempty"`
	UpdateMode   string    `dynamodbav:"updateMode,omitempty"`
	RolledBack   int       `dynamodbav:"rolledBack,omitempty"`
	RolledBackAt time.Time `dynamodbav:"rolledBackAt,omitempty"`
	Attempts     int       `dynamodbav:"attempts,omitempty"`
	Reservation  string    `dynamodbav:"reservation,omitempty"`
	ReservedFor  string    `dynamodbav:"reservedFor,omitempty"`
	ReservedAt   time.Time `dynamodbav:"reservedAt,omitempty"`
	ReservedUSD  float64   `dynamodbav:"reservedUsd,omitempty"`
	Instances    int       `dynamodbav:"instances,omitempty"`
	State        string    `dynamodbav:"state"`
	Words        string    `dynamodbav:"words"`
	At           time.Time `dynamodbav:"at"`
}

// Report is what one sync of one recipe did.
type Report struct {
	RecipeID string `json:"recipeId"`
	Endpoint string `json:"endpoint"`
	Action   string `json:"action"`
	Words    string `json:"words"`
}

// Actions a sync reports.
const (
	ActionNone     = "none"
	ActionCreated  = "created"
	ActionUpdating = "updating"
	ActionWaiting  = "waiting"
	ActionServing  = "serving"
	ActionDeleted  = "deleted"
	ActionRefused  = "refused"
	ActionRolled   = "rolled_back"
	ActionCleaned  = "cleaned"
)

// want is what LIVE asks of one recipe's endpoint.
type want struct {
	needed bool
	why    string
	model  mr.Model
	recipe mr.Recipe
}

// IsNetwork says whether a SageMaker version is served from an endpoint per event: every SageMaker learner but
// trees, which the event lane scores itself.
func IsNetwork(m mr.Model) bool {
	return m.Backend == mr.BackendSageMaker && m.Learner != mr.LearnerXGBoost && m.Learner != ""
}

// Reactive says whether a recipe answers events: a rank or classify recipe on people whose score block serves online.
func Reactive(r mr.Recipe) bool {
	s, _ := mr.Settings[mr.ScoreSettings](r.Block(mr.BlockScore))
	return slices.Contains([]string{mr.PurposeRank, mr.PurposeClassify}, r.Purpose) && r.IsPersonUnit() && s.Serving == program.ServingOnline
}

func (s *Syncer) want(ctx context.Context, recipeID string) (want, error) {
	live, err := s.Recipes.GetLive(ctx, recipeID)
	if errors.Is(err, mr.ErrNotFound) {
		return want{why: "the recipe has no live pointer"}, nil
	}
	if err != nil {
		return want{}, err
	}
	if live.Champion.Version == 0 {
		return want{why: "the recipe has no live model"}, nil
	}
	v, err := s.Recipes.GetVersion(ctx, recipeID, live.RecipeVersion)
	if err != nil {
		return want{}, err
	}
	r, err := v.Recipe()
	if err != nil {
		return want{}, err
	}
	m, err := s.Recipes.GetModel(ctx, recipeID, live.Champion.Version)
	if errors.Is(err, mr.ErrNotFound) {
		return want{why: fmt.Sprintf("model version %d has no model item", live.Champion.Version), recipe: r}, nil
	}
	if err != nil {
		return want{}, err
	}
	switch {
	case !IsNetwork(m):
		return want{why: fmt.Sprintf("model version %d is not a network SageMaker serves", m.Version), model: m, recipe: r}, nil
	case !Reactive(r):
		return want{why: "the recipe's score block does not serve online", model: m, recipe: r}, nil
	}
	return want{needed: true, model: m, recipe: r}, nil
}

// endpointOf is the part of DescribeEndpoint a sync reads.
type endpointOf struct {
	EndpointArn        string `json:"EndpointArn"`
	EndpointStatus     string `json:"EndpointStatus"`
	EndpointConfigName string `json:"EndpointConfigName"`
	FailureReason      string `json:"FailureReason"`
	ProductionVariants []struct {
		VariantName          string `json:"VariantName"`
		CurrentInstanceCount int    `json:"CurrentInstanceCount"`
	} `json:"ProductionVariants"`
}

func (e endpointOf) variant() (name string, instances int) {
	if len(e.ProductionVariants) == 0 {
		return "", 0
	}
	v := e.ProductionVariants[0]
	return v.VariantName, max(v.CurrentInstanceCount, 1)
}

func (s *Syncer) describe(ctx context.Context, name string) (out endpointOf, ok bool, err error) {
	err = s.SM.Call(ctx, "DescribeEndpoint", map[string]string{"EndpointName": name}, &out)
	if smapi.NotFound(err) {
		return out, false, nil
	}
	return out, err == nil, err
}

// Sync brings one recipe's endpoint in line with LIVE and records what it did.
func (s *Syncer) Sync(ctx context.Context, recipeID string) (Report, error) {
	return s.sync(ctx, recipeID, nil)
}

// Clear is Sync for a recipe the check found tagged configs, models or alarms of: with no live model to serve, it
// deletes them, by name whatever their name, even when no endpoint record says one was made.
func (s *Syncer) Clear(ctx context.Context, recipeID string, tagged []Tagged) (Report, error) {
	return s.sync(ctx, recipeID, append([]Tagged{}, tagged...))
}

func (s *Syncer) sync(ctx context.Context, recipeID string, tagged []Tagged) (Report, error) {
	leftovers := tagged != nil
	name := Name(s.Stage, recipeID)
	rep := Report{RecipeID: recipeID, Endpoint: name, Action: ActionNone}
	w, err := s.want(ctx, recipeID)
	if err != nil {
		return rep, err
	}
	rec, err := s.State.Get(ctx, recipeID)
	if err != nil {
		return rep, err
	}
	rec.RecipeID, rec.Endpoint = recipeID, name
	if w.needed {
		rec.Family, rec.Want = w.recipe.Family, w.model.Version
	}
	ep, exists, err := s.describe(ctx, name)
	if err != nil {
		return rep, err
	}
	switch {
	case !w.needed && !exists:
		if rec.State == "" && !leftovers {
			return rep, nil
		}
		rep.Action, rep.Words, err = s.clearGone(ctx, name, w.why, tagged)
	case !w.needed:
		rep.Action, rep.Words, err = s.remove(ctx, &rec, ep, w.why)
	case !exists:
		rep.Action, rep.Words, err = s.create(ctx, &rec, w)
	default:
		rep.Action, rep.Words, err = s.follow(ctx, &rec, ep, w)
	}
	if err != nil {
		return rep, err
	}
	rec.State, rec.Words, rec.At = rep.Action, rep.Words, s.Now().UTC()
	return rep, s.State.Put(ctx, rec)
}

// clearGone deletes what a recipe with no endpoint left: its own named configs, models and alarms, and with tagged
// (a Clear) every resource its tag names.
func (s *Syncer) clearGone(ctx context.Context, name, why string, tagged []Tagged) (action, words string, err error) {
	cleanErr := s.clean(ctx, name, 0)
	if tagged == nil {
		return ActionNone, "no endpoint: " + why, cleanErr
	}
	if err := errors.Join(cleanErr, s.deleteTagged(ctx, tagged)); err != nil {
		return "", "", err
	}
	return ActionCleaned, "deleted the configs, models and alarms left of endpoint " + name + ": " + why, nil
}

func (s *Syncer) remove(ctx context.Context, rec *Record, ep endpointOf, why string) (action, words string, err error) {
	if ep.EndpointStatus == "Deleting" {
		return ActionWaiting, "the endpoint is being deleted: " + why, nil
	}
	variant, _ := ep.variant()
	s.deregister(ctx, rec.Endpoint, variant)
	if err := s.SM.Call(ctx, "DeleteEndpoint", map[string]string{"EndpointName": rec.Endpoint}, nil); err != nil && !smapi.NotFound(err) {
		return "", "", err
	}
	if err := s.settle(ctx, rec); err != nil {
		return "", "", err
	}
	rec.Serving, rec.UpdatingTo, rec.Want = 0, 0, 0
	words = "deleted endpoint " + rec.Endpoint + " and its configs, models and alarms: " + why
	if err := s.sweep(ctx, rec.Endpoint, func(string) bool { return false }, 0, 0); err != nil {
		words = "deleted endpoint " + rec.Endpoint + "; its configs, models and alarms go at the next check (" + err.Error() + "): " + why
	}
	return ActionDeleted, words, nil
}

func (s *Syncer) create(ctx context.Context, rec *Record, w want) (action, words string, err error) {
	if err := s.clean(ctx, rec.Endpoint, 0); err != nil {
		return "", "", err
	}
	if words, ok, err := s.reserve(ctx, rec, 1); err != nil || !ok {
		return ActionRefused, words, err
	}
	cfg, err := s.deploy(ctx, rec, w.model, 1)
	if err != nil {
		return "", "", err
	}
	tags := tagsOf(rec.RecipeID, w.model.Version)
	if err := s.SM.Call(ctx, "CreateEndpoint", map[string]any{"EndpointName": rec.Endpoint, "EndpointConfigName": cfg, "Tags": tags}, nil); err != nil {
		return "", "", err
	}
	rec.UpdatingTo, rec.UpdateMode, rec.Instances = w.model.Version, "create", 1
	return ActionCreated, fmt.Sprintf("creating endpoint %s for model version %d on %s", rec.Endpoint, w.model.Version, Instance), nil
}

// follow moves an endpoint that exists toward the live version, or records that it already serves it.
func (s *Syncer) follow(ctx context.Context, rec *Record, ep endpointOf, w want) (action, words string, err error) {
	variant, instances := ep.variant()
	served := VariantVersion(variant)
	switch ep.EndpointStatus {
	case "Creating", "Updating", "SystemUpdating", "RollingBack", "Deleting":
		return ActionWaiting, fmt.Sprintf("the endpoint is %s; it serves model version %d and the live model is version %d",
			strings.ToLower(ep.EndpointStatus), served, w.model.Version), nil
	case "Failed":
		s.deregister(ctx, rec.Endpoint, variant)
		if err := s.SM.Call(ctx, "DeleteEndpoint", map[string]string{"EndpointName": rec.Endpoint}, nil); err != nil && !smapi.NotFound(err) {
			return "", "", err
		}
		return ActionDeleted, "the endpoint failed (" + ep.FailureReason + "); it was deleted and is made again on the next check", nil
	}
	rec.Serving, rec.Instances = served, instances
	if served == w.model.Version {
		return s.serving(ctx, rec, ep.EndpointArn, variant, instances)
	}
	if rec.UpdatingTo == w.model.Version {
		rec.RolledBack, rec.RolledBackAt, rec.UpdatingTo, rec.Attempts = w.model.Version, s.Now().UTC(), 0, rec.Attempts+1
		return ActionRolled, fmt.Sprintf("the endpoint still serves model version %d: the update to version %d rolled back (%s)",
			served, w.model.Version, cmpOr(ep.FailureReason, "its alarms fired")), nil
	}
	if rec.RolledBack == w.model.Version && s.Now().Sub(rec.RolledBackAt) < RetryAfterRollbackMinutes*time.Minute {
		return ActionWaiting, fmt.Sprintf("the endpoint still serves model version %d: the update to version %d rolled back at %s and is tried again after %d minutes",
			served, w.model.Version, rec.RolledBackAt.Format(time.RFC3339), RetryAfterRollbackMinutes), nil
	}
	return s.update(ctx, rec, w, variant, instances)
}

func (s *Syncer) serving(ctx context.Context, rec *Record, arn, variant string, instances int) (action, words string, err error) {
	rec.UpdatingTo, rec.RolledBack = 0, 0
	if err := s.SM.Call(ctx, "AddTags", map[string]any{"ResourceArn": arn, "Tags": tagsOf(rec.RecipeID, rec.Serving)}, nil); err != nil {
		return "", "", err
	}
	if err := s.scale(ctx, rec.Endpoint, variant, instances); err != nil {
		return "", "", err
	}
	if err := s.clean(ctx, rec.Endpoint, rec.Serving); err != nil {
		return "", "", err
	}
	if words, ok, err := s.reserve(ctx, rec, instances); err != nil {
		return "", "", err
	} else if !ok {
		return ActionRefused, words, nil
	}
	return ActionServing, fmt.Sprintf("endpoint %s serves model version %d on %d %s", rec.Endpoint, rec.Serving, instances, Instance), nil
}

// update moves the endpoint to the live version: blue/green when the quota holds a second fleet, else rolling. Both
// roll back when an alarm of the new version fires.
func (s *Syncer) update(ctx context.Context, rec *Record, w want, variant string, instances int) (action, words string, err error) {
	mode, err := s.updateMode(ctx, instances)
	if err != nil {
		return "", "", err
	}
	cfg, err := s.deploy(ctx, rec, w.model, instances)
	if err != nil {
		return "", "", err
	}
	s.deregister(ctx, rec.Endpoint, variant)
	alarms := make([]map[string]string, 0, len(alarmKinds))
	for _, k := range alarmKinds {
		alarms = append(alarms, map[string]string{"AlarmName": AlarmName(rec.Endpoint, w.model.Version, k.kind)})
	}
	deploy := map[string]any{"AutoRollbackConfiguration": map[string]any{"Alarms": alarms}}
	if mode == "blue_green" {
		deploy["BlueGreenUpdatePolicy"] = map[string]any{"TrafficRoutingConfiguration": map[string]any{"Type": "ALL_AT_ONCE", "WaitIntervalInSeconds": 0},
			"TerminationWaitInSeconds": BakeSeconds, "MaximumExecutionTimeoutInSeconds": 3600}
	} else {
		deploy["RollingUpdatePolicy"] = map[string]any{"MaximumBatchSize": map[string]any{"Type": "INSTANCE_COUNT", "Value": 1},
			"WaitIntervalInSeconds": BakeSeconds, "MaximumExecutionTimeoutInSeconds": 3600,
			"RollbackMaximumBatchSize": map[string]any{"Type": "INSTANCE_COUNT", "Value": 1}}
	}
	if err := s.SM.Call(ctx, "UpdateEndpoint", map[string]any{"EndpointName": rec.Endpoint, "EndpointConfigName": cfg, "DeploymentConfig": deploy}, nil); err != nil {
		return "", "", err
	}
	rec.UpdatingTo, rec.UpdateMode = w.model.Version, mode
	return ActionUpdating, fmt.Sprintf("updating endpoint %s from model version %d to %d, %s, rolled back by its alarms",
		rec.Endpoint, VariantVersion(variant), w.model.Version, strings.ReplaceAll(mode, "_", "/")), nil
}

// updateMode is blue/green when the instances left in the quota hold a copy of the fleet, else rolling.
func (s *Syncer) updateMode(ctx context.Context, instances int) (string, error) {
	left, err := s.quotaLeft(ctx)
	if err != nil {
		return "", err
	}
	if left >= instances {
		return "blue_green", nil
	}
	return "rolling", nil
}

// quotaLeft is the endpoint instances of the type the account may still start.
func (s *Syncer) quotaLeft(ctx context.Context) (int, error) {
	quota, err := s.Quotas.EndpointQuota(ctx, Instance)
	if err != nil {
		return 0, err
	}
	used, err := s.instancesInUse(ctx)
	if err != nil {
		return 0, err
	}
	return quota - used, nil
}

func (s *Syncer) instancesInUse(ctx context.Context) (int, error) {
	used, token := 0, ""
	for {
		var page struct {
			Endpoints []struct {
				EndpointName string `json:"EndpointName"`
			} `json:"Endpoints"`
			NextToken string `json:"NextToken"`
		}
		in := map[string]any{"MaxResults": 100}
		if token != "" {
			in["NextToken"] = token
		}
		if err := s.SM.Call(ctx, "ListEndpoints", in, &page); err != nil {
			return 0, err
		}
		for _, e := range page.Endpoints {
			used += s.instancesOf(ctx, e.EndpointName)
		}
		if page.NextToken == "" {
			return used, nil
		}
		token = page.NextToken
	}
}

// instancesOf is how many instances of the type one endpoint runs or is moving to; one it cannot read counts none.
func (s *Syncer) instancesOf(ctx context.Context, name string) int {
	var d struct {
		ProductionVariants []struct {
			CurrentInstanceCount int `json:"CurrentInstanceCount"`
			DesiredInstanceCount int `json:"DesiredInstanceCount"`
		} `json:"ProductionVariants"`
		EndpointConfigName string
	}
	if err := s.SM.Call(ctx, "DescribeEndpoint", map[string]string{"EndpointName": name}, &d); err != nil {
		return 0
	}
	var cfg struct {
		ProductionVariants []struct {
			InstanceType string `json:"InstanceType"`
		} `json:"ProductionVariants"`
	}
	if err := s.SM.Call(ctx, "DescribeEndpointConfig", map[string]string{"EndpointConfigName": d.EndpointConfigName}, &cfg); err != nil {
		return 0
	}
	used := 0
	for i, v := range d.ProductionVariants {
		if i < len(cfg.ProductionVariants) && cfg.ProductionVariants[i].InstanceType == Instance {
			used += max(v.CurrentInstanceCount, v.DesiredInstanceCount)
		}
	}
	return used
}

// deploy makes the model, its alarms and an endpoint config of one version.
func (s *Syncer) deploy(ctx context.Context, rec *Record, m mr.Model, instances int) (string, error) {
	job, err := s.trainingJob(ctx, m)
	if err != nil {
		return "", err
	}
	prefix := ServingPrefix(rec.Family, rec.RecipeID, m.Version)
	if err := EnsureServingCopy(ctx, s.Objects, s.Bucket, job.ModelArtifacts.S3ModelArtifacts, prefix); err != nil {
		return "", fmt.Errorf("lay out the model of version %d for serving: %w", m.Version, err)
	}
	try := strconv.Itoa(rec.Attempts) + "/" + strconv.FormatInt(s.Now().Unix()/60, 10)
	model := VersionName(rec.Endpoint, m.Version, "model/"+try)
	cfg := VersionName(rec.Endpoint, m.Version, "config/"+try)
	tags := tagsOf(rec.RecipeID, m.Version)
	err = s.SM.Call(ctx, "CreateModel", map[string]any{
		"ModelName": model, "ExecutionRoleArn": job.RoleArn, "EnableNetworkIsolation": true,
		"PrimaryContainer": map[string]any{"Image": s.Image, "ModelDataUrl": "s3://" + s.Bucket + "/" + prefix + ServingArchive, "Environment": map[string]string{
			"SAGEMAKER_PROGRAM": "inference.py", "SAGEMAKER_SUBMIT_DIRECTORY": "/opt/ml/model/code", "SAGEMAKER_MODEL_SERVER_TIMEOUT": "600",
			"SAGEMAKER_TS_RESPONSE_TIMEOUT": "60", "SAGEMAKER_MODEL_SERVER_WORKERS": "1"}},
		"VpcConfig": map[string]any{"Subnets": s.Network.Subnets, "SecurityGroupIds": s.Network.Groups}, "Tags": tags}, nil)
	if err != nil {
		return "", fmt.Errorf("create the model of version %d: %w", m.Version, err)
	}
	if err := s.putAlarms(ctx, rec.RecipeID, rec.Endpoint, m.Version); err != nil {
		return "", err
	}
	err = s.SM.Call(ctx, "CreateEndpointConfig", map[string]any{"EndpointConfigName": cfg, "Tags": tags,
		"ProductionVariants": []map[string]any{{"VariantName": VariantName(m.Version), "ModelName": model, "InstanceType": Instance,
			"InitialInstanceCount": instances, "ContainerStartupHealthCheckTimeoutInSeconds": 900}}}, nil)
	if err != nil {
		return "", fmt.Errorf("create the endpoint config of version %d: %w", m.Version, err)
	}
	return cfg, nil
}

type trainingJob struct {
	RoleArn        string `json:"RoleArn"`
	ModelArtifacts struct {
		S3ModelArtifacts string `json:"S3ModelArtifacts"`
	} `json:"ModelArtifacts"`
}

func (s *Syncer) trainingJob(ctx context.Context, m mr.Model) (trainingJob, error) {
	var job trainingJob
	if m.JobArn == "" {
		return job, fmt.Errorf("model version %d names no training job, so its model archive cannot be found", m.Version)
	}
	name := m.JobArn[strings.LastIndex(m.JobArn, "/")+1:]
	if err := s.SM.Call(ctx, "DescribeTrainingJob", map[string]string{"TrainingJobName": name}, &job); err != nil {
		return job, fmt.Errorf("read the training job of version %d: %w", m.Version, err)
	}
	if job.ModelArtifacts.S3ModelArtifacts == "" {
		return job, fmt.Errorf("the training job of version %d wrote no model archive", m.Version)
	}
	return job, nil
}

// VariantName is the production variant of one version, so a reply names the version that answered it.
func VariantName(version int) string { return "v" + strconv.Itoa(version) }

// VariantVersion is the version a variant serves, or 0.
func VariantVersion(name string) int {
	n, err := strconv.Atoi(strings.TrimPrefix(name, "v"))
	if err != nil || !strings.HasPrefix(name, "v") {
		return 0
	}
	return n
}

func tagsOf(recipeID string, version int) []map[string]string {
	return []map[string]string{{"Key": TagRecipe, "Value": recipeID}, {"Key": TagVersion, "Value": strconv.Itoa(version)}}
}

type alarmKind struct {
	kind, metric, stat string
	threshold          float64
	periods            int
}

// alarmKinds are the three alarms that roll an update back: server errors, model latency and overall latency.
var alarmKinds = []alarmKind{
	{"errors", "Invocation5XXErrors", "Sum", 5, 1},
	{"model-latency", "ModelLatency", "p99", 2e6, 3},
	{"latency", "OverheadLatency", "p99", 1e6, 3},
}

func (s *Syncer) putAlarms(ctx context.Context, recipeID, endpoint string, version int) error {
	for _, k := range alarmKinds {
		in := map[string]any{"AlarmName": AlarmName(endpoint, version, k.kind), "Namespace": "AWS/SageMaker", "MetricName": k.metric,
			"Dimensions": []map[string]string{{"Name": "EndpointName", "Value": endpoint}, {"Name": "VariantName", "Value": VariantName(version)}},
			"Period":     60, "EvaluationPeriods": k.periods, "Threshold": k.threshold, "ComparisonOperator": "GreaterThanOrEqualToThreshold",
			"TreatMissingData": "notBreaching", "ActionsEnabled": false, "Tags": tagsOf(recipeID, version),
			"AlarmDescription": fmt.Sprintf("Rolls back an update of %s to model version %d (%s)", endpoint, version, k.kind)}
		if k.stat == "Sum" {
			in["Statistic"] = "Sum"
		} else {
			in["ExtendedStatistic"] = k.stat
		}
		if err := s.Alarms.Call(ctx, "PutMetricAlarm", in, nil); err != nil {
			return fmt.Errorf("put alarm %s: %w", in["AlarmName"], err)
		}
	}
	return nil
}

// scale lets the variant run 1 to the smaller of 4 and the quota left, by invocations per instance.
func (s *Syncer) scale(ctx context.Context, endpoint, variant string, instances int) error {
	left, err := s.quotaLeft(ctx)
	if err != nil {
		return err
	}
	top := max(1, min(MaxInstances, instances+left))
	id := "endpoint/" + endpoint + "/variant/" + variant
	err = s.Scaling.Call(ctx, "RegisterScalableTarget", map[string]any{"ServiceNamespace": "sagemaker", "ResourceId": id,
		"ScalableDimension": "sagemaker:variant:DesiredInstanceCount", "MinCapacity": 1, "MaxCapacity": top}, nil)
	if err != nil {
		return fmt.Errorf("register scaling of %s: %w", id, err)
	}
	return s.Scaling.Call(ctx, "PutScalingPolicy", map[string]any{"PolicyName": "invocations", "ServiceNamespace": "sagemaker", "ResourceId": id,
		"ScalableDimension": "sagemaker:variant:DesiredInstanceCount", "PolicyType": "TargetTrackingScaling",
		"TargetTrackingScalingPolicyConfiguration": map[string]any{"TargetValue": 600.0, "ScaleInCooldown": 300, "ScaleOutCooldown": 60,
			"PredefinedMetricSpecification": map[string]string{"PredefinedMetricType": "SageMakerVariantInvocationsPerInstance"}}}, nil)
}

// deregister takes a variant out of autoscaling, which an endpoint update and a delete need; a target that is not
// there is fine.
func (s *Syncer) deregister(ctx context.Context, endpoint, variant string) {
	if variant == "" {
		return
	}
	_ = s.Scaling.Call(ctx, "DeregisterScalableTarget", map[string]any{"ServiceNamespace": "sagemaker",
		"ResourceId": "endpoint/" + endpoint + "/variant/" + variant, "ScalableDimension": "sagemaker:variant:DesiredInstanceCount"}, nil)
}

// clean deletes the endpoint's configs, models and alarms of every version but keep and the one in use; keep 0
// keeps none but the one in use.
func (s *Syncer) clean(ctx context.Context, endpoint string, keep int) error {
	inUse := ""
	if ep, ok, err := s.describe(ctx, endpoint); err != nil {
		return err
	} else if ok {
		inUse = ep.EndpointConfigName
	}
	spare := func(name string) bool {
		v := versionOf(name)
		return name == inUse || (keep > 0 && v == keep) || (inUse != "" && v == versionOf(inUse))
	}
	return s.sweep(ctx, endpoint, spare, keep, versionOf(inUse))
}

// sweep deletes the endpoint's configs and models that spare does not keep, and its alarms but those of keep and
// inUse. Each kind is deleted whatever another kind's list or delete does; the errors are joined.
func (s *Syncer) sweep(ctx context.Context, endpoint string, spare func(string) bool, keep, inUse int) error {
	return errors.Join(
		s.cleanList(ctx, endpoint, "ListEndpointConfigs", "EndpointConfigs", "EndpointConfigName", "DeleteEndpointConfig", spare),
		s.cleanList(ctx, endpoint, "ListModels", "Models", "ModelName", "DeleteModel", spare),
		s.cleanAlarms(ctx, endpoint, keep, inUse))
}

// cleanList deletes each listed resource of the endpoint that spare does not keep, each whatever another delete does;
// the errors are joined.
func (s *Syncer) cleanList(ctx context.Context, endpoint, list, field, nameField, del string, spare func(string) bool) error {
	page := map[string][]map[string]any{}
	if err := s.SM.Call(ctx, list, map[string]any{"NameContains": listPrefix(endpoint), "MaxResults": 100}, &page); err != nil {
		return err
	}
	var errs []error
	for _, item := range page[field] {
		name, _ := item[nameField].(string)
		if !Owns(endpoint, name) || spare(name) {
			continue
		}
		if err := s.SM.Call(ctx, del, map[string]string{nameField: name}, nil); err != nil && !smapi.NotFound(err) {
			errs = append(errs, fmt.Errorf("%s %s: %w", del, name, err))
		}
	}
	return errors.Join(errs...)
}

func (s *Syncer) cleanAlarms(ctx context.Context, endpoint string, keep, inUse int) error {
	var found struct {
		MetricAlarms []struct {
			AlarmName string `json:"AlarmName"`
		} `json:"MetricAlarms"`
	}
	if err := s.Alarms.Call(ctx, "DescribeAlarms", map[string]any{"AlarmNamePrefix": endpoint + "-v", "MaxRecords": 100}, &found); err != nil {
		return err
	}
	var gone []string
	for _, a := range found.MetricAlarms {
		v := versionOf(a.AlarmName)
		if !ownsAlarm(endpoint, a.AlarmName) {
			continue
		}
		if (keep > 0 && v == keep) || (inUse > 0 && v == inUse) {
			continue
		}
		gone = append(gone, a.AlarmName)
	}
	if len(gone) == 0 {
		return nil
	}
	return s.Alarms.Call(ctx, "DeleteAlarms", map[string]any{"AlarmNames": gone}, nil)
}

var (
	versionNamed = regexp.MustCompile(`^(.+)-v\d+-[0-9a-f]{6}$`)
	alarmNamed   = regexp.MustCompile(`^-v\d+-(errors|model-latency|latency)$`)
)

// Owns says whether a model or config name is one this package made for the endpoint: the endpoint's name, cut
// only as far as SageMaker's limit needs, then -v<N>-<hash>.
func Owns(endpoint, name string) bool {
	m := versionNamed.FindStringSubmatch(name)
	return len(m) == 2 && (m[1] == endpoint || len(name) == maxName && strings.HasPrefix(endpoint, m[1]))
}

// listPrefix is the part of the endpoint's name every model and config name of it holds.
func listPrefix(endpoint string) string { return endpoint[:min(len(endpoint), maxName-12)] }

func ownsAlarm(endpoint, name string) bool {
	return strings.HasPrefix(name, endpoint) && alarmNamed.MatchString(name[len(endpoint):])
}

// versionOf reads the version of a config, model or alarm name: the number after its last -v.
func versionOf(name string) int {
	i := strings.LastIndex(name, "-v")
	for i >= 0 {
		rest := name[i+2:]
		digits := rest
		if j := strings.IndexByte(rest, '-'); j >= 0 {
			digits = rest[:j]
		}
		if n, err := strconv.Atoi(digits); err == nil {
			return n
		}
		i = strings.LastIndex(name[:i], "-v")
	}
	return 0
}

// reserve holds the endpoint's hours for the rest of the UTC day at the gate, once per day: the previous day's
// reservation is settled at its measured hours first. A refusal deletes nothing by itself; it is returned in words.
func (s *Syncer) reserve(ctx context.Context, rec *Record, instances int) (words string, ok bool, err error) {
	now := s.Now().UTC()
	day := now.Format(time.DateOnly)
	if rec.Reservation != "" && rec.ReservedFor == day && instances <= rec.Instances {
		return "", true, nil
	}
	if err := s.settle(ctx, rec); err != nil {
		return "", false, err
	}
	end := time.Date(now.Year(), now.Month(), now.Day()+1, 0, 0, 0, 0, time.UTC)
	hours := math.Max(end.Sub(now).Hours(), 1)
	usd := prices.SageMakerUSD(Instance, max(instances, 1), hours)
	unit, err := s.State.OwnerUnit(ctx, rec.Family)
	if err != nil {
		return "", false, err
	}
	id, err := s.Gate.Reserve(ctx, unit, "endpoint "+rec.Endpoint, usd, int(math.Ceil(hours*60)), rec.RecipeID)
	var refused *Refused
	if errors.As(err, &refused) {
		return "the endpoint did not start: " + refused.Message, false, nil
	}
	if err != nil {
		return "", false, err
	}
	rec.Reservation, rec.ReservedFor, rec.ReservedAt, rec.ReservedUSD, rec.Instances = id, day, now, usd, max(instances, 1)
	return "", true, nil
}

// settle closes the open reservation at the hours the endpoint ran since it was made.
func (s *Syncer) settle(ctx context.Context, rec *Record) error {
	if rec.Reservation == "" {
		return nil
	}
	hours := s.Now().UTC().Sub(rec.ReservedAt).Hours()
	usd := math.Min(prices.SageMakerUSD(Instance, max(rec.Instances, 1), hours), rec.ReservedUSD)
	if err := s.Gate.Settle(ctx, rec.Reservation, usd, "endpoint "+rec.Endpoint, rec.RecipeID); err != nil {
		return err
	}
	rec.Reservation, rec.ReservedFor = "", ""
	return nil
}

// Refused is the gate's refusal of an endpoint's hours.
type Refused struct{ Message string }

func (r *Refused) Error() string { return r.Message }

func cmpOr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}
