# Design Document: Run it from the GUI

## Overview

This milestone adds the React GUI in `web/` and the `ceap-<stage>-web`
stack, and closes the approval loop for agents. The GUI is a thin face on
the REST API: each page calls the generated TypeScript client and holds no
rule that the API does not also enforce. Four list routes fill gaps the GUI
needs, and three token routes let an approver grant an agent a narrow,
short-lived approval token. The MCP server gains the write tools `start_run`
and `approve_run`, which check that token and then call the same handlers
as the REST routes.

## Architecture

```mermaid
flowchart LR
  USER[browser] --> CF[CloudFront]
  CF --> S3[(GUI bucket)]
  USER --> HUI[Cognito hosted UI PKCE]
  USER --> API[HTTP API]
  API --> H[internal/platform/api handlers]
  H --> TOK[internal/platform/api tokens]
  TOK --> DDB[(state table TOKEN items)]
  AGENT[AI agent] --> MCP[cmd/mcp]
  MCP --> W[internal/platform/mcp start_run approve_run]
  W --> TOK
  W --> H
```

## Components and Interfaces

### `web/`

React 18, TypeScript, Vite and TanStack Query. The client in
`web/src/api/` is generated from `api/openapi.yaml` with
`openapi-typescript`. One page per stage:

| Path | Stage | Main calls |
|---|---|---|
| `/` | 1 Deploy | `GET /health` |
| `/datasets`, `/datasets/new` | 2 Connect data | `GET /datasets`, `POST /datasets` |
| `/datasets/:id` | 3 Confirm meaning | `GET /datasets/{id}/profile`, `PATCH /datasets/{id}/schema` |
| `/programs`, `/programs/new` | 4 Set a goal | `GET /programs`, `POST /programs/draft`, `POST /programs` |
| `/programs/:id/preview` | 5 Preview | `POST /programs/{id}/preview`, `GET /runs/{id}` |
| `/programs/:id/actions` | 6 Connect actions | `PUT /programs/{id}/actions`, `POST /programs` |
| `/runs/:id` | 7 Approve | `GET /runs/{id}`, `POST /runs/{id}/approve` |
| `/programs/:id/results` | 8 Results | `GET /programs/{id}/runs`, `GET /programs/{id}/readout` |
| `/tokens` | agent access | `GET /tokens`, `POST /tokens`, `DELETE /tokens/{id}` |

Key modules:

```ts
export function useSession(): { idToken: string | null; signIn(): void; signOut(): void };
export function startPkceSignIn(cfg: AuthConfig): Promise<void>;
export function finishPkceSignIn(cfg: AuthConfig, url: URL): Promise<Tokens>;
export function programToYaml(p: ProgramForm): string;
export function yamlToProgram(text: string): ProgramForm | ParseProblem[];
export function maskPiiCells(rows: Row[], pii: string[]): Row[];
```

The form and YAML editors share one `ProgramForm` state; `yamlToProgram`
shows parse problems without losing the last valid form.

### New REST routes

```text
GET    /datasets                     -> 200 { "items": [ { "id", "version", "status", "rowCount" } ] }
GET    /programs                     -> 200 { "items": [ { "id", "version", "dataset", "lastRunStatus" } ] }
GET    /programs/{id}/runs?limit=20  -> 200 { "items": [ { "runId", "mode", "status", "startedAt" } ] }
POST   /tokens                       -> 201
GET    /tokens                       -> 200
DELETE /tokens/{id}                  -> 204
```

`POST /tokens` request and response:

```json
{ "programId": "review-request", "tools": ["start_run", "approve_run"],
  "uses": 3, "expiresInHours": 24, "label": "nightly agent" }
```

```json
{ "id": "tk_01JF4Z8", "secret": "ceap_at_tk_01JF4Z8.Wm9vLkV4YW1wbGU",
  "programId": "review-request", "tools": ["start_run", "approve_run"],
  "usesLeft": 3, "expiresAt": "2026-12-11T09:00:00Z" }
```

`GET /tokens` returns the same items without `secret`.

### `services/internal/platform/api` (tokens)

```go
type TokenStore interface {
    PutToken(ctx context.Context, t ApprovalToken) error
    ListTokens(ctx context.Context, granter string) ([]ApprovalToken, error)
    RevokeToken(ctx context.Context, granter, id string) error
    UseToken(ctx context.Context, id string, hash []byte, scope TokenScope, now time.Time) (ApprovalToken, error)
}

func IssueToken(ctx context.Context, s TokenStore, approvers ApproverCheck, req TokenRequest, granter string, now time.Time) (ApprovalToken, string, error)
func VerifyApproval(ctx context.Context, s TokenStore, approvers ApproverCheck, secret, programID, tool string, now time.Time) (ApprovalToken, error)
```

`UseToken` is one conditional update: `usesLeft > 0`, `revoked = false`,
`expiresAt > now`, a matching hash, and the `scope` program and tool, then
`usesLeft - 1`. Checking the scope in the same condition means a call for
another program or tool never spends a use. The secret is 32
random bytes from `crypto/rand`, base64url encoded. `ApproverCheck` reads
the approvers list from the milestone 7 `EXECUTOR#ask` config at each use.

