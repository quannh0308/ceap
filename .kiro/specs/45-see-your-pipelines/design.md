# Design: See your pipelines

## Overview

Verdict: option A. The Go package `services/internal/models/pipeline`
gains flow templates that bind each plain step to real AWS resources
and read their live state. No new package. The flows replace the
"Model health" loop on the Pipeline tab, so one piece of work appears
once.

Option A wins because CEAP's state machines are shared by all datasets.
A raw Step Functions drawing (option B) shows one generic machine, not
"this dataset's Monday campaign". The console graph (option C) cannot be
embedded.

The templates hold no copy of a flow. They hold the plain words and the
names of the AWS states behind them. Each read checks those names
against the live definition. A test checks them both ways against the
CDK code (Requirement 1, Live flows come from the real resources).

The build starts after 44c ships its `brainlearn` and `outcomescore`
workflows, so the templates bind to the post-44c shape only. The
`log_run` binding lands after milestone 39c ends.

The amendment of 2026-12-18 adds a default drawing app. It draws the
flows and a "What CEAP understood" picture per family in the README
card style, from live state, with names from the data's intent. See
"Amendment of 2026-12-18: the drawing app".

## What CEAP has today

### Flows that run for a dataset

| Flow (plain words) | Trigger | Runs in | Code |
|---|---|---|---|
| Campaign (program) | Scheduler `gap.ProgramScheduleName(stage, program)` | API claims the run; `ceap-<stage>-run` starts only after approval; execution name = run id | `services/internal/act/gap/live.go:30-80`, `schedule.go:34-56`, `sfn.go:33`, `infra/lib/run-workflow.ts:115-130` |
| Hold back as control | spec `holdout`, 0.01 to 0.5 | `Choose` state of the run | `services/internal/act/program/spec.go:33`, `rules.go:17-18` |
| New data lands | rule `ceap-<stage>-upload`; import API call; log run API call | `ceap-<stage>-ingest`, which runs `RunChecks` and `RunAnomaly` inline | `infra/lib/ingest-workflow.ts:85,99-118` |
| Rechecks the API queues | API call, no name today | `ceap-<stage>-checks` | `services/cmd/api/checks.go:64` |
| Health check on each new version | rule `ceap-<stage>-dataset-ready` | monitor gate (`ReadEvent`, `MarkReady`, `QuietTime`, `CheckCapsAndStart`), which starts the monitor Glue job from the API Lambda; then rule `ceap-<stage>-model-checked` runs the automatic rungs | `infra/lib/monitor-job.ts:45-96` |
| Status columns | after every ingest and program run, when on | status Glue job via `Jobs.StartJob`, outside the 43b gate | `services/internal/platform/api/datahome_status.go:71-89,137` |
| Monday relearn | rule `ceap-<stage>-brain-weekly`; after 44c it starts `ceap-<stage>-brainlearn` | brain Glue job | `infra/lib/brain-schedule.ts:7-19`; spec 44 design "brainlearn" (381-400) |
| First model on settle | dataset settles (44c) | `ceap-<stage>-brainlearn`, `mode: first`, 0.50 USD cap | spec 44 design 582-583, 623-626 |
| Score each version | each new version (44c) | `ceap-<stage>-outcomescore` | spec 44 design 692-694 |
| Model train and daily score | Scheduler `ceap-<stage>-train-<program>` Monday 03:00, `ceap-<stage>-score-daily` 02:00 | train machine, API Lambda | `infra/lib/ml-schedules.ts:9-10,29-34` |
| Log runs | API call | `logrunMachineName`, name starts with the dataset id | `services/internal/ingest/logrun/start.go:106` |
| Imports | API call | `importMachineName`, name starts with the dataset id | `services/internal/ingest/source/imports.go:208` |

### What the tab shows today

`web/src/pages/work/Pipeline.tsx:79-86` draws four things. The flows
change two of them:

| Section | Source | After 45 |
|---|---|---|
| How CEAP read your data (8 cards) | `pipeline.Read`, loop 1 | stays, second, in a Fold that opens when a card needs a person |
| Model health (5 cards: Monitor, Shadow inference, Gap analysis, Remedy ladder, Gate) | `pipeline.Read`, loop 2 (`loop2.go`) | removed as a section; its cards become flow steps (see "Model health becomes two flows") |
| What CEAP can do | `CapabilityTable` | stays, after the cold-start loop |
| Where a model comes from | lineage strips | stays, last |

### What the API exposes, and what is missing

| Need | Exposed today | Missing |
|---|---|---|
| Programs of a dataset | `GET /programs`, `ProgramSummary` (`api/openapi.yaml:3891`), spec in `ProgramVersion` (5325) | nothing |
| Schedule and next run | spec text; `NextRun` in Go (`act/program/schedule.go:32`) has no caller | the live schedule state from Scheduler |
| Runs and their result | `GET /programs/{id}/runs` (2223), `Run` (5660) | the running step; `costUsd` on `RunSummary` (3916) |
| Step cost | `StepCost` (5151); the run gate writes `PROGRAM#/RUN#` (`run-workflow.ts:34,164`) | cost for flows outside the gate |
| Proposals and actions | `GET /datasets/{id}/proposals` (1639), `GET /datasets/{id}/actions` (1415); both carry the action id and kind | the steps they would run |
| AWS reads | the API role may only start machines and list train runs (`infra/lib/api-access.ts:144-145`) | read-only grants (see "AWS reads and grants") |

## Designs compared

