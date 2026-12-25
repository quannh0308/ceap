package main

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"os"
	"path"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	v4 "github.com/aws/aws-sdk-go-v2/aws/signer/v4"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/s3"

	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
	"github.com/quannh0308/ceap/services/internal/models/modelrecipe/runner"
	"github.com/quannh0308/ceap/services/internal/platform/app"
	"github.com/quannh0308/ceap/services/internal/platform/org"
	"github.com/quannh0308/ceap/services/internal/platform/prices"
)

const (
	AppRunsPrefix   = "app-runs"
	appPolicyName   = "install-runs"
	appOutputSubdir = "output"
	appInputSubdir  = "input"
	iamEndpoint     = "https://iam.amazonaws.com/"
	iamVersion      = "2010-05-08"
	iamSigningZone  = "us-east-1"
	maxAppJobHours  = 24
)

var (
	ecrImage    = regexp.MustCompile(`^(\d{12})\.dkr\.ecr\.([a-z0-9-]+)\.amazonaws\.com/([a-z0-9][a-z0-9._/-]{0,254})@sha256:[0-9a-f]{64}$`)
	cpuInstance = regexp.MustCompile(`^ml\.(t3|m5|m6i|m7i|c5|c6i|c7i|r5|r6i)\.(medium|large|\d*xlarge)$`)
	channelName = regexp.MustCompile(`^[a-z][a-z0-9_]{0,39}$`)
)

// AppInstall is one block app bundle uploaded to one family: the unit that gets its own role and run prefix.
type AppInstall struct {
	App    string
	SHA256 string
	Family string
}

// ID is the install's name in role and prefix paths: the app and 12 hex of a hash of its family and bundle, so the same
// bundle uploaded to two families is two installs with two roles.
func (i AppInstall) ID() string {
	sum := sha256.Sum256([]byte(i.Family + "/" + i.SHA256))
	return i.App + "-" + hex.EncodeToString(sum[:])[:12]
}

func (i AppInstall) Prefix() string { return AppRunsPrefix + "/" + i.ID() + "/" }

func appRoleARN(account, stage string, i AppInstall) string {
	return fmt.Sprintf("arn:aws:iam::%s:role/ceap/%s/app/%s", account, stage, i.ID())
}

// appJobName is unique per install, run and candidate and stays inside SageMaker's 63 characters.
func appJobName(stage string, i AppInstall, runID, candidate string) string {
	sum := sha256.Sum256([]byte(i.ID() + "/" + runID + "/" + candidate))
	return fmt.Sprintf("ceap-%s-app-%s", stage, hex.EncodeToString(sum[:])[:20])
}

