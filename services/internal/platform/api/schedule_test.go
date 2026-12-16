package api

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/quannh0308/ceap/services/internal/act/program"
	"github.com/quannh0308/ceap/services/internal/platform/config"
)

type fakeProgramSchedules struct {
	synced []program.Spec
	err    error
}

func (f *fakeProgramSchedules) SyncSchedule(_ context.Context, spec program.Spec) error {
	f.synced = append(f.synced, spec)
	return f.err
}

func TestPostProgramsSyncsTheProgramSchedule(t *testing.T) {
	deps, schedules := programDeps(&memPrograms{}, confirmedDatasets()), &fakeProgramSchedules{}
	deps.Schedules = schedules
	spec := strings.Replace(specYAML, "holdout: 0.1\n", "holdout: 0.1\nschedule: weekly(MON) 06:00\n", 1)
	if code, body := serve(t, deps, http.MethodPost, "/programs", submission(spec, gapsSQL)); code != http.StatusCreated {
		t.Fatalf("status %d body %v", code, body)
	}
	if len(schedules.synced) != 1 || schedules.synced[0].Program != "catalog-fill" || schedules.synced[0].Schedule != "weekly(MON) 06:00" {
		t.Fatalf("synced %+v", schedules.synced)
	}
}

func TestPostProgramsFailsWhenTheScheduleCannotBeSet(t *testing.T) {
	deps := programDeps(&memPrograms{}, confirmedDatasets())
	deps.Schedules = &fakeProgramSchedules{err: errors.New("scheduler down")}
	if code, _ := serve(t, deps, http.MethodPost, "/programs", submission(specYAML, gapsSQL)); code != http.StatusInternalServerError {
		t.Fatalf("status %d", code)
	}
}

func TestStartScheduledRunReportsAMissingProgram(t *testing.T) {
	s := NewServer(config.Config{Stage: "dev"}, programDeps(&memPrograms{}, confirmedDatasets()))
	if err := s.StartScheduledRun(context.Background(), "win-back"); !errors.Is(err, program.ErrProgramNotFound) {
		t.Fatalf("err %v", err)
	}
}
