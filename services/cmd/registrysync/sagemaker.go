package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	v4 "github.com/aws/aws-sdk-go-v2/aws/signer/v4"

	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
)

// markProperty holds the state the sync last set, beside the approval: SageMaker keeps an approval description only
// when the status changes, while metadata is written on every update.
const markProperty = "ceapApproval"

// groupWords starts the description of every package group the sync makes; the rest is the recipe id.
const groupWords = "CEAP model versions of recipe "

// sageMaker calls the SageMaker API's JSON protocol, signed with the function's role. The module has no SageMaker
// client, and the registry needs only these calls.
type sageMaker struct {
	cfg    aws.Config
	http   *http.Client
	signer *v4.Signer
	url    string
	sleep  func(time.Duration)
}

func newSageMaker(cfg aws.Config) *sageMaker {
	return &sageMaker{cfg: cfg, http: &http.Client{Timeout: 30 * time.Second}, signer: v4.NewSigner(), sleep: time.Sleep,
		url: fmt.Sprintf("https://api.sagemaker.%s.amazonaws.com/", cfg.Region)}
}

type apiError struct {
	Type    string `json:"__type"`
	Message string `json:"message"`
	Status  int    `json:"-"`
}

// errTransport marks a call that got no answer from SageMaker, such as a dropped connection.
var errTransport = errors.New("no answer from SageMaker")

func (e *apiError) Error() string { return e.Type + ": " + e.Message }

// callAttempts is how many times a call is tried when it may pass on a later try.
const callAttempts = 4

// call makes one SageMaker call, and tries it again, after about 1, 2 and 4 seconds with jitter, when SageMaker
// throttles it, answers with a server error, or does not answer.
func (c *sageMaker) call(ctx context.Context, op string, in, out any) error {
	var err error
	for attempt := range callAttempts {
		if err = c.callOnce(ctx, op, in, out); !retryable(err) {
			return err
		}
		if attempt < callAttempts-1 {
			c.sleep(time.Duration(float64(time.Second<<attempt) * (0.5 + rand.Float64())))
		}
	}
	return err
}

// retryable is whether a failed call may pass on a later try.
func retryable(err error) bool {
	var e *apiError
	if errors.As(err, &e) {
		return e.Type == "ThrottlingException" || e.Status >= http.StatusInternalServerError
	}
	return errors.Is(err, errTransport)
}

