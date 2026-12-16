package install

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/quannh0308/ceap/services/internal/platform/app"
	"github.com/quannh0308/ceap/services/internal/platform/store"
)

var errBoom = errors.New("boom")

type world struct {
	installs map[string]store.Install
	stacks   map[string]string
	secrets  map[string]string
	failOn   string
}

func newWorld(failOn string) *world {
	return &world{installs: map[string]store.Install{}, stacks: map[string]string{}, secrets: map[string]string{}, failOn: failOn}
}

func (w *world) fail(step string) error {
	if w.failOn == step {
		return errBoom
	}
	return nil
}

func (w *world) RecordAppVersion(context.Context, store.AppVersion) (int, error) { return 3, nil }

func (w *world) PutInstall(_ context.Context, in store.Install) error {
	w.installs[in.AppID] = in
	return w.fail(StepRecord)
}

func (w *world) ForgetInstall(_ context.Context, appID string) error {
	delete(w.installs, appID)
	return w.fail(UndoRecord)
}

func (w *world) MarkInstall(_ context.Context, appID, status, failedStep, reason string) error {
	if err := w.fail("mark:" + status); err != nil {
		return err
	}
	in := w.installs[appID]
	in.AppID, in.Status, in.FailedStep, in.Reason = appID, status, failedStep, reason
	w.installs[appID] = in
	return nil
}

func (w *world) MarkInstalled(_ context.Context, appID, stackStatus string) error {
	if err := w.fail("mark:" + StatusInstalled); err != nil {
		return err
	}
	in := w.installs[appID]
	in.AppID, in.Status, in.StackStatus, in.FailedStep, in.Reason = appID, StatusInstalled, stackStatus, "", ""
	w.installs[appID] = in
	return nil
}

func (w *world) CreateAppStack(_ context.Context, req app.StackRequest) error {
	w.stacks[req.Name] = "CREATE_COMPLETE"
	return w.fail(StepCreateStack)
}

func (w *world) DeleteAppStack(_ context.Context, name string) error {
	delete(w.stacks, name)
	return w.fail(UndoStack)
}

func (w *world) ReadStackStatus(_ context.Context, name string) (status, reason string, err error) {
	s, ok := w.stacks[name]
	if !ok {
		return app.StackGone, "", nil
	}
	return s, "", nil
}

func (w *world) WriteAppSecret(_ context.Context, name string, value []byte) error {
	w.secrets[name] = string(value)
	return w.fail(StepPutSecrets)
}

func (w *world) PurgeAppSecret(_ context.Context, name string) error {
	delete(w.secrets, name)
	return w.fail(UndoSecrets)
}

func newSaga(w *world) Saga {
	return Saga{
		Records: w, Deployer: w, NewKey: func() string { return "key" }, Now: func() time.Time { return time.Unix(0, 0) },
		Settings: Settings{Stage: "dev", ArtifactsBucket: "b", Region: "us-east-1", CodePrefix: "apps/", DeployerRole: "arn:role"},
	}
}

func runSaga(ctx context.Context, s Saga, ev Event) error {
	for i, f := range Forward {
		ev.Step = f.Step
		if _, err := s.RunStep(ctx, ev); err != nil {
			return undoFrom(ctx, s, ev, i, err)
		}
	}
	return nil
}

func undoFrom(ctx context.Context, s Saga, ev Event, failed int, cause error) error {
	ev.FailedStep, ev.Reason = Forward[failed].Step, cause.Error()
	for i := failed; i >= 0; i-- {
		if Forward[i].Undo == "" {
			continue
		}
		ev.Step = Forward[i].Undo
		if _, err := s.RunStep(ctx, ev); err != nil {
			ev.Cleanup = true
		}
	}
	ev.Step = StepMarkFailed
	_, err := s.RunStep(ctx, ev)
	return errors.Join(cause, err)
}