| | A. Templates in `models/pipeline`, bound to live resources (preferred) | B. Draw from Step Functions definitions | C. Embed the Step Functions console graph |
|---|---|---|---|
| Pros | plain words per dataset; covers schedules, rules, Glue jobs and Lambda steps; proposed flows use the same templates; two-way binding test stops drift; reuses the loop 2 card readers | no templates to keep; the drawing always matches the definition | no drawing code |
| Cons | 12 templates to keep, guarded by a test; one new endpoint | shared machines draw the same graph for every dataset; state names such as `ByMode` are AWS words; misses Glue-only and Lambda-only flows; no proposed flows; needs a graph layout library | the console refuses to load in a frame and needs an AWS sign-in; no customer view; no proposed flows |
| Effort (days) | 18-23 (estimate) | 11-13 plus a word map per state, which becomes option A | 1 for links only; embedding is not possible |
| Cost | AWS read calls are free; about 0 USD a month | the same | 0 |

Verdict: A. Option C becomes the console link in the engineer view
(Requirement 4, Engineer view).

## The flow templates

`services/internal/models/pipeline/flows.go` holds one template per
kind. A template is Go data: a trigger, steps, and per step a plain name,
a binding and an optional person act. `flows_read.go` holds `ReadFlows`.
The existing `Read` keeps loop 1.

Binding kinds: `SFN{machine, states}`, `Glue{job}`, `Rule{name}`,
`Schedule{name}`, `RunStatus{statuses}` (read from the run record, no
AWS call) and `Lambda{name}`.

### Every template

All machine, rule and job names use the CDK name helpers or
`ceap-<stage>-` plus the name shown. State names are from the files
cited above. The binding test owns the exact spelling.

**`campaign`**. Trigger: `Schedule{gap.ProgramScheduleName}`.

| Step | Binding | Person |
|---|---|---|
| Approve the run | `RunStatus{awaiting_approval}` | approve, link to the program's run |
| Find customers to ask | `SFN{run, ReadRun, Gaps, GapJob}` | |
| Hold back {holdout} as control | `SFN{run, Choose}` | |
| Keep to the limits | `SFN{run, Arbitrate}`; dry run: skipped | |
| Send the ask | `SFN{run, Execute, ExecuteBatch, AnyBatchFailed}`; dry run: skipped | |
| Record results | `SFN{run, Complete, Partial, EmitCompleted, EmitPartial, RefreshHome}` | |

A live run that is not approved stops in the API before any execution
exists (`live.go:40-48`). Step 1 reads `Run.status`. Steps 2 to 6 show
"Not started" until `ApproveRun` starts the workflow (`live.go:55-80`).
In a dry run `ByMode` jumps to `Complete` (`run-workflow.ts:121-124`),
so steps 4 and 5 show "Skipped in a dry run". Hidden: `ByMode`,
`UnknownMode`, `BatchFailed`, `Done`, the fail states.

**`new_data`**. Triggers: `Rule{upload}` "When you upload a file",
"When an import runs", "When a log run lands". One flow, three
trigger lines.

| Step | Binding |
|---|---|
| Read the new file | `SFN{ingest, ReadOwnerUnit, PickInput, ParseUpload, ParseImport, ParseLogs, SizeInput, CheckCeiling}` |
| Load the new version | `SFN{ingest, RunIngest, ProposeSchema, KeepSnapshots}` |
| Profile the columns | `SFN{ingest, RunProfile}` |
| Check the data | `SFN{ingest, RunChecks, RunAnomaly}` |
| Find questions to ask | `SFN{ingest, MineQuestions}` |
| Mark it ready | `SFN{ingest, MarkReady, SendDatasetReady, RefreshHome}` |
| Score each version | `SFN{outcomescore, ...}` (from 44c) |

Each 43b gate state before a job (`Ingest`, `Profile`) binds to the
same step as its job. Hidden: `RefuseCeiling`, `OverCeiling`,
`NotPending`, `RecordSchemaFailure`, `IngestFailed`, `Ready`, the
status marks.

**`recheck`**. Trigger: "When you press Check again" (API call).
Steps: "Check the data" `SFN{checks, ...}`. Shown only when a checks
execution of the dataset exists in the last 30 days.

**`health_check`** ("Check models on each new version"). Trigger:
`Rule{dataset-ready}`.

| Step | Binding | Text and counts from |
|---|---|---|
| Wait for the data to settle | `SFN{monitor gate, ReadEvent, MarkReady, QuietTime}` | |
| Check drift per model | `SFN{monitor gate, CheckCapsAndStart}`, `Glue{monitor job}` | `loop2.go` `monitor` |
| Score with a challenger | `Glue{monitor job}` | `loop2.go` `shadow` |
| Find where the error comes from | `Glue{monitor job}` | `loop2.go` `gaps` |
| Run the automatic repairs | `Rule{model-checked}`, `Lambda{api}` | `loop2.go` `remedy`, waiting rungs |

**`relearn`** ("Every Monday: relearn"). Trigger: `Rule{brain-weekly}`.
Steps: "Learn from new results" `SFN{brainlearn, ...}`, `Glue{brain
job}`; "Compare with the champion bar", text and counts from `loop2.go`
`gate`. A Learn press shows as a second trigger line, "When you press
Learn".

**`first_model`** (44c). Trigger: "When the data settles". Steps: "Find
a label", "Learn a first model (at most 0.50 USD)", "Accept it in What
CEAP learned" (person: accept). Binding: `SFN{brainlearn}` in
`mode: first`.

