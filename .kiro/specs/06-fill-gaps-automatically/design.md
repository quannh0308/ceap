# Design Document: Fill gaps automatically

## Overview

This milestone plugs the first real estimator into the chooser from
milestone 5 and adds the first executor. The `auto_fill` estimator for
`lookup_same_key` runs one Athena query per field over the dataset
snapshot, picks the top normalized candidate value per subject and gives it
a confidence. The same estimator runs a masked check that measures accuracy
on known values. Fills at or above `min_confidence` are proposed; the rest
fall through to the next action in spec order.

Live runs reuse the run workflow. A live run of a program version waits in
`awaiting_approval` until a person approves it once. After the chooser, a
new `Execute` step calls the executor Lambda for `auto_fill`, which writes
Action items and `results` rows. CEAP never changes the customer's dataset
table; the filled values live in `results`.

## Architecture

```mermaid
flowchart LR
  U[GUI / CLI / API] -->|POST /programs/id/runs| API[cmd/api]
  U -->|POST /runs/id/approve| API
  API -->|StartExecution| SFN[ceap-stage-run]
  SFN --> GJ[GapJob]
  GJ --> CH[Choose<br/>cmd/arbiter]
  CH --> EST[internal/act/executor/autofill<br/>Estimator + masked check]
  EST -->|Athena| DS[(ceap.ds_dataset)]
  CH -->|proposals jsonl| S3[(artifacts bucket)]
  CH --> C{mode}
  C -->|dry_run| DONE[Complete]
  C -->|live| EX[Execute auto_fill<br/>cmd/executor]
  EX --> S3
  EX -->|Action items| DDB[(ceap-stage-state)]
  EX -->|Firehose ceap-stage-results| RES[(ceap.results)]
  EX -->|ActionExecuted, ResultCaptured| BUS[bus ceap-stage]
  EX --> DONE
```

## Components and Interfaces

### Changes to `services/internal/act/chooser`

`Estimate` and `Proposal` from milestone 5 gain two fields. Existing callers
keep working, because the new fields are empty for other kinds.

```go
type Estimate struct {
    Applies             bool
    Confidence          float64
    Cost                float64
    Note, Value, Source string
}
type Proposal struct {
    GapID, Subject, Field, Kind, Note, Value, Source string
    Confidence                                       *float64
}
```

`Proposal.Confidence` stays a pointer from milestone 5, so a kind without
an estimator still has no confidence. `chooser` also holds `MaskedCheck`
and `AutofillSummary`, because `Preview` carries the `autofill` section and
`store` imports `chooser`; `autofill.MaskedCheck` is an alias.

In a live run the `choose` handler writes the proposals of each kind with
an executor (`program.KindsWithExecutor()`, today `auto_fill`) to the
artifacts bucket at `runs/<runId>/proposals/<kind>.jsonl`, also when the
list is empty, because Firehose delivery to `actions` is buffered and cannot
be read back at once. The other live proposals go to `actions` at once with
`dry_run = false` and status `skipped_no_executor`. A dry run writes every
proposal to `actions` as before and writes no proposals file.

The handler builds a new `autofill.Estimator` for each invocation, because
the estimator records the masked checks and the fell-through count that
`Summarize` turns into the `autofill` section of the preview.

### `services/internal/act/executor/autofill`

```go
type Querier interface {
    QueryRows(ctx context.Context, sql string, params []string) ([][]string, error)
}
type Candidate struct {
    Subject, TopValue  string
    TopCount, Total    int
}
type MaskedCheck struct {
    Field                            string
    Masked, Filled, Correct          int
    Accuracy, Coverage               float64
    SmallSample, BlockedLowAccuracy  bool
}

type Estimator struct {
    q        Querier
    profiles dataset.ProfileReader
    catalog  string
}

func (e Estimator) EstimateGaps(ctx context.Context, run chooser.RunRef, a program.Action, gaps []chooser.Gap) (map[string]chooser.Estimate, error)
func (e *Estimator) lookupCandidates(ctx context.Context, run chooser.RunRef, field string) (map[string]Candidate, error)
func ScoreCandidate(c Candidate) float64
func NormalizeValue(v string) string
func (e *Estimator) CheckMasked(ctx context.Context, run chooser.RunRef, field string, minConfidence float64) (MaskedCheck, error)
func ScoreMasked(field string, hidden []HiddenValue, counts map[string][]ValueCount, minConfidence float64) MaskedCheck
func ExecuteFills(ctx context.Context, run store.Run, props []chooser.Proposal, minConfidence float64, w FillWriter, now time.Time) (FillSummary, error)
```

`ScoreCandidate` returns `TopCount / (Total + 1)` rounded to 4 decimals and
capped at 0.9999 (from 20,000 rows the rounding would reach 1). A subject
with 12 candidate rows that all agree scores 0.9231. `PickTop` turns the
per-value counts of one subject into a `Candidate`, which also keeps the
top normalized value as `TopNorm`. The field name
is checked against the confirmed schema and quoted as an identifier; subject
values and the run day are query parameters.

