# Design Document: Fix broken data

## Overview

This milestone adds the Fix and Route action kinds and the data fix
program. The gaps job finds missing and short partitions of
`ds_taxi_trips`. The Fix executor reruns the Glue job
`ceap-<stage>-taxi-load` for the broken day, once per attempt, guarded by a
conditional write. An EventBridge rule on the default bus sends Glue job
state changes to result capture. When the attempts run out, the chooser
falls through to Route, which posts a signed webhook or calls a tool on
another MCP server. A dev-only webhook receiver lets the smoke test check
Route end to end.

## Architecture

```mermaid
flowchart LR
  GAPS[ceap_jobs.gaps data-fix] --> CH[internal/act/chooser]
  CH --> ARB[internal/act/arbiter job reruns]
  ARB --> FIX[internal/act/executor/fix]
  FIX --> DDB[(state table Action)]
  FIX --> GLUE[Glue ceap-stage-taxi-load]
  GLUE --> TAXI[(ds_taxi_trips)]
  GLUE --> RULE[default bus rule Glue Job State Change]
  RULE --> RES[internal/act/result]
  RES --> BUS[ResultCaptured]
  BUS --> CH
  CH --> ROUTE[internal/act/executor/route]
  ROUTE --> HOOK[signed webhook]
  ROUTE --> MCPT[target MCP server create_issue]
  SEC[(Secrets Manager)] --> ROUTE
```

## Components and Interfaces

### `programs/data-fix`

```yaml
program: data-fix
dataset: taxi_trips
subject: partition_day
gaps: gaps.sql
actions:
  - kind: fix
    job: ceap-{{stage}}-taxi-load
    max_attempts: 2
    arguments: { "--partition_day": "{{subject}}" }
  - kind: route
    mode: mcp
    server: github
    tool: create_issue
    arguments:
      title: "ds_taxi_trips {{subject}} is {{reason}}"
      body: "Rows {{rows}}, expected about {{expected_rows}}."
arbitration: { priority: 60, budget: { job_reruns_concurrent: 2, job_reruns_per_day: 10 } }
holdout: 0.05
success: time_to_fix
```

The `{{stage}}` placeholder in `job` is resolved with the API's stage; the
check in Requirement 1.4 runs after resolution and answers 422.

### `jobs/src/ceap_jobs/gaps`

```python
def find_broken_partitions(spark: SparkSession, table: str, run_day: date, window_days: int = 14) -> DataFrame: ...
def trailing_median(counts: DataFrame, days: int = 7) -> DataFrame: ...
```

### `jobs/src/ceap_jobs/ingest` and `jobs/src/ceap_jobs/data`

```python
def load_taxi_partition(spark: SparkSession, landing_uri: str, partition_day: date, table: str) -> int: ...
def generate_taxi_trips(seed: int, days: int, missing: list[int], short: list[int]) -> list[list[str]]: ...
```

`load_taxi_partition` uses Iceberg `overwritePartitions`. The table also
carries the `_ingest_day` and `_dataset_version` columns that the gaps job
reads, and the load adds them to an older table that lacks them. After each
load, `register_taxi_dataset` writes the column profiles for version 1 and
puts the `DATASET#taxi_trips` record as `READY` with a confirmed schema
(entity key and time column `partition_day`). Its `createdAt` is the first
loaded day, because a run picks the newest confirmed version created on or
before its run day, and the taxi runs use the trip days. So the gaps job, the program
draft and the GUI see the table like an uploaded dataset. The generator returns plain rows, because the Glue image has no pandas. The fixture
generator adds a 14-day taxi-shaped fixture with one missing and one short
day.

### `services/internal/act/executor/fix`

```go
type JobRunner interface {
    StartJobRun(ctx context.Context, job string, args map[string]string) (string, error)
    FindRunByAction(ctx context.Context, job, actionID string) (string, bool, error)
}

func RunFix(ctx context.Context, db AttemptStore, jobs JobRunner, a Action, now time.Time) (string, error)
func ExecuteFixes(ctx context.Context, deps Deps, run store.Run, spec program.Action) (Summary, error)
```

`RunFix` writes the attempt item `FIX#<program>#<subject>` /
`ATTEMPT#<n>` with `attribute_not_exists`. The key holds the gap, not the
run, so a later run that finds the same gap reuses the attempt. If the item
exists with a job run id, `runFix` returns that id. If it is still
`starting` after 5 minutes, it takes the attempt over with a conditional
update on `startedAt`, then calls `FindRunByAction` before it starts a run.
The attempt number is the latest attempt, or the next one when the latest
failed. The action moves to `running` with the job run id in `value`.

