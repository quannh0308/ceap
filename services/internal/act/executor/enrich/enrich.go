package enrich

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/quannh0308/ceap/services/internal/act/program"
	"github.com/quannh0308/ceap/services/internal/platform/app"
	"github.com/quannh0308/ceap/services/internal/platform/appkit/ragenrich"
	"github.com/quannh0308/ceap/services/internal/platform/store"
)

const (
	Kind                 = "enrich"
	DefaultMinConfidence = 0.8
	BudgetKey            = "api_spend_usd_per_day"
	NoteNotInstalled     = "app_not_installed"
	NoteAppFailed        = "app_failed"
	NoteOverBudget       = "over_budget"
	NoteOverRunLimit     = "over_run_limit"
	NoteNoRecord         = "no_record"
	NoteNoneCorrect      = "masked_none_correct"
	NoteNoFillPrefix     = "no_fill_"
	PIIMask              = "[personal data]"
	CitationsHeader      = "grounded in"
)

var (
	ErrNotFilled = errors.New("the app did not answer with a fill")
	emailPattern = regexp.MustCompile(`[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}`)
	phonePattern = regexp.MustCompile(`\+?\d[\d ()-]{7,}\d`)
)

func MinConfidenceOf(a program.Action) float64 {
	if a.MinConfidence == nil {
		return DefaultMinConfidence
	}
	return *a.MinConfidence
}

func IndexName(stage, programID string) string { return "ceap-" + stage + "-" + programID }

func ScrubText(v string) string {
	return phonePattern.ReplaceAllString(emailPattern.ReplaceAllString(v, PIIMask), PIIMask)
}

func MaskRecord(row map[string]string, pii []string) map[string]string {
	out := make(map[string]string, len(row))
	for k, v := range row {
		if slices.Contains(pii, k) {
			out[k] = PIIMask
			continue
		}
		out[k] = ScrubText(v)
	}
	return out
}

func FormatCitations(cs []ragenrich.Citation) string {
	lines := []string{fmt.Sprintf("%s %d passages", CitationsHeader, len(cs))}
	for _, c := range cs {
		lines = append(lines, fmt.Sprintf("%s/%s@%d: %s", c.DatasetID, c.SourceID, c.Offset, strings.Join(strings.Fields(c.Text), " ")))
	}
	return strings.Join(lines, "\n")
}

type InstallReader interface {
	ListInstalls(ctx context.Context) ([]store.Install, error)
}

type SecretReader interface {
	GetSecret(ctx context.Context, name string) ([]byte, error)
}

type AppDeps struct {
	Installs InstallReader
	Secrets  SecretReader
	Invoker  app.Invoker
	Stage    string
	Sleep    func(ctx context.Context, d time.Duration) error
}

func FindApp(ctx context.Context, deps AppDeps, appID string) (app.Dispatcher, bool, error) {
	installs, err := deps.Installs.ListInstalls(ctx)
	if err != nil {
		return app.Dispatcher{}, false, fmt.Errorf("read installs: %w", err)
	}
	i := slices.IndexFunc(installs, func(in store.Install) bool { return in.AppID == appID && !in.Disabled && in.StackName != "" })
	if i < 0 {
		return app.Dispatcher{}, false, nil
	}
	key, err := deps.Secrets.GetSecret(ctx, app.SigningKeyName(deps.Stage, appID))
	if err != nil {
		return app.Dispatcher{}, false, fmt.Errorf("read signing key of app %s: %w", appID, err)
	}
	target := app.Target{Runtime: app.TargetLambda, Name: installs[i].StackName}
	return app.Dispatcher{Invoker: deps.Invoker, Target: target, Key: key, Sleep: deps.Sleep}, true, nil
}

func CallApp(ctx context.Context, d app.Dispatcher, actionID, kind string, gap any) (app.ChannelReply, error) {
	raw, err := json.Marshal(gap)
	if err != nil {
		return app.ChannelReply{}, fmt.Errorf("encode %s request %s: %w", kind, actionID, err)
	}
	var fields map[string]any
	if err := json.Unmarshal(raw, &fields); err != nil {
		return app.ChannelReply{}, fmt.Errorf("encode %s request %s: %w", kind, actionID, err)
	}
	req := app.ChannelRequest{ActionID: actionID, IdempotencyKey: app.IdempotencyKey(actionID, 1), Kind: kind, Gap: fields, Config: map[string]string{}}
	return app.DispatchAction(ctx, d, req)
}

func ReadFill(reply app.ChannelReply) (ragenrich.FillResult, error) {
	var res ragenrich.FillResult
	if reply.Status != app.StatusFilled {
		return res, fmt.Errorf("status %s: %w", reply.Status, ErrNotFilled)
	}
	if err := json.Unmarshal(reply.Result, &res); err != nil {
		return res, fmt.Errorf("%w: %w", ErrNotFilled, err)
	}
	return res, nil
}

func NormalizeValue(v string) string {
	return strings.TrimRight(strings.ToLower(strings.Join(strings.Fields(v), " ")), ".,;: ")
}
