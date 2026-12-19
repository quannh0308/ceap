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
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	v4 "github.com/aws/aws-sdk-go-v2/aws/signer/v4"
)

const (
	ceRegion     = "us-east-1"
	ceService    = "ce"
	ceEndpoint   = "https://ce.us-east-1.amazonaws.com/"
	ceTarget     = "AWSInsightsIndexService."
	ceJSON       = "application/x-amz-json-1.1"
	ceMaxBody    = 1 << 20
	ceDay        = "2006-01-02"
	TagActive    = "Active"
	linkedReason = "Linked account"
)

// Doer sends one HTTP request.
type Doer interface {
	Do(req *http.Request) (*http.Response, error)
}

// CostExplorer calls the two Cost Explorer reads the check needs, signed with the Lambda's own role. It reads only.
type CostExplorer struct {
	HTTP        Doer
	Credentials aws.CredentialsProvider
	Now         func() time.Time
}

// CEError is a refused Cost Explorer call.
type CEError struct {
	Status        int
	Code, Message string
}

func (e *CEError) Error() string {
	return fmt.Sprintf("cost explorer %d %s: %s", e.Status, e.Code, e.Message)
}

// Linked says the account is a linked account, which cannot read or turn on cost allocation tags itself.
func Linked(err error) bool {
	var ce *CEError
	return errors.As(err, &ce) && strings.Contains(ce.Message, linkedReason)
}

func (c CostExplorer) call(ctx context.Context, op string, in, out any) error {
	body, err := json.Marshal(in)
	if err != nil {
		return fmt.Errorf("encode %s: %w", op, err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, ceEndpoint, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("build %s: %w", op, err)
	}
	req.Header.Set("Content-Type", ceJSON)
	req.Header.Set("X-Amz-Target", ceTarget+op)
	creds, err := c.Credentials.Retrieve(ctx)
	if err != nil {
		return fmt.Errorf("read credentials: %w", err)
	}
	sum := sha256.Sum256(body)
	if err := v4.NewSigner().SignHTTP(ctx, creds, req, hex.EncodeToString(sum[:]), ceService, ceRegion, c.Now()); err != nil {
		return fmt.Errorf("sign %s: %w", op, err)
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return fmt.Errorf("call %s: %w", op, err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, ceMaxBody))
	if err != nil {
		return fmt.Errorf("read %s: %w", op, err)
	}
	if resp.StatusCode >= http.StatusMultipleChoices {
		return readCEError(resp.StatusCode, raw)
	}
	return json.Unmarshal(raw, out)
}

func readCEError(status int, raw []byte) error {
	var e struct {
		Type    string `json:"__type"`
		Message string `json:"message"`
		Upper   string `json:"Message"`
	}
	_ = json.Unmarshal(raw, &e)
	if e.Message == "" {
		e.Message = e.Upper
	}
	code := e.Type[strings.LastIndex(e.Type, "#")+1:]
	return &CEError{Status: status, Code: code, Message: e.Message}
}

// TagState is the cost allocation tag's status, Active or Inactive, or "" when Billing does not know the tag.
func (c CostExplorer) TagState(ctx context.Context, key string) (string, error) {
	var out struct {
		Tags []struct {
			TagKey, Status string
		} `json:"CostAllocationTags"`
	}
	if err := c.call(ctx, "ListCostAllocationTags", map[string]any{"TagKeys": []string{key}}, &out); err != nil {
		return "", err
	}
	for _, t := range out.Tags {
		if t.TagKey == key {
			return t.Status, nil
		}
	}
	return "", nil
}

// StageCost is the unblended cost of the resources that carry the tag value, from start to end (end excluded).
func (c CostExplorer) StageCost(ctx context.Context, key, value string, start, end time.Time) (float64, error) {
	in := map[string]any{
		"TimePeriod":  map[string]string{"Start": start.Format(ceDay), "End": end.Format(ceDay)},
		"Granularity": "MONTHLY", "Metrics": []string{"UnblendedCost"},
		"Filter": map[string]any{"Tags": map[string]any{"Key": key, "Values": []string{value}}},
	}
	var out struct {
		Results []struct {
			Total map[string]struct{ Amount string } `json:"Total"`
		} `json:"ResultsByTime"`
	}
	if err := c.call(ctx, "GetCostAndUsage", in, &out); err != nil {
		return 0, err
	}
	usd := 0.0
	for _, r := range out.Results {
		n, err := strconv.ParseFloat(r.Total["UnblendedCost"].Amount, 64)
		if err != nil {
			return 0, fmt.Errorf("read the cost of %s=%s: %w", key, value, err)
		}
		usd += n
	}
	return usd, nil
}