### `services/internal/act/executor/route`

```go
type ToolCaller interface {
    ListTools(ctx context.Context, server Server) ([]string, error)
    CallTool(ctx context.Context, server Server, tool string, args map[string]any) (ToolResult, error)
}

func DeliverGap(ctx context.Context, cfg Config, g Gap, s Senders) error
func RenderArguments(tmpl map[string]string, g Gap) map[string]any
```

`MCPClient` implements `ToolCaller` over the MCP Go SDK client with
Streamable HTTP and a bearer token. The token comes from Secrets Manager.
`RenderArguments` inserts gap fields in one pass as plain strings and never
evaluates them, so a field that holds `{{rows}}` stays as written. The
webhook mode reuses the milestone 11 signed webhook (`hold.HTTPWebhook`).

### `services/internal/act/arbiter`

```go
type BudgetStore interface {
    Reserve(ctx context.Context, r Reservation) (Outcome, error)
    Defer(ctx context.Context, a store.Action) (Outcome, error)
    Preempt(ctx context.Context, day string, keys []BudgetKey, a store.Action) (bool, error)
    Release(ctx context.Context, day string, keys []BudgetKey) error
}

func RerunKeys(spec program.Spec) []BudgetKey
```

`Release` is new: an `ADD used :-1` update with condition `used > :zero`.
Fix reserves both rerun keys; result capture releases only the running key.
A program may set lower caps, never higher ones: the caps are shared by all
programs. A fix deferred on a full key carries the reason `rerun_budget_full`.

### `services/internal/act/result`

```go
func CaptureJobState(ctx context.Context, deps JobDeps, ev GlueStateChange) (store.Result, error)
```

The Glue event carries no arguments, so `CaptureJobState` reads them with
`GetJobRun`: Fix starts each run with `--ceap_action_id` and `--ceap_run_id`.
It moves the attempt from `running` to `succeeded` or `failed` with a
conditional update, and only the caller that moves it releases the running
slot and writes the Result, so a repeated event is a no-op.

### `internal/act/chooser` fall-through

`fix.AttemptEstimator` marks a gap's Fix option as not applying
(`attempts_used`) when its latest attempt ended and `max_attempts` are
used. The chooser then picks the next action, Route. A failed attempt with
attempts left gets its next rerun on the next data-fix run, which finds the
same gap. A Fix costs 0.05 by default, below Route's 0.1, so Fix wins while
it still applies.

### `PUT /programs/{id}/actions`

The milestone 7 body gains `fix` and `route` keys next to `ask`:

```json
{ "fix": { "job": "ceap-dev-taxi-load" },
  "route": { "mode": "mcp",
    "server": { "name": "github", "url": "https://mcp.example.com/mcp", "secret": "..." },
    "allowedTools": ["create_issue"] } }
```

The response replaces `secret` with `secretSet: true` and adds `enabled`,
`reason` and the test result to each key:

```json
{ "fix": { "job": "ceap-dev-taxi-load", "enabled": true, "reason": null },
  "route": { "mode": "mcp", "secretSet": true, "enabled": true, "reason": null,
    "test": { "ok": true, "tools": 14 } } }
```

### Dev-only route `POST /test/webhook`

Created only in stages whose name is not `prod`. It checks the
`X-Ceap-Signature` header against the data-fix route secret
(`ceap/<stage>/program/data-fix/route`), returns 401 when it is wrong, and
writes the body to `s3://<artifacts>/smoke/webhooks/`. The API Lambda wraps
the generated handler with `api.WithTestWebhook`, which is a no-op in prod.

### `infra`

`ceap-<stage>-data` adds the Glue job `ceap-<stage>-taxi-load`.
`ceap-<stage>-control` adds the rule on the default bus for source
`aws.glue`, detail type `Glue Job State Change`, job names with prefix
`ceap-<stage>-`, targeting `cmd/executor`, and the test webhook route.

## Data Models

### DynamoDB