func TestAFullInstallLeavesAnInstalledApp(t *testing.T) {
	w := newWorld("")
	if err := runSaga(context.Background(), newSaga(w), Event{AppID: "slack-ask", Version: "1.0.0", InstalledBy: "ann"}); err != nil {
		t.Fatal(err)
	}
	in := w.installs["slack-ask"]
	if in.Status != StatusInstalled || in.Registry != 3 || in.StackName != "ceap-dev-app-slack-ask" || w.secrets["ceap/dev/app/slack-ask/signing-key"] != "key" {
		t.Fatalf("install %+v secrets %v", in, w.secrets)
	}
	if w.stacks["ceap-dev-app-slack-ask"] == "" || in.StackStatus != "CREATE_COMPLETE" {
		t.Fatalf("stacks %v install stack status %q", w.stacks, in.StackStatus)
	}
}

func TestEachFailingStepLeavesNothingBehind(t *testing.T) {
	for _, f := range Forward {
		if f.Step == StepMark {
			continue
		}
		t.Run(f.Step, func(t *testing.T) {
			w := newWorld(f.Step)
			err := runSaga(context.Background(), newSaga(w), Event{AppID: "a", Version: "1"})
			if !errors.Is(err, errBoom) {
				t.Fatalf("err %v", err)
			}
			if len(w.stacks) != 0 || len(w.secrets) != 0 {
				t.Fatalf("left stacks %v secrets %v", w.stacks, w.secrets)
			}
			in := w.installs["a"]
			if in.Status != StatusFailed || in.FailedStep != f.Step || in.Reason != errBoom.Error() || in.StackName != "" {
				t.Fatalf("install %+v", in)
			}
		})
	}
}

func TestAFailedUndoIsMarkedFailedCleanup(t *testing.T) {
	w := newWorld(UndoSecrets)
	w.failOn = StepPutSecrets
	s := newSaga(w)
	w2 := &undoFails{world: w}
	s.Deployer = w2
	err := runSaga(context.Background(), s, Event{AppID: "a"})
	if !errors.Is(err, errBoom) || w.installs["a"].Status != StatusFailedCleanup {
		t.Fatalf("err %v install %+v", err, w.installs["a"])
	}
}

type undoFails struct{ *world }

func (u *undoFails) PurgeAppSecret(context.Context, string) error { return errBoom }

func TestStepsAndStackStatus(t *testing.T) {
	w := newWorld("")
	s := newSaga(w)
	ctx := context.Background()
	if r, err := s.RunStep(ctx, Event{Step: StepCheckStack, AppID: "a"}); err != nil || r.StackStatus != app.StackGone {
		t.Fatalf("%+v %v", r, err)
	}
	w.stacks["ceap-dev-app-a"] = "CREATE_IN_PROGRESS"
	if r, _ := s.RunStep(ctx, Event{Step: UndoCheckStack, AppID: "a"}); r.StackStatus != "CREATE_IN_PROGRESS" {
		t.Fatalf("%+v", r)
	}
	if _, err := s.RunStep(ctx, Event{Step: "nope"}); !errors.Is(err, ErrUnknownStep) {
		t.Fatalf("%v", err)
	}
	req := s.buildStackRequest("a")
	if req.TemplateURL != "https://b.s3.us-east-1.amazonaws.com/apps/a/template.json" || req.Parameters["CodeKey"] != "apps/a/handler.zip" {
		t.Fatalf("%+v", req)
	}
}

func TestRecordStopsWhenTheRegistryFails(t *testing.T) {
	s := newSaga(newWorld(""))
	s.Records = badRegistry{world: newWorld("")}
	if _, err := s.RunStep(context.Background(), Event{Step: StepRecord, AppID: "a"}); !errors.Is(err, errBoom) {
		t.Fatalf("%v", err)
	}
}

type badRegistry struct{ *world }

func (badRegistry) RecordAppVersion(context.Context, store.AppVersion) (int, error) {
	return 0, errBoom
}