### `services/internal/platform/mcp`

```go
func startRunTool(h api.Handlers, s TokenStore) mcp.Tool
func approveRunTool(h api.Handlers, s TokenStore) mcp.Tool
```

Both tools take `approvalToken` as a required argument. Input for
`approve_run`:

```json
{ "runId": "r-01JF3Q8M", "decision": "approve", "approvalToken": "ceap_at_..." }
```

The tool calls `VerifyApproval`, then the `POST /runs/{id}/approve` handler
with the granter as the acting user and `via: token:<id>`.

### `infra`

`ceap-<stage>-web` (new): the GUI bucket with public access blocked,
CloudFront with origin access control, a response headers policy with the
headers in Requirement 1.4, and a `BucketDeployment` of `web/dist`.
`ceap-<stage>-foundation` gains the user pool client `ceap-<stage>-web` with
the code flow, PKCE, no client secret and the CloudFront callback URL, and a
hosted UI domain. `ceap-<stage>-control` sets CORS to the CloudFront domain,
adds the web client to the JWT audience, and writes `config.json` (API URL,
client id, hosted UI domain) into the GUI bucket. The web stack deploys
first, so the CloudFront domain is known to the user pool client and CORS;
that is why `config.json` is written by the control stack and not by the
web stack, which would make a cycle.

## Data Models

### DynamoDB

| Item | pk | sk | Fields |
|---|---|---|---|
| Approval token | `TOKEN#<id>` | `TOKEN` | hash, granter, programId, tools, usesLeft, expiresAt, revoked, label, createdAt, ttl |
| Token by granter | `GRANTER#<userSub>` | `TOKEN#<id>` | programId, expiresAt, revoked, label |
| Run (extended) | `PROGRAM#<id>` | `RUN#<runId>` | `approvedVia` (`person` for a signed-in person in the GUI or CLI, `token:<id>` for an MCP approval token); `rejectedVia` likewise |

The `TOKEN#` and `GRANTER#` partition keys are new in this milestone. The
`ttl` attribute deletes a token 7 days after it expires.

### Events

`RunStarted` gains `startedVia`; no new event types.

## Correctness Properties

1. For any token and any sequence of uses, revocations and clock times, a
   use succeeds only when the hash matches, the token is not revoked, the
   time is before `expiresAt` and `usesLeft > 0`. (Requirements 7.1, 8.3,
   9.2)
2. For any token with `uses = n`, at most n write calls succeed, even under
   concurrent calls. (Requirements 7.1, 8.2)
3. For any API response, no token secret appears except in the 201 body of
   `POST /tokens`. (Requirements 7.1, 7.2, 7.3)
4. For any token, calls to routes other than the two run routes are
   refused. (Requirements 7.5)
5. For any table view and PII column list, `maskPiiCells` returns no
   original value of a PII column. (Requirements 2.5)
6. For any valid `ProgramForm`, `yamlToProgram(programToYaml(p))` equals p.
   (Requirements 3.2)

## Error Handling

| Condition | Behaviour | Status or event |
|---|---|---|
| Session expired in the GUI | refresh once, else redirect to hosted UI | 401 then redirect |
| Granter not an approver | no token | 403 `not_an_approver` |
| Uses or expiry out of range | no token | 400 with field name |
| Token missing, wrong, expired, revoked or used up | tool refused | MCP error `approval_required` |
| Token used for another program or tool | tool refused | MCP error `approval_required` |
| Run not awaiting approval | no change | 409 `run_not_awaiting_approval` |
| YAML does not parse in the editor | form keeps last valid state, problems shown | none |
| Upload fails in the browser | retry button, dataset stays `PENDING_UPLOAD` | none |

## Testing Strategy

- **Web unit (`vitest`, Testing Library, `msw`):** each page renders,
  calls the right route and shows errors; the form and YAML editors stay in
  sync; `maskPiiCells`; the PKCE helpers with a fake crypto.
- **Go unit:** `IssueToken`, `VerifyApproval`, the list routes, the token
  routes, and both MCP tools with fake handlers and a fake `TokenStore`.
- **Go property (`rapid`):** random sequences of issue, use, revoke and
  clock moves never accept a bad token, and never allow more than `uses`
  successes.
- **CDK assertions:** bucket public access blocked, CloudFront origin access
  control and headers policy, web app client with PKCE and no secret, CORS
  origin; `cdk-nag` clean.
- **End to end:** Playwright tests in `web/e2e/`, run by
  `make smoke STAGE=dev` with `CEAP_SMOKE_EMAIL` and its password from
  milestone 1. They upload the catalog fixture, confirm the schema, create
  catalog-fill from the template, preview, connect the webhook, approve and
  open the readout. A Go smoke test then grants a token and approves a
  review-request run through `approve_run`.
- **Faked:** the REST API with `msw` in web unit tests; DynamoDB and the
  handlers in Go unit tests.
