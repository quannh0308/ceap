package api

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"github.com/quannh0308/ceap/services/internal/platform/app/install"
	"github.com/quannh0308/ceap/services/internal/platform/store"
)

type fakeInstaller struct {
	events []install.Event
	err    error
}

func (f *fakeInstaller) StartInstall(_ context.Context, ev install.Event) error {
	f.events = append(f.events, ev)
	return f.err
}

func TestInstallALambdaAppStartsTheSagaAndAnswers202(t *testing.T) {
	deps, reg, dep := buildCodeAppDeps(t)
	starter := &fakeInstaller{}
	deps.Installer = starter
	code, out := callCodeApps(t, deps, http.MethodPost, "/apps/slack-ask/install")
	if code != http.StatusAccepted || out["status"] != "installing" || len(dep.stacks) != 0 || len(reg.installs) != 0 {
		t.Fatalf("code %d out %v stacks %v", code, out, dep.stacks)
	}
	if len(starter.events) != 1 || starter.events[0].AppID != "slack-ask" || starter.events[0].Manifest == "" || starter.events[0].Hash == "" {
		t.Fatalf("events %+v", starter.events)
	}
	starter.err = errors.New("throttled")
	if code, _ := callCodeApps(t, deps, http.MethodPost, "/apps/slack-ask/install"); code != http.StatusInternalServerError {
		t.Fatalf("start failure: %d", code)
	}
}

func TestConvertInstallShowsTheFailedStep(t *testing.T) {
	out := convertInstall(&store.Install{AppID: "a", Status: install.StatusFailed, FailedStep: install.StepCreateStack, Reason: "no role"})
	if out.Status == nil || string(*out.Status) != "failed" || *out.FailedStep != "createStack" || *out.Reason != "no role" {
		t.Fatalf("%+v", out)
	}
	if out := convertInstall(&store.Install{AppID: "a"}); out.Status != nil || out.FailedStep != nil {
		t.Fatalf("%+v", out)
	}
}
