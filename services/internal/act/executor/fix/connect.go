package fix

import (
	"context"
	"time"

	"github.com/quannh0308/ceap/services/internal/act/program"
	"github.com/quannh0308/ceap/services/internal/platform/store"
)

type JobChecker interface {
	CheckJob(ctx context.Context, job string) error
}

type ConfigWriter interface {
	PutExecutorConfig(ctx context.Context, c store.ExecutorConfig) error
}

type ConnectDeps struct {
	Programs program.Store
	Configs  ConfigWriter
	Jobs     JobChecker
	Stage    string
	Now      func() time.Time
}

func ConnectFix(ctx context.Context, deps ConnectDeps, programID, job string) (store.ExecutorConfig, error) {
	if _, err := deps.Programs.GetLatestProgram(ctx, programID); err != nil {
		return store.ExecutorConfig{}, err
	}
	spec := program.Spec{Actions: []program.Action{{Kind: Kind, Job: job}}}
	if err := program.CheckJobs(spec, deps.Stage); err != nil {
		return store.ExecutorConfig{}, err
	}
	fix := &store.FixConfig{Job: program.ResolveJob(job, deps.Stage), Enabled: true}
	if err := deps.Jobs.CheckJob(ctx, fix.Job); err != nil {
		fix.Enabled, fix.Reason = false, err.Error()
	}
	cfg := store.ExecutorConfig{ProgramID: programID, Kind: Kind, Fix: fix, UpdatedAt: deps.Now().UTC().Truncate(time.Second)}
	return cfg, deps.Configs.PutExecutorConfig(ctx, cfg)
}
