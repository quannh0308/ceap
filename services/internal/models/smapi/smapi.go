// Package smapi calls the SageMaker, SageMaker runtime and Application Auto Scaling APIs, signed with the caller's
// role. The module has no client for these services, and serving needs only a few calls.
package smapi

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	v4 "github.com/aws/aws-sdk-go-v2/aws/signer/v4"
)

// Attempts is how many times a throttled call or a transport error is tried, waiting 1, 2, 4 and 8 seconds.
const Attempts = 5

// Error is an AWS API error by its type name, such as ValidationException.
type Error struct {
	Type    string `json:"__type"`
	Message string `json:"message"`
	Status  int    `json:"-"`
}

func (e *Error) Error() string { return e.Type + ": " + e.Message }

// IsType says whether err is an API error of one of the given types.
func IsType(err error, types ...string) bool {
	var e *Error
	if !errors.As(err, &e) {
		return false
	}
	for _, t := range types {
		if e.Type == t {
			return true
		}
	}
	return false
}

// NotFound says whether err says the named resource does not exist, as each API words it.
func NotFound(err error) bool {
	var e *Error
	if !errors.As(err, &e) {
		return false
	}
	if e.Type == "ResourceNotFound" || e.Type == "ObjectNotFoundException" {
		return true
	}
	m := strings.ToLower(e.Message)
	return e.Type == "ValidationException" && (strings.Contains(m, "could not find") || strings.Contains(m, "does not exist"))
}

// Client signs and sends requests for one service.
type Client struct {
	cfg     aws.Config
	http    *http.Client
	signer  *v4.Signer
	service string
	host    string
	target  string
	sleep   func(time.Duration)
}

func newClient(cfg aws.Config, service, host, target string) *Client {
	return &Client{cfg: cfg, http: &http.Client{Timeout: 60 * time.Second}, signer: v4.NewSigner(), service: service, host: host, target: target, sleep: time.Sleep}
}

// SageMaker is the control plane: models, endpoint configs, endpoints, transform jobs.
func SageMaker(cfg aws.Config) *Client {
	return newClient(cfg, "sagemaker", fmt.Sprintf("api.sagemaker.%s.amazonaws.com", cfg.Region), "SageMaker.")
}

// Runtime calls endpoints.
func Runtime(cfg aws.Config) *Client {
	return newClient(cfg, "sagemaker", fmt.Sprintf("runtime.sagemaker.%s.amazonaws.com", cfg.Region), "")
}

// Scaling is Application Auto Scaling.
func Scaling(cfg aws.Config) *Client {
	return newClient(cfg, "application-autoscaling", fmt.Sprintf("application-autoscaling.%s.amazonaws.com", cfg.Region), "AnyScaleFrontendService.")
}

// CloudWatch is the CloudWatch JSON protocol, for alarms.
func CloudWatch(cfg aws.Config) *Client {
	return newClient(cfg, "monitoring", fmt.Sprintf("monitoring.%s.amazonaws.com", cfg.Region), "GraniteServiceVersion20100801.")
}

// Call makes one JSON-protocol call, tried again on throttling and transport errors.
func (c *Client) Call(ctx context.Context, op string, in, out any) error {
	body, err := json.Marshal(in)
	if err != nil {
		return err
	}
	header := map[string]string{"Content-Type": "application/x-amz-json-1.1", "X-Amz-Target": c.target + op}
	if c.service == "monitoring" {
		header["Content-Type"] = "application/x-amz-json-1.0"
		header["Content-Encoding"] = "amz-1.0"
	}
	raw, _, err := c.send(ctx, op, "/", header, body)
	if err != nil || out == nil || len(raw) == 0 {
		return err
	}
	return json.Unmarshal(raw, out)
}

// Invoked is an endpoint's reply and the production variant that answered it.
type Invoked struct {
	Body    []byte
	Variant string
}

// Invoke calls one endpoint and returns its reply and the variant that served it.
func (c *Client) Invoke(ctx context.Context, endpoint, contentType, accept string, body []byte) (Invoked, error) {
	header := map[string]string{"Content-Type": contentType, "Accept": accept}
	raw, h, err := c.send(ctx, "InvokeEndpoint", "/endpoints/"+url.PathEscape(endpoint)+"/invocations", header, body)
	if err != nil {
		return Invoked{}, err
	}
	return Invoked{Body: raw, Variant: h.Get("X-Amzn-Invoked-Production-Variant")}, nil
}

func (c *Client) send(ctx context.Context, op, path string, header map[string]string, body []byte) ([]byte, http.Header, error) {
	var err error
	for attempt := range Attempts {
		raw, h, e := c.once(ctx, path, header, body)
		if err = e; err == nil {
			return raw, h, nil
		}
		if !retryable(err) || ctx.Err() != nil {
			break
		}
		if attempt < Attempts-1 {
			c.sleep(time.Duration(1<<attempt) * time.Second)
		}
	}
	return nil, nil, fmt.Errorf("%s: %w", op, err)
}

func retryable(err error) bool {
	var e *Error
	if errors.As(err, &e) {
		return e.Type == "ThrottlingException" || e.Type == "Throttling" || e.Status >= 500
	}
	return true
}

func (c *Client) once(ctx context.Context, path string, header map[string]string, body []byte) ([]byte, http.Header, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://"+c.host+path, bytes.NewReader(body))
	if err != nil {
		return nil, nil, err
	}
	for k, v := range header {
		req.Header.Set(k, v)
	}
	creds, err := c.cfg.Credentials.Retrieve(ctx)
	if err != nil {
		return nil, nil, &Error{Type: "CredentialsError", Message: err.Error()}
	}
	sum := sha256.Sum256(body)
	if err := c.signer.SignHTTP(ctx, creds, req, hex.EncodeToString(sum[:]), c.service, c.cfg.Region, time.Now()); err != nil {
		return nil, nil, &Error{Type: "SigningError", Message: err.Error()}
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, nil, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, nil, err
	}
	if resp.StatusCode/100 == 2 {
		return raw, resp.Header, nil
	}
	return nil, nil, readError(resp, raw)
}

// readError is an API error from a reply that is not a success, in each protocol's spelling.
func readError(resp *http.Response, raw []byte) *Error {
	e := &Error{Status: resp.StatusCode}
	_ = json.Unmarshal(raw, e)
	if e.Type == "" {
		e.Type = resp.Header.Get("X-Amzn-ErrorType")
	}
	if e.Message == "" {
		var alt struct {
			Message string `json:"Message"`
		}
		_ = json.Unmarshal(raw, &alt)
		e.Message = cmp.Or(alt.Message, strings.TrimSpace(string(raw)))
	}
	e.Type = strings.Split(e.Type[strings.LastIndex(e.Type, "#")+1:], ":")[0]
	if e.Type == "" {
		e.Type = http.StatusText(resp.StatusCode)
	}
	return e
}
