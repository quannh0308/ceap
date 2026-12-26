// Package endpointcall is CEAP's one way to call an app's own SageMaker endpoint: the contract a reply must meet, the
// probe that every path installing or attaching an endpoint app runs first, and the refusal of CEAP's own endpoints.
// It only invokes an endpoint; it never creates, updates or deletes one.
package endpointcall

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"slices"
	"strings"
	"sync"

	"github.com/aws/aws-sdk-go-v2/aws"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/sagemakerruntime"

	"github.com/quannh0308/ceap/services/internal/platform/app"
)

const (
	// HashedKey is the only key an endpoint sees: a salted hash of the unit key, fresh for each run.
	HashedKey   = "__h"
	ProbeRows   = 5
	maxBytes    = 5 << 20
	jsonType    = "application/json"
	ceapPrefix  = "ceap-"
	arnEndpoint = ":endpoint/"
	classify    = "classify"
)

// API is the one SageMaker call CEAP makes on an app's endpoint.
type API interface {
	InvokeEndpoint(ctx context.Context, in *sagemakerruntime.InvokeEndpointInput, opts ...func(*sagemakerruntime.Options)) (*sagemakerruntime.InvokeEndpointOutput, error)
}

// Refusal is a contract failure in words a person can act on: the app is not installed or attached.
type Refusal struct{ Words string }

func (r *Refusal) Error() string { return r.Words }

// callWords is why an endpoint call failed, in words: CEAP may not call it, it does not exist, or the call failed. The
// AWS text, with its role, account and request id, goes to the log only.
func callWords(err error) string {
	text := strings.ToLower(err.Error())
	switch {
	case strings.Contains(text, "not authorized") || strings.Contains(text, "accessdenied") || strings.Contains(text, "access denied"):
		return "this stage is not allowed to call it, so the app's endpoint needs to grant CEAP access"
	case strings.Contains(text, "not found") || strings.Contains(text, "could not find"):
		return "no endpoint of that name runs on this stage"
	case strings.Contains(text, "throttl") || strings.Contains(text, "timeout") || strings.Contains(text, "deadline"):
		return "it did not answer in time"
	}
	return "the call failed; the reason is in the stage's logs"
}

func refuse(format string, a ...any) error { return &Refusal{Words: fmt.Sprintf(format, a...)} }

// Words is a refusal's own words, CEAP's sentence, or "" for any other error.
func Words(err error) string {
	var r *Refusal
	if errors.As(err, &r) {
		return r.Words
	}
	return ""
}

// IsRefusal says whether err is a contract failure rather than a failure to reach AWS at all.
func IsRefusal(err error) bool {
	var r *Refusal
	return errors.As(err, &r)
}

// Row is what an endpoint gets for one unit: the hashed key and declared feature columns, nothing else.
type Row map[string]any

type request struct {
	Rows []Row `json:"rows"`
}

type reply struct {
	Scores []map[string]any `json:"scores"`
}

// IsCEAPEndpoint compares a name the way SageMaker does, without case, after spaces and any ARN part are taken off.
func IsCEAPEndpoint(name string) bool {
	n := strings.TrimSpace(name)
	if i := strings.LastIndex(n, arnEndpoint); i >= 0 {
		n = n[i+len(arnEndpoint):]
	}
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(n)), ceapPrefix)
}

// CheckReply is the reply contract: JSON with a scores list holding exactly one finite number per sent key, each
// under the same hashed key. It returns the rows as unitKey and score.
func CheckReply(raw []byte, sent []string) ([]map[string]any, error) {
	var r reply
	if err := json.Unmarshal(raw, &r); err != nil {
		return nil, refuse("the reply is not JSON with a scores list")
	}
	if r.Scores == nil {
		return nil, refuse("the reply has no scores list; it must be a JSON object whose scores list gives each row's %s key and its score", HashedKey)
	}
	if len(r.Scores) != len(sent) {
		return nil, refuse("the reply scored %d of %d rows sent", len(r.Scores), len(sent))
	}
	out := make([]map[string]any, 0, len(r.Scores))
	seen := map[string]bool{}
	for i, s := range r.Scores {
		key, _ := s[HashedKey].(string)
		if !slices.Contains(sent, key) || seen[key] {
			return nil, refuse("reply row %d names a %s that was not sent once", i+1, HashedKey)
		}
		seen[key] = true
		v, ok := s["score"].(float64)
		if !ok || math.IsNaN(v) || math.IsInf(v, 0) {
			return nil, refuse("reply row %d has no score that is a number", i+1)
		}
		out = append(out, map[string]any{"unitKey": key, "score": v})
	}
	return out, nil
}

