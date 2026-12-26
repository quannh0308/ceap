package api

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/aws/aws-lambda-go/events"

	"github.com/quannh0308/ceap/services/internal/act/gap"
	"github.com/quannh0308/ceap/services/internal/platform/store"
	"github.com/quannh0308/ceap/services/internal/understand/business"
)

type HTTPProxy func(ctx context.Context, req events.APIGatewayV2HTTPRequest) (events.APIGatewayV2HTTPResponse, error)

type ScheduledRunner interface {
	StartScheduledRun(ctx context.Context, programID string) error
	CaptureReceiptsFile(ctx context.Context, key string) error
	MineQuestions(ctx context.Context, datasetID string) (business.Stored, error)
	RefreshHome(ctx context.Context, datasetID, programID string) error
	LearnBrains(ctx context.Context) error
	ReadBrief(ctx context.Context, datasetID string) error
	AskFamily(ctx context.Context, familyID string) error
	ArchiveAudit(ctx context.Context, raw json.RawMessage) (bool, error)
	MonitorGate(ctx context.Context, e MonitorGateEvent) error
	RemedyCheck(ctx context.Context, e RemedyCheckEvent) error
	OrgDaily(ctx context.Context) error
	StartScores(ctx context.Context, e ScoreEvent) error
	GlueEnded(ctx context.Context, e GlueEndedEvent) error
	RemineNow(ctx context.Context, e RemineEvent) error
	RefreshUnderstanding(ctx context.Context, family string) error
	UnderstandAll(ctx context.Context) error
}

// ScoreEvent is what the daily score schedule sends: the score job and the ranked programs, one run each.
type ScoreEvent struct {
	Job      string            `json:"job"`
	Programs []json.RawMessage `json:"programs"`
}

// GlueEndedEvent is a Glue job state change; a finished run moves its real cost to spent.
type GlueEndedEvent struct {
	JobName  string `json:"jobName"`
	JobRunID string `json:"jobRunId"`
	State    string `json:"state"`
}

type orgEvents struct {
	OrgDaily   string          `json:"orgDaily"`
	ScoreDaily *ScoreEvent     `json:"scoreDaily"`
	GlueEnded  *GlueEndedEvent `json:"glueEnded"`
}

// LearnBrainsEvent is what the weekly schedule sends to relearn every family.
type LearnBrainsEvent struct {
	LearnBrains string `json:"learnBrains"`
}

// RefreshHomeEvent asks the API function to rebuild the data home tables after an ingest or a program run.
type RefreshHomeEvent struct {
	RefreshHome    string `json:"refreshHome"`
	RefreshProgram string `json:"refreshProgram"`
	// After is "models" when the understand-with-models run sends it at its end, so the models step ends here.
	After string `json:"after,omitempty"`
}

type monitorGateEvent struct {
	MonitorGate *MonitorGateEvent `json:"monitorGate"`
}

type remedyCheckEvent struct {
	RemedyCheck *RemedyCheckEvent `json:"remedyCheck"`
}

type mineQuestionsEvent struct {
	MineQuestions string `json:"mineQuestions"`
}

type remineFamiliesEvent struct {
	RemineFamilies *RemineEvent `json:"remineFamilies"`
}

type receiptsFileEvent struct {
	ReceiptsFile string `json:"receiptsFile"`
}

// RouteEvents answers every event this function takes. A runner that keeps the stored Models list hears of each event
// but an HTTP request or an audit stream batch, since any of them may change it.
func RouteEvents(proxy HTTPProxy, runs ScheduledRunner) func(ctx context.Context, raw json.RawMessage) (any, error) {
	route := routeEvent(proxy, runs)
	lists, keeps := runs.(ModelListRunner)
	if !keeps {
		return route
	}
	return func(ctx context.Context, raw json.RawMessage) (any, error) {
		var e modelListEvent
		if json.Unmarshal(raw, &e) == nil && e.RefreshModels != "" {
			return nil, lists.RefreshModels(ctx)
		}
		if e.ModelsChanged != "" {
			lists.ModelsChanged(ctx, false)
			return nil, nil
		}
		out, err := route(ctx, raw)
		if err == nil && changesModels(raw, out) {
			lists.ModelsChanged(ctx, false)
		}
		return out, err
	}
}

