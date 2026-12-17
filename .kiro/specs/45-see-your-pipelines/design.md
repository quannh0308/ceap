# Design: See your pipelines

## Overview

Verdict: option A, a flow catalog in the Go API that binds each plain
step to real AWS resources and reads their live state. CEAP draws each
flow from that answer in plain words. Option A wins because CEAP's state
machines are shared by all datasets. A raw Step Functions drawing
(option B) shows one generic machine, not "this dataset's Monday
campaign". The console graph (option C) cannot be embedded.

The catalog holds no copy of a flow. It holds the plain words and the
names of the AWS states behind them. Each read checks those names
against the live definition, and a unit test checks them against the
CDK code (Requirement 1, Live flows come from the real resources).

## What CEAP has today

### Flows that run for a dataset

| Flow (plain words) | Trigger today | Runs in | Code |
|---|---|---|---|
| Weekly or daily campaign (program) | Scheduler `ceap-<stage>-program-<id>`, from the spec's `schedule` | state machine `ceap-<stage>-run`, execution name = run id | `services/internal/act/gap/schedule.go:33-56`, `services/internal/act/gap/sfn.go:33`, `infra/lib/run-workflow.ts:81,126-189` |
| Campaign cadence | `daily 09:00` or `weekly(MON) 09:00` | (sets the schedule above) | `services/internal/understand/home/start.go:17` |
| Hold back as control | spec `holdout`, 0.01 to 0.5 | chooser step of the run | `services/internal/act/program/spec.go:33`, `services/internal/act/program/rules.go:17-18` |
| New data lands | rule `ceap-<stage>-upload` | state machine `ceap-<stage>-ingest`, then `ceap-<stage>-checks` | `infra/lib/ingest-workflow.ts:85,99-100`, `infra/lib/checks-workflow.ts:29-31` |
| Health check on each new version | rule `ceap-<stage>-dataset-ready` | monitor gate machine, then rule `ceap-<stage>-model-checked` | `infra/lib/monitor-job.ts:57,76-96` |
| Status columns on each version | after every ingest and program run | Glue job started by the API | `services/internal/platform/api/datahome_status.go:71,137-138` |
| Monday relearn | rule `ceap-<stage>-brain-weekly`, Monday 03:00 UTC | API Lambda | `infra/lib/brain-schedule.ts:7-19` |
| Model train and daily score | Scheduler `ceap-<stage>-train-<program>` Monday 03:00, `ceap-<stage>-score-daily` 02:00 | train machine, API Lambda | `infra/lib/ml-schedules.ts:9-10,29-34` |
| Log runs | API call | state machine of `logrunMachineName`, execution name starts with the dataset id | `services/internal/ingest/logrun/start.go:105` |
| Imports | API call | import machine, execution name starts with the dataset id | `services/internal/ingest/source/imports.go:207` |
| Planned by spec 44 | dataset settles; Accept; each version | `ceap-<stage>-brainlearn`, `ceap-<stage>-outcomescore` | `.kiro/specs/44-data-that-reads-right/design.md` "Capped first model on settle" |

### What the API exposes, and what is missing

| Need | Exposed today | Missing |
|---|---|---|
| Programs of a dataset | `GET /programs` (`api/openapi.yaml:1956`, `ProgramSummary` at 3891), spec YAML in `ProgramVersion` (5325) | nothing |
| Schedule and next run | schedule text in the spec; `NextRun` in Go (`services/internal/act/program/schedule.go:32`) has no caller; the web has `nextRun` (`web/src/lib/schedule.ts:31`) | the live schedule state (enabled or not) from Scheduler |
| Runs and their result | `GET /programs/{id}/runs` (2223), `Run` (5660) with status, error, counts | the step that runs now; cost per run; the console link |
| Step cost | `StepCost` on a dataset version (5151); the run gate writes to `PROGRAM#/RUN#` (`infra/lib/run-workflow.ts:34,164`) | `costs` on `Run` |
| Proposals | `GET /datasets/{id}/proposals` (1639), `ProposalAction` with kind and cadence (7050) | the steps a proposal would run |
| Suggested actions | `GET /datasets/{id}/actions` (1415) | the steps an action would run |
| AWS reads | the API role may only start machines and list train runs (`infra/lib/api-access.ts:144-145`) | read-only grants (see "AWS reads and grants") |
| Rule and machine names | only in CDK | a list the API can read (the catalog) |

