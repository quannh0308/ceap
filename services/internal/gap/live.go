package gap

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/quannh0308/ceap/services/internal/store"
)

var ErrApprovalRequiresPerson = errors.New("approval_requires_person")

func StartLiveRun(ctx context.Context, deps Deps, req PreviewRequest) (store.Run, error) {
	r, err := buildRun(ctx, deps, req, store.ModeLive)
	if err != nil {
		return store.Run{}, err
	}
	approval, approved, err := deps.Runs.FindApproval(ctx, r.ProgramID, r.ProgramVersion)
	if err != nil {
		return store.Run{}, err
	}
	r.ApprovedBy, r.ApprovedAt = approval.ApprovedBy, approval.ApprovedAt
	if !approved {
		r.Status = store.StatusAwaitingApproval
	}
	if err := claimRun(ctx, deps, r); err != nil {
		return store.Run{}, err
	}
	if !approved {
		return r, nil
	}
	if err := startWorkflow(ctx, deps, r); err != nil {
		return store.Run{}, err
	}
	return r, nil
}

func ApproveRun(ctx context.Context, deps Deps, runID, person string) (store.Run, error) {
	if person == "" {
		return store.Run{}, fmt.Errorf("approve run %s: %w", runID, ErrApprovalRequiresPerson)
	}
	r, err := deps.Runs.ApproveRun(ctx, runID, person, deps.Now().UTC().Truncate(time.Second))
	if err != nil {
		return store.Run{}, err
	}
	if err := startWorkflow(ctx, deps, r); err != nil {
		return store.Run{}, err
	}
	return r, nil
}