**`status_columns`**. Trigger: "After each new version and each campaign
run". Steps: "Write quality flag, segment, next step" `Glue{status
job}`; "Update the summary" (`RefreshHome`). Live when the setting is
on. Proposed when it is off. Never both.

**`train_score`**. Triggers: `Schedule{train-<program>}`,
`Schedule{score-daily}`. Steps: "Train the program's model", "Score new
customers".

**`log_run`**. Trigger: API call. Steps: "Copy the log files", "Read
the log lines", then the `new_data` steps. Bound after 39c ends; until
then the flow shows its title and "Being rebuilt" with no steps.

**`import`**. Trigger: API call. Steps: "Copy from the source", then the
`new_data` steps.

**`data_request`** (proposed or one-time). Steps: "Ask the data owner",
"Wait for the answer" (person: data owner), "Load the new version".
After Accept it is a live one-time flow. When the new version lands it
shows "Done" and the work goes on in `new_data`.

**`install_app`** (proposed). Steps: "Install the app", then the app's
first program as a `campaign` flow once it exists.

### Model health becomes two flows

The 5 loop 2 cards move into `health_check` (Monitor, Shadow inference,
Gap analysis, Remedy ladder) and `relearn` (Gate). Their reader
functions in `loop2.go` stay and feed the steps' text, counts and links.
`Pipeline.Production` is dropped from the response once the web reads
flows. The step table in `steps.go` keeps its loop 2 rows, because the
step names and doc links come from there.

### `ReadFlows(family)`

1. Programs of the family give `campaign` and `train_score` flows, with
   the schedule and holdout from the spec.
2. Family facts give `new_data`, `health_check`, `relearn`,
   `first_model` and, when on, `status_columns`.
3. Open proposal actions and suggested actions give proposed flows.
   They are keyed by action id, so a pair draws once. The kind map:

   | Action kind (`home/actions.go:24-27`, `predict.go:15`) | Template |
   |---|---|
   | `campaign` | `campaign` |
   | `status_columns` | `status_columns` |
   | `data_request` | `data_request` |
   | `program` | `install_app` |
   | `check`, any other | title only, no steps |

   The response keeps the first 3 by proposal rank and adds
   `moreProposed: N`.
4. Each live flow reads its trigger, definition and last 10 runs in
   parallel (see "AWS reads and grants").

### Binding check

Each read calls `DescribeStateMachine` once per machine (cached 10
seconds). A bound name that the definition lacks sets `drift: true` and
logs the name.

Two tests stop drift before deploy:

- A Go test writes every binding and hidden state to
  `services/internal/models/pipeline/testdata/bindings.json`. It fails
  when the file is stale.
- `infra/test/flows.test.ts` synthesises the stacks with
  `Template.fromStack`. It fails when a bound state, rule or job name is
  missing. It also fails when a bound machine has a state that is
  neither bound nor hidden, so a new gate or approval state cannot go
  undrawn.

Program schedules are made at run time, not in CDK. The Go test checks
that the template calls `gap.ProgramScheduleName`.

## API

One new read-only operation, `GET /families/{id}/flows`, returns `Flows`:

```yaml
/families/{id}/flows:
  get:
    operationId: getFlows
    x-ceap-right: read
    x-ceap-object: family:path.id
