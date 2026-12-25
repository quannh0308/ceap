// Command smroles is the family role broker: it makes or updates one SageMaker role per family under the stage's
// permissions boundary, so a job of one family reads and writes only that family's prefixes.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/aws/aws-lambda-go/lambda"
	"github.com/aws/aws-sdk-go-v2/aws"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/iam"
	iamtypes "github.com/aws/aws-sdk-go-v2/service/iam/types"
)

const (
	OpEnsure    = "ensure"
	OpReconcile = "reconcile"
	PolicyName  = "family"
	settleWait  = 10 * time.Second
	maxRoleName = 64
)

var nameChars = regexp.MustCompile(`[^a-zA-Z0-9+=,.@_-]+`)

// Request asks for one family's role, with the recipes and object prefixes it must reach on top of what it has.
type Request struct {
	Op      string   `json:"op"`
	Family  string   `json:"family"`
	Recipes []string `json:"recipes"`
	Objects []string `json:"objects"`
}

type Reply struct {
	RoleArn string   `json:"roleArn,omitempty"`
	Roles   []string `json:"roles,omitempty"`
	Created bool     `json:"created,omitempty"`
}

// Env is what the broker reads from its Lambda environment.
type Env struct {
	Stage, Account, Bucket, Boundary, KeyAlias, CodeArn, Cache string
}

func readEnv() Env {
	return Env{Stage: os.Getenv("CEAP_STAGE"), Account: os.Getenv("CEAP_ACCOUNT"), Bucket: os.Getenv("CEAP_ARTIFACTS_BUCKET"),
		Boundary: os.Getenv("CEAP_SM_BOUNDARY"), KeyAlias: os.Getenv("CEAP_ARTIFACTS_KEY"), CodeArn: os.Getenv("CEAP_SM_CODE_ARN"),
		Cache: os.Getenv("CEAP_SM_CACHE_PREFIX")}
}

// IAM is the part of the IAM API the broker calls.
type IAM interface {
	GetRole(ctx context.Context, in *iam.GetRoleInput, opts ...func(*iam.Options)) (*iam.GetRoleOutput, error)
	CreateRole(ctx context.Context, in *iam.CreateRoleInput, opts ...func(*iam.Options)) (*iam.CreateRoleOutput, error)
	GetRolePolicy(ctx context.Context, in *iam.GetRolePolicyInput, opts ...func(*iam.Options)) (*iam.GetRolePolicyOutput, error)
	PutRolePolicy(ctx context.Context, in *iam.PutRolePolicyInput, opts ...func(*iam.Options)) (*iam.PutRolePolicyOutput, error)
	ListRoles(ctx context.Context, in *iam.ListRolesInput, opts ...func(*iam.Options)) (*iam.ListRolesOutput, error)
}

type Broker struct {
	IAM   IAM
	Env   Env
	Sleep func(time.Duration)
}

func Path(stage string) string { return fmt.Sprintf("/ceap/%s/sm/", stage) }

// RoleName is a family's role name: the stage and the family, within IAM's 64 characters.
func RoleName(stage, family string) string {
	name := nameChars.ReplaceAllString(fmt.Sprintf("ceap-%s-sm-%s", stage, family), "-")
	if len(name) > maxRoleName {
		name = name[:maxRoleName]
	}
	return name
}

func (b Broker) trust() string {
	doc := map[string]any{"Version": "2012-10-17", "Statement": []any{map[string]any{
		"Effect": "Allow", "Principal": map[string]any{"Service": "sagemaker.amazonaws.com"}, "Action": "sts:AssumeRole",
		"Condition": map[string]any{"StringEquals": map[string]any{"aws:SourceAccount": b.Env.Account}}}}}
	raw, _ := json.Marshal(doc)
	return string(raw)
}

func statement(actions, resources []string, cond map[string]any) map[string]any {
	s := map[string]any{"Effect": "Allow", "Action": actions, "Resource": resources}
	if cond != nil {
		s["Condition"] = cond
	}
	return s
}