// AppRolePolicy is an install role's own policy: its run prefixes only, the data key only through S3 for this bucket
// (with S3 Bucket Keys the key sees the bucket, not the object, so the S3 statements keep the role to its prefix), and
// pulls of its own image's repository. The boundary caps it again.
func AppRolePolicy(account, region, bucket, keyARN, image string, i AppInstall) (string, error) {
	m := ecrImage.FindStringSubmatch(image)
	if m == nil {
		return "", fmt.Errorf("the image %q is not an ECR image pinned by digest", image)
	}
	bucketARN := "arn:aws:s3:::" + bucket
	runs := bucketARN + "/" + i.Prefix() + "*"
	doc := map[string]any{"Version": "2012-10-17", "Statement": []map[string]any{
		{"Sid": "InstallRuns", "Effect": "Allow", "Action": []string{"s3:GetObject", "s3:PutObject"}, "Resource": runs},
		{"Sid": "ListInstallRuns", "Effect": "Allow", "Action": "s3:ListBucket", "Resource": bucketARN,
			"Condition": map[string]any{"StringLike": map[string]any{"s3:prefix": i.Prefix() + "*"}}},
		{"Sid": "DataKeyOnInstallRuns", "Effect": "Allow", "Action": []string{"kms:Decrypt", "kms:GenerateDataKey"}, "Resource": keyARN,
			"Condition": map[string]any{"StringEquals": map[string]any{"kms:ViaService": "s3." + region + ".amazonaws.com"},
				"StringLike": map[string]any{"kms:EncryptionContext:aws:s3:arn": []string{bucketARN, runs}}}},
		{"Sid": "PullOwnImage", "Effect": "Allow", "Action": []string{"ecr:BatchGetImage", "ecr:GetDownloadUrlForLayer"},
			"Resource": fmt.Sprintf("arn:aws:ecr:%s:%s:repository/%s", m[2], m[1], m[3])},
		{"Sid": "EcrToken", "Effect": "Allow", "Action": "ecr:GetAuthorizationToken", "Resource": "*"},
		{"Sid": "JobLogs", "Effect": "Allow", "Action": []string{"logs:CreateLogGroup", "logs:CreateLogStream", "logs:PutLogEvents", "logs:DescribeLogStreams"},
			"Resource": fmt.Sprintf("arn:aws:logs:%s:%s:log-group:/aws/sagemaker/TrainingJobs:*", region, account)},
		{"Sid": "JobMetrics", "Effect": "Allow", "Action": "cloudwatch:PutMetricData", "Resource": "*",
			"Condition": map[string]any{"StringEquals": map[string]any{"cloudwatch:namespace": "/aws/sagemaker/TrainingJobs"}}},
	}}
	raw, err := json.Marshal(doc)
	return string(raw), err
}

// appTrustPolicy lets only SageMaker in this account take an install role.
func appTrustPolicy(account string) string {
	raw, _ := json.Marshal(map[string]any{"Version": "2012-10-17", "Statement": []map[string]any{{
		"Effect": "Allow", "Principal": map[string]any{"Service": "sagemaker.amazonaws.com"}, "Action": "sts:AssumeRole",
		"Condition": map[string]any{"StringEquals": map[string]any{"aws:SourceAccount": account}},
	}}})
	return string(raw)
}

// AppJobSpec is what CEAP decides of an app's training job; the app decides only its image and instance type.
type AppJobSpec struct {
	Stage, Account, Bucket, KeyARN string
	Install                        AppInstall
	RunID, Candidate               string
	Image, InstanceType            string
	Channels                       []string
	Hours                          float64
}

// AppTrainingJob is the CreateTrainingJob request of an app candidate: network isolation on, the install's own role,
// its channels and output under the install's run prefix, and its output encrypted with the data key.
func AppTrainingJob(s AppJobSpec) map[string]any {
	run := fmt.Sprintf("s3://%s/%s%s/%s/", s.Bucket, s.Install.Prefix(), s.RunID, s.Candidate)
	channels := make([]map[string]any, 0, len(s.Channels))
	for _, c := range s.Channels {
		channels = append(channels, map[string]any{"ChannelName": c, "InputMode": "File", "DataSource": map[string]any{"S3DataSource": map[string]any{
			"S3DataType": "S3Prefix", "S3DataDistributionType": "FullyReplicated", "S3Uri": run + appInputSubdir + "/" + c + "/"}}})
	}
	seconds := int(min(max(s.Hours, 0.25), maxAppJobHours) * 3600)
	return map[string]any{
		"TrainingJobName":        appJobName(s.Stage, s.Install, s.RunID, s.Candidate),
		"RoleArn":                appRoleARN(s.Account, s.Stage, s.Install),
		"EnableNetworkIsolation": true,
		"AlgorithmSpecification": map[string]any{"TrainingImage": s.Image, "TrainingInputMode": "File"},
		"ResourceConfig":         map[string]any{"InstanceType": s.InstanceType, "InstanceCount": 1, "VolumeSizeInGB": 30},
		"InputDataConfig":        channels,
		"OutputDataConfig":       map[string]any{"S3OutputPath": run + appOutputSubdir + "/", "KmsKeyId": s.KeyARN},
		"StoppingCondition":      map[string]any{"MaxRuntimeInSeconds": seconds},
		"Tags":                   []map[string]any{{"Key": "ceap-install", "Value": s.Install.ID()}, {"Key": "ceap-run", "Value": s.RunID}},
	}
}

