package hold

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/quannh0308/ceap/services/internal/act/program"
	"github.com/quannh0308/ceap/services/internal/platform/store"
)

const (
	HeaderSignature = "X-Ceap-Signature"
	HeaderTimestamp = "X-Ceap-Timestamp"
)

type HTTPWebhook struct {
	Client *http.Client
	Now    func() time.Time
}

func (w *HTTPWebhook) PostWebhook(ctx context.Context, url string, secret, body []byte) (int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return 0, fmt.Errorf("build release request: %w", err)
	}
	ts := w.Now().Unix()
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(HeaderTimestamp, strconv.FormatInt(ts, 10))
	req.Header.Set(HeaderSignature, signPayload(secret, ts, body))
	resp, err := w.Client.Do(req)
	if err != nil {
		return 0, fmt.Errorf("post release: %w", err)
	}
	defer resp.Body.Close()
	return resp.StatusCode, nil
}

type Summary struct {
	RunID    string `json:"runId"`
	Kind     string `json:"kind"`
	Executed int    `json:"executed"`
	Failed   int    `json:"failed"`
}

func ExecuteHolds(ctx context.Context, deps Deps, run store.Run) (Summary, error) {
	actions, err := deps.Actions.ListRunActions(ctx, run.RunID)
	if err != nil {
		return Summary{}, fmt.Errorf("list holds of run %s: %w", run.RunID, err)
	}
	sum := Summary{RunID: run.RunID, Kind: Kind}
	for i := range actions {
		a := &actions[i]
		if a.Kind != Kind || a.Status != store.StatusAllowed {
			continue
		}
		if _, err := ExecuteHold(ctx, deps, *a); err != nil {
			sum.Failed++
			continue
		}
		sum.Executed++
	}
	return sum, nil
}

type ConfigReader interface {
	GetExecutorConfig(ctx context.Context, programID, kind string) (store.ExecutorConfig, error)
}

type SecretReader interface {
	GetSecret(ctx context.Context, name string) ([]byte, error)
}

func SecretName(stage, programID string) string {
	return "ceap/" + stage + "/program/" + programID + "/" + Kind
}

func ReadTarget(ctx context.Context, configs ConfigReader, secrets SecretReader, stage, programID string) (Target, error) {
	cfg, err := configs.GetExecutorConfig(ctx, programID, Kind)
	if err != nil {
		return Target{}, fmt.Errorf("read hold executor of %s: %w", programID, err)
	}
	hook, ok := cfg.Channels["webhook"]
	if !ok || !hook.Enabled || hook.URL == "" {
		return Target{}, fmt.Errorf("hold executor of %s: %w", programID, store.ErrExecutorNotConnected)
	}
	secret, err := secrets.GetSecret(ctx, SecretName(stage, programID))
	if err != nil {
		return Target{}, err
	}
	return Target{URL: hook.URL, Secret: secret}, nil
}

type ProgramReader interface {
	GetLatestProgram(ctx context.Context, id string) (program.Version, error)
}

func ReadOnTimeout(ctx context.Context, programs ProgramReader, programID string) (string, error) {
	v, err := programs.GetLatestProgram(ctx, programID)
	if err != nil {
		return "", fmt.Errorf("read on_timeout of %s: %w", programID, err)
	}
	b, problems := program.ParseBundle([]byte(v.SpecYAML), nil)
	if len(problems) > 0 {
		return "", fmt.Errorf("read on_timeout of %s: %w", programID, &program.ProblemsError{Problems: problems})
	}
	for i := range b.Spec.Actions {
		if b.Spec.Actions[i].Kind == Kind {
			return b.Spec.Actions[i].OnTimeout, nil
		}
	}
	return "", nil
}
