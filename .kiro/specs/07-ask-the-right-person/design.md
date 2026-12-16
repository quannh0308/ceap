# Design Document: Ask the right person

## Overview

This milestone turns a preview into real asks. A run goes through the run
workflow: find gaps, choose one action per gap, wait for approval when
needed, arbitrate budgets, execute, and capture answers. The chooser ranks
actions by expected value minus cost. The arbiter is one shared step for all
programs and enforces budgets with DynamoDB transactions. The Ask executor
sends email (SES), SMS (SNS) and signed webhooks. Answers come back through a
token link and `POST /results`. Action and result records stream into the
Iceberg tables `actions` and `results` for milestone 8.

The run workflow is the Step Functions state machine from milestone 5. This
milestone adds mode `live`, the approval gate, the arbitrate step and the
Ask branch of the executor dispatch. Dry runs keep their milestone 5 path and
skip all three. The chooser keeps the milestone 5 estimator interface and
replaces "first that applies" with "highest EV" when `choose` is
`best_value_minus_cost`. Run statuses stay lowercase as in milestone 5:
`running`, `awaiting_approval`, `succeeded`, `failed`, `rejected`.
Milestone 6 also adds live runs and approval; whichever of 6 and 7 lands
first builds both routes. This milestone adds approvers and `reject`.

Milestone 6 landed first, so the approval gate is its gate: a live run of a
program version with no approved run is stored `awaiting_approval` and its
workflow starts only when a person approves it. There is no
`waitForTaskToken` state, so no second approval mechanism exists. A reject
moves the run `awaiting_approval -> rejected` under a condition, sets
`finishedAt`, emits `RunCompleted` with status `rejected` and starts nothing.
When the ask config lists approvers, the caller's `sub` must be one of
theirs.

The live branch of the state machine is `Arbitrate` (the arbiter Lambda
with `step: arbitrate`) and then a `Map` named `Execute` over the kinds with
an executor (`auto_fill`, `ask`), one executor call per kind. The task
timeouts are gap job 1,500 s, `Choose` 240 s, `Arbitrate` 240 s and one
executor call 240 s, so the run timeout is 2,400 s. `Arbitrate` reads
`runs/<runId>/proposals/ask.jsonl`, resolves each person through the contact
source, hashes the address into the person key (HMAC with the answer token
key, so the hash is the same across programs), drops opted-out people,
reserves budgets and writes the Action items; an ask with no contact is
stored `failed` with reason `no_contact`. `ActionsArbitrated` carries
`allowed`, `deferred`, `optedOut` and `noContact`; `GapsFound` is emitted by
`Choose` with the gap counts.

## Architecture

```mermaid
flowchart LR
  CLI[ceap run] --> API[cmd/api]
  API -->|POST /programs/id/runs, once approved| SFN[run workflow]
  SFN --> GJ[Glue ceap_jobs.gaps]
  GJ --> GT[(gaps)]
  SFN --> CH[cmd/arbiter choose]
  CH --> AR[cmd/arbiter arbitrate]
  AR --> DDB[(state table BUDGET items)]
  AR --> MAP[Map over allowed actions]
  MAP --> EX[cmd/executor ask]
  EX --> SES[SES]
  EX --> SNS[SNS]
  EX --> WH[webhook]
  P[person] -->|GET /answer, POST /results| API
  API --> RES[internal/act/result]
  EX --> FHA[Firehose actions]
  RES --> FHR[Firehose results]
  FHA --> IA[(actions)]
  FHR --> IR[(results)]
  SFN --> BUS[bus ceap-stage]
```

## Components and Interfaces

### `services/internal/act/chooser`

```go
type Option struct {
    Kind      string
    PSuccess  float64
    Cost      float64
    EV        float64
    Available bool
    Reason    string
}

type Choice struct {
    Index      int
    Chosen     Option
    Considered []Option
}

func expectedValue(a program.Action, est Estimate, estimated bool) (pSuccess, ev float64)
func rankGaps(gaps []Gap) []Gap
func ChooseAction(options []Option) Choice
func ProposeActions(ctx context.Context, run RunRef, spec program.Spec, gaps []Gap,
    est map[string]Estimator, enabled ExecutorSet) ([]Proposal, error)
```

