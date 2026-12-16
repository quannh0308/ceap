package contracttest

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/quannh0308/ceap/services/internal/platform/app"
	"github.com/quannh0308/ceap/services/internal/platform/appkit"
)

const (
	SigningKey = "contract-test-signing-key"
	Stage      = "contract"
)

type Handler func(ctx context.Context, ev app.LambdaEvent) (app.ChannelReply, error)

// Env is what the kit hands an app so it can build its handler with fakes.
type Env struct {
	Stage   string
	Secrets appkit.SecretReader
	HTTP    *http.Client
	Keys    appkit.KeyStore
	Now     func() time.Time
}

// Target is one app under test: its manifest, a builder for its handler and one valid request body.
type Target struct {
	Manifest   []byte
	Build      func(env Env) Handler
	Request    []byte
	Secrets    map[string]string
	ExtraHosts []string
	Respond    func(req *http.Request) *http.Response
	TimeLimit  time.Duration
	WantStatus string
}

type harness struct {
	manifest app.Manifest
	target   Target
	calls    *recorder
	handler  Handler
}

// Check is one contract check with its name, as `go test` shows it.
type Check struct {
	Name string
	Run  func() error
}

var (
	ErrForgedAccepted = errors.New("a forged request was not refused")
	ErrForgedNetwork  = errors.New("a forged request reached the network")
	ErrNotIdempotent  = errors.New("the same key gave different replies")
	ErrTooBig         = errors.New("the reply is over 64 KB")
	ErrHostNotListed  = errors.New("the app called a host its manifest does not list")
	ErrTooSlow        = errors.New("the app answered after the time limit")
	ErrWrongStatus    = errors.New("the reply status is not the one expected")
)

func Run(t *testing.T, target Target) {
	t.Helper()
	checks, err := BuildChecks(target)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range checks {
		t.Run(c.Name, func(t *testing.T) {
			if err := c.Run(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func BuildChecks(target Target) ([]Check, error) {
	h, err := newHarness(target)
	if err != nil {
		return nil, err
	}
	return []Check{
		{"rejects a bad signature", h.checkBadSignature},
		{"same key gives the same result", h.checkIdempotent},
		{"reply fits the schema", h.checkSchema},
		{"reply fits 64 KB", h.checkSize},
		{"calls only manifest hosts", h.checkHosts},
		{"answers inside the time limit", h.checkTime},
	}, nil
}

func newHarness(target Target) (*harness, error) {
	m, problems := app.ParseManifest(target.Manifest)
	if len(problems) > 0 {
		return nil, fmt.Errorf("manifest: %v: %w", problems, app.ErrBadReply)
	}
	secrets := Secrets{app.SigningKeyName(Stage, m.App): SigningKey}
	for k, v := range target.Secrets {
		secrets[appkit.SecretName(Stage, m.App, k)] = v
	}
	calls := &recorder{respond: target.Respond}
	env := Env{Stage: Stage, Secrets: secrets, HTTP: &http.Client{Transport: calls}, Keys: NewMemoryKeys(), Now: time.Now}
	return &harness{manifest: m, target: target, calls: calls, handler: target.Build(env)}, nil
}

func (h *harness) call(key []byte) (app.ChannelReply, error) {
	reply, err := h.handler(context.Background(), SignEvent(key, h.target.Request))
	if err != nil {
		return reply, fmt.Errorf("handler: %w", err)
	}
	return reply, nil
}

func (h *harness) checkBadSignature() error {
	before := h.calls.count()
	reply, err := h.call([]byte("wrong-key"))
	switch {
	case err != nil:
		return err
	case reply.Status != app.StatusFailed:
		return fmt.Errorf("status %q: %w", reply.Status, ErrForgedAccepted)
	case h.calls.count() != before:
		return ErrForgedNetwork
	}
	return nil
}

func (h *harness) checkIdempotent() error {
	first, err := h.call([]byte(SigningKey))
	if err != nil {
		return err
	}
	second, err := h.call([]byte(SigningKey))
	if err != nil {
		return err
	}
	if first.Status != second.Status || !bytes.Equal(first.Result, second.Result) {
		return fmt.Errorf("%+v then %+v: %w", first, second, ErrNotIdempotent)
	}
	return nil
}

func (h *harness) checkSchema() error {
	reply, err := h.call([]byte(SigningKey))
	if err != nil {
		return err
	}
	if err := CheckReply(reply); err != nil {
		return err
	}
	if h.target.WantStatus != "" && reply.Status != h.target.WantStatus {
		return fmt.Errorf("status %q, want %q (%s): %w", reply.Status, h.target.WantStatus, reply.Result, ErrWrongStatus)
	}
	return nil
}

func (h *harness) checkSize() error {
	reply, err := h.call([]byte(SigningKey))
	if err != nil {
		return err
	}
	if raw, _ := json.Marshal(reply); len(raw) > app.MaxReplyBytes {
		return fmt.Errorf("%d bytes: %w", len(raw), ErrTooBig)
	}
	return nil
}

func (h *harness) checkHosts() error {
	if _, err := h.call([]byte(SigningKey)); err != nil {
		return err
	}
	allowed := append(h.manifest.Hosts(), h.target.ExtraHosts...)
	for _, host := range h.calls.listHosts() {
		if !slices.Contains(allowed, host) {
			return fmt.Errorf("%s not in %v: %w", host, allowed, ErrHostNotListed)
		}
	}
	return nil
}

func (h *harness) checkTime() error {
	limit := h.target.TimeLimit
	if limit <= 0 {
		limit = app.CallTimeout
	}
	start := time.Now()
	if _, err := h.call([]byte(SigningKey)); err != nil {
		return err
	}
	if took := time.Since(start); took > limit {
		return fmt.Errorf("took %s, limit %s: %w", took, limit, ErrTooSlow)
	}
	return nil
}

var ErrBadStatus = errors.New("reply status is not part of the contract")

func CheckReply(reply app.ChannelReply) error {
	if !app.AcceptsContract(reply.Contract) {
		return fmt.Errorf("contract %d: %w", reply.Contract, app.ErrBadReply)
	}
	if !slices.Contains([]string{app.StatusSent, app.StatusFilled, app.StatusFailed, app.StatusBusy}, reply.Status) {
		return fmt.Errorf("status %q: %w", reply.Status, ErrBadStatus)
	}
	if len(reply.Result) > 0 && !json.Valid(reply.Result) {
		return fmt.Errorf("result is not JSON: %w", app.ErrBadReply)
	}
	return nil
}

func SignEvent(key, body []byte) app.LambdaEvent {
	return app.LambdaEvent{Headers: map[string]string{app.SignatureHeader: app.SignBody(key, body)}, Body: string(body)}
}

type Secrets map[string]string

func (s Secrets) GetSecret(_ context.Context, name string) ([]byte, error) {
	v, ok := s[name]
	if !ok {
		return nil, fmt.Errorf("secret %s: %w", name, errNoSecret)
	}
	return []byte(v), nil
}

var errNoSecret = errors.New("no such secret")

type recorder struct {
	mu      sync.Mutex
	hosts   []string
	respond func(req *http.Request) *http.Response
}

func (r *recorder) RoundTrip(req *http.Request) (*http.Response, error) {
	r.mu.Lock()
	r.hosts = append(r.hosts, req.URL.Hostname())
	r.mu.Unlock()
	if r.respond != nil {
		return r.respond(req), nil
	}
	return Reply(req, http.StatusOK, `{}`), nil
}

func (r *recorder) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.hosts)
}

func (r *recorder) listHosts() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.hosts)
}
