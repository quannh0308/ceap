# Design Document: Let agents help

## Overview

This milestone adds the MCP face. `cmd/mcp` is one Go binary with two
modes. In Lambda mode it serves Streamable HTTP at `POST /mcp` behind the
same API Gateway and JWT authorizer as the REST API. In stdio mode it runs
on a developer machine and forwards each message to the stage's `/mcp` with
the token that `ceap login` saved, so access control lives in one place.

Tools are generated from `api/openapi.yaml`. An operation tagged
`x-mcp-tool` and `x-mcp-access: read` becomes one tool. The tool handler
calls the generated strict-server method of `internal/platform/api` in process, so
the MCP face adds no business logic. Only the six read tools exist in this
milestone; `start_run` and `approve_run` arrive with approval tokens in
milestone 13.

## Architecture

```mermaid
flowchart LR
  AG[agent, HTTP client] -->|POST /mcp + token| GW[API Gateway JWT authorizer]
  LOC[agent, local] -->|stdio| STDIO[ceap-mcp --stdio]
  STDIO -->|POST /mcp + saved token| GW
  GW --> MCPL[cmd/mcp Lambda]
  MCPL --> MCP[internal/platform/mcp generated tools]
  MCP --> H[internal/platform/api strict handlers]
  H --> DS[internal/ingest/dataset]
  H --> PG[internal/act/program]
  H --> RUN[internal/platform/store runs and actions]
  H --> RO[internal/prove/readout]
  OAS[api/openapi.yaml x-mcp-tool] -->|go generate| MCP
```

## Components and Interfaces

### Tool map

| Tool | Operation | Handler |
|---|---|---|
| `explain_dataset` | `GET /datasets/{id}?include=profile` | `GetDataset` |
| `list_gaps` | `GET /runs/{id}?include=gaps` | `GetRun` |
| `draft_program` | `POST /programs/draft` | `PostProgramsDraft` |
| `preview_actions` | `POST /programs/{id}/preview` | `PostProgramPreview` |
| `explain_action` | `GET /runs/{runId}/actions/{actionId}` | `GetRunAction` |
| `get_readout` | `GET /programs/{id}/readout` | `GetProgramReadout` |

`preview_actions` starts a dry run. It is a read tool because a dry run
writes only its own Run item and preview rows, and reaches no person or
outside system.

### OpenAPI extension

```yaml
/programs/{id}/readout:
  get:
    operationId: GetProgramReadout
    summary: Read the holdout readout of a program
    x-mcp-tool: get_readout
    x-mcp-access: read
```

### `services/internal/platform/mcp`

```go
type Tool struct {
    Name        string
    Operation   string
    Description string
    InputSchema json.RawMessage
    Call        func(ctx context.Context, h api.StrictServerInterface, args json.RawMessage) (Result, error)
}

func NewServer(h gen.StrictServerInterface, tools []Tool, version string, log *slog.Logger) *mcp.Server
func callTool(ctx context.Context, t Tool, h api.StrictServerInterface, args json.RawMessage) (*mcp.CallToolResult, error)
func capResult(body []byte, limit int) ([]byte, bool)
func hashArgs(args json.RawMessage) string
```

`tools_gen.go` holds `var Tools = []Tool{...}`. `callTool` runs the handler,
maps a 4xx or 5xx response to `isError: true` with `{ "status", "code",
"message" }`, applies `capResult` with a 64 KB limit and writes the log
line.

### `services/internal/platform/mcp/gen`

```go
func LoadTaggedOperations(spec []byte) ([]Operation, error)
func CheckOperations(ops []Operation) error
func RenderTools(ops []Operation) ([]byte, error)
```

`CheckOperations` fails on a duplicate tool name, a tag without
`x-mcp-access: read`, and an `x-mcp-access` value other than `read`. Run
with `//go:generate go run ./gen` from `internal/platform/mcp`.

### `services/cmd/mcp`

```go
func main()
func runLambda(ctx context.Context, log *slog.Logger) error
func newHTTPHandler(srv *mcp.Server) http.Handler
func runStdio(ctx context.Context, stage string, in io.Reader, out io.Writer, log *slog.Logger) error
func forwardMessage(ctx context.Context, c *http.Client, url string, tok client.Tokens, msg []byte) ([]byte, error)
```

Lambda mode uses the SDK's Streamable HTTP handler in stateless mode with
JSON responses, behind the aws-lambda-go HTTP adapter. The caller's claims
come from the authorizer context and go into `ctx` the same way `cmd/api`
does it. Stdio mode uses `LoadTokens` and `SaveTokens` from
`internal/platform/client` (milestone 1). This milestone adds
`func RefreshTokens(ctx context.Context, auth Authenticator, clientID string, t Tokens) (Tokens, error)`
to the same package.

### New and extended REST routes

`GET /datasets/{id}?include=profile` adds the milestone 2 `columns` list,
with the milestone 3 `masked` flag, next to the schema block.

`GET /runs/{id}?include=gaps&limit=20&cursor=<c>` adds:

```json
{ "gaps": [ { "gapId": "0a1b2c3d4e5f6071", "subject": "85123A", "field": "description",
              "eligible": true, "kind": "auto_fill", "arm": "treated", "status": "executed" } ],
  "nextCursor": "eyJnIjoiMGExYi4uLiJ9" }
```