`Estimate` is the milestone 5 estimator output (applies, confidence, cost).
`ProposeActions` builds one `Option` per declared action and gap, and
`ChooseAction` picks the highest EV above 0 (first in spec order on a tie),
or kind `none`. Each `Proposal` carries its `Choice`.
`ExecutorSet` reports which kinds and channels are enabled.

### `services/internal/act/arbiter`

```go
type BudgetStore interface {
    Reserve(ctx context.Context, r Reservation) (Outcome, error)
    Defer(ctx context.Context, a store.Action) (Outcome, error)
}

type BudgetKey struct {
    PK  string
    Cap int
}

type Reservation struct {
    Day    string
    Keys   []BudgetKey
    Action store.Action
}

func ArbitrateBatch(ctx context.Context, s BudgetStore, day string, actions []Pending) ([]Decision, error)
func DropOptedOut(actions []Pending, optedOut map[string]bool) (kept []Pending, dropped int)
func budgetKeys(p *Pending) []BudgetKey
```

`Reserve` is one `TransactWriteItems` call: an `ADD used :1` update per key
with condition `attribute_not_exists(used) OR used < :cap`, plus a put of
the Action item with status `allowed` under `attribute_not_exists(sk)`. So a
rerun of the step for the same action changes no counter. A cancelled
transaction returns the first key whose condition failed, or `Exists` with
the stored status when the Action item is already there. A
`TransactionConflict` is retried 3 times; then, or when a key is full,
`Defer` puts the Action item with status `deferred` and the full key.

The shared person key `BUDGET#shared#person:<personKey>` applies to asks
on `email`, `sms` and `push`. A webhook reaches a system owner, not a
person, so it counts only against the per-program owner key
`BUDGET#<program>#owner:<personKey>`, which applies when the program
declares `asks_per_owner_per_day`. Caps are the declared numbers rounded
down.

### `services/internal/act/executor/ask`

```go
type Sender interface {
    SendEmail(ctx context.Context, m EmailMessage) (string, error)
    PublishSMS(ctx context.Context, phone, text string) (string, error)
    PostWebhook(ctx context.Context, url string, secret []byte, body []byte) (int, error)
}

func ExecuteAsks(ctx context.Context, deps Deps, run store.Run, cfg store.ExecutorConfig) (Summary, error)
func renderAsk(tpl *template.Template, a store.Action, links AnswerLinks) (string, error)
func SignWebhook(secret []byte, ts int64, body []byte) string
```