// CheckAppJob refuses an app job request that does not keep the app to its install: no network isolation, another
// role, a channel or output outside the install's prefix, a missing data key, a GPU or unknown instance, or a VPC.
func CheckAppJob(job map[string]any, account, stage, bucket string, i AppInstall) error {
	if iso, _ := job["EnableNetworkIsolation"].(bool); !iso {
		return permanent("an app's training job runs with network isolation; this request has none")
	}
	if job["VpcConfig"] != nil {
		return permanent("an app's training job runs with no network, so it takes no VPC")
	}
	if role, _ := job["RoleArn"].(string); role != appRoleARN(account, stage, i) {
		return permanent("an app's training job runs with its own install's role, not %q", role)
	}
	under := fmt.Sprintf("s3://%s/%s", bucket, i.Prefix())
	for _, c := range asMaps(job["InputDataConfig"]) {
		src, _ := c["DataSource"].(map[string]any)
		s3src, _ := src["S3DataSource"].(map[string]any)
		uri, _ := s3src["S3Uri"].(string)
		if !strings.HasPrefix(uri, under) {
			return permanent("the channel %v reads %q, outside the install's prefix", c["ChannelName"], uri)
		}
	}
	out, _ := job["OutputDataConfig"].(map[string]any)
	if p, _ := out["S3OutputPath"].(string); !strings.HasPrefix(p, under) {
		return permanent("an app's job writes only under its install's prefix, not %q", p)
	}
	rc, _ := job["ResourceConfig"].(map[string]any)
	if k, _ := out["KmsKeyId"].(string); k == "" {
		return permanent("an app's job encrypts its output with the data key")
	}
	if t, _ := rc["InstanceType"].(string); !cpuInstance.MatchString(t) {
		return permanent("an app's job runs on a CPU instance, not %q", t)
	}
	return nil
}

func asMaps(v any) []map[string]any {
	switch x := v.(type) {
	case []map[string]any:
		return x
	case []any:
		out := make([]map[string]any, 0, len(x))
		for _, e := range x {
			if m, ok := e.(map[string]any); ok {
				out = append(out, m)
			}
		}
		return out
	}
	return nil
}

// roleAPI creates or updates an install role; IAM is called through signed requests.
type roleAPI interface {
	EnsureRole(ctx context.Context, path, name, trust, boundary, policy string) (made time.Time, err error)
}

// objectCopier copies the exported windows into the install's prefix.
type objectCopier interface {
	CopyObject(ctx context.Context, in *s3.CopyObjectInput, opts ...func(*s3.Options)) (*s3.CopyObjectOutput, error)
	ListObjectsV2(ctx context.Context, in *s3.ListObjectsV2Input, opts ...func(*s3.Options)) (*s3.ListObjectsV2Output, error)
}

type appAWS struct {
	once    sync.Once
	err     error
	roles   roleAPI
	objects objectCopier
	invoke  endpointAPI
	account string
	region  string
}

var appClients = &appAWS{}

func (a *appAWS) ready(ctx context.Context) error {
	a.once.Do(func() {
		if a.roles != nil || a.invoke != nil {
			return
		}
		cfg, err := awsconfig.LoadDefaultConfig(ctx)
		if err != nil {
			a.err = err
			return
		}
		a.roles = &signedIAM{cfg: cfg, http: http.DefaultClient}
		a.objects = s3.NewFromConfig(cfg)
		a.invoke = newEndpointClient(cfg)
		a.region = cfg.Region
		a.account = accountOf(os.Getenv("CEAP_APP_BOUNDARY_ARN"))
	})
	return transient(a.err)
}

func accountOf(arn string) string {
	parts := strings.Split(arn, ":")
	if len(parts) < 5 {
		return ""
	}
	return parts[4]
}

type signedIAM struct {
	cfg  aws.Config
	http *http.Client
	url  string
}

