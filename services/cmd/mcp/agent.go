package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"slices"
	"strconv"
	"time"

	"github.com/aws/aws-lambda-go/events"
	"github.com/aws/aws-lambda-go/lambda"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/bedrockruntime"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"

	"github.com/quannh0308/ceap/apps"
	"github.com/quannh0308/ceap/services/internal/platform/access"
	"github.com/quannh0308/ceap/services/internal/platform/agent"
	"github.com/quannh0308/ceap/services/internal/platform/api"
	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
	"github.com/quannh0308/ceap/services/internal/platform/app"
	"github.com/quannh0308/ceap/services/internal/platform/config"
	"github.com/quannh0308/ceap/services/internal/platform/llm"
	"github.com/quannh0308/ceap/services/internal/platform/mcp"
	"github.com/quannh0308/ceap/services/internal/platform/org"
	"github.com/quannh0308/ceap/services/internal/platform/prices"
	"github.com/quannh0308/ceap/services/internal/platform/store"
)

var agentReadTools = []string{"explain_dataset", "explain_action", "explain_app", "get_readout", "list_findings", "list_gaps", "list_apps"}

type proposalAudit struct{ log *store.Audit }

func (a proposalAudit) RecordProposal(ctx context.Context, p agent.Proposal) error {
	return a.log.WriteAuditEntry(ctx, store.AuditEntry{ID: p.ItemID, Actor: "agent", Action: "propose", Target: "proposal " + p.ItemID + ": " + p.Cause, At: p.CreatedAt})
}

func runAgentLambda(ctx context.Context, log *slog.Logger) error {
	cfg, err := config.LoadConfig(os.Getenv)
	if err != nil {
		return fmt.Errorf("start agent: %w", err)
	}
	awsCfg, err := awsconfig.LoadDefaultConfig(ctx)
	if err != nil {
		return fmt.Errorf("start agent: %w", err)
	}
	catalog, err := app.LoadCatalog(apps.Catalog)
	if err != nil {
		return fmt.Errorf("start agent: %w", err)
	}
	price, err := prices.Price(cfg.BedrockModelID)
	if err != nil {
		return fmt.Errorf("start agent: %w", err)
	}
	db := dynamodb.NewFromConfig(awsCfg)
	agents := store.NewAgentStore(db, cfg.TableName, cfg.Stage, readFloat(os.Getenv("AGENT_BUDGET_USD"), store.DefaultAgentBudgetUSD))
	svc := &agent.Service{
		Agent: &agent.Agent{
			Model: llm.NewGuardedClient(llm.NewMetered(bedrockruntime.NewFromConfig(awsCfg), nil, store.FamilyOf), "agent", log), ModelID: cfg.BedrockModelID, Budget: agents, Now: time.Now,
			Tools:  buildAgentTools(agentGuard(cfg, readOnlyDeps(buildRunDeps(awsCfg, cfg, catalog)), store.NewOrgs(db, cfg.TableName))),
			Prices: agent.Prices{InputPerMillion: readFloat(os.Getenv("AGENT_PRICE_IN"), price.InPerMillion()), OutputPerMillion: readFloat(os.Getenv("AGENT_PRICE_OUT"), price.OutPerMillion())},
		},
		Store: agents, Audit: proposalAudit{log: store.NewAudit(db, cfg.TableName, cfg.Stage)},
	}
	lambda.StartWithOptions(handleAttention(svc, log), lambda.WithContext(ctx))
	return nil
}

// AgentPerson is the principal the ops agent acts as: a viewer of the root unit, so it reads every object and changes none.
const AgentPerson = "agent"

func agentGuard(cfg config.Config, deps api.Deps, orgs api.OrgRecords) *access.Guard {
	deps.Person = func(context.Context) string { return AgentPerson }
	if deps.Org == nil {
		return api.Guard(cfg, deps, nil, nil)
	}
	d := access.NewDecider(deps.Org.Resolver, orgs, nil)
	d.Fixed = map[string][]org.Member{AgentPerson: {{Sub: AgentPerson, Unit: org.RootUnit, Role: org.Viewer}}}
	return api.Guard(cfg, deps, d, orgs)
}

