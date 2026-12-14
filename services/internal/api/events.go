package api

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/aws/aws-lambda-go/events"

	"github.com/quannh0308/ceap/services/internal/business"
	"github.com/quannh0308/ceap/services/internal/gap"
)

type HTTPProxy func(ctx context.Context, req events.APIGatewayV2HTTPRequest) (events.APIGatewayV2HTTPResponse, error)

type ScheduledRunner interface {
	StartScheduledRun(ctx context.Context, programID string) error
	CaptureReceiptsFile(ctx context.Context, key string) error
	MineQuestions(ctx context.Context, datasetID string) (business.Stored, error)
	RefreshHome(ctx context.Context, datasetID, programID string) error
}

// RefreshHomeEvent asks the API function to rebuild the data home tables after an ingest or a program run.
type RefreshHomeEvent struct {
	RefreshHome    string `json:"refreshHome"`
	RefreshProgram string `json:"refreshProgram"`
}

type mineQuestionsEvent struct {
	MineQuestions string `json:"mineQuestions"`
}

type receiptsFileEvent struct {
	ReceiptsFile string `json:"receiptsFile"`
}

func RouteEvents(proxy HTTPProxy, runs ScheduledRunner) func(ctx context.Context, raw json.RawMessage) (any, error) {
	return func(ctx context.Context, raw json.RawMessage) (any, error) {
		var scheduled gap.ScheduledRun
		if json.Unmarshal(raw, &scheduled) == nil && scheduled.ScheduledRun != "" {
			return nil, runs.StartScheduledRun(ctx, scheduled.ScheduledRun)
		}
		var file receiptsFileEvent
		if json.Unmarshal(raw, &file) == nil && file.ReceiptsFile != "" {
			return nil, runs.CaptureReceiptsFile(ctx, file.ReceiptsFile)
		}
		var mine mineQuestionsEvent
		if json.Unmarshal(raw, &mine) == nil && mine.MineQuestions != "" {
			_, err := runs.MineQuestions(ctx, mine.MineQuestions)
			return nil, err
		}
		var refresh RefreshHomeEvent
		if json.Unmarshal(raw, &refresh) == nil && (refresh.RefreshHome != "" || refresh.RefreshProgram != "") {
			return nil, runs.RefreshHome(ctx, refresh.RefreshHome, refresh.RefreshProgram)
		}
		var req events.APIGatewayV2HTTPRequest
		if err := json.Unmarshal(raw, &req); err != nil {
			return nil, fmt.Errorf("decode the api event: %w", err)
		}
		return proxy(ctx, req)
	}
}