type iamError struct {
	Code    string `xml:"Error>Code"`
	Message string `xml:"Error>Message"`
}

func (s *signedIAM) call(ctx context.Context, form url.Values) error {
	_, err := s.fetch(ctx, form)
	return err
}

// fetch is one signed IAM query call and its XML answer.
func (s *signedIAM) fetch(ctx context.Context, form url.Values) ([]byte, error) {
	form.Set("Version", iamVersion)
	body := form.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, cmp.Or(s.url, iamEndpoint), strings.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded; charset=utf-8")
	creds, err := s.cfg.Credentials.Retrieve(ctx)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256([]byte(body))
	if err := v4.NewSigner().SignHTTP(ctx, creds, req, hex.EncodeToString(sum[:]), "iam", iamSigningZone, time.Now()); err != nil {
		return nil, err
	}
	resp, err := s.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<16))
	if resp.StatusCode/100 == 2 {
		return raw, nil
	}
	var e iamError
	_ = xml.Unmarshal(raw, &e)
	return nil, &iamCallError{Action: form.Get("Action"), Code: e.Code, Message: e.Message, Status: resp.StatusCode}
}

// roleCreated is when an existing role was made, read from GetRole, so a retried run waits out a role made seconds ago.
func (s *signedIAM) roleCreated(ctx context.Context, name string) (time.Time, error) {
	raw, err := s.fetch(ctx, url.Values{"Action": {"GetRole"}, "RoleName": {name}})
	if err != nil {
		return time.Time{}, err
	}
	var r struct {
		Created time.Time `xml:"GetRoleResult>Role>CreateDate"`
	}
	if err := xml.Unmarshal(raw, &r); err != nil {
		return time.Time{}, fmt.Errorf("read the GetRole answer of %s: %w", name, err)
	}
	return r.Created, nil
}

type iamCallError struct {
	Action, Code, Message string
	Status                int
}

func (e *iamCallError) Error() string {
	return fmt.Sprintf("iam %s: %d %s: %s", e.Action, e.Status, e.Code, e.Message)
}

// EnsureRole creates the role under its path with the boundary, then always puts its policy, so each run reconciles
// it; it says when the role was made (now for a new one, GetRole's CreateDate for one that exists, as when a retried
// run finds the role its first attempt made), since IAM takes seconds before SageMaker can assume a new role.
func (s *signedIAM) EnsureRole(ctx context.Context, rolePath, name, trust, boundary, policy string) (time.Time, error) {
	err := s.call(ctx, url.Values{"Action": {"CreateRole"}, "Path": {rolePath}, "RoleName": {name}, "AssumeRolePolicyDocument": {trust},
		"PermissionsBoundary": {boundary}, "Tags.member.1.Key": {"ceap-install"}, "Tags.member.1.Value": {name}})
	made := time.Now()
	var e *iamCallError
	if errors.As(err, &e) && e.Code == "EntityAlreadyExists" {
		made, err = s.roleCreated(ctx, name)
	}
	if err != nil {
		return time.Time{}, err
	}
	return made, s.call(ctx, url.Values{"Action": {"PutRolePolicy"}, "RoleName": {name}, "PolicyName": {appPolicyName}, "PolicyDocument": {policy}})
}

// appRoleSettle is the age an install role must reach before its first job: IAM is eventually consistent, and a job
// started seconds after CreateRole fails "Could not assume role". The training call also retries that error with
// backoff, so a slower propagation still ends in a fit or in a failed candidate with the reason. settle waits; tests
// replace it and the clock.
var (
	appRoleSettle = 20 * time.Second
	settle        = waitFor
	clock         = time.Now
)

// ensureInstallRole reconciles the install's role and waits until it is old enough for SageMaker to assume it.
func ensureInstallRole(ctx context.Context, stage, boundary string, inst AppInstall, policy string) error {
	made, err := appClients.roles.EnsureRole(ctx, "/ceap/"+stage+"/app/", inst.ID(), appTrustPolicy(appClients.account), boundary, policy)
	if err != nil {
		return transient(err)
	}
	if left := appRoleSettle - clock().Sub(made); left > 0 {
		return transient(settle(ctx, left))
	}
	return nil
}