// Call sends one batch to an owner's endpoint and checks the reply; a CEAP endpoint is never called.
func Call(ctx context.Context, api API, endpoint string, rows []Row) ([]map[string]any, error) {
	if IsCEAPEndpoint(endpoint) {
		return nil, refuse("the endpoint %s is one of CEAP's own; an app names an endpoint you run", endpoint)
	}
	body, err := json.Marshal(request{Rows: rows})
	if err != nil {
		return nil, err
	}
	if len(body) > maxBytes {
		return nil, refuse("a batch of %d rows is over 5 MB; the endpoint gets fewer columns or smaller values", len(rows))
	}
	resp, err := api.InvokeEndpoint(ctx, &sagemakerruntime.InvokeEndpointInput{EndpointName: aws.String(endpoint), Body: body,
		ContentType: aws.String(jsonType), Accept: aws.String(jsonType)})
	if err != nil {
		slog.ErrorContext(ctx, "an endpoint call failed", "endpoint", endpoint, "error", err.Error())
		return nil, refuse("the endpoint %s did not answer: %s", endpoint, callWords(err))
	}
	sent := make([]string, 0, len(rows))
	for _, r := range rows {
		k, _ := r[HashedKey].(string)
		sent = append(sent, k)
	}
	got, err := CheckReply(resp.Body, sent)
	if err != nil {
		return nil, refuse("the endpoint %s replied in the wrong shape: %s", endpoint, Words(err))
	}
	return got, nil
}

// Probe is the install-time contract call: rows of the declared columns at 0 under fresh hashed keys, refused on no
// reply, a wrong shape, or a score that is not a chance between 0 and 1 for a classify app.
func Probe(ctx context.Context, api API, endpoint string, purposes, columns []string) error {
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return err
	}
	rows := make([]Row, 0, ProbeRows)
	for i := range ProbeRows {
		sum := sha256.Sum256(fmt.Appendf(salt, "probe-%d", i))
		row := Row{HashedKey: hex.EncodeToString(sum[:12])}
		for _, c := range columns {
			row[c] = 0.0
		}
		rows = append(rows, row)
	}
	got, err := Call(ctx, api, endpoint, rows)
	if err != nil {
		return err
	}
	if !slices.Contains(purposes, classify) {
		return nil
	}
	for i, g := range got {
		if v := g["score"].(float64); v < 0 || v > 1 {
			return refuse("the endpoint %s replied %v on probe row %d; a classify score is a chance between 0 and 1", endpoint, v, i+1)
		}
	}
	return nil
}

// ProbeBlocks runs the contract call of every endpoint block an app provides; other runtimes pass untouched.
func ProbeBlocks(ctx context.Context, api API, blocks []app.BlockApp, columns []string) error {
	for _, b := range blocks {
		if b.Runtime != app.RuntimeSageMakerEndpoint || b.SageMaker == nil {
			continue
		}
		if err := Probe(ctx, api, b.SageMaker.Endpoint, b.Purposes, columns); err != nil {
			return err
		}
	}
	return nil
}

var (
	defaultOnce sync.Once
	defaultAPI  API
	defaultErr  error
)

// Default is the SageMaker runtime client of this process, made once from its own AWS settings.
func Default(ctx context.Context) (API, error) {
	defaultOnce.Do(func() {
		if defaultAPI != nil {
			return
		}
		cfg, err := awsconfig.LoadDefaultConfig(ctx)
		if err != nil {
			defaultErr = err
			return
		}
		defaultAPI = sagemakerruntime.NewFromConfig(cfg)
	})
	return defaultAPI, defaultErr
}

// SetDefault replaces the client Default returns; tests use it, and it returns the step that puts the old one back.
func SetDefault(api API) (restore func()) {
	defaultOnce.Do(func() {})
	old := defaultAPI
	defaultAPI = api
	return func() { defaultAPI = old }
}
