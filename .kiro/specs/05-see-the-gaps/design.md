# Design Document: See the gaps

## Overview

A dry run is the first step of the run workflow, stopped before execution.
The API creates a Run item and starts the Step Functions state machine. A
Glue job runs the program's gap SQL over a snapshot of the dataset as of the
run day, applies eligibility and writes the `gaps` table. The chooser, in
the arbiter Lambda, proposes one action per eligible gap and writes the
proposals to the `actions` table with `dry_run = true`. The last step stores
the preview totals on the Run item. Nothing is executed, so no Action items
and no budget use are written.

Milestones 6 to 8 reuse the same workflow for live runs and add steps after
the chooser.

## Architecture

```mermaid
flowchart LR
  U[GUI / CLI / API] -->|POST /programs/id/preview| API[cmd/api]
  API -->|Run item| DDB[(ceap-stage-state)]
  API -->|StartExecution| SFN[ceap-stage-run]
  SFN --> GJ[Glue job ceap-stage-gaps<br/>ceap_jobs.gaps]
  GJ -->|read| DS[(ceap.ds_dataset)]
  GJ -->|read cooldown| ACT[(ceap.actions)]
  GJ -->|write| GAPS[(ceap.gaps)]
  GJ -->|GapsFound| BUS[bus ceap-stage]
  SFN --> CH[cmd/arbiter choose<br/>internal/act/chooser]
  CH -->|Athena| GAPS
  CH -->|Firehose ceap-stage-actions| ACT
  CH -->|preview totals| DDB
  CH -->|ActionsChosen| BUS
  SFN -->|RunCompleted| BUS
  U -->|GET /runs/id| API
```

## Components and Interfaces

### REST routes, added to `api/openapi.yaml`

`POST /programs/{id}/preview`

```json
{ "version": 3, "runDay": "2026-12-09" }
```

202:

```json
{ "runId": "01JF3Q8M6Y4K2T9W0B5N7C1D2E", "status": "running" }
```

`GET /runs/{id}` returns 200:

```json
{
  "runId": "01JF3Q8M6Y4K2T9W0B5N7C1D2E", "programId": "catalog-fill", "programVersion": 3, "datasetVersion": 1,
  "mode": "dry_run", "status": "succeeded", "runDay": "2026-12-09",
  "startedAt": "2026-12-09T10:00:00Z", "finishedAt": "2026-12-09T10:03:12Z",
  "preview": {
    "datasetRows": 4000, "gapsFound": 61, "subjects": 61, "eligibleGaps": 50, "eligibleSubjects": 50,
    "notEligible": { "exclude:discontinued": 11, "cooldown": 0 },
    "proposed": { "auto_fill": 50, "ask": 0, "none": 0 },
    "notes": { "executor_missing": 50 },
    "budget": [ { "key": "asks_per_owner_per_day", "proposed": 0, "cap": 20, "daysNeeded": 0 } ],
    "holdoutEstimate": 5,
    "cost": { "usd": 0.04, "glueDpuSeconds": 240, "athenaBytes": 10485760, "paidApiCalls": 0 },
    "sample": [ { "gapId": "0a1b2c3d4e5f6071", "subject": "85123A", "field": "description",
                  "eligible": true, "proposed": "auto_fill" } ]
  },
  "error": null
}
```

`internal/act/gap.StartPreview` holds the start logic behind the route: it reads
the program version, picks the run day and the dataset version, refuses a
second running dry run, stores the Run item, emits `RunStarted` and then
starts the execution named after the run id. The dataset version's ingest
day is the UTC day it was registered.

### `services/internal/platform/store`

```go
type Run struct {
    RunID, ProgramID, Mode, Status, RunDay, ErrorCode, ErrorMessage string
    ProgramVersion, DatasetVersion, DatasetRows int
    StartedAt, FinishedAt time.Time
    Preview               *Preview
}
type RunStore interface {
    PutRun(ctx context.Context, r Run) error
    GetRun(ctx context.Context, runID string) (Run, error)
    FindRunningRun(ctx context.Context, programID string, version int, mode, runDay string) (Run, bool, error)
    UpdateRunStatus(ctx context.Context, runID, status string, p *Preview, errCode, errMsg string) error
}
```