`Deps` holds the `Sender`, an `ActionStore`, a `ContactReader` (one Athena
query per channel that joins the run's gaps to the contacts dataset), a
`RecordSink` (Firehose), the bus publisher and the answer link builder.
`ExecuteAsks` lists the run's `allowed` asks and, for each, moves the
Action item `allowed -> sending` under a condition before it sends, then
`sending -> executed | failed`. A second invocation finds no `allowed` item,
so it sends nothing; an item left in `sending` by a crash is never resent.
`cmd/executor` dispatches by `kind` to `ExecuteAsks`.

### `services/internal/act/result`

```go
func SignToken(key []byte, runID, actionID string, expires time.Time) string
func VerifyToken(key []byte, token string, now time.Time) (Claims, error)
func CaptureResult(ctx context.Context, deps Deps, in ResultInput) (Captured, error)
```

The token is `base64url(runID|actionID|expiryUnix|kid).base64url(hmac)`; the
run id is in the claims because the Action item key starts with it. The key
is in Secrets Manager at `ceap/<stage>/answer-token-key`, generated by CDK,
and the API reads it once at start. The result id equals the action id, so
a retried answer writes the same item.

### REST routes

`PUT /programs/{id}/actions`

```json
{ "ask": {
    "channels": {
      "email": { "from": "asks@shop.example", "contacts": { "dataset": "olist-customers", "key": "customer_id", "address": "email" } },
      "webhook": { "url": "https://hooks.example/catalog", "secret": "..." } },
    "approvers": ["mia"] } }
```

Response: the same shape with `secret` replaced by `secretSet: true` and each
channel carrying `enabled` and `reason`.

`contacts.key` names the contacts column that holds the program subject and
`contacts.address` the column with the email address or phone number; both
must match `^[a-z_][a-z0-9_]{0,63}$`. A channel also carries its message
template as `subject` and `body` (Go `text/template` over `.Subject`,
`.Field`, `.Program`, `.AnswerURL` and `.OptOutURL`); a default template
applies when they are empty, and `programs/<name>/templates/` holds the
files the CLI and the smoke test send. The `email` test reads the SES
identity of the `from` domain, the `sms` test reads the SNS topic in
`topicArn` (sends go to the contact's phone number), and `push` is stored
disabled with the reason `push has no sender yet`. Approvers are user pool
usernames; the config also stores their `sub`, which is what the approve
route compares with the caller.

`POST /programs/{id}/runs` with `{ "version": 3 }` returns
`201 { "runId": "01JF...", "status": "running" | "awaiting_approval" }`.

`POST /runs/{id}/approve` with `{ "decision": "approve" | "reject", "comment": "" }`
returns `200 { "runId": "...", "status": "running", "approvedBy": "mia" }`.

`GET /runs/{id}` returns the milestone 5 run fields plus, for a live run,
`"counts": { "gaps", "none", "allowed", "deferred", "executed", "failed", "answered" }`;
`gaps` and `none` come from the stored preview, the rest from one query over
the run's Action and Result items (`sending` counts as `allowed`).

`GET /answer?token=<t>` returns `text/html`. It needs no Cognito token.

`POST /results` with `{ "token": "...", "kind": "answer" | "opt_out", "answer": "5", "scope": "program" | "all" }`
returns `201 { "resultId": "...", "actionId": "..." }`. It accepts a form
body from the answer page and JSON from other callers.

### CLI and infra

- `cmd/ceap`: `ceap run start <program> [--version n]`, `ceap run approve <runId> [--reject]`,
  `ceap run status <runId>`. They replace milestone 6's `ceap run <program>`
  and `ceap approve <runId>`.
- `programs/review-request/templates/` holds `email-subject.txt` and
  `email-body.txt`; `fixtures/olist_contacts.csv` maps each Olist order to a
  `success+<n>@simulator.amazonses.com` address, made by the fixture
  generator.
- `ceap-<stage>-control`: the run state machine changes, the arbiter and
  executor Lambdas, routes above, the SES configuration set
  `ceap-<stage>-asks`.
- `ceap-<stage>-data`: the milestone 5 `actions` stream gains the live
  columns. The `results` stream comes from milestone 6, or is added here
  as `ceap-<stage>-results` if milestone 6 is not built yet.

## Data Models

### DynamoDB items

| Item | pk | sk | Fields |
|---|---|---|---|
| Executor config | `PROGRAM#<id>` | `EXECUTOR#ask` | channels, approvers, enabled, reason, updatedAt |
| Run | `PROGRAM#<id>` | `RUN#<runId>` | version, status, taskToken, approvedBy, approvedAt, counts |
| Action | `RUN#<runId>` | `ACTION#<actionId>` | gapId, subject, kind, status, pSuccess, cost, ev, considered, personKey, channel, reason (the full budget key or the failure reason), attempts, executedAt |
| Result | `RUN#<runId>` | `ACTION#<actionId>#RESULT` | resultId, kind, answer, source, capturedAt |
| Budget use | `BUDGET#shared#person:<hash>` or `BUDGET#<program>#owner:<key>` | `DAY#<yyyy-mm-dd>` | used, cap, ttl (8 days) |
| Opt-out | `OPTOUT#<personHash>` | `PROGRAM#<id>` or `ALL` | createdAt, actionId |

`actionId` is `sha256(runId|gapId|kind)` cut to 26 characters, so a retried
step writes the same item. `personKey` is the SHA-256 of the contact key
with a per-stage salt; addresses are never stored on Action items. Status
moves `chosen -> allowed | deferred | no_action`, then `allowed -> executed | failed`. Status `executed` matches milestones 5 and 6, so the
milestone 5 cooldown also counts sent asks.

### Iceberg

`actions` keeps its milestone 5 columns and gains `p_success`, `cost`,
`ev` (double) and `person_key` (string), all nullable for dry-run rows.

`results` keeps its milestone 6 columns, with `confidence` now optional.
An answer row has `kind` `ask`, the answer in `value`, `source` `person`
and a null `confidence`. The `results` stream came from milestone 6.

### Events

```json
{ "source": "ceap", "detail-type": "ActionsArbitrated",
  "detail": { "runId": "01JF...", "programId": "review-request", "allowed": 412, "deferred": 88 } }
```

`ActionExecuted` carries `runId`, `actionId`, `kind`, `status`.
`ResultCaptured` carries `runId`, `actionId`, `resultId`, `kind`.

## Correctness Properties

1. For any caps and any interleaving of concurrent `Reserve` calls, every
   budget counter stays at or below its cap. (Requirements 3.2, 3.3, 3.5)
2. For any action, `Reserve` either increments all its keys or none.
   (Requirements 3.2, 3.3)
3. For any gap and enabled set, the chosen action has the highest EV among
   available options, and no action with EV at or below 0 is chosen.
   (Requirements 2.1, 2.2, 2.3)
4. For any number of executor invocations for one action id, at most one
   message is sent. (Requirements 5.2)
5. For any sequence of results for one action, exactly one result is stored
   and it is the first. (Requirements 6.2, 6.4)
6. For any token with one byte changed, `VerifyToken` returns an error.
   (Requirements 6.3)
7. For any opted-out person, no action for that person reaches the arbiter.
   (Requirements 3.6, 6.5)

## Error Handling

| Condition | Behaviour | Status or event |
|---|---|---|
| Channel test call fails | channel stored disabled with reason | 200, `enabled: false` |
| Unknown approver | config not stored | 400 `unknown_approver` |
| Live run started while one is running for the program | second start refused | 409 `run_in_progress` |
| Caller is not a pool user | no change | 403 `approval_requires_person` |
| Approver not in the config list | no change | 403 `not_an_approver` |
| Run not awaiting approval | no change | 409 `not_awaiting_approval` |
| Budget key full | action deferred | `ActionsArbitrated` counts |
| Transaction conflict on reserve | retried up to 3 times, then deferred | `deferred`, reason `contention` |
| SES throttle, 429 or 5xx | 3 retries with backoff, then failed | `ActionExecuted` `failed` |
| Webhook 4xx except 429 | failed, no retry | `ActionExecuted` `failed` |
| Contact not found | failed, no send | `failed`, reason `no_contact` |
| Bad token signature | no result | 401 `invalid_token` |
| Expired token | no result | 410 `token_expired` |
| Second answer | first kept | 409 `already_answered` |
| Firehose put fails | retried by the SDK, then run step fails | Step Functions retry |

## Testing Strategy

- **Go unit:** table tests for `expectedValue`, `ChooseAction`,
  `budgetKeys`, `ArbitrateBatch` ordering, `renderAsk`, `signWebhook`,
  `SignToken` and `VerifyToken`, `CaptureResult`, each handler and each CLI
  command. Fakes for `BudgetStore`, `Sender`, `ActionStore`, `RecordSink`
  and the workflow client.
- **Go property (`rapid`):** properties 1 and 2 run against an in-memory
  `BudgetStore` that applies the same condition with a mutex and random
  goroutine interleavings; properties 3 to 7 on generated gaps, actions,
  invocations and tokens.
- **CDK assertions:** the state machine has `Arbitrate` and the Map state, the `results` Firehose stream with the
  Iceberg destination, `GET /answer` and `POST /results` without the JWT authorizer,
  least-privilege SES and SNS policies, and `cdk-nag` clean.
- **Smoke:** `make smoke STAGE=dev SCENARIO=ask` (with `CEAP_SMOKE_SENDER`,
  an address on a verified SES identity) connects review request
  with contacts at `success+<n>@simulator.amazonses.com`, starts and approves a
  run, waits for `succeeded` (at most 10 minutes), checks `executed` equals
  `min(gaps, cap)`, posts one answer with a token and queries `results`.
- **Faked:** every AWS client and HTTP in unit tests; real AWS only in smoke.