// changesModels says whether an answered event may change the Models list: any event but an HTTP request, whose writes
// the API marks itself, and an audit stream batch.
func changesModels(raw json.RawMessage, out any) bool {
	if _, ok := out.(events.APIGatewayV2HTTPResponse); ok {
		return false
	}
	var stream streamEvent
	return json.Unmarshal(raw, &stream) != nil || len(stream.Records) == 0
}

func routeEvent(proxy HTTPProxy, runs ScheduledRunner) func(ctx context.Context, raw json.RawMessage) (any, error) {
	return func(ctx context.Context, raw json.RawMessage) (any, error) {
		ctx = store.WithFamily(ctx, eventFamily(raw))
		if handled, err := runs.ArchiveAudit(ctx, raw); handled {
			return nil, err
		}
		if out, handled, err := routeCubePlan(ctx, raw, runs); handled {
			return out, err
		}
		if out, handled, err := routeFinders(ctx, raw, runs); handled {
			return out, err
		}
		if out, handled, err := routeRecipeEvents(ctx, raw, runs); handled {
			return out, err
		}
		if out, handled, err := routeAnalyst(ctx, raw, runs); handled {
			return out, err
		}
		if handled, err := routeScheduled(ctx, raw, runs); handled {
			return nil, err
		}
		var req events.APIGatewayV2HTTPRequest
		if err := json.Unmarshal(raw, &req); err != nil {
			return nil, fmt.Errorf("decode the api event: %w", err)
		}
		return proxy(ctx, req)
	}
}

// scheduledEvent is every event the scheduler, a job or the API sends to this Lambda outside HTTP.
type scheduledEvent struct {
	gap.ScheduledRun
	receiptsFileEvent
	mineQuestionsEvent
	RefreshHomeEvent
	LearnBrainsEvent
	readBriefEvent
	askFamilyEvent
	monitorGateEvent
	remedyCheckEvent
	remineFamiliesEvent
	refreshEvent
	understandAllEvent
	orgEvents
}

func routeScheduled(ctx context.Context, raw json.RawMessage, runs ScheduledRunner) (bool, error) {
	var e scheduledEvent
	if json.Unmarshal(raw, &e) != nil {
		return false, nil
	}
	switch {
	case e.OrgDaily != "":
		return true, runs.OrgDaily(ctx)
	case e.ScoreDaily != nil:
		return true, runs.StartScores(ctx, *e.ScoreDaily)
	case e.GlueEnded != nil:
		return true, runs.GlueEnded(ctx, *e.GlueEnded)
	case e.ScheduledRun.ScheduledRun != "":
		return true, runs.StartScheduledRun(ctx, e.ScheduledRun.ScheduledRun)
	case e.ReceiptsFile != "":
		return true, runs.CaptureReceiptsFile(ctx, e.ReceiptsFile)
	case e.MineQuestions != "":
		_, err := runs.MineQuestions(ctx, e.MineQuestions)
		return true, err
	case e.RefreshHome != "" || e.RefreshProgram != "":
		return true, runs.RefreshHome(withAfter(ctx, e.After), e.RefreshHome, e.RefreshProgram)
	case e.MonitorGate != nil:
		return true, runs.MonitorGate(ctx, *e.MonitorGate)
	case e.RemedyCheck != nil:
		return true, runs.RemedyCheck(ctx, *e.RemedyCheck)
	case e.LearnBrains != "":
		return true, runs.LearnBrains(ctx)
	case e.ReadBrief != "":
		return true, runs.ReadBrief(ctx, e.ReadBrief)
	case e.AskFamily != "":
		return true, runs.AskFamily(ctx, e.AskFamily)
	case e.RemineFamilies != nil:
		return true, runs.RemineNow(ctx, *e.RemineFamilies)
	case e.UnderstandAll != "":
		return true, runs.UnderstandAll(ctx)
	case e.UnderstandingRefresh != "":
		return true, runs.RefreshUnderstanding(ctx, e.UnderstandingRefresh)
	}
	return false, nil
}