func readOnlyDeps(d api.Deps) api.Deps {
	d.Starter, d.Events, d.Drafter, d.Tokens, d.Presigner = nil, nil, nil, nil, nil
	return d
}

func readFloat(s string, fallback float64) float64 {
	v, err := strconv.ParseFloat(s, 64)
	if err != nil || v <= 0 {
		return fallback
	}
	return v
}

type itemHandler interface {
	HandleItem(ctx context.Context, item agent.Item) (agent.Outcome, error)
}

func handleAttention(svc itemHandler, log *slog.Logger) func(context.Context, events.SQSEvent) (events.SQSEventResponse, error) {
	return func(ctx context.Context, ev events.SQSEvent) (events.SQSEventResponse, error) {
		var resp events.SQSEventResponse
		for i := range ev.Records {
			rec := &ev.Records[i]
			item, err := agent.ReadItem([]byte(rec.Body))
			if err != nil {
				log.InfoContext(ctx, "agent_skip", "messageId", rec.MessageId, "reason", fmt.Sprint(err))
				continue
			}
			outcome, err := svc.HandleItem(ctx, item)
			log.InfoContext(ctx, "agent_item", "itemId", item.ID, "kind", item.Kind, "outcome", string(outcome), "error", fmt.Sprint(err))
			if err != nil {
				resp.BatchItemFailures = append(resp.BatchItemFailures, events.SQSBatchItemFailure{ItemIdentifier: rec.MessageId})
			}
		}
		return resp, nil
	}
}

func buildAgentTools(h access.Guarded) []agent.Tool {
	tools := []agent.Tool{getRunTool(h), listRunsTool(h)}
	for i := range mcp.Tools {
		t := mcp.Tools[i]
		if !slices.Contains(agentReadTools, t.Name) {
			continue
		}
		tools = append(tools, agent.Tool{Name: t.Name, Description: t.Description, Schema: t.InputSchema,
			Call: func(ctx context.Context, args json.RawMessage) (string, error) {
				res, err := t.Call(ctx, h, args)
				if err != nil {
					return "", fmt.Errorf("%s: %w", t.Name, err)
				}
				return string(res.Body), nil
			}})
	}
	return tools
}

var idSchema = json.RawMessage(`{"type":"object","required":["id"],"properties":{"id":{"type":"string"}}}`)

func getRunTool(h gen.StrictServerInterface) agent.Tool {
	return agent.Tool{Name: "get_run", Description: "Read one run by run id: status, mode, counts and error.", Schema: idSchema,
		Call: func(ctx context.Context, args json.RawMessage) (string, error) {
			var in struct{ ID string }
			if err := json.Unmarshal(args, &in); err != nil {
				return "", fmt.Errorf("get_run: %w", err)
			}
			out, err := h.GetRun(ctx, gen.GetRunRequestObject{Id: in.ID})
			return encodeReply(out, err)
		}}
}

func listRunsTool(h gen.StrictServerInterface) agent.Tool {
	return agent.Tool{Name: "list_runs", Description: "List the newest runs of one program by program id.", Schema: idSchema,
		Call: func(ctx context.Context, args json.RawMessage) (string, error) {
			var in struct{ ID string }
			if err := json.Unmarshal(args, &in); err != nil {
				return "", fmt.Errorf("list_runs: %w", err)
			}
			limit := 10
			out, err := h.ListProgramRuns(ctx, gen.ListProgramRunsRequestObject{Id: in.ID, Params: gen.ListProgramRunsParams{Limit: &limit}})
			return encodeReply(out, err)
		}}
}

func encodeReply(out any, err error) (string, error) {
	if err != nil {
		_, body := api.MapError(err)
		b, _ := json.Marshal(body)
		return string(b), nil
	}
	b, err := json.Marshal(out)
	if err != nil {
		return "", fmt.Errorf("encode reply: %w", err)
	}
	return string(b), nil
}