The current Pipeline tab is `web/src/pages/work/Pipeline.tsx:72-89`. The
menu count is `countSteps` in `web/src/pages/data/DataHomeLayout.tsx:48-51,66`.

## Designs compared

| | A. Flow catalog bound to live resources (preferred) | B. Draw from Step Functions definitions | C. Embed the Step Functions console graph |
|---|---|---|---|
| Pros | plain words per dataset; covers schedules, rules, Glue jobs and Lambda steps, not only state machines; proposed flows use the same templates; binding check stops drift | no catalog to keep; the drawing always matches the definition | no drawing code |
| Cons | a catalog of about 10 templates to keep, guarded by a test; one new endpoint | shared machines draw the same graph for every dataset; state names such as `ByMode` are AWS words; misses Glue-only and Lambda-only flows; no proposed flows; needs a graph layout library | the console refuses to load in a frame and needs an AWS sign-in; no customer view; no proposed flows |
| Effort (days) | 12.5-16.5 | 10-12 plus a word map per state, which becomes option A | 1 for links only; embedding is not possible |
| Cost | AWS read calls are free; about 0 USD a month | the same | 0 |

Verdict: A. Option C becomes the console link in the engineer view
(Requirement 4, Engineer view).

## The flow catalog

A new package `services/internal/models/flows` holds one template per
flow kind: `campaign`, `new_data`, `health_check`, `status_columns`,
`relearn`, `train_score`, `log_run`, `import`, `first_model` and
`outcome_score` (the last two from spec 44).

A template is Go data:

```text
Template{
  Kind:    "campaign",
  Trigger: Schedule{Name: "ceap-{stage}-program-{program}"},
  Steps: [
    {Name: "Find customers to ask",      Bind: SFN{"ceap-{stage}-run", ["ReadRun", "Gaps", "GapJob"]}},
    {Name: "Hold back {holdout} as control", Bind: SFN{"ceap-{stage}-run", ["Choose"]}},
    {Name: "Keep to the limits",         Bind: SFN{"ceap-{stage}-run", ["Arbitrate"]}},
    {Name: "Send the ask",               Bind: SFN{"ceap-{stage}-run", ["Execute"]}, Person: "approve" },
    {Name: "Record results",             Bind: SFN{"ceap-{stage}-run", ["Complete", "Partial", "RefreshHome"]}},
  ],
}
```

The state names come from `infra/lib/run-workflow.ts:104-261`. A step
with `Person` turns amber when the run waits for that act. For a
campaign that is the run status `awaiting_approval` (`api/openapi.yaml`,
`Run.status`).

`flows.Read(family)` builds the flow list:

1. Programs of the family give `campaign` flows, with the schedule and
   holdout from the spec.
2. Family facts give `new_data`, `health_check` and `relearn`.
   `status_columns` is live when its setting is on.
3. Open goal proposals and suggested actions that are not turned on give
   proposed flows. The action kind picks the template.
4. Each live flow reads its trigger, definition and last 10 runs (see
   "AWS reads and grants").

### Binding check

Each read calls `DescribeStateMachine` once per machine (cached 30
seconds) and checks that every bound state name exists. A missing name
sets `drift: true` on the flow and logs the name.

Two tests stop drift before deploy. A Go test writes the catalog's
bindings to `services/internal/models/flows/testdata/bindings.json` and
fails when the file is stale. A Jest test in `infra/test/flows.test.ts`
synthesises the stacks with `Template.fromStack`, as the other infra
tests do, and fails when a bound state, rule or schedule name is
missing. An infra change that renames a state fails in the same commit.

## API

One new read-only operation, `GET /families/{id}/flows`, returns
`Flows`. It goes through the 41b1 guard like every other operation, and
shows only datasets in the caller's reach.