// FamilyPolicy is what one family's jobs may do: its own SageMaker prefix, its recipes' model prefixes, its object
// prefixes read only, the code bundle and model cache read only, and the job's own network, logs and image pulls.
func FamilyPolicy(e Env, family string, recipes, objects []string) map[string]any {
	bucket := "arn:aws:s3:::" + e.Bucket
	own := bucket + "/sagemaker/" + family + "/*"
	writes := []string{own}
	for _, r := range recipes {
		writes = append(writes, bucket+"/models/"+r+"/*")
	}
	reads := []string{own, e.CodeArn, bucket + "/" + strings.Trim(e.Cache, "/") + "/*"}
	listed := []string{"sagemaker/" + family + "/*", strings.Trim(e.Cache, "/") + "/*"}
	for _, o := range objects {
		reads = append(reads, "arn:aws:s3:::"+strings.Trim(o, "/")+"/*")
	}
	codeBucket, codeKeys, _ := strings.Cut(strings.TrimPrefix(e.CodeArn, "arn:aws:s3:::"), "/")
	statements := []any{
		statement([]string{"s3:GetObject"}, reads, nil),
		statement([]string{"s3:ListBucket"}, []string{"arn:aws:s3:::" + codeBucket}, map[string]any{"StringLike": map[string]any{"s3:prefix": codeKeys}}),
		statement([]string{"s3:PutObject", "s3:AbortMultipartUpload"}, writes, nil),
		statement([]string{"s3:ListBucket"}, []string{bucket}, map[string]any{"StringLike": map[string]any{"s3:prefix": listed}}),
		statement([]string{"kms:Decrypt", "kms:GenerateDataKey"}, []string{fmt.Sprintf("arn:aws:kms:*:%s:key/*", e.Account)},
			map[string]any{"ForAnyValue:StringEquals": map[string]any{"kms:ResourceAliases": e.KeyAlias}}),
		statement([]string{"ec2:CreateNetworkInterface", "ec2:CreateNetworkInterfacePermission", "ec2:DeleteNetworkInterface",
			"ec2:DeleteNetworkInterfacePermission", "ec2:DescribeNetworkInterfaces", "ec2:DescribeVpcs", "ec2:DescribeDhcpOptions",
			"ec2:DescribeSubnets", "ec2:DescribeSecurityGroups"}, []string{"*"}, nil),
		statement([]string{"ecr:GetAuthorizationToken", "cloudwatch:PutMetricData", "cloudwatch:DescribeAlarms"}, []string{"*"}, nil),
		statement([]string{"ecr:BatchGetImage", "ecr:GetDownloadUrlForLayer", "ecr:BatchCheckLayerAvailability"},
			[]string{"arn:aws:ecr:*:683313688378:repository/*", "arn:aws:ecr:*:763104351884:repository/*"}, nil),
		statement([]string{"logs:CreateLogGroup", "logs:CreateLogStream", "logs:PutLogEvents", "logs:DescribeLogStreams"},
			[]string{fmt.Sprintf("arn:aws:logs:*:%s:log-group:/aws/sagemaker/*", e.Account)}, nil),
	}
	return map[string]any{"Version": "2012-10-17", "Statement": statements}
}

var modelPrefix = regexp.MustCompile(`/models/([^/]+)/\*$`)

// granted reads the recipes and object prefixes a family's policy already holds, so an update never drops one.
func granted(doc map[string]any, bucket string) (recipes, objects []string) {
	stmts, _ := doc["Statement"].([]any)
	for _, s := range stmts {
		m, _ := s.(map[string]any)
		res, _ := m["Resource"].([]any)
		acts := fmt.Sprint(m["Action"])
		for _, r := range res {
			arn := fmt.Sprint(r)
			if got := modelPrefix.FindStringSubmatch(arn); got != nil && strings.Contains(acts, "PutObject") {
				recipes = append(recipes, got[1])
			}
			if strings.Contains(acts, "GetObject") && strings.HasSuffix(arn, "/*") && !strings.HasPrefix(arn, "arn:aws:s3:::"+bucket+"/") {
				objects = append(objects, strings.TrimSuffix(strings.TrimPrefix(arn, "arn:aws:s3:::"), "/*"))
			}
		}
	}
	return recipes, objects
}

func union(a, b []string) []string {
	out := slices.Clone(a)
	for _, v := range b {
		if v != "" && !slices.Contains(out, v) {
			out = append(out, v)
		}
	}
	slices.Sort(out)
	return out
}