```

It has no `x-mcp-tool`, so the MCP server does not list it. The 41b1
guard checks it like `/families/{id}/pipeline` (`api/openapi.yaml:937-945`).

```json
{
  "id": "fin_account",
  "moreProposed": 0,
  "flows": [
    {
      "id": "campaign:review-weekly",
      "kind": "campaign",
      "state": "live",
      "title": "Weekly review campaign",
      "triggers": [{ "words": "Every Monday 09:00 UTC", "enabled": true }],
      "lastRun": { "runId": "01JF...", "at": "2026-12-15T09:00:04Z", "result": "succeeded", "words": "Sent 412 asks, held back 46", "seconds": 540, "waitedSeconds": 1260 },
      "typical": { "seconds": 510, "runs": 10, "source": "run_record" },
      "nextRun": "2026-12-22T09:00:00Z",
      "cost": { "perRunUsd": 0.04, "perMonthUsd": 0.17, "source": "gate", "estimate": false },
      "drift": false,
      "steps": [
        {
          "name": "Hold back 10% as control",
          "state": "done",
          "needs": null,
          "engineer": { "service": "stepfunctions", "resource": "ceap-dev-run", "states": ["Choose"], "execution": "arn:aws:states:REGION:ACCOUNT:execution:ceap-dev-run:01JF..." }
        }
      ]
    }
  ]
}
```

Values are invented and the ARN is a placeholder. Step `state` is one
of `done`, `running`, `failed`, `waiting_for_you`, `not_started`,
`skipped`. A failed step adds `reason` and `next` in plain words. A
proposed flow has `"state": "proposed"`, `decision` ("Accept in
Proposals") and a link. `cost.source` is `gate`, `job_run` or
`estimate`.

`engineer` is present only when the caller holds `administer` on the
dataset's owning unit. The handler checks it on the server.

A step bound to a Glue job adds `typicalSeconds`. `typical` is absent
when fewer than 3 runs succeeded. `typical.source` is `execution`,
`job_run`, `run_record` or `version_item` (see "Run times").

`RunSummary` gains `costUsd`, the sum of the run's step costs, and
`durationSeconds`, from `ApprovedAt` (or `StartedAt` for a dry run) to
`FinishedAt`. One list call then gives 30 days of cost and time. The run
record already holds the three times (`platform/store/runs.go:34`);
`RunSummary` sends only `startedAt` today (`platform/api/lists.go:136`,
`api/openapi.yaml:3916-3928`).

## Data reach

All CEAP machines are shared by every unit and dataset. `infra/lib`
sets `includeExecutionData: true` 7 times on machine logs.

- `GetExecutionHistory` runs with `includeExecutionData: false`. The
  failure `error` and `cause` still come back in that mode. Task 45.2
  proves this on dev.
- The handler keeps only executions of the requested dataset, matched
  by execution name or by the id on the version record. It then keeps
  only those whose unit (41c, `UNIT_ARG` on the run) the caller reaches.
  This happens before any field goes into the response.
- A program's `joins` (`ProgramSummary`, openapi 3891-3905) can name a
  dataset in another unit. Its name shows only when the caller can read
  it. Otherwise the step says "a joined dataset".
- The MCP role (`buildMcpStatements` in `api-access.ts`) gets none of
  the new reads.

## AWS reads and grants

The API role gains read-only actions, scoped to `ceap-<stage>-*`:

| Service | Actions | Resource |
|---|---|---|
| Step Functions | `DescribeStateMachine`, `ListExecutions` | `stateMachine:ceap-<stage>-*` |
| Step Functions | `DescribeExecution`, `GetExecutionHistory` | `execution:ceap-<stage>-*:*` |
| EventBridge Scheduler | `GetSchedule` | `schedule/default/ceap-<stage>-*` |
| EventBridge | `DescribeRule` | `rule/ceap-<stage>-*` and `rule/<ceap bus>/ceap-<stage>-*` |
| Glue | `GetJobRuns` | the status, monitor, brain and score jobs |

The grants go in `infra/lib/api-access.ts`, near line 144.

Finding a dataset's executions, with no scans:

- campaign runs: the run id is the execution name (`sfn.go:33`);
- imports and log runs: their records store the execution name at start
  (`imports.go:208`, `logrun/start.go:106`), then one `DescribeExecution`;
- checks: `checks.go:64` sets `Name` to `<id>-<version>-<unix>`, as
  imports do;
- monitor gate: `MarkReady` already calls the API Lambda
  (`monitor-job.ts:52`). Its payload adds `$states.context.Execution.Id`,
  and the API writes it on the version record. No new state;
- ingest: the upload rule starts it, so CEAP does not pick its name. A
  first state writes `$states.context.Execution.Id` on the version
  record. This is the only workflow change.

Live state comes from `GetExecutionHistory` with `reverseOrder` and a
page of 50 events. The newest `StateEntered` without a matching
`StateExited` is the running state. `TaskFailed` or `ExecutionFailed`
gives the error code.

Calls per read: about 20 for a family with 10 flows. They run in
parallel with a limit of 8. The cache is 10 seconds, so a 15-second
poll gets a fresh answer. The Step Functions quotas for this account are
not checked. Task 45.2 reads them in Service Quotas before the page
polls.

## Failure words

`CAUSE_MESSAGE` (`run-workflow.ts:36-40`) passes raw Glue and Lambda
messages through, for example `Glue.ConcurrentRunsExceededException`.
A Go map turns error codes into plain words and a next action:

| Error code | Words | Next |
|---|---|---|
| `Glue.ConcurrentRunsExceededException` | Another job of this kind was running. | CEAP tries again on the next run. |
| gate over limit (43b) | Over the {limit} USD monthly limit. | Raise the limit in Settings or wait until {date}. |
| `States.Timeout` | The step took too long. | Open the run and press Retry. |
| `RunError` codes (`api/openapi.yaml:5950`) | the existing run words | the existing next action |
| any other | This step failed. | Ask an engineer to open the engineer view. |

## Cost

- Gated flows (campaign, ingest, first model, score): the sum of the
  run's 43b `actualUsd`, or `estimateUsd` while it runs. Source `gate`.
- Flows outside the gate (health check, status columns, and the relearn
  until its brainlearn run carries a 43b record): `DPUSeconds` from Glue
  `GetJobRuns`, divided by 3,600, times `org.USDPerDPUHour` (0.44,
  `services/internal/platform/org/limits.go:15`). Source `job_run`,
  labelled "measured from the job run". The 43b record replaces it when
  one exists.
- Per month: the sum of the last 30 days of runs. With fewer than 2
  runs, the expected runs per month (from the schedule) times the
  estimate, labelled "estimate".

## Run times

Requirement 10, Run times. Verdict: the reads 45 already makes carry
the times, so run times add no new AWS call kind. The only new read is
one DynamoDB query of the dataset's version items.

| Flow | Last and typical duration from | Per-step typical from |
|---|---|---|
| When new data lands (ingest, imports, log runs) | the version items that spec 44 44a.5 writes: `flowStartedAt` to the last step's `endedAt`; `ListDatasetVersions` (`platform/store/datasets.go:159`), newest 10 | the same items, `costs.<step>.startedAt` and `endedAt` |
| Campaign | the run record, `ApprovedAt` to `FinishedAt` (`store/runs.go:34`); the wait is `ApprovedAt` minus `StartedAt` | the gaps Glue job, from `GetJobRuns` |
| Other Step Functions flows (checks, monitor gate, `brainlearn`, `outcomescore`) | `ListExecutions` `startDate` and `stopDate`, the same 10 executions the flow reads | `GetJobRuns` of the bound Glue job |
| Glue-only flows (status columns, the health check job, relearn before `brainlearn`, daily score) | `GetJobRuns` `StartedOn` and `CompletedOn`, kept to the dataset by its `--dataset_id` argument | the same run |

- Typical is the median of the last 10 runs that succeeded, so a run
  that failed early does not pull it down. With fewer than 3, there is
  no typical.
- A step that is not a Glue job shows only the last run's time, from
  the `StateEntered` and `StateExited` events of the one
  `GetExecutionHistory` read that live state already makes. Ten history
  reads per flow would add about 100 calls to the about 20 that a read
  of 10 flows makes (see "AWS reads and grants").
- Running: now minus the start. "Slower than usual" when that passes
  twice the typical time.
- Proposed flows: the first run's estimate from the same sizing the
  cost estimate uses, labelled "estimate".

Spec 44 shows one version of one dataset: each step's time, rows, cost
and estimate, and the first load. This page shows how each flow
behaves over its runs. The new data row links to the Summary fold "How
long each step took" and repeats none of its columns.

## Web

### Pipeline tab

The order on the page:

1. **Flows CEAP runs.** One row per live flow, newest activity first.
2. **Proposed flows.** At most 3 dashed rows labelled "Proposed", then
   "N more in Proposals and Actions" when there are more.
3. **How CEAP read your data.** The cold-start cards, in a Fold that
   opens when any card needs a person.
4. **What CEAP can do** and the lineage strips, as today.

The view toggle sits in the page header: a two-button group with
`aria-pressed`. It shows only when the response holds engineer fields.
It stores `ceap.pipelineView` in local storage.

### A flow row

Each flow is a `<section>` with an `<h2>` title and an `<ol>` of steps.
CSS grid draws steps left to right with CSS arrows (`aria-hidden`)
between them. A container query at an inline size of 390 px or less
turns the grid into one column with arrows pointing down. It uses the
flow area's width, because the data-home menu takes width at that size.
No graph library and no canvas.

The row header shows the triggers, last run with its duration, the
typical duration, next run and cost. Each
step card shows its name, its state chip (text and shape: check, ring,
cross, clock, dash, slash for skipped) and, when it needs a person, one
line and one link.

- Running: blue edge; a slow pulse only under
  `prefers-reduced-motion: no-preference`.
- Failed: red edge, the reason and the next action.
- Waiting for you: amber edge and "Waiting for you".
- Proposed: dashed border on the whole row.

A polite live region announces changes once per poll in one sentence,
for example "Weekly review campaign: Send the ask is running. When new
data lands: Check the data failed." The page polls every 15 seconds
while any flow runs (Requirement 5, Live state).

### Engineer view

The same cards show the AWS service icon, the resource name, the state
names and an "Open in AWS console" link per run. The web builds the link
from the execution ARN with a helper next to `buildTraceUrl`
(`web/src/config.ts:19-23`). The server sends no console URL.

The icons follow `docs/figures/build.py:1-19`. A build script downloads
the AWS Architecture Icons package, checks its SHA-256, caches it outside
the repo and writes the 7 SVGs into the web build output. No icon file is
committed. When the cache is empty and the download fails, each step
shows a plain glyph and the service name. The customer view loads no
icons.

### Fin mockup (customer view, 1,200 px)

```text
Pipeline                                        [Customer view | Engineer view]