```json
{
  "id": "fin_account",
  "flows": [
    {
      "id": "campaign:review-weekly",
      "kind": "campaign",
      "state": "live",
      "title": "Weekly review campaign",
      "trigger": { "words": "Every Monday 09:00 UTC", "enabled": true },
      "lastRun": { "runId": "01JF...", "at": "2026-12-15T09:00:04Z", "result": "succeeded", "words": "Sent 412 asks, held back 46" },
      "nextRun": "2026-12-22T09:00:00Z",
      "cost": { "perRunUsd": 0.04, "perMonthUsd": 0.17, "estimate": false },
      "drift": false,
      "steps": [
        {
          "name": "Hold back 10% as control",
          "state": "done",
          "needs": null,
          "engineer": { "service": "stepfunctions", "resource": "ceap-dev-run", "states": ["Choose"], "consoleUrl": "https://..." }
        }
      ]
    }
  ]
}
```

Values in the example are invented. Step `state` is one of `done`,
`running`, `failed`, `waiting_for_you`, `not_run`. A failed step adds
`reason` and `next` in plain words. A proposed flow has
`"state": "proposed"`, `decision` ("Accept in Proposals") and a link.

`Run` gains `costs` (a list of `StepCost`), read from the gate's run
record.

## AWS reads and grants

The API role gains read-only actions, scoped to the stage prefix
`ceap-<stage>-*`:

| Service | Actions | Resource |
|---|---|---|
| Step Functions | `DescribeStateMachine`, `ListExecutions`, `DescribeExecution`, `GetExecutionHistory` | stage state machines and their executions |
| EventBridge Scheduler | `GetSchedule` | `schedule/default/ceap-<stage>-*` |
| EventBridge | `DescribeRule` | stage rules on the default bus and the CEAP bus |
| Glue | `GetJobRuns` | the status columns job |

The grants go in `infra/lib/api-access.ts`, near line 144.

Finding a dataset's executions:

- campaign runs: the run id from `/programs/{id}/runs` is the execution
  name (`services/internal/act/gap/sfn.go:33`);
- imports and log runs: list executions and keep names that start with
  the dataset id (`imports.go:207`, `logrun/start.go:105`);
- ingest, checks and health check: their executions do not carry the
  dataset id in the name. 45.2 records the execution ARN on the dataset
  version when each machine starts (see "Things to check").

Live state comes from `GetExecutionHistory` with `reverseOrder` and a
page of 50 events. The newest `StateEntered` without a matching
`StateExited` is the running state. A `TaskFailed` or `ExecutionFailed`
gives the cause, which the existing run error words map to plain text
(`RunError`, `api/openapi.yaml:5950`).

## Cost

Per run: the sum of `actualUsd` of the run's step costs, or of
`estimateUsd` while it runs. Lambda-only flows (relearn trigger, status
columns start) show their Glue or Athena cost, which the 43b gate
already records.

Per month: the sum of the last 30 days of runs. With fewer than 2 runs,
the expected runs per month (from the schedule) times the estimate,
labelled "estimate".

## Web

### Pipeline tab

The tab title becomes "Pipeline". The order on the page:

1. **Flows CEAP runs.** One row per live flow, newest activity first.
2. **Proposed flows.** Dashed rows with the label "Proposed".
3. **How CEAP read your data.** The 40a cards, as today, in a Fold that
   opens when any card needs a person.

The view toggle sits in the page header: a two-button group with
`aria-pressed`. It stores `ceap.pipelineView` in local storage.

### A flow row

Each flow is a `<section>` with an `<h2>` title and an `<ol>` of steps.
CSS grid draws steps left to right with CSS arrows between them. At
`max-width: 390px` the grid becomes one column and the arrows point
down. No graph library and no canvas.

The row header shows the trigger, last run, next run and cost. Each
step card shows its name, its state chip (text and shape: check, ring,
cross, clock, dash) and, when it needs a person, one line and one link.

- Running: blue edge; a slow pulse only under
  `prefers-reduced-motion: no-preference`.
- Failed: red edge, the reason and the next action.
- Waiting for you: amber edge and "Waiting for you".
- Proposed: dashed border on the whole row.

