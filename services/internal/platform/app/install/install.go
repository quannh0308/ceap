package install

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/quannh0308/ceap/services/internal/platform/app"
	"github.com/quannh0308/ceap/services/internal/platform/store"
)

const (
	StatusInstalling    = "installing"
	StatusInstalled     = "installed"
	StatusFailed        = "failed"
	StatusFailedCleanup = "failed_cleanup"

	StepRecord      = "record"
	StepCreateStack = "createStack"
	StepCheckStack  = "checkStack"
	StepPutSecrets  = "putSecrets"
	StepMark        = "markInstalled"
	UndoSecrets     = "deleteSecrets"
	UndoStack       = "deleteStack"
	UndoCheckStack  = "checkStackGone"
	UndoRecord      = "deleteRecord"
	StepMarkFailed  = "markFailed"
)

var (
	ErrUnknownStep = errors.New("unknown install step")
	ErrStackFailed = errors.New("the app stack failed")
)

// Forward lists the install steps in order; each has the undo step that reverses it.
var Forward = []struct{ Step, Undo string }{
	{StepRecord, UndoRecord},
	{StepCreateStack, UndoStack},
	{StepPutSecrets, UndoSecrets},
	{StepMark, ""},
}

type Records interface {
	RecordAppVersion(ctx context.Context, v store.AppVersion) (int, error)
	PutInstall(ctx context.Context, in store.Install) error
	ForgetInstall(ctx context.Context, appID string) error
	MarkInstall(ctx context.Context, appID, status, failedStep, reason string) error
	MarkInstalled(ctx context.Context, appID, stackStatus string) error
}

type Deployer interface {
	CreateAppStack(ctx context.Context, req app.StackRequest) error
	DeleteAppStack(ctx context.Context, name string) error
	ReadStackStatus(ctx context.Context, name string) (status, reason string, err error)
	WriteAppSecret(ctx context.Context, name string, value []byte) error
	PurgeAppSecret(ctx context.Context, name string) error
}

type Settings struct {
	Stage, ArtifactsBucket, Region, CodePrefix, DeployerRole string
}

type Saga struct {
	Records  Records
	Deployer Deployer
	Settings Settings
	NewKey   func() string
	Now      func() time.Time
}

// Event is one step's input, as the state machine passes it.
type Event struct {
	Step        string `json:"step"`
	AppID       string `json:"appId"`
	Version     string `json:"version"`
	Manifest    string `json:"manifestYaml"`
	Hash        string `json:"hash"`
	InstalledBy string `json:"installedBy"`
	FailedStep  string `json:"failedStep,omitempty"`
	Reason      string `json:"reason,omitempty"`
	Cleanup     bool   `json:"cleanupFailed,omitempty"`
}

type Result struct {
	StackStatus string `json:"stackStatus,omitempty"`
	Reason      string `json:"reason,omitempty"`
}

func (s Saga) RunStep(ctx context.Context, ev Event) (Result, error) {
	switch ev.Step {
	case StepRecord:
		return Result{}, s.record(ctx, ev)
	case StepCreateStack:
		return Result{}, s.Deployer.CreateAppStack(ctx, s.buildStackRequest(ev.AppID))
	case StepCheckStack, UndoCheckStack:
		status, reason, err := s.Deployer.ReadStackStatus(ctx, app.StackName(s.Settings.Stage, ev.AppID))
		return Result{StackStatus: status, Reason: reason}, err
	case StepPutSecrets:
		return Result{}, s.Deployer.WriteAppSecret(ctx, app.SigningKeyName(s.Settings.Stage, ev.AppID), []byte(s.NewKey()))
	case StepMark:
		return s.markInstalled(ctx, ev)
	}
	return s.runUndo(ctx, ev)
}

func (s Saga) runUndo(ctx context.Context, ev Event) (Result, error) {
	switch ev.Step {
	case UndoSecrets:
		return Result{}, s.Deployer.PurgeAppSecret(ctx, app.SigningKeyName(s.Settings.Stage, ev.AppID))
	case UndoStack:
		return Result{}, s.Deployer.DeleteAppStack(ctx, app.StackName(s.Settings.Stage, ev.AppID))
	case UndoRecord:
		return Result{}, s.Records.ForgetInstall(ctx, ev.AppID)
	case StepMarkFailed:
		return Result{}, s.markFailed(ctx, ev)
	}
	return Result{}, fmt.Errorf("step %q: %w", ev.Step, ErrUnknownStep)
}

func (s Saga) record(ctx context.Context, ev Event) error {
	now := s.Now().UTC()
	registry, err := s.Records.RecordAppVersion(ctx, store.AppVersion{AppID: ev.AppID, Version: ev.Version, Hash: ev.Hash, ManifestYAML: ev.Manifest, RecordedAt: now})
	if err != nil {
		return err
	}
	return s.Records.PutInstall(ctx, store.Install{
		AppID: ev.AppID, Registry: registry, Version: ev.Version, InstalledBy: ev.InstalledBy, InstalledAt: now, Runtime: app.RuntimeLambda,
		StackName: app.StackName(s.Settings.Stage, ev.AppID), StackStatus: app.StackCreating, Status: StatusInstalling,
	})
}

func (s Saga) markInstalled(ctx context.Context, ev Event) (Result, error) {
	status, reason, err := s.Deployer.ReadStackStatus(ctx, app.StackName(s.Settings.Stage, ev.AppID))
	if err != nil {
		return Result{}, err
	}
	return Result{StackStatus: status, Reason: reason}, s.Records.MarkInstalled(ctx, ev.AppID, status)
}

func (s Saga) markFailed(ctx context.Context, ev Event) error {
	status := StatusFailed
	if ev.Cleanup {
		status = StatusFailedCleanup
	}
	return s.Records.MarkInstall(ctx, ev.AppID, status, ev.FailedStep, ev.Reason)
}

func (s Saga) buildStackRequest(appID string) app.StackRequest {
	base := s.Settings.CodePrefix + appID + "/"
	return app.StackRequest{
		Name:        app.StackName(s.Settings.Stage, appID),
		TemplateURL: fmt.Sprintf("https://%s.s3.%s.amazonaws.com/%s%s", s.Settings.ArtifactsBucket, s.Settings.Region, base, app.TemplateFile),
		RoleARN:     s.Settings.DeployerRole,
		Parameters:  map[string]string{"CodeBucket": s.Settings.ArtifactsBucket, "CodeKey": base + app.HandlerFile},
	}
}