When you upload a file, an import runs, or a log run lands · last 2026-12-16 14:02, done in 9 min · typical 8 min · 0.21 USD a run · See times per step
 [Read the new file ✓] → [Load the new version ✓] → [Profile the columns ✓] → [Check the data ✓] → [Find questions to ask ✓] → [Mark it ready ✓]

Check models on each new version · last 2026-12-16 14:20, done in 3 min · too few runs for a typical time · 0.03 USD a run, measured from the job run
 [Wait for the data to settle ✓] → [Check drift per model ✓] → [Score with a challenger ✓] → [Find where the error comes from –] → [Run the automatic repairs ✓]

Every Monday 03:00 UTC: relearn · next 2026-12-21 · last result: kept the model
 [Learn from new results ✓] → [Compare with the champion bar ✓]

PROPOSED · Fill the empty columns · waits for you: Accept in Proposals
 ┆[Ask the data owner] → [Wait for the answer] → [Load the new version]┆

PROPOSED · Write status columns on every record · Turn on in Actions
 ┆[Write quality flag, segment, next step] → [Update the summary]┆

▸ How CEAP read your data (8 steps, 1 needs you)
```

The Fin family has no program today, so it has no campaign row. Status
columns are off, so they show only as proposed. "Fill the empty
columns" and the suggested action "Ask the source owner to fill 3 row
columns" share one action id, so they draw once. Values are invented.

## Relation to other pages

| Page | Keeps | The flows show |
|---|---|---|
| Summary (spec 44, How long the load took) | one version's time per step, with rows, cost and the estimate; the first and the latest load | the new data flow's last and typical time, with a link "See times per step" |
| Actions | Turn on and Start buttons, cadence choice | the flow an action starts, with a link "Turn on in Actions" |
| Proposals | the proposal text, evidence, Accept and Reject | the steps a proposal would run, with a link "Accept in Proposals" |
| What CEAP learned | model metrics, model card, drift numbers | "Learn from new results" and "Compare with the champion bar" with a result in words and a link |
| Models, health, gaps and Remedies pages (40b, 40c) | per-model detail | the health check flow's steps, linking there |
| Program page | spec, runs list, readout, Approve | the program's flow and last result, with a link to the run |

The menu count adds waiting flow steps to `countSteps`
(`web/src/pages/data/DataHomeLayout.tsx:48-51,66`). A flow step and a
cold-start card that point at the same link target count once.

## Things to check

- The ingest first state touches `infra/lib/ingest-workflow.ts`, which
  44c also edits (settle and mining). The 45 build starts after 44c, so
  the edit goes on top of the 44c shape.
- `GetExecutionHistory` with `includeExecutionData: false` must still
  return the failure `cause`. 45.2 proves it on one failed dev run.
- The Step Functions quotas for `GetExecutionHistory` and
  `ListExecutions` are not checked for this account. 45.2 reads them.
- Spec 44 44a.5 must ship before 45 reads step times from the version
  items. Versions loaded before it have no times; the new data flow
  then shows the execution's `startDate` and `stopDate` only.
- `GetJobRuns` returns at most 200 runs per page. A job that runs for
  many datasets may need more pages to find 10 of one dataset. 45.3
  measures the pages on dev.
- `RecordSizing`, the ingest state that 44a.5 adds, needs a binding or
  a place on the hidden list.
- `PlanCube`, `HasCubePlan`, `GateCube`, `RunCube`, `CubeFailed` and
  `CubeSkipped`, the ingest states that spec 46 task 46a.2 adds for the
  cube step, need a binding or a place on the
  hidden list. `CubeFailed` means "Story not built", not a failed ingest.
- `guidance`, the action kind that spec 46 task 46d.3 adds, needs a
  template in the kind map. It must not fall to "title only, no steps".
  Its executor is the `route` kind.
- The holdout chooser is per gap. Confirm that "Hold back 10%" reads
  right when eligibility excludes rows first.

## Amendment of 2026-12-18: the drawing app

Requirements 11 to 14. Verdict: option A2. One React card renderer,
`CardDiagram`, draws both pictures: the flows of this spec and a new
"What CEAP understood" picture. A declarative default app, `drawings`,
places them as two panels. The flows design above keeps its endpoint,
templates, bindings, live state and costs. Only its drawing code moves
into the shared renderer.

Revised on 2026-12-18 after a no-context review. The picture replaces
the Summary's "What it contains" card and its cards only link (option
(a) of the review). The other option, a separate "Map" tab, was not
taken: it adds a tab and still needs the same no-repeat rule.

### How it fits the design above

| Part of 45 | Before the amendment | After |
|---|---|---|
| `GET /families/{id}/flows` | flows, steps, state, cost, times | unchanged |
| `Flows.tsx` | its own CSS grid rows and step cards | maps `Flows` to lanes and cards, then calls `CardDiagram` |
| Engineer view | 7 service icons from a build-time script | the same script also fetches 6 general resource icons |
| Pipeline tab order | flows first, then cold-start cards | unchanged, now inside the `flows` panel |
| Summary page | "What it contains": a list of tables with rows, notes, left-out tables, "See products" | "What CEAP understood": the picture, then the same notes, left-out tables and link |
| New | | `GET /families/{id}/understood`, `CardDiagram`, the `drawings` manifest |

### Designs compared

| | A2. One web renderer in the card style, a default declarative app (preferred) | B2. SVG built on the server with `build.py`'s code, shown as an image | C2. A graph layout library (for example ELK or dagre) |
|---|---|---|---|
| Pros | one style for README and app; live data; text stays HTML, so screen readers, links and focus work; container queries give the phone layout; no new AWS resource | pixel match with the README; one renderer for docs and app | handles any graph shape and crossing edges |
| Cons | the layout constants live in two languages, guarded by a test | an SVG service per request; text inside an image is not a link or a focusable control; one picture per width | new dependency; free layouts do not read left to right in lanes; a second style to keep |
| Effort (days, estimate) | 9.5-13 | 11-14 | 10-13 |
| Monthly cost | 0 USD; reads only | Lambda time per draw, under 1 USD | 0 USD |

Verdict: A2. B2 makes a picture that people cannot click. C2 breaks
the lane style the owner asked for.

### The `drawings` app

```yaml
app: drawings
version: 1.0.0
contract: 1
default: true
publisher: ceap
summary: Draws what CEAP understood about each family and the flows it runs.
costPerRun: Free. It reads CEAP's own records; no job runs.
provides:
  panels:
    - name: understood
    - name: flows