A polite live region announces a change once, for example "Weekly review
campaign: Send the ask is running". The page polls every 15 seconds
while any flow runs (Requirement 5, Live state).

### Engineer view

The same cards show the AWS service icon, the resource name, the state
names and an "Open in AWS console" link per run. The icons are the
official AWS Architecture Icons SVGs, copied into `web/src/ui/aws-icons/`
with the AWS terms file. The customer view loads none of them.

### Fin mockup (customer view, 1,200 px)

```text
Pipeline                                        [Customer view | Engineer view]

When new data lands · last 2026-12-16 14:02, done · 0.21 USD a run
 [Load the new version ✓] → [Check the data ✓] → [Write status columns: not on] → [Check models ✓]

Every Monday 03:00 UTC · next 2026-12-21 · last result: kept the model
 [Learn from new results ✓] → [Compare with the current model ✓]

PROPOSED · Fill the empty columns · waits for you: Accept in Proposals
 ┆[Ask the data owner] → [Wait for the answer] → [Load the new version] → [Check the data]┆

PROPOSED · Write status columns on every record · Turn on in Actions
 ┆[Each new version] → [Write quality flag, segment, next step] → [Update the summary]┆

▸ How CEAP read your data (8 steps, 1 needs you)
```

The Fin family has no program today, so it has no campaign row. Values
are invented.

## Relation to other pages

| Page | Keeps | The flows show |
|---|---|---|
| Actions | Turn on and Start buttons, cadence choice | the flow an action starts, with a link "Turn on in Actions" |
| Proposals | the proposal text, evidence, Accept and Reject | the steps a proposal would run, with a link "Accept in Proposals" |
| What CEAP learned | model metrics, model card, drift numbers | "Relearn" and "Check models" steps with a result in words and a link |
| Program page | spec, runs list, readout | the program's flow and last result, with a link to the run |

The menu count adds waiting flow steps to `countSteps`. A flow step and
a 40a card that point at the same proposal count once, keyed by the
link target.

## Things to check

- Ingest, checks and monitor executions start from EventBridge rules,
  so CEAP does not choose their names. 45.2 adds a first state that
  writes `$$.Execution.Id` to the dataset version record. That touches
  `infra/lib/ingest-workflow.ts`, `checks-workflow.ts` and
  `monitor-job.ts`, which other milestones also edit.
- Step Functions API quotas for `GetExecutionHistory` and
  `ListExecutions` are not checked for this account. The 30-second
  cache and one call per flow keep a family with 10 flows to about 20
  calls a read.
- The AWS Architecture Icons terms allow use in diagrams. Check that a
  public repo may hold the SVG files.
- The holdout chooser is per gap. Confirm that "Hold back 10%" reads
  right when eligibility excludes rows first.

## Testing

- Go: each template against fake AWS clients (running, failed, waiting,
  disabled schedule, missing state name); the binding check against the
  synthesised CDK fixture; cost per month with 0, 1 and 30 runs.
- Web: Vitest for each state, the toggle and the menu count; Playwright
  at 1,200 px and 390 px with axe; reduced motion.
- Dev proof: Fin and one shop family with a weekly campaign, recorded in
  `docs/12-real-data.md`.

## Files

- `services/internal/models/flows/` (new): templates, read, binding check
- `services/internal/platform/api/flows.go` (new): handler
- `api/openapi.yaml`: `/families/{id}/flows`, `Flows`, `Run.costs`
- `infra/lib/api-access.ts`: read grants
- `infra/test/flows.test.ts` (new): binding check against the synthesised stacks
- `infra/lib/ingest-workflow.ts`, `checks-workflow.ts`, `monitor-job.ts`:
  execution id on the version record
- `web/src/pages/work/Pipeline.tsx`, `web/src/pages/work/Flows.tsx`
  (new), `web/src/pages/work/queries.ts`,
  `web/src/pages/data/DataHomeLayout.tsx`, `web/src/ui/aws-icons/`
  (new), `web/src/demo/flows.ts` (new)
- `docs/06-gui-guide.md`, `docs/02-hld.md`