var familyChars = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,40}$`)

func (b Broker) Ensure(ctx context.Context, req Request) (Reply, error) {
	if !familyChars.MatchString(req.Family) {
		return Reply{}, fmt.Errorf("the family %q is not a family id", req.Family)
	}
	name := RoleName(b.Env.Stage, req.Family)
	role, created, err := b.role(ctx, name, req.Family)
	if err != nil {
		return Reply{}, err
	}
	recipes, objects := req.Recipes, req.Objects
	if !created {
		got, err := b.IAM.GetRolePolicy(ctx, &iam.GetRolePolicyInput{RoleName: aws.String(name), PolicyName: aws.String(PolicyName)})
		var missing *iamtypes.NoSuchEntityException
		switch {
		case errors.As(err, &missing):
		case err != nil:
			return Reply{}, fmt.Errorf("read the role %s: %w", name, err)
		default:
			doc := map[string]any{}
			raw, _ := url.QueryUnescape(aws.ToString(got.PolicyDocument))
			if err := json.Unmarshal([]byte(raw), &doc); err == nil {
				had, hadObjects := granted(doc, b.Env.Bucket)
				recipes, objects = union(had, recipes), union(hadObjects, objects)
			}
		}
	}
	doc, err := json.Marshal(FamilyPolicy(b.Env, req.Family, union(nil, recipes), union(nil, objects)))
	if err != nil {
		return Reply{}, err
	}
	if _, err := b.IAM.PutRolePolicy(ctx, &iam.PutRolePolicyInput{RoleName: aws.String(name), PolicyName: aws.String(PolicyName),
		PolicyDocument: aws.String(string(doc))}); err != nil {
		return Reply{}, fmt.Errorf("write the role %s: %w", name, err)
	}
	if created {
		b.Sleep(settleWait)
	}
	return Reply{RoleArn: role, Created: created}, nil
}

func (b Broker) role(ctx context.Context, name, family string) (arn string, created bool, err error) {
	got, err := b.IAM.GetRole(ctx, &iam.GetRoleInput{RoleName: aws.String(name)})
	var missing *iamtypes.NoSuchEntityException
	if err == nil {
		return aws.ToString(got.Role.Arn), false, nil
	}
	if !errors.As(err, &missing) {
		return "", false, fmt.Errorf("read the role %s: %w", name, err)
	}
	made, err := b.IAM.CreateRole(ctx, &iam.CreateRoleInput{RoleName: aws.String(name), Path: aws.String(Path(b.Env.Stage)),
		AssumeRolePolicyDocument: aws.String(b.trust()), PermissionsBoundary: aws.String(b.Env.Boundary),
		Tags: []iamtypes.Tag{{Key: aws.String("ceap:stage"), Value: aws.String(b.Env.Stage)}, {Key: aws.String("ceap:family"), Value: aws.String(family)}}})
	if err != nil {
		return "", false, fmt.Errorf("make the role %s: %w", name, err)
	}
	return aws.ToString(made.Role.Arn), true, nil
}

// Reconcile writes today's policy to every family role of the stage, keeping each one's recipes and object prefixes.
func (b Broker) Reconcile(ctx context.Context) (Reply, error) {
	out := Reply{}
	var marker *string
	for {
		page, err := b.IAM.ListRoles(ctx, &iam.ListRolesInput{PathPrefix: aws.String(Path(b.Env.Stage)), Marker: marker})
		if err != nil {
			return out, fmt.Errorf("list the family roles: %w", err)
		}
		for _, r := range page.Roles {
			family := strings.TrimPrefix(aws.ToString(r.RoleName), RoleName(b.Env.Stage, ""))
			if _, err := b.Ensure(ctx, Request{Op: OpEnsure, Family: family}); err != nil {
				return out, err
			}
			out.Roles = append(out.Roles, aws.ToString(r.Arn))
		}
		if !page.IsTruncated {
			return out, nil
		}
		marker = page.Marker
	}
}

func (b Broker) Handle(ctx context.Context, req Request) (Reply, error) {
	switch req.Op {
	case OpEnsure:
		return b.Ensure(ctx, req)
	case OpReconcile, "":
		return b.Reconcile(ctx)
	}
	return Reply{}, fmt.Errorf("the broker has no op %q", req.Op)
}

func main() {
	cfg, err := awsconfig.LoadDefaultConfig(context.Background())
	if err != nil {
		panic(err)
	}
	b := Broker{IAM: iam.NewFromConfig(cfg), Env: readEnv(), Sleep: time.Sleep}
	lambda.Start(b.Handle)
}
