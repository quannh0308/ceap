package gap

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/platform/org"
	"github.com/quannh0308/ceap/services/internal/platform/store"
)

const (
	DecisionApprove = "approve"
	DecisionReject  = "reject"
	askKind         = "ask"
)

var (
	ErrApprovalRequiresPerson = errors.New("approval_requires_person")
	ErrNotAnApprover          = errors.New("not_an_approver")
)

type ExecutorConfigs interface {
	GetExecutorConfig(ctx context.Context, programID, kind string) (store.ExecutorConfig, error)
}

func StartLiveRun(ctx context.Context, deps Deps, req PreviewRequest) (store.Run, error) {
	r, err := buildRun(ctx, deps, req, store.ModeLive)
	if err != nil {
		return store.Run{}, err
	}
	approval, approved, err := deps.Runs.FindApproval(ctx, r.ProgramID, r.ProgramVersion)
	if err != nil {
		return store.Run{}, err
	}
	r.ApprovedBy, r.ApprovedVia, r.ApprovedAt = approval.ApprovedBy, approval.ApprovedVia, approval.ApprovedAt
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

func ApproveRun(ctx context.Context, deps Deps, runID, person, via, decision string) (store.Run, error) {
	if person == "" {
		return store.Run{}, fmt.Errorf("approve run %s: %w", runID, ErrApprovalRequiresPerson)
	}
	if decision != DecisionApprove && decision != DecisionReject {
		return store.Run{}, &dataset.FieldError{Field: "decision", Reason: "must be approve or reject"}
	}
	r, err := deps.Runs.GetRun(ctx, runID)
	if err != nil {
		return store.Run{}, err
	}
	if err := checkApprover(ctx, deps.Executors, r.ProgramID, person); err != nil {
		return store.Run{}, err
	}
	at := deps.Now().UTC().Truncate(time.Second)
	if decision == DecisionReject {
		return rejectRun(ctx, deps, runID, person, via, at)
	}
	if r, err = deps.Runs.ApproveRun(ctx, runID, person, via, at); err != nil {
		return store.Run{}, err
	}
	if err := startWorkflow(ctx, deps, r); err != nil {
		return store.Run{}, err
	}
	return r, nil
}

func checkApprover(ctx context.Context, executors ExecutorConfigs, programID, person string) error {
	if org.Decided(ctx) {
		return nil
	}
	cfg, err := executors.GetExecutorConfig(ctx, programID, askKind)
	if errors.Is(err, store.ErrExecutorNotConnected) {
		return nil
	}
	if err != nil {
		return err
	}
	if len(cfg.ApproverIDs) > 0 && !slices.Contains(cfg.ApproverIDs, person) {
		return fmt.Errorf("program %s: %w", programID, ErrNotAnApprover)
	}
	return nil
}

func rejectRun(ctx context.Context, deps Deps, runID, person, via string, at time.Time) (store.Run, error) {
	r, err := deps.Runs.RejectRun(ctx, runID, person, via, at)
	if err != nil {
		return store.Run{}, err
	}
	event := runCompleted{RunID: r.RunID, ProgramID: r.ProgramID, ProgramVersion: r.ProgramVersion, Mode: r.Mode, RunDay: r.RunDay, Status: r.Status}
	if err := deps.Events.Publish(ctx, "RunCompleted", event); err != nil {
		return store.Run{}, fmt.Errorf("reject run %s: %w", runID, err)
	}
	return r, nil
}

type runCompleted struct {
	RunID          string  `json:"runId"`
	ProgramID      string  `json:"programId"`
	ProgramVersion int     `json:"programVersion"`
	Mode           string  `json:"mode"`
	RunDay         string  `json:"runDay"`
	Status         string  `json:"status"`
	ErrorCode      *string `json:"errorCode"`
}