The lookup query, per field:

```sql
SELECT subject, norm, max_by(raw, n) AS top_raw, sum(n) AS cnt
FROM (SELECT "<subject col>" AS subject, "<field>" AS raw,
             lower(trim(regexp_replace("<field>", '\s+', ' '))) AS norm, count(*) AS n
      FROM ceap.ds_<dataset>
      WHERE _ingest_day <= date(?) AND _dataset_version = ? AND trim(coalesce("<field>", '')) <> ''
      GROUP BY 1, 2, 3)
GROUP BY subject, norm
```

Go then picks the top `norm` per subject, with ties broken by sort order.
The subject filter is a subquery on `ceap.gaps` by `run_id` and `field`
instead of a long literal `IN` list. Subject and field are cast to
`varchar`, so the subject matches the string subject of `ceap.gaps`. The
field must be a column of the profile of the run's dataset version.
`chooser.RunRef` gains `DatasetID`, `SubjectColumn` and `DatasetVersion`
for this.

`CheckMasked` ranks present rows of subjects with 2 or more candidate rows
by `xxhash64` of a seed (program, field, run day), the subject, the raw
value and the row's number among identical rows,
keeps the first 1,000, and reads each sampled subject's value counts. For a
hidden row with normalized value `v`, it subtracts 1 from the count of `v`
and from the total, then scores the top value as above. One query returns
the hidden rows and the value counts of their subjects; `ScoreMasked` does
the count math in Go. A fill counts when
its score is at or above `min_confidence`, and is correct when its
normalized value equals `v`.

`EstimateGaps` runs `CheckMasked` first. If the check is blocked, every gap
of that field gets `Applies = false` and `Note = "blocked_low_accuracy"`.
Otherwise a gap applies when its score is at or above `min_confidence`, with
`Source = "lookup_same_key:<Total> rows"`.

### `services/cmd/executor`

The executor Lambda takes `{ "runId": "...", "kind": "auto_fill" }`, reads
the run, the program's `min_confidence` and the proposals file, dispatches
to `ExecuteFills`, and returns a `FillSummary`. `ExecuteFills` checks each
confidence again, writes Action items one `PutItem` each under
`attribute_not_exists(sk)` (`BatchWriteItem` takes no conditions), sends
`results` rows and `actions` rows to Firehose and emits events in batches
of 100. An id that already exists counts as done, so a retried step writes
no Action item twice. `results` rows and events are sent again on a retry;
`result_id` equals the action id, so readers drop the repeats.

```go
type FillWriter interface {
    PutActions(ctx context.Context, items []store.Action) (int, error)
    PutResults(ctx context.Context, rows []result.Row) error
    PutActionRecords(ctx context.Context, records []chooser.ActionRecord) error
    EmitBatch(ctx context.Context, detailType string, ids []string, run store.Run) error
}
```

A fill below the threshold, or with no value, gets an `actions` row with
status `below_threshold` and no Action item, so no fill below
`min_confidence` reaches the state table or `results`.

The run state machine replaces the milestone 5 `IsDryRun` choice with
`ByMode`: `dry_run` goes to `Complete`, `live` goes to `Execute` (the
executor Lambda with `{ runId, kind: "auto_fill" }`, 55 second task
timeout) and then `Complete`, and any other mode fails the run. The
executor role may read `runs/*` in the artifacts bucket, get, query and
put items in the state table, put records to `ceap-<stage>-results` and
`ceap-<stage>-actions`, and put events on the bus.

### REST routes, added to `api/openapi.yaml`

`POST /programs/{id}/runs` with `{ "version": 3, "runDay": "2026-12-09" }`
returns 201:

```json
{ "runId": "01JF3R...", "status": "awaiting_approval" }
```

`POST /runs/{id}/approve` with an empty body returns 200:

```json
{ "runId": "01JF3R...", "status": "running", "approvedBy": "user-sub", "approvedAt": "2026-12-09T11:00:00Z" }
```

The handler accepts only a Cognito user pool token whose `token_use` is
`id` or `access` and that has a `username` (or `cognito:username` on an id
token); a machine client token gets 403. `approvedBy` is the token's `sub`.
Milestone 13 adds agent approval tokens.

A run that waits for approval has no Step Functions execution yet. The
approve route moves it to `running` with a conditional update
(`status = awaiting_approval`) and then publishes `RunStarted` and starts
the execution, so a task token is not needed.