| Item | pk | sk | Fields |
|---|---|---|---|
| Fix attempt | `FIX#<program>#<subject>` | `ATTEMPT#<n>` | actionId, runId, job, jobRunId, state (`starting`, `running`, `succeeded`, `failed`), startedAt |
| Budget, running | `BUDGET#shared#job_reruns_concurrent` | `DAY#<yyyy-mm-dd>` | used, cap, ttl |
| Budget, per day | `BUDGET#shared#job_reruns_per_day` | `DAY#<yyyy-mm-dd>` | used, cap, ttl |
| Executor config | `PROGRAM#data-fix` | `EXECUTOR#fix` | job, enabled |
| Route day | `ROUTE#<program>#<subject>` | `DAY#<yyyy-mm-dd>` | actionId, ttl (written with `attribute_not_exists`) |
| Executor config | `PROGRAM#data-fix` | `EXECUTOR#route` | mode, server name and URL, secretArn, allowedTools, enabled |

Action items keep the milestone 7 key and id. The `FIX#` partition key is
new in this milestone.

### Iceberg

`ds_taxi_trips`: the taxi trip columns plus `partition_day date`
(partition). `gaps` rows for this program carry `reason`, `rows` and
`expected_rows` as a JSON object in `detail`, because the shared `gaps`
table has no program columns. The chooser copies `detail` into a route
proposal's `value`, the arbiter keeps it on the action, and the Route
executor reads it back into the gap it delivers. `outcomes` gains `time_to_fix_hours double` and
`closed_by string` (`fix`, `route`, `none`; null while the gap is open).
The outcomes job measures `time_to_fix` over 14 days: a gap closes at the
first `SUCCEEDED` `job_state` result (`fix`), or on the first later run day
whose gaps no longer hold its subject (`route` for a routed gap, else
`none`). The hours run from the action's `executed_at`, or the run day for
held-out gaps. The readout adds `timeToFix`: per arm the closed count and
the median and p90 hours, plus the counts closed by Fix, by Route, by
neither, and still open.

### Events

`ActionExecuted` with `kind: fix` or `kind: route`; `ResultCaptured` with
`jobState` for Fix and `delivered` for Route.

## Correctness Properties

1. For any number of executions of one Fix action and attempt, at most one
   Glue job run starts. (Requirements 3.2, 8.2)
2. For any partition loaded twice from the same landing file, the table
   holds the same rows as after one load. (Requirements 3.3, 8.3)
3. For any day, running reruns never exceed 2 and started reruns never
   exceed 10. (Requirements 3.4)
4. For any gap, Route is chosen only after Fix has used `max_attempts`.
   (Requirements 4.3)
5. For any day and data, the gaps job returns the same gaps on a rerun.
   (Requirements 2.3)
6. For any rendered tool call, every argument value is a string copied from
   gap fields, and the tool is in `allowedTools`. (Requirements 5.2, 5.3)

## Error Handling

| Condition | Behaviour | Status or event |
|---|---|---|
| Job name outside `ceap-<stage>-` | spec rejected | 422 `job_not_allowed` |
| Rerun budget full | gap waits for the next run | log `rerun_budget_full` |
| Glue start throttled | retry 3 times, then attempt marked failed | `ResultCaptured` failed |
| Job ends `FAILED` or `TIMEOUT` | next attempt, else Route | `ResultCaptured` |
| Tool not allowed | no call | action failed `tool_not_allowed` |
| Webhook or tool call fails | 3 retries, 1, 4 and 16 s | action failed in readout |
| Test call fails on connect | executor saved as disabled | 200 with `enabled: false` and reason |
| Wrong signature on test webhook | body dropped | 401 |

## Testing Strategy

- **Go unit:** `runFix` for new, repeated and stuck attempts;
  `routeGap` for webhook and MCP; `renderArguments`; `rerunKeys` and
  `Release`; `captureJobState` for each Glue state; the connect test
  call and the test webhook handler.
- **Go property (`rapid`):** random repeats and interleaving of one Fix
  action start at most one run per attempt; rerun counters never exceed
  their caps.
- **MCP client:** an in-memory MCP server from the MCP Go SDK exposes a fake
  `create_issue` tool; tests assert the rendered arguments.
- **Python unit and property:** `find_broken_partitions` and
  `trailing_median` on the taxi fixture; `hypothesis` checks that a double
  load equals a single load.
- **CDK assertions:** the taxi load job, the Glue state rule and its job
  name filter, the executor role allowed to start only `ceap-<stage>-*`
  jobs, and the test webhook only in non-prod stages; `cdk-nag` clean.
- **Smoke:** drop one fixture partition, run data-fix, wait for the rerun
  and the closed gap; remove one landing file, run again, and find the
  signed body under `smoke/webhooks/`.
- **Faked:** Glue, DynamoDB, Secrets Manager, HTTP and MCP in unit tests.