func waitFor(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// appTaskArgs is what the candidate plan puts in an app candidate's job: the install, the recipe family and the
// exported windows by channel.
type appTaskArgs struct {
	App      string            `json:"app"`
	SHA256   string            `json:"sha256"`
	Family   string            `json:"family"`
	Hours    float64           `json:"hours"`
	Channels map[string]string `json:"channels"`
}

func readAppTaskArgs(t *runner.TaskInput) (appTaskArgs, error) {
	var a appTaskArgs
	if t.Candidate == nil {
		return a, permanent("an app task names no candidate")
	}
	raw, _ := json.Marshal(t.Candidate.Job)
	if err := json.Unmarshal(raw, &a); err != nil || a.App == "" || len(a.SHA256) < 12 || a.Family == "" {
		return a, permanent("an app candidate names its app, bundle and family")
	}
	if len(a.Channels) == 0 {
		return a, permanent("an app candidate receives its data through at least one channel")
	}
	for name, key := range a.Channels {
		if !channelName.MatchString(name) || key == "" || strings.HasPrefix(key, AppRunsPrefix+"/") {
			return a, permanent("the channel %q must name an exported window outside %s/", name, AppRunsPrefix)
		}
	}
	return a, nil
}

// readTrainApp is the bundle an app candidate pins, refused when it was uploaded to another family or does not fill
// the train block with the sagemaker runtime.
func readTrainApp(ctx context.Context, a appTaskArgs) (app.BlockApp, error) {
	b, err := app.ReadBundleRecord(ctx, lakeObject, a.App, a.SHA256, a.Family)
	if err != nil {
		return app.BlockApp{}, permanent("%v", err)
	}
	if b.Family != a.Family || b.SHA256 != a.SHA256 {
		return app.BlockApp{}, permanent("the bundle %s was uploaded to %s, not to %s", a.App, b.Family, a.Family)
	}
	i := slices.IndexFunc(b.Blocks, func(x app.BlockApp) bool { return x.Block == "train" && x.Runtime == app.RuntimeSageMaker })
	if i < 0 || b.Blocks[i].SageMaker == nil {
		return app.BlockApp{}, permanent("the app %s does not fill the train block with a sagemaker image", a.App)
	}
	return b.Blocks[i], nil
}

// runAppSageMaker prepares an app candidate's fit: it reconciles the install's role under the boundary, copies each
// exported window into the install's run prefix, and returns the checked CreateTrainingJob request the Map then runs.
func runAppSageMaker(ctx context.Context, t *runner.TaskInput) (map[string]any, error) {
	a, err := readAppTaskArgs(t)
	if err != nil {
		return nil, err
	}
	if err := ensureReady(ctx); err != nil {
		return nil, err
	}
	if err := appClients.ready(ctx); err != nil {
		return nil, err
	}
	ba, err := readTrainApp(ctx, a)
	if err != nil {
		return nil, err
	}
	stage, bucket, keyARN, boundary := os.Getenv("CEAP_STAGE"), os.Getenv("CEAP_ARTIFACTS_BUCKET"), os.Getenv("CEAP_DATA_KEY_ARN"), os.Getenv("CEAP_APP_BOUNDARY_ARN")
	if keyARN == "" || boundary == "" {
		return nil, permanent("this stage has no app boundary or data key set for SageMaker apps")
	}
	inst := AppInstall{App: a.App, SHA256: a.SHA256, Family: a.Family}
	policy, err := AppRolePolicy(appClients.account, appClients.region, bucket, keyARN, ba.SageMaker.Image, inst)
	if err != nil {
		return nil, permanent("%v", err)
	}
	if err := ensureInstallRole(ctx, stage, boundary, inst, policy); err != nil {
		return nil, err
	}
	spec := AppJobSpec{Stage: stage, Account: appClients.account, Bucket: bucket, KeyARN: keyARN, Install: inst, RunID: t.Input.RunID,
		Candidate: t.Candidate.ID, Image: ba.SageMaker.Image, InstanceType: ba.SageMaker.InstanceType, Hours: a.Hours}
	spec.Channels = slices.Sorted(maps.Keys(a.Channels))
	if err := copyChannels(ctx, bucket, inst, t, a.Channels); err != nil {
		return nil, err
	}
	job := AppTrainingJob(spec)
	if err := CheckAppJob(job, appClients.account, stage, bucket, inst); err != nil {
		return nil, err
	}
	return map[string]any{"job": job, "install": inst.ID(), "roleArn": job["RoleArn"]}, nil
}

// copyChannels copies each channel's export into the candidate's input folder under the install's prefix: every object
// under a folder source, keeping its path below the folder, or the one object a key names.
func copyChannels(ctx context.Context, bucket string, inst AppInstall, t *runner.TaskInput, channels map[string]string) error {
	for _, name := range slices.Sorted(maps.Keys(channels)) {
		dst := path.Join(inst.Prefix(), t.Input.RunID, t.Candidate.ID, appInputSubdir, name)
		keys, err := channelObjects(ctx, bucket, channels[name])
		if err != nil {
			return err
		}
		for _, k := range keys {
			to := path.Join(dst, strings.TrimPrefix(k, channels[name]))
			if !strings.HasSuffix(channels[name], "/") {
				to = path.Join(dst, path.Base(k))
			}
			if _, err := appClients.objects.CopyObject(ctx, &s3.CopyObjectInput{Bucket: aws.String(bucket), Key: aws.String(to),
				CopySource: aws.String(bucket + "/" + k)}); err != nil {
				return transient(err)
			}
		}
	}
	return nil
}

// channelObjects are the objects of one channel source; an empty folder fails the candidate, as no data reached it.
func channelObjects(ctx context.Context, bucket, src string) ([]string, error) {
	if !strings.HasSuffix(src, "/") {
		return []string{src}, nil
	}
	var keys []string
	var token *string
	for {
		out, err := appClients.objects.ListObjectsV2(ctx, &s3.ListObjectsV2Input{Bucket: aws.String(bucket), Prefix: aws.String(src), ContinuationToken: token})
		if err != nil {
			return nil, transient(err)
		}
		for _, o := range out.Contents {
			if !strings.HasSuffix(aws.ToString(o.Key), "/") {
				keys = append(keys, aws.ToString(o.Key))
			}
		}
		if !aws.ToBool(out.IsTruncated) {
			break
		}
		token = out.NextContinuationToken
	}
	if len(keys) == 0 {
		return nil, permanent("the channel source %s holds no file", src)
	}
	return keys, nil
}

// appCandidate is the Map item of a train block that pins a sagemaker app: the blockrun task prepares the job over the
// run's window export, under the same gate kind and estimate as CEAP's own SageMaker candidates.
func appCandidate(b *runner.BlockInput, ba app.BlockApp, ref *mr.AppRef, hours float64) runner.CandidateTask {
	target := RunPrefix(b.Recipe.Family, b.Flow.RunID) + "/target/"
	channels := map[string]string{"manifest": target + "manifest.json"}
	for _, w := range []string{"train", "calibration", "test"} {
		channels[w] = target + "window=" + w + "/"
	}
	return runner.CandidateTask{ID: "app", Learner: ref.App, Backend: mr.BackendSageMaker, Task: TaskAppSageMaker, GateKind: org.KindSageMaker,
		USD: prices.SageMakerUSD(ba.SageMaker.InstanceType, 1, hours), Minutes: int(hours * 60), Step: "recipe train candidate app " + ref.App,
		Job: map[string]any{"app": ref.App, "sha256": ref.SHA256, "family": b.Recipe.Family, "hours": hours, "channels": channels}}
}