func (c *sageMaker) callOnce(ctx context.Context, op string, in, out any) error {
	body, err := json.Marshal(in)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.url, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/x-amz-json-1.1")
	req.Header.Set("X-Amz-Target", "SageMaker."+op)
	creds, err := c.cfg.Credentials.Retrieve(ctx)
	if err != nil {
		return err
	}
	sum := sha256.Sum256(body)
	if err := c.signer.SignHTTP(ctx, creds, req, hex.EncodeToString(sum[:]), "sagemaker", c.cfg.Region, time.Now()); err != nil {
		return err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("%s: %w: %w", op, errTransport, err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return fmt.Errorf("%s: %w: %w", op, errTransport, err)
	}
	if resp.StatusCode != http.StatusOK {
		e := &apiError{Status: resp.StatusCode}
		_ = json.Unmarshal(raw, e)
		if e.Message == "" {
			e.Message = strings.TrimSpace(string(raw))
		}
		e.Type = e.Type[strings.LastIndex(e.Type, "#")+1:]
		return fmt.Errorf("%s: %w", op, e)
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal(raw, out)
}

// EnsureGroup makes the group unless it exists; a group another run made at the same moment counts as made.
func (c *sageMaker) EnsureGroup(ctx context.Context, name, recipeID string) error {
	if _, err := c.GroupRecipe(ctx, name); err == nil {
		return nil
	}
	err := c.call(ctx, "CreateModelPackageGroup", map[string]any{"ModelPackageGroupName": name, "ModelPackageGroupDescription": groupWords + recipeID,
		"Tags": []map[string]string{{"Key": "ceap:recipe", "Value": recipeID}}}, nil)
	if err != nil {
		if _, again := c.GroupRecipe(ctx, name); again == nil {
			return nil
		}
	}
	return err
}

// packageToken is the client token of one package create: the same group, version and state give the same token, so
// two runs that create the same package at once make it once.
func packageToken(p mr.PackageSpec) string {
	sum := sha256.Sum256([]byte(fmt.Sprintf("%s#%d#%s", p.Group, p.Version, p.Status)))
	return hex.EncodeToString(sum[:])[:36]
}

func (c *sageMaker) GroupRecipe(ctx context.Context, name string) (string, error) {
	var out struct {
		ModelPackageGroupDescription string
	}
	if err := c.call(ctx, "DescribeModelPackageGroup", map[string]any{"ModelPackageGroupName": name}, &out); err != nil {
		return "", err
	}
	rid, _ := strings.CutPrefix(out.ModelPackageGroupDescription, groupWords)
	return rid, nil
}

func (c *sageMaker) ListGroups(ctx context.Context, prefix string) ([]string, error) {
	var names []string
	token := ""
	for {
		in := map[string]any{"NameContains": strings.TrimRight(prefix, "-"), "MaxResults": 100}
		if token != "" {
			in["NextToken"] = token
		}
		var out struct {
			ModelPackageGroupSummaryList []struct{ ModelPackageGroupName string }
			NextToken                    string
		}
		if err := c.call(ctx, "ListModelPackageGroups", in, &out); err != nil {
			return nil, err
		}
		for _, g := range out.ModelPackageGroupSummaryList {
			if strings.HasPrefix(g.ModelPackageGroupName, prefix) {
				names = append(names, g.ModelPackageGroupName)
			}
		}
		if token = out.NextToken; token == "" {
			return names, nil
		}
	}
}

func (c *sageMaker) List(ctx context.Context, group string) ([]mr.Package, error) {
	var arns []string
	token := ""
	for {
		in := map[string]any{"ModelPackageGroupName": group, "ModelPackageType": "Versioned", "MaxResults": 100}
		if token != "" {
			in["NextToken"] = token
		}
		var out struct {
			ModelPackageSummaryList []struct{ ModelPackageArn string }
			NextToken               string
		}
		if err := c.call(ctx, "ListModelPackages", in, &out); err != nil {
			return nil, err
		}
		for _, p := range out.ModelPackageSummaryList {
			arns = append(arns, p.ModelPackageArn)
		}
		if token = out.NextToken; token == "" {
			break
		}
	}
	pkgs := make([]mr.Package, 0, len(arns))
	for _, arn := range arns {
		p, err := c.describe(ctx, arn)
		if err != nil {
			return nil, err
		}
		pkgs = append(pkgs, p)
	}
	return pkgs, nil
}

func (c *sageMaker) describe(ctx context.Context, arn string) (mr.Package, error) {
	var out struct {
		ModelPackageArn            string
		ModelApprovalStatus        string
		ApprovalDescription        string
		LastModifiedTime           float64
		CustomerMetadataProperties map[string]string
		InferenceSpecification     struct {
			Containers []struct {
				ModelDataURL string `json:"ModelDataUrl"`
			}
		}
	}
	if err := c.call(ctx, "DescribeModelPackage", map[string]any{"ModelPackageName": arn}, &out); err != nil {
		return mr.Package{}, err
	}
	p := mr.Package{Arn: out.ModelPackageArn, Version: mr.PackageVersion(out.CustomerMetadataProperties), Status: out.ModelApprovalStatus,
		Description: mr.MarkedDescription(out.CustomerMetadataProperties[markProperty])}
	if out.LastModifiedTime > 0 {
		p.ModifiedAt = time.UnixMilli(int64(out.LastModifiedTime * 1000)).UTC()
	}
	if len(out.InferenceSpecification.Containers) > 0 {
		p.ModelDataURL = out.InferenceSpecification.Containers[0].ModelDataURL
	}
	return p, nil
}

func (c *sageMaker) Create(ctx context.Context, p mr.PackageSpec) (string, error) {
	types := []string{"text/csv", "application/json"}
	var out struct{ ModelPackageArn string }
	err := c.call(ctx, "CreateModelPackage", map[string]any{"ModelPackageGroupName": p.Group, "ModelApprovalStatus": p.Status, "ClientToken": packageToken(p),
		"ModelPackageDescription":    fmt.Sprintf("Model version %d of CEAP recipe %s", p.Version, p.RecipeID),
		"CustomerMetadataProperties": mr.PackageMetadata(p.RecipeID, p.Version),
		"InferenceSpecification": map[string]any{"Containers": []map[string]string{{"Image": p.Image, "ModelDataUrl": p.ModelDataURL}},
			"SupportedContentTypes": types, "SupportedResponseMIMETypes": types}}, &out)
	var e *apiError
	if errors.As(err, &e) && e.Type == "ValidationException" && strings.Contains(e.Message, "check if your S3 object exists") {
		return "", fmt.Errorf("%w: %s", mr.ErrArchiveUnreadable, p.ModelDataURL)
	}
	if err != nil {
		return "", err
	}
	return out.ModelPackageArn, c.SetApproval(ctx, out.ModelPackageArn, p.Status, p.Description)
}

// TrainingJob is a finished training job's model archive and the image it trained with.
func (c *sageMaker) TrainingJob(ctx context.Context, arn string) (modelDataURL, image string, err error) {
	var out struct {
		ModelArtifacts struct {
			S3ModelArtifacts string
		}
		AlgorithmSpecification struct {
			TrainingImage string
		}
	}
	name := arn[strings.LastIndex(arn, "/")+1:]
	if err := c.call(ctx, "DescribeTrainingJob", map[string]any{"TrainingJobName": name}, &out); err != nil {
		return "", "", err
	}
	return out.ModelArtifacts.S3ModelArtifacts, out.AlgorithmSpecification.TrainingImage, nil
}

func (c *sageMaker) SetApproval(ctx context.Context, arn, status, description string) error {
	return c.call(ctx, "UpdateModelPackage", map[string]any{"ModelPackageArn": arn, "ModelApprovalStatus": status, "ApprovalDescription": description,
		"CustomerMetadataProperties": map[string]string{markProperty: mr.ApprovalMark(description)}}, nil)
}