Run ids are ULIDs. `DatasetRows` is the row count of the dataset version,
copied from the Dataset item when the run starts. `UpdateRunStatus` finds
the run through `gsi1` and then updates the item under the program's key. `GetRun` uses the new GSI `gsi1` (`gsi1pk =
RUN#<runId>`, `gsi1sk = RUN`), because the Run item sits under the program's
`pk`.

### `services/internal/act/chooser`

```go
type Gap struct {
    GapID, Subject, Field, Detail string
    Eligible                      bool
}
type Estimate struct {
    Applies    bool
    Confidence float64
    Cost       float64
    Note       string
}
type Estimator interface {
    EstimateGaps(ctx context.Context, run RunRef, a program.Action, gaps []Gap) (map[string]Estimate, error)
}
type Proposal struct {
    GapID, Subject, Kind, Note string
    Confidence                 *float64
}

func ProposeActions(ctx context.Context, run RunRef, spec program.Spec, gaps []Gap, est map[string]Estimator) ([]Proposal, error)
type PreviewInput struct {
    Spec      program.Spec
    Counts    Counts
    Eligible  []Gap
    Proposals []Proposal
    Sample    []Gap
    Cost      Cost
}

func SummarizePreview(in PreviewInput) Preview
```

`ProposeActions` calls each action's estimator once per run with all
eligible gaps still open, in spec order, so a later action sees only the
gaps an earlier one did not take. A kind with no registered estimator gets
`Applies = true` and `Note = "executor_missing"` and no confidence, so the
`actions` row stores a null confidence. A gap an estimator leaves out of its
map does not apply.

`SummarizePreview` is pure and owns all preview totals. It takes `Counts`
(dataset rows, gaps, subjects and not-eligible gaps per reason) rather than
every gap, so the chooser never loads not-eligible gaps; `Sample` is the
first 20 gaps of the run by gap id. Budget lines appear for
`asks_per_owner_per_day` and `asks_per_person_per_day` (ask),
`holds_per_day` (hold) and `job_reruns_per_day` (fix) when the spec has that
kind. Days needed is the proposed count over the cap, rounded up; for a
per-person key it is the largest count for one subject over the cap. Cost
uses $0.44 per Glue DPU-hour and $5 per TB that Athena scans.

### `services/cmd/arbiter`

The arbiter Lambda gets a `choose` handler that the state machine calls with
`{ "runId": "...", "mode": "dry_run", "glue": { "executionTime", "workers",
"dpuSeconds" } }`, the last part read from the Glue task result. It reads
three things from `gaps` through Athena (workgroup from milestone 2): the
counts per reason, the eligible gaps (at most 100,001, so the limit check
needs no full read) and the first 20 gaps by id. It calls `ProposeActions`,
sends proposals to Firehose in batches of 500, stores the preview on the
Run item (status stays `running`) and emits `ActionsChosen` through
`internal/platform/bus`. Glue DPU-seconds are `dpuSeconds` when Glue reports it,
otherwise execution time times workers (G.1X is 1 DPU). Failures return an
error whose message carries the error code, for the state machine's `Fail`
step. Firehose records carry `chosen_at` as `yyyy-MM-ddTHH:mm:ss.SSSZ`. Milestone 7 adds the `arbitrate` handler
to the same Lambda.

### `jobs/src/ceap_jobs/gaps`