```

It is declarative, like `data-insights` (`docs/08-app-store.md`, the
default apps), and passes `ValidateManifest`
(`services/internal/platform/app/manifest.go:262-271`).
`services/internal/platform/app/catalog_test.go:32` lists every app id
and gains `drawings:declarative`. A default app is on for the whole
stage until an admin uninstalls it, which writes a `disabled` install
item (`docs/08-app-store.md:181-185`). No web code hides a panel by app
state today, so 45.10b adds the read: the web takes the install state
from `GET /apps` (`listApps`). With the app off, each panel renders its
lanes as ordered lists, the same DOM without the grid.

### `GET /families/{id}/understood`

The handler reads only records CEAP already keeps, in parallel, with a
10-second cache. It reads the story and questions blobs by their keys
(`storyKey`, `api/cube.go:127`; `askedKey`, `api/asked.go:54`). It never
calls `familyStory`, `familyQuestions`, `tellStory` or `askedOnce`,
because they run Athena when nothing is stored (`api/cube.go:147-165`,
`api/asked.go:119-145`). A missing blob gives "Not read yet". A test
passes a fake query runner that fails when it is called.

The reader is one function, `readUnderstanding(ctx, family)` in
`services/internal/platform/api/understood.go`, which returns a
`pipeline.Understanding` value: the tables, links, roles, stored story,
stored questions, findings, outside sources, labels, models and
proposals. The lanes builder in `pipeline/understood.go` takes that
value. Spec 47 builds its knowledge entries from the same value.

| Lane | Card | Links to | Source |
|---|---|---|---|
| Your data | one per table: row noun, span, rows, role | the table's details page | 44a family tables, `Family.Noun` (`home/family.go:284`), 44b roles, the profile time column |
| Your data | arrows between tables, label "by account" | | 44a links |
| What CEAP read | cube summary; story ("6 statements"); blocking findings ("2 findings block an answer"); outside data with license | the story card, Quality, the source record | 46a cube grain and stored story, checks, 46c sources |
| What CEAP can predict | label columns; models with result words | What CEAP learned | 44b.3 labels, 44c champions and model cards |
| What CEAP proposes | one count card: "3 actions, in Actions" | Actions | 46d proposals and actions |

No card carries a state chip, an action title, a button, a metric or
story text. The Summary page already shows those in StoryCard, Data
quality, Suggested actions, What CEAP learned and the top proposal
(`web/src/pages/data/Summary.tsx:44-150`). This keeps Requirement 7.5
and spec 46 Requirement 13.3.

```json
{
  "id": "nyc_yellow",
  "lanes": [
    {
      "name": "Your data",
      "cards": [
        { "id": "t:nyc_yellow", "icon": "document", "title": "Taxi rides 2011-2016", "line": "962,681,221 rides, a trip table", "badge": null, "dashed": false, "link": "/data/nyc_yellow/details/tables",
          "engineer": { "icon": "s3tables", "names": ["nyc_yellow"] } }
      ]
    },
    {
      "name": "What CEAP proposes",
      "cards": [
        { "id": "p:count", "icon": "chat", "title": "3 actions", "line": "In Actions", "badge": null, "dashed": false, "link": "/data/nyc_yellow/actions" }
      ]
    }
  ],
  "arrows": [{ "from": "t:nyc_yellow", "to": "c:cube", "label": null }]
}
```

The row count is spec 46's taxi family; the rest is invented. `engineer`
is present only with `administer` on the owning unit, as for flows.

### Names from the data's intent

`services/internal/models/pipeline/names.go` (new) makes each title:

| Thing | Title rule | Example |
|---|---|---|
| table with a calendar time | row noun, plural, capitalised, then first and last year of the time column | Taxi rides 2011-2016 |
| table with a time index (`TimeIndex`, `cube/build.go:65`) | row noun, then the index span in its unit | PaySim transfers, 744 hours |
| snapshot table, no time | row noun, then "one row each" | Telco customers, one row each |
| cube | the shape's grain words (trip: zone and hour) + "summary" | Zone and hour summary |
| label | outcome words + "label" | Fraud label |
| model | outcome words + "model", then "(weak)" when AUC < 0.65 | Tip model (weak) |
| proposals | the count + "actions" | 3 actions |
| outside data | the source name | NYC zones (TLC) |

The row noun comes from the family record (`Family.Noun`), as
`api/cube.go:191` reads it; `/families/{id}/nouns` is a write-only
`PUT`. No rule may fall back to an id. With no words yet, the title is
the dataset's display name and the line is "Not read yet". A Go test
runs the rules over the six proof families and fails on any title that
matches a table id, a column id or `^[a-z0-9_]+$`, and on an empty span.

### `CardDiagram`

`web/src/ui/CardDiagram.tsx` (new) takes lanes, cards and arrows:

- each lane is a `<section>` with an `<h3>` and an `<ol>` of cards;
- a CSS grid places cards by container query on the panel width: 3 a
  line at 790 px or more (3 x 226 + 2 x 56), 2 at 508 px or more
  (2 x 226 + 56), else 1 with arrows down;
- a card is an `<li>` with the icon (`aria-hidden`), a bold title, one
  line, a badge and a link when it has one;
- arrows are CSS pseudo elements between cards in a line and an elbow
  to the next line, as `build.py` draws them; `aria-hidden`;
- a dashed amber outline for `dashed`; the legend under the picture
  names AI, PERSON, GATE and dashed.

Four cards a line do not fit. The page is at most 1,120 px
(`web/src/styles/tokens.css:86`), and the data home takes a 208 px menu
and a gap (`web/src/styles/app.css:1432-1435`), which leaves about
888 px. Four cards need 4 x 226 + 3 x 56 = 1,072 px.

The constants match `docs/figures/build.py`: `W` 226 and `GAP` 56 on
line 61, `SUB_WRAP` 32 and `TITLE_WRAP` 18 on line 62.
`web/src/ui/CardDiagram.test.ts` parses both lines and fails when the
values differ. The layout test sets the container width (1,000, 790,
789, 508, 507 and 390 px), not the viewport.

The lane name "What CEAP can do" is already the title of the Pipeline
tab's capability fold (`web/src/pages/work/Pipeline.tsx:86`) and of a
Settings card (`web/src/pages/SettingsPage.tsx:36`), so the last lane
is "What CEAP proposes".

### Engineer view of the picture

With engineer fields, the toggle of Requirement 4 also swaps the
`understood` icons to service icons (S3 Tables for tables, Athena for
the cube, Glue for models, Step Functions for tests) and adds the
table ids and join columns to each line.

### Shared files with spec 47

45 builds first. Spec 47 edits `api/openapi.yaml`,
`infra/lib/api-access.ts` and `web/src/pages/data/Summary.tsx` after
45. 47 changes only the "What your data can answer" card of the Summary,
not "What CEAP understood". "A joined dataset" is one Go constant,
`access.JoinedDataset` (new), used by Requirement 12.7 and by spec 47,
Requirement 3.5.

## Testing

- Go: each template against fake AWS clients (awaiting approval, dry
  run, running, failed, waiting, disabled schedule, missing state name);
  the kind map, the dedup by action id and the 3-row limit; the
  engineer fields with and without `administer`; executions of another
  unit and another dataset dropped; cost from the gate, from
  `DPUSeconds` and the estimate with 0, 1 and 30 runs; the failure word
  map and its fallback; the typical time with 0, 2, 3 and 10 runs, with
  failed runs left out; a campaign wait apart from its duration;
  "slower than usual" at twice the typical time.
- Infra: `flows.test.ts`, both directions; the grants; the MCP role has
  no new read.
- Web: Vitest for each state, the toggle shown only with engineer
  fields, the menu count, the combined live region; Playwright at
  1,200 px and 390 px with axe; reduced motion.
- Dev proof: Fin and one shop family with a weekly campaign, one run
  that waits for approval and one failed run, recorded in
  `docs/12-real-data.md` with placeholder ARNs.
- Drawing app (amendment): the name rules on the six proof families
  with the no-id and empty-span test; `CardDiagram` at container widths
  1,000, 790, 789, 508, 507 and 390 px with axe; the constants test
  against both lines of `build.py`; the understood handler with a fake
  query runner that fails when called; no card with a state chip or an
  action title; the app off shows lists; a joined dataset of another
  unit draws as "A joined dataset".

## Files

- `services/internal/models/pipeline/flows.go`, `flows_read.go`,
  `flows_words.go`, `testdata/bindings.json` (new files in the existing
  package)
- `services/internal/models/pipeline/read.go`: drop `Production` once the
  web reads flows
- `services/internal/platform/api/flows.go` (new): handler, reach filter,
  `administer` check
- `services/cmd/api/checks.go`: execution name
- `services/internal/ingest/source/imports.go`,
  `services/internal/ingest/logrun/start.go`: store the execution name
- `api/openapi.yaml`: `/families/{id}/flows`, `Flows`,
  `RunSummary.costUsd`, `RunSummary.durationSeconds`
- `services/internal/platform/api/lists.go`: `durationSeconds` on
  `RunSummary`
- `services/internal/models/pipeline/flows_times.go` (new): durations
  and the median
- `infra/lib/api-access.ts`: read grants
- `infra/lib/ingest-workflow.ts`: first state writes the execution id
- `infra/lib/monitor-job.ts`: `MarkReady` payload adds the execution id
- `infra/test/flows.test.ts` (new): two-way binding check
- `web/src/pages/work/Pipeline.tsx`, `web/src/pages/work/Flows.tsx`
  (new), `web/src/pages/work/queries.ts`, `web/src/config.ts`,
  `web/src/pages/data/DataHomeLayout.tsx`, `web/src/demo/flows.ts` (new,
  placeholder ARNs), `web/scripts/aws-icons.mjs` (new, build time)
- `docs/06-gui-guide.md`, `docs/02-hld.md`, `docs/12-real-data.md`
- Amendment: `apps/drawings/app.yaml` (new),
  `services/internal/models/pipeline/understood.go` and `names.go`
  (new), `services/internal/platform/api/understood.go` (new),
  `api/openapi.yaml` (`/families/{id}/understood`, `Understood`),
  `web/src/ui/CardDiagram.tsx` and its test (new),
  `web/src/pages/data/Understood.tsx` (new), `web/scripts/aws-icons.mjs`
  (6 more icons), `services/internal/platform/app/catalog_test.go`,
  `web/src/pages/data/Summary.tsx` ("What it contains" becomes the
  `understood` panel), `web/src/lib/apps.ts` (the install state read),
  `services/internal/platform/access/` (`JoinedDataset`)


## Build notes (2026-12-19)

The build kept the design's goal and changed these details:

- The ingest workflow writes its execution id on the version item in
  the existing `MarkIngesting` update, so no state was added. Imports
  and log runs are found by `ListExecutions` with the dataset id as the
  name prefix, which they already use; checks now take a name
  `<id>-<version>-<unix>`.
- The health check reads its last run, time and cost from the monitor
  Glue job runs. `MarkReady` does not pass the gate's execution id; the
  engineer link opens the Glue run.
- The new data flow takes per-step typical times from the version items
  (spec 44 44a.5), not from `GetJobRuns`.
- Proposed flows come from the suggested actions. Building goal
  proposals writes goals, so a read-only endpoint does not call it; the
  two share action ids. `guidance` maps to the `campaign` template.
- A family's facts are cached for 60 seconds; machine definitions for
  5 minutes, rules and schedules for 1 minute, job runs for 30 seconds,
  executions and history for 10 seconds.
- The picture's links between tables show as a list, "How your tables
  link", under the lanes. `CardDiagram` draws only the arrows of a lane.
- The understood proposals card counts the suggested actions, not the
  46d business actions.
- The flows read fix of 2026-12-19: the API Lambda has 1,769 MB (one full
  vCPU) instead of 256 MB; a finished execution's history is kept for
  the life of the Lambda; a job runs refresh reads the newest 25 runs;
  facts older than 60 s are served once more while one refresh runs in
  the background, and facts older than 10 minutes are read first. On dev,
  reads 2 to 12 of 12 reads 11 s apart take 0.52 to 0.91 s. The first
  read of a family on a new Lambda instance still reads the facts first
  and takes 2.6 to 11 s.
