package api

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/quannh0308/ceap/services/internal/act/gap"
	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/platform/store"
)

const (
	ToolStartRun   = "start_run"
	ToolApproveRun = "approve_run"
	ViaPerson      = "person"
	tokenPrefix    = "ceap_at_"
)

var (
	ErrApprovalRequired = errors.New("approval_required")
	ErrTokenNotFound    = errors.New("token_not_found")
)

type ApprovalToken struct {
	ID        string
	Hash      []byte
	Granter   string
	ProgramID string
	Tools     []string
	UsesLeft  int
	ExpiresAt time.Time
	CreatedAt time.Time
	Revoked   bool
	Label     string
}

type TokenScope struct {
	ProgramID string
	Tool      string
}

type TokenStore interface {
	PutToken(ctx context.Context, t ApprovalToken) error
	ListTokens(ctx context.Context, granter string) ([]ApprovalToken, error)
	RevokeToken(ctx context.Context, granter, id string) error
	UseToken(ctx context.Context, id string, hash []byte, scope TokenScope, now time.Time) (ApprovalToken, error)
}

type ApproverCheck interface {
	IsApprover(ctx context.Context, programID, person string) (bool, error)
}

type TokenRequest struct {
	ProgramID      string
	Tools          []string
	Uses           int
	ExpiresInHours int
	Label          string
}

type ExecutorApprovers struct {
	Configs gap.ExecutorConfigs
}

func (a ExecutorApprovers) IsApprover(ctx context.Context, programID, person string) (bool, error) {
	cfg, err := a.Configs.GetExecutorConfig(ctx, programID, "ask")
	if errors.Is(err, store.ErrExecutorNotConnected) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("read approvers of %s: %w", programID, err)
	}
	return person != "" && slices.Contains(cfg.ApproverIDs, person), nil
}

func validateTokenRequest(req TokenRequest) error {
	switch {
	case req.ProgramID == "":
		return &dataset.FieldError{Field: "programId", Reason: "is required"}
	case len(req.Tools) == 0 || slices.ContainsFunc(req.Tools, func(t string) bool { return t != ToolStartRun && t != ToolApproveRun }):
		return &dataset.FieldError{Field: "tools", Reason: "must be start_run, approve_run or both"}
	case req.Uses < 1 || req.Uses > 10:
		return &dataset.FieldError{Field: "uses", Reason: "must be from 1 to 10"}
	case req.ExpiresInHours < 1 || req.ExpiresInHours > 72:
		return &dataset.FieldError{Field: "expiresInHours", Reason: "must be from 1 to 72"}
	}
	return nil
}

func hashSecret(secret string) []byte {
	sum := sha256.Sum256([]byte(secret))
	return sum[:]
}

func IssueToken(ctx context.Context, s TokenStore, approvers ApproverCheck, req TokenRequest, granter string, now time.Time) (ApprovalToken, string, error) {
	if err := validateTokenRequest(req); err != nil {
		return ApprovalToken{}, "", err
	}
	ok, err := approvers.IsApprover(ctx, req.ProgramID, granter)
	if err != nil {
		return ApprovalToken{}, "", err
	}
	if !ok {
		return ApprovalToken{}, "", fmt.Errorf("program %s: %w", req.ProgramID, gap.ErrNotAnApprover)
	}
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return ApprovalToken{}, "", fmt.Errorf("issue token: %w", err)
	}
	id := "tk_" + gap.NewRunID()
	secret := tokenPrefix + id + "." + base64.RawURLEncoding.EncodeToString(raw)
	t := ApprovalToken{
		ID: id, Hash: hashSecret(secret), Granter: granter, ProgramID: req.ProgramID, Tools: slices.Clone(req.Tools),
		UsesLeft: req.Uses, ExpiresAt: now.Add(time.Duration(req.ExpiresInHours) * time.Hour).UTC(), CreatedAt: now.UTC(), Label: req.Label,
	}
	if err := s.PutToken(ctx, t); err != nil {
		return ApprovalToken{}, "", fmt.Errorf("issue token: %w", err)
	}
	return t, secret, nil
}

func readTokenID(secret string) (string, bool) {
	rest, ok := strings.CutPrefix(secret, tokenPrefix)
	if !ok {
		return "", false
	}
	id, _, ok := strings.Cut(rest, ".")
	return id, ok && id != ""
}

func VerifyApproval(ctx context.Context, s TokenStore, approvers ApproverCheck, secret, programID, tool string, now time.Time) (ApprovalToken, error) {
	id, ok := readTokenID(secret)
	if !ok {
		return ApprovalToken{}, ErrApprovalRequired
	}
	t, err := s.UseToken(ctx, id, hashSecret(secret), TokenScope{ProgramID: programID, Tool: tool}, now)
	if err != nil {
		return ApprovalToken{}, fmt.Errorf("token %s: %w", id, ErrApprovalRequired)
	}
	still, err := approvers.IsApprover(ctx, programID, t.Granter)
	if err != nil {
		return ApprovalToken{}, err
	}
	if !still {
		return ApprovalToken{}, fmt.Errorf("granter of %s: %w", id, ErrApprovalRequired)
	}
	return t, nil
}

func AcceptsUse(t *ApprovalToken, hash []byte, scope TokenScope, now time.Time) bool {
	return !t.Revoked && t.UsesLeft > 0 && now.Before(t.ExpiresAt) && bytes.Equal(t.Hash, hash) &&
		t.ProgramID == scope.ProgramID && slices.Contains(t.Tools, scope.Tool)
}
