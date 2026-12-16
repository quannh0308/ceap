# Requirements Document

## Introduction

After this milestone, a user can ask an AI agent about their data, gaps and
results. CEAP runs an MCP server with six read tools: `explain_dataset`,
`list_gaps`, `draft_program`, `preview_actions`, `explain_action` and
`get_readout`. The server is reachable over Streamable HTTP behind the same
API Gateway and over stdio on a developer machine. Each tool maps to exactly
one REST operation, so agents see the same data and rules as the API. Write
tools (`start_run`, `approve_run`) and approval tokens are out of scope and
come in milestone 13.

## Glossary

- **MCP tool:** a named operation an agent can list and call through the
  Model Context Protocol.
- **Tagged operation:** an operation in `api/openapi.yaml` with the
  extension `x-mcp-tool: <name>`.
- **Read tool:** a tool whose operation changes no customer data and
  reaches no person or outside system.
- **Stdio mode:** `cmd/mcp` run as a local process that speaks MCP on
  standard input and output.
- **Tool call log:** one structured log line per tool call.

## Requirements

### Requirement 1: Serve MCP over HTTP

**User Story:** As a developer, I want to point my agent at my CEAP stage,
so that it can use CEAP without custom code.

#### Acceptance Criteria

1. WHEN an MCP client sends `initialize` to `POST /mcp` with a valid token,
   THE System SHALL answer with server name `ceap`, the CEAP version and the
   `tools` capability.
2. WHEN the client sends `tools/list`, THE System SHALL return exactly the
   six read tools, each with a description and a JSON input schema.
3. IF the request has no valid token, THEN THE System SHALL return status
   401 from the JWT authorizer.
4. THE System SHALL run in stateless mode with JSON responses, and SHALL
   return status 405 for `GET /mcp`.
5. THE System SHALL throttle `/mcp` at 10 requests per second with a burst of
   20 per stage.

### Requirement 2: Run MCP locally over stdio

**User Story:** As a developer, I want to add CEAP to a local agent as a
stdio server, so that I can use it from my editor.

#### Acceptance Criteria

1. WHEN `ceap-mcp --stdio --stage <stage>` starts, THE System SHALL load the
   token from `~/.config/ceap/<stage>.json` and forward each MCP message to
   `POST /mcp` of that stage.
2. WHEN the token expires within 5 minutes, THE System SHALL refresh it
   with the refresh token and save it with file mode 0600.
3. IF no token file exists, THEN THE System SHALL write
   `run ceap login --stage <stage>` to standard error and exit with code 1.
4. THE System SHALL write logs to standard error only, never to standard
   output.

### Requirement 3: Generate tools from tagged operations

**User Story:** As the maintainer, I want tools derived from the REST
contract, so that the API and MCP never drift apart.

#### Acceptance Criteria

1. WHEN `go generate ./internal/mcp` runs, THE System SHALL emit one tool per
   tagged operation, with the operation summary as description and the
   parameters and request body as the input schema.
2. IF two operations carry the same tool name, THEN THE System SHALL fail
   generation and name both operations.
3. IF a tagged operation is not marked `x-mcp-access: read`, THEN THE System
   SHALL fail generation, so no write route becomes a tool by mistake.
4. THE System SHALL call the generated strict-server handler of
   `internal/platform/api` in process, with the caller's claims from the token.
5. WHEN a handler returns a 4xx or 5xx status, THE System SHALL return a
   tool result with `isError: true`, the status and the API error code.

### Requirement 4: Explain a dataset

**User Story:** As an analyst using an agent, I want the agent to describe
my dataset, so that I understand it before I write a program.

#### Acceptance Criteria

1. WHEN `explain_dataset` is called with a dataset id, THE System SHALL call
   `GET /datasets/{id}?include=profile` and return the status, row count,
   schema block and column profiles.
2. THE System SHALL return values of PII columns only in masked form, using
   the milestone 3 masking policy.
3. THE System SHALL return no data rows, only the schema block and the
   column statistics.

### Requirement 5: Draft, preview and list gaps

**User Story:** As a data owner using an agent, I want the agent to draft a
program and show its gaps, so that I can judge a goal in one conversation.

#### Acceptance Criteria

1. WHEN `draft_program` is called with a dataset id and a goal or template,
   THE System SHALL call `POST /programs/draft` and return the spec, gap SQL,
   problems and warnings, and SHALL store nothing.
2. WHEN `preview_actions` is called with a program id, THE System SHALL call
   `POST /programs/{id}/preview` and return the run id and status.
3. WHEN `list_gaps` is called with a run id, THE System SHALL call
   `GET /runs/{id}?include=gaps` and return the run status, the preview
   totals and one page of gaps.
4. THE System SHALL return at most `limit` gaps per page (default 20, at
   most 100) with a `cursor` for the next page.

### Requirement 6: Explain an action and read results

**User Story:** As a program owner using an agent, I want to ask why CEAP
chose an action and whether the program works, so that I trust its choices.

#### Acceptance Criteria

1. WHEN `explain_action` is called with a run id and action id, THE System
   SHALL call `GET /runs/{runId}/actions/{actionId}` and return the kind,
   arm, status, EV parts, every considered option and the budget decision.
2. WHEN the action has a result, THE System SHALL include its kind, source
   and capture time, and the answer only for non-PII fields.
3. WHEN `get_readout` is called with a program id, THE System SHALL call
   `GET /programs/{id}/readout` and return the response unchanged.
4. IF the action or run does not exist, THEN THE System SHALL return status
   404 with code `action_not_found`.

### Requirement 7: Keep agents read-only and safe

**User Story:** As a data owner, I want agents limited to reading, so that
no agent can change what CEAP does in the world.

#### Acceptance Criteria

1. IF a client calls a tool that is not one of the six read tools, such as
   `start_run` or `approve_run`, THEN THE System SHALL return the MCP error
   `-32602` with the message `unknown tool`.
2. THE System SHALL cut any tool result above 64 KB to fit, and set
   `truncated: true`.
3. WHEN a tool is called, THE System SHALL write one tool call log line with
   the tool name, the user, a SHA-256 of the arguments, the status and the
   duration, and never the argument values.

### Requirement 8: Tests and quality gates

**User Story:** As the maintainer, I want the MCP faces covered by tests, so
that agents keep working as the API grows.

#### Acceptance Criteria

1. THE System SHALL have table tests showing that each MCP tool maps to one
   API handler, plus tests for the generator checks, the error mapping, the
   size cap, the log line, stdio forwarding and the new routes.
2. THE System SHALL keep line coverage at 80% or more for `services/internal`
   and pass `golangci-lint` with nesting of 4 or less and the `depguard`
   rule that domain packages do not import `internal/platform/mcp`.
3. THE System SHALL have CDK assertion tests for the `/mcp` route, its
   authorizer, its throttle and the `cmd/mcp` Lambda, and pass `cdk-nag`.
4. WHEN `make smoke STAGE=dev SCENARIO=mcp` runs, THE System SHALL connect
   an MCP client over HTTP, list exactly six tools, call each one on fixture
   data, and find no fixture PII value in any result.