```python
def render_gap_sql(sql: str, snapshot_view: str, run_day: date) -> str: ...
def snapshot_dataset(spark: SparkSession, dataset: str, version: int, run_day: date) -> str: ...
def find_gaps(spark: SparkSession, sql: str, program: str, exclude: list[str]) -> DataFrame: ...
def compute_gap_id(program: str, subject: str, field: str) -> str: ...
def apply_eligibility(gaps: DataFrame, exclude: list[str], cooldown_days: int,
                      actions: DataFrame | None, run_day: date) -> DataFrame: ...
def write_gaps(gaps: DataFrame, table: str, meta: RunMeta) -> GapSummary: ...
def emit_gaps_found(events: EventSender, bus: str, meta: RunMeta, summary: GapSummary) -> None: ...
def run(argv: list[str], db: ItemReader, events: EventSender) -> GapSummary: ...
```

Job arguments: `--run_id`, `--program`, `--version`, `--dataset_version`,
`--run_day`, `--mode`, plus the defaults `--state_table` and `--bus_name`
(underscores, like the ingest jobs). `jobs/glue/gaps.py` calls `run` with
boto3 clients. The job
reads the Program item from DynamoDB to get the spec and SQL.
`snapshot_dataset` creates a temp view over `ceap.ds_<dataset>` with
`_ingest_day <= run_day` and `_dataset_version` set to the run's dataset
version. Duplicate gap ids keep the row with the smallest
`detail`. A null exclude flag counts as false, and rows with a null `subject`
or `field` are dropped.

The gap SQL runs in Spark, and Athena reads the same tables, so the templates
use only forms both engines accept: date arithmetic is
`date '{{run_day}}' - INTERVAL '365' DAY`, never Athena's 3-argument
`date_add`. Catalog fill flags a stock code when any of its rows has a blank
description, so the gaps are the ones `lookup_same_key` can fill. The fixture
generator writes `fixtures/known_gaps.json` with the gap count of each
template on its fixture; the Spark tests and the smoke test compare against
it.

`write_gaps` overwrites rows where `run_id` matches and returns the counts;
`run` then emits `GapsFound`. A Spark error while the SQL runs fails the job
with `gap_sql_error`. Cooldown counts actions executed on the run day or in
the N days before it.

### State machine `ceap-<stage>-run`

`ReadRun` (a Pass that keeps the input as variables), then `GapJob` (Glue
`startJobRun.sync`), then `Choose` (Lambda), then `Complete` (DynamoDB
`UpdateItem`) and `EmitCompleted` (EventBridge `PutEvents`). A `Catch` on
every task goes to `RecordFailure`, which sets `failed` with the error code
and message, then `EmitFailed` sends `RunCompleted` and `RunFailed` ends the
execution. The state machine timeout is 1,800 seconds. A state machine
timeout skips every `Catch`, so the tasks time out first: the gaps job and
its task at 25 minutes, `Choose` at 240 seconds (the Lambda at 180), and a
task timeout is recorded as `timeout`. The error code is the first known
code in the Glue or Lambda error message, otherwise `run_failed`. A
`Choice` after `Choose` ends dry runs; other modes fail with `run_failed`
until milestones 6 and 7 add live runs. The API starts the execution with
`{ runId, programId, programVersion, datasetVersion, runDay, mode }`.

### CLI

`ceap preview <program> [--day yyyy-mm-dd] --stage <stage>` posts the
preview, polls `GET /runs/{id}` every 5 seconds for at most 35 minutes,
reads the program version for its subject, actions and holdout, and prints
the text block from doc 03:

```text
program catalog-fill v3, dry run on online_retail v1 (4,000 rows), run day 2026-12-09
gaps found                 61 gaps, 61 stock_code values
after eligibility          50 gaps, 50 stock_code values (not eligible: 11 exclude:discontinued)
chosen action
  auto_fill (>= 0.90)      50
  ask catalog_owner        0, capped at 20 a day by asks_per_owner_per_day, 0 days
  none                     0
note                       50 proposals are executor_missing
holdout (10%)              5 stock_code values, an estimate, no action
estimated cost             $0.04 compute, 0 paid API calls
sample
  0a1b2c3d4e5f6071 85123A description auto_fill
```

A failed run prints its error code and message and exits 1.

## Data Models

Run item: `pk = PROGRAM#<id>`, `sk = RUN#<runId>`, `gsi1pk = RUN#<runId>`,
`gsi1sk = RUN`, plus the `Run` fields and `preview` as a map.

