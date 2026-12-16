package readout

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"

	"github.com/quannh0308/ceap/services/internal/platform/store"
)

type approvals interface {
	FindApproval(ctx context.Context, programID string, version int) (store.Run, bool, error)
}

type askConfigs interface {
	GetExecutorConfig(ctx context.Context, programID, kind string) (store.ExecutorConfig, error)
}

type objectReader interface {
	GetObject(ctx context.Context, in *s3.GetObjectInput, opts ...func(*s3.Options)) (*s3.GetObjectOutput, error)
}

type ExtrasReader struct {
	Runs    approvals
	Configs askConfigs
	Objects objectReader
	Bucket  string
}

func ReplayModelKey(programID string) string { return "replay/" + programID + "/model.json" }

func (e ExtrasReader) ReadExtras(ctx context.Context, programID string, version int) (Extras, error) {
	var x Extras
	run, found, err := e.Runs.FindApproval(ctx, programID, version)
	if err != nil {
		return x, fmt.Errorf("read the approved dry run of %s: %w", programID, err)
	}
	if found && run.Preview != nil && run.Preview.Autofill != nil {
		x.Masked = run.Preview.Autofill.Masked
	}
	if found && run.Preview != nil && run.Preview.Enrich != nil {
		x.EnrichMasked = run.Preview.Enrich.Masked
	}
	if cfg, err := e.Configs.GetExecutorConfig(ctx, programID, kindAsk); err == nil && cfg.Replay.Enabled {
		x.OrganicFactor = cfg.Replay.OrganicFactor
		x.ReplayAUC = e.readAUC(ctx, programID)
	}
	return x, nil
}

func (e ExtrasReader) readAUC(ctx context.Context, programID string) *float64 {
	out, err := e.Objects.GetObject(ctx, &s3.GetObjectInput{Bucket: aws.String(e.Bucket), Key: aws.String(ReplayModelKey(programID))})
	if err != nil {
		return nil
	}
	defer out.Body.Close()
	var model struct {
		AUC *float64 `json:"auc"`
	}
	if json.NewDecoder(out.Body).Decode(&model) != nil {
		return nil
	}
	return model.AUC
}