The cursor is the last gap id, base64url encoded. Gaps come from `gaps`
joined with `actions` through Athena (the readout query runner), sorted by
gap id. Subjects are masked with `llm.MaskValue` when an entity key column
of the program's dataset is a PII column, or when the schema cannot be read.

An Action item exists only for the treated arm, so `GET /runs/{runId}/actions/{actionId}`
reports `arm: treated`; the budget decision is `deferred` with the full
budget key when the arbiter deferred the action, else `allowed`.

`GET /runs/{runId}/actions/{actionId}` returns:

```json
{ "actionId": "9f2c...", "runId": "01JF...", "programId": "review-request",
  "kind": "ask", "arm": "treated", "status": "executed",
  "ev": { "pSuccess": 0.2, "cost": 0.3, "value": -0.1 },
  "considered": [ { "kind": "auto_fill", "ev": null, "available": false, "reason": "no_candidates" } ],
  "budget": { "decision": "allowed", "keys": ["asks_per_person_per_day"] },
  "result": { "kind": "ask", "source": "person", "capturedAt": "2026-12-09T11:02:00Z" } }
```

### Infra

- `ceap-<stage>-control`: Lambda `cmd/mcp` (arm64, 512 MB, 25 s timeout),
  route `ANY /mcp` with the JWT authorizer, route throttle 10 rps and burst
  20, and read-only grants: the state table, Athena, the Glue Data Catalog,
  the lake read path and Bedrock for `draft_program`. The Lambda gets no
  SES, SNS, Secrets Manager or Step Functions grant except
  `states:StartExecution` on the run state machine for dry runs. A dry run
  claims its Run item and publishes `RunStarted`, so the role also holds
  `dynamodb:PutItem` on the state table and `events:PutEvents` on the bus.
- `Makefile`: `make mcp-local STAGE=dev` builds `ceap-mcp` for stdio use.

## Data Models

No new DynamoDB items, Iceberg tables or events.

Tool call log line, JSON on CloudWatch Logs or standard error:

```json
{ "msg": "mcp_tool_call", "tool": "list_gaps", "user": "mia",
  "argsSha256": "5e88...", "status": 200, "durationMs": 412, "truncated": false }
```

Tool error result content:

```json
{ "status": 404, "code": "action_not_found", "message": "no action 9f2c in run 01JF" }
```

## Correctness Properties

1. For every tool in `Tools`, there is exactly one tagged operation and one
   strict-server handler, and no two tools share a name. (Requirements 3.1,
   3.2, 8.1)
2. For any OpenAPI document where a tagged operation lacks
   `x-mcp-access: read`, generation fails. (Requirements 3.3, 7.1)
3. For any handler response, the tool result carries the same body, or an
   error with the same status and code. (Requirements 3.5, 6.3)
4. For any tool result, the encoded size is at most 64 KB, and `truncated`
   is true exactly when the handler body was larger. (Requirements 7.2)
5. For any fixture dataset with PII columns, no tool result contains a raw
   value of a PII column. (Requirements 4.2, 4.3, 6.2)
6. For any tool call, the log line holds the SHA-256 of the arguments and
   none of the argument values. (Requirements 7.3)
7. For any page size and dataset, following `nextCursor` from the first
   page returns every gap of the run once, in gap id order.
   (Requirements 5.3, 5.4)

## Error Handling

| Condition | Behaviour | Status or event |
|---|---|---|
| No or bad token on `/mcp` | rejected by the authorizer | 401 |
| `GET /mcp` | no session support | 405 |
| Unknown tool, including `start_run` and `approve_run` | no handler runs | MCP error `-32602` `unknown tool` |
| Arguments fail the input schema | no handler runs | MCP error `-32602` with the field path |
| Handler 4xx or 5xx | passed through | tool result `isError: true` |
| Result above 64 KB | cut to fit | `truncated: true` |
| Throttle exceeded | rejected by API Gateway | 429 |
| Stdio without token file | process stops | exit 1, hint on standard error |
| Stdio token refresh fails | message not forwarded | MCP error `-32603`, hint to log in |
| Lambda near its 25 s timeout | handler context cancelled | tool result `isError: true`, status 504 |

## Testing Strategy

- **Go unit:** a table test walks `Tools` and checks each name maps to one
  operation id and one method on `api.StrictServerInterface`; generator
  tests for duplicate names and missing access tags; `callTool` error
  mapping, `capResult` and `hashArgs`; `forwardMessage` against an
  `httptest` server; token refresh with a fake Cognito; the two new route
  extensions and `GetRunAction`.
- **Go property (`rapid`):** properties 3, 4, 6 and 7 on generated bodies,
  arguments and gap pages; property 5 on generated tables with planted PII
  values through the full tool path with fake stores.
- **In-process MCP test:** the SDK client connects to `NewServer` over an
  in-memory transport, lists tools, calls each one with fakes behind
  `internal/platform/api`, and calls `approve_run` to get `unknown tool`.
- **CDK assertions:** the `/mcp` route and authorizer, the throttle, the
  Lambda settings, the absence of SES, SNS and Secrets Manager grants, and
  `cdk-nag` clean.
- **Smoke:** `make smoke STAGE=dev SCENARIO=mcp` connects over HTTP with the
  smoke user's token, lists six tools, calls each on the fixture programs
  from milestones 5 to 8, and scans every result for the fixture's PII
  values.
- **Faked:** DynamoDB, Athena, Bedrock, Step Functions and Cognito in unit
  tests.