Iceberg `gaps`, partitioned by `program` and `run_day`:

| Column | Type |
|---|---|
| `run_id`, `program`, `gap_id`, `subject`, `field`, `detail` | string |
| `program_version` | int |
| `run_day` | date |
| `eligible` | boolean |
| `excluded_reason` | string, null when eligible |
| `found_at` | timestamp |

Iceberg `actions`, partitioned by `program` and day of `chosen_at`:

| Column | Type |
|---|---|
| `run_id`, `program`, `gap_id`, `subject`, `kind`, `note`, `status` | string |
| `action_id` | string, null for dry runs |
| `confidence` | double, null when unknown |
| `dry_run` | boolean |
| `chosen_at`, `executed_at` | timestamp, `executed_at` null until executed |

In dry runs `status` is `proposed`. Cooldown reads rows with `dry_run =
false` and `status = 'executed'`.

Events, all with `runId`, `programId`, `programVersion`, `mode`, `runDay`:
`RunStarted`; `GapsFound` adds `gaps`, `subjects`, `eligibleGaps`, `eligibleSubjects`;
`ActionsChosen` adds `proposed` per kind; `RunCompleted` adds `status` and
`errorCode`.

## Correctness Properties

1. For any dataset version and run day, two runs of the same program
   version give the same set of `(gap_id, eligible, excluded_reason)`.
   (Requirements 1.3, 2.3, 3.1, 7.2)
2. For any gaps, `gap_id` is unique within a run. (2.3)
3. For any preview, eligible plus not-eligible gaps equals gaps found, and
   the sum of `proposed` equals eligible gaps. (4.1, 4.2, 5.1)
4. For any dry run, no DynamoDB Action item and no Budget use item is
   written. (4.4)
5. For any eligible gap, the proposed kind is the first action in spec order
   whose estimate applies, or `none`. (4.1, 4.2)

## Error Handling

| Condition | Behaviour | Status or event |
|---|---|---|
| program or version missing | no run | 404 `program_not_found` |
| same dry run already running | return its id | 409 `run_in_progress` |
| SQL output lacks columns | job fails | run `failed`, `bad_gap_output` |
| SQL fails in Spark | job fails | run `failed`, `gap_sql_error` with the message |
| more than 100,000 eligible gaps | chooser stops | run `failed`, `too_many_gaps` |
| estimator error | chooser stops | run `failed`, `estimate_failed` |
| Firehose partial failure | retry failed records 3 times | then `failed`, `write_failed` |
| run over 30 minutes | state machine timeout | run `failed`, `timeout` |
| run id unknown | none | 404 `run_not_found` |
| no `READY` dataset version with a `CONFIRMED` schema registered on or before the run day | no run | 409 `schema_not_confirmed` |
| `RunStarted` or `StartExecution` fails | run `failed` | 500, run error `start_failed` |

## Testing Strategy

- **Unit (Go):** table tests for `ProposeActions`, `SummarizePreview`, the
  budget days math, the run store with a fake DynamoDB client, the handlers,
  the `choose` handler with fake Athena and Firehose clients, and the CLI
  text output.
- **Unit (Python):** `render_gap_sql`, `compute_gap_id`, `find_gaps` and
  `apply_eligibility` on a local Spark session over the catalog fixture,
  with `moto` for DynamoDB and EventBridge.
- **Property:** Python `hypothesis` for property 1 on generated fixture rows
  and run days; Go `rapid` for properties 3 and 5.
- **CDK assertion:** the state machine has the three steps, a catch and a
  1,800 second timeout; the Glue job uses Glue 5.0; the Firehose stream
  targets the `actions` table; GSI `gsi1` exists; `cdk-nag` passes.
- **Smoke:** a dry run of catalog-fill on the catalog fixture; the gap count
  equals the count the fixture generator records.
- **Faked:** Glue, Athena, Firehose, DynamoDB and EventBridge in unit tests.
