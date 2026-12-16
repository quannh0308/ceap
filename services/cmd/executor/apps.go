package main

import (
	"context"
	"errors"

	"github.com/quannh0308/ceap/services/internal/act/executor/appcall"
	"github.com/quannh0308/ceap/services/internal/platform/app"
)

func executeAppKind(ctx context.Context, deps executeDeps, in executeInput) (sum any, handled bool, err error) {
	run, err := readLiveRun(ctx, deps.runs, in.RunID)
	if err != nil {
		return nil, true, err
	}
	spec, err := readProgramAction(ctx, deps.programs, run, in.Kind)
	if errors.Is(err, ErrNoExecutor) {
		return nil, false, nil
	}
	if err != nil {
		return nil, true, err
	}
	ref := spec.AppRef()
	if ref == "" {
		return nil, false, nil
	}
	call := appcall.Call{Kind: in.Kind, Ref: ref, Config: spec.Arguments}
	if appID, name, ok := app.ParseChannelRef(ref); ok && deps.catalog != nil {
		call.Limit = deps.catalog.FindRateLimit(appID, name)
	}
	out, err := appcall.ExecuteAppActions(ctx, deps.apps, run, call)
	return out, true, err
}
