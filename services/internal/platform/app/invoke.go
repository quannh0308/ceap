package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/lambda"

	"github.com/quannh0308/ceap/services/internal/platform/obs"
)

var ErrNotHTTPS = errors.New("an external app endpoint must use https")

type LambdaAPI interface {
	Invoke(ctx context.Context, in *lambda.InvokeInput, opts ...func(*lambda.Options)) (*lambda.InvokeOutput, error)
}

type LambdaEvent struct {
	Headers map[string]string `json:"headers"`
	Body    string            `json:"body"`
}

type HTTPDoer interface {
	Do(req *http.Request) (*http.Response, error)
}

type Caller struct {
	Lambda LambdaAPI
	HTTP   HTTPDoer
}

func (a Caller) InvokeApp(ctx context.Context, target Target, call SignedCall) ([]byte, error) {
	switch target.Runtime {
	case TargetLambda:
		return a.invokeLambda(ctx, target.Name, call)
	case TargetHTTPS:
		return a.postHTTPS(ctx, target.Name, call)
	}
	return nil, fmt.Errorf("app target runtime %q: %w", target.Runtime, ErrBadReply)
}

func (a Caller) invokeLambda(ctx context.Context, name string, call SignedCall) ([]byte, error) {
	payload, err := json.Marshal(LambdaEvent{Headers: buildHeaders(ctx, call), Body: string(call.Body)})
	if err != nil {
		return nil, fmt.Errorf("encode lambda event: %w", err)
	}
	out, err := a.Lambda.Invoke(ctx, &lambda.InvokeInput{FunctionName: aws.String(name), Payload: payload})
	if err != nil {
		return nil, fmt.Errorf("invoke %s: %w: %w", name, ErrTransient, err)
	}
	if out.FunctionError != nil {
		return nil, fmt.Errorf("invoke %s: %w: %s", name, ErrTransient, aws.ToString(out.FunctionError))
	}
	return out.Payload, nil
}

func (a Caller) postHTTPS(ctx context.Context, endpoint string, call SignedCall) ([]byte, error) {
	if err := CheckEndpoint(endpoint); err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(call.Body))
	if err != nil {
		return nil, fmt.Errorf("build request to %s: %w", endpoint, err)
	}
	req.Header.Set("Content-Type", "application/json")
	for k, v := range buildHeaders(ctx, call) {
		req.Header.Set(k, v)
	}
	resp, err := a.HTTP.Do(req)
	if err != nil {
		return nil, fmt.Errorf("post %s: %w: %w", endpoint, ErrTransient, err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, MaxReplyBytes+1))
	switch {
	case err != nil:
		return nil, fmt.Errorf("read reply from %s: %w: %w", endpoint, ErrTransient, err)
	case resp.StatusCode >= http.StatusInternalServerError || resp.StatusCode == http.StatusConflict:
		return nil, fmt.Errorf("post %s: status %d: %w", endpoint, resp.StatusCode, ErrTransient)
	case resp.StatusCode != http.StatusOK:
		return nil, fmt.Errorf("post %s: status %d: %w", endpoint, resp.StatusCode, ErrBadReply)
	}
	return body, nil
}

func buildHeaders(ctx context.Context, call SignedCall) map[string]string {
	h := map[string]string{SignatureHeader: call.Signature}
	if trace := obs.TraceID(ctx); trace != "" {
		h[obs.TraceHeader] = trace
	}
	if call.Key != "" {
		h[KeyHeader] = call.Key
	}
	return h
}

func CheckEndpoint(endpoint string) error {
	u, err := url.Parse(endpoint)
	if err != nil || u.Scheme != "https" || u.Host == "" {
		return fmt.Errorf("endpoint %q: %w", endpoint, ErrNotHTTPS)
	}
	return nil
}