Two concurrent starts of the same program version, mode and day used to
both pass the milestone 5 `FindRunningRun` check. `store.Runs.ClaimRun`
replaces that check: one `TransactWriteItems` writes the Run item and a
lock item `pk = PROGRAM#<id>`, `sk = ACTIVE#<mode>#<version>#<runDay>` that
holds the run id, under `attribute_not_exists(sk)`. When the lock exists,
the store reads its run with a consistent read; if that run is still
`running` or `awaiting_approval` the start gets 409 `run_in_progress` with
its id, otherwise the lock is taken over with the condition
`runId = <old run id>`. Only one of many concurrent starts can win.

`GET /runs/{id}` gains:

```json
"autofill": {
  "minConfidence": 0.9, "fills": { "description": 44 }, "meanConfidence": 0.962,
  "fellThrough": 6,
  "masked": [ { "field": "description", "masked": 1000, "filled": 961, "correct": 948,
                "accuracy": 0.9865, "coverage": 0.961, "smallSample": false, "blockedLowAccuracy": false } ]
}
```

### CLI

`ceap run <program>` starts a live run, prints `awaiting_approval` with the
run id, or waits and prints the summary. `ceap approve <runId>` calls the
approve route, then waits and prints the summary. Both, and `ceap preview`,
print the line `auto_fill (>= 0.90)  44 fills, masked accuracy 0.99`, where
the accuracy is the correct fills over the fills of all masked fields.

## Data Models

Run item gains `approvedBy`, `approvedAt` and an `autofill` map (inside the
stored preview). A program version counts as approved when any of its live
runs has `approvedBy` set; `POST /programs/{id}/runs` checks this with a
query on `PROGRAM#<id>` (`store.Runs.FindApproval`) and copies that
approver and time onto the new run, so every Action item names an
approver.

Action item: `pk = RUN#<runId>`, `sk = ACTION#<actionId>`, where `actionId`
is the first 26 hex characters of SHA-256 over run id, gap id and kind.
Attributes: `programId`, `programVersion`, `gapId`, `subject`, `field`,
`kind`, `status` (`executed`), `value`, `confidence`, `source`,
`approvedBy`, `executedAt`.

Iceberg `results`, partitioned by `program` and day of `captured_at`,
through the new Firehose stream `ceap-<stage>-results`:

| Column | Type |
|---|---|
| `result_id` (equals `action_id`), `run_id`, `action_id`, `program`, `gap_id`, `subject`, `field`, `kind`, `value`, `source` | string |
| `confidence` | double |
| `captured_at` | timestamp |

The `actions` table from milestone 5 gets one row per live proposal with
`dry_run = false` and `status` `executed`, `below_threshold` or
`skipped_no_executor`.

`ActionExecuted` and `ResultCaptured` carry the run fields, `kind` and
`actionIds` (at most 100).

## Correctness Properties

1. For any candidate counts and threshold, a fill with score below
   `min_confidence` is never written. (Requirements 2.3, 2.4, 7.2)
2. For any candidate counts, `ScoreCandidate` is in [0, 1) and the same on
   every call, ties included. (1.3, 1.4)
3. For any string, `NormalizeValue(NormalizeValue(s))` equals
   `NormalizeValue(s)`. (1.2, 3.2)
4. For any retry of the `Execute` step, each action id is written at most
   once. (5.3)
5. For any masked check, `Correct <= Filled <= Masked <= 1000`. (3.1, 3.3)
6. For any live run, a status of `running` implies `approvedBy` is set on
   this run or an earlier live run of the same version. (4.1, 4.2, 4.3)

## Error Handling

| Condition | Behaviour | Status or event |
|---|---|---|
| field not in confirmed schema | no query | run `failed`, `unknown_field` |
| Athena query fails | retry twice, then stop | run `failed`, `estimate_failed` |
| masked accuracy below threshold | no fills for the field | note `blocked_low_accuracy` |
| fill below threshold at execute | skip | status `below_threshold` |
| Action id already exists | skip, count as done | none |
| Firehose partial failure | retry 3 times | then run `failed`, `write_failed` |
| approve by a machine token | refuse | 403 `approval_requires_person` |
| approve a run not waiting | refuse | 409 `not_awaiting_approval` |
| proposals file missing | stop | run `failed`, `proposals_missing` |

## Testing Strategy

- **Unit (Go):** table tests for `NormalizeValue`, `ScoreCandidate`, ties,
  the estimator with a fake `Querier`, `CheckMasked` count math,
  `ExecuteFills` with a fake `FillWriter`, the approve rules, the routes and
  the CLI lines.
- **Property (rapid):** properties 1 to 5. Property 1 generates candidate
  counts and thresholds and asserts the fake writer never sees a low fill.
- **CDK assertion:** the executor role can read the proposals prefix, write
  Action items and put records to `ceap-<stage>-results`; the state machine
  has the `Execute` step after a `Choice` on mode; `cdk-nag` passes.
- **Smoke:** approve and run catalog-fill live on the catalog fixture;
  masked accuracy is at least 0.9 and no `results` row is below 0.9.
- **Faked:** Athena, S3, DynamoDB, Firehose and EventBridge in unit tests.
