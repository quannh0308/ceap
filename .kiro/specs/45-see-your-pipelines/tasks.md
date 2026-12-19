# Implementation Plan: See your pipelines

Effort is in focused days. Total: 27-35.5 days (estimate). The
amendment of 2026-12-17, Run times (Requirement 10), adds 1-1.5 days in
45.3. The amendment of 2026-12-18, the drawing app (Requirements 11 to
14), adds 10-13.5 days in 45.9 to 45.13 and the proof, and takes 1 day
out of 45.5 because the shared renderer draws the flows: 9-12.5 days
net. Before it the total was 18-23 days. The review of 2026-12-18 added
0.5-1 day: the blob-only reader shared with spec 47, the install state
read, the time index and snapshot title rules, and the Summary change.

| Part | Days (estimate) |
|---|---|
| 45.1 to 45.4 and 45.6 to 45.8, as before | 15-19.5 |
| 45.5 Customer view, now on the shared renderer | 2-2.5 |
| 45.9 to 45.13 The drawing app | 9.5-13 |
| Proof of the drawing app, in 45.7 | 0.5 |
| Total | 27-35.5 |

Monthly cost: 0 USD of new resources. The flows and understood reads
are API Lambda time and AWS read calls, under 1 USD a month (estimate).

Order: 44c and 39c are built (`docs/04-implementation-plan.md`, 39c1
and 39c2 on 2026-12-17, 44c on 2026-12-18). The gate for 45.11 is spec
46's proof on six datasets, which is still open. No two tasks in one
round hand work to each other:

| Round | Tasks | Needs |
|---|---|---|
| 1 | 45.1, 45.9, 45.12, 45.6b, 45.10a | 44c, 46 shipped |
| 2 | 45.2, 45.4, 45.8, 45.11 | 45.1; 45.1c for 45.8; 45.12 and the 46 proof for 45.11 |
| 3 | 45.3, 45.13 | 45.2; 45.6b and 45.11 |
| 4 | 45.5 | 45.1b, 45.2 and 45.3 for 45.5a; 45.9a for 45.5b |
| 5 | 45.6a, 45.6c | 45.5a (the engineer fields) |
| 6 | 45.10b | 45.5, 45.6, 45.11 |
| 7 | 45.7 | all |

45.9 draws each icon slot by name with the plain glyph fallback of
45.6b, so it does not wait for the icon files.

The risk that would double it: 44c or 39c changes `ingest-workflow.ts`,
`brain-schedule.ts` or `logs-workflow.ts` again after 45.1 binds them.
Then the bindings, the two-way test and the dev proof run twice. A
second risk: `GetExecutionHistory` without execution data drops the
failure cause, and failed reasons need a second read path.

- [x] 45.1 Templates and the binding check (Requirement 1, Live flows
  come from the real resources; Requirement 7, One place for each
  thing). 3.5-4.5 days.
  - 45.1a The 12 templates in `services/internal/models/pipeline/flows.go`
    as the design spells them out, with plain step names and hidden
    states. Program schedules call `gap.ProgramScheduleName`.
  - 45.1b `ReadFlows(family)`: programs, family facts, the status
    columns setting. The loop 2 card readers feed the `health_check`
    and `relearn` steps.
  - 45.1c `testdata/bindings.json` written by a Go test, and
    `infra/test/flows.test.ts` against the synthesised stacks, checking
    both ways.
- [x] 45.2 Live state readers and data reach (Requirement 5, Live state;
  Requirement 9, Data stays inside its reach). 4-5 days.
  - 45.2a Read-only grants in `infra/lib/api-access.ts`, with execution
    ARNs, bus rules and the four Glue jobs. The MCP role gets none.
  - 45.2b Readers for Scheduler, EventBridge rules, Step Functions and
    Glue job runs. Parallel calls, a 10-second cache,
    `includeExecutionData: false`.
  - 45.2c Execution ids without scans: the checks name in
    `services/cmd/api/checks.go`; the execution name on import and log
    run records; the `MarkReady` payload; one first state in the ingest
    workflow.
  - 45.2d The reach filter by dataset and 41c unit; the joined-dataset
    rule; the `administer` check for engineer fields.
  - 45.2e The approval step from `Run.status`, dry-run skips, the
    running state, and the failure word map with its fallback.
  - 45.2f On dev: one failed run read without execution data still
    gives the cause; the Step Functions quotas read in Service Quotas.
- [x] 45.3 Cost and time per run (Requirement 8, Cost and limits;
  Requirement 10, Run times). 2.5-3.5 days.
  - 45.3a `costUsd` on `RunSummary`, from the gate's run record.
  - 45.3b `DPUSeconds` cost for the health check, status columns and the
    relearn without a 43b record, labelled "measured from the job run".
  - 45.3c Per month from 30 days of runs, or the labelled estimate.
  - 45.3d `durationSeconds` on `RunSummary` from `ApprovedAt` to
    `FinishedAt`, and the approval wait apart.
  - 45.3e `flows_times.go`: last and typical duration per flow and per
    Glue step from the version items (spec 44 44a.5), `ListExecutions`,
    `GetJobRuns` and the run record; the median of 10 succeeded runs,
    none under 3; "slower than usual"; the link to the Summary fold. On
    dev: the `GetJobRuns` pages needed to find 10 runs of one dataset.
- [x] 45.4 Proposed flows (Requirement 2, Proposed flows). 2-2.5 days.
  - 45.4a The kind map, the title-only fallback and the dedup by action
    id.
  - 45.4b At most 3 rows and "N more in Proposals and Actions".
  - 45.4c The `data_request` life after Accept, and the switch to live
    for the others.
- [x] 45.5 Customer view (Requirements 3, 6 and 7). 2-2.5 days (was
  3-3.5; the grid, arrows and container query move to 45.9).
  - 45.5a `GET /families/{id}/flows` in `api/openapi.yaml` with
    `x-ceap-right: read` and no MCP tool, the handler and the demo
    fixture `web/src/demo/flows.ts` with placeholder ARNs.
  - 45.5b `Flows.tsx`: rows, steps, state chips, `aria-hidden` arrows,
    polling, the combined live region, the 390 px container query,
    reduced motion.
  - 45.5c The Pipeline tab order; the Model health section removed; the
    menu count without double counts; links to Actions, Proposals and
    What CEAP learned.
- [x] 45.6 Engineer view (Requirement 4, Engineer view). 1.5-2 days.
  - 45.6a The toggle, shown only with engineer fields, and its stored
    choice.
  - 45.6b A build-time icon script that follows `docs/figures/build.py`:
    download, SHA-256 check, cache outside the repo, plain glyph
    fallback. No icon file in the repo.
  - 45.6c Resource and state names; the console link built in the web
    next to `buildTraceUrl`.
- [x] 45.7 Proof and docs. 1-1.5 days.
  - 45.7a On dev: Fin, and one shop family with a weekly campaign, one
    run that waits for approval and one failed run.
  - 45.7b `docs/06-gui-guide.md`, `docs/02-hld.md`,
    `docs/12-real-data.md` with placeholder ARNs; Playwright with axe at
    1,200 px and 390 px.
- [x] 45.8 The `log_run` binding, after 39c ends. 0.5 day.
  - 45.8a Bind `log_run` to the final `logs-workflow.ts` states and
    extend the two-way test.
- [x] 45.9 `CardDiagram` (Requirement 14, One card style). 3-3.5 days.
  - 45.9a Lanes, cards, badges, dashed proposed cards, labelled arrows
    and the elbow to the next line, as `docs/figures/build.py` draws
    them.
  - 45.9b 3, 2 and 1 cards a line by container width (790 px and
    508 px); ordered lists; `aria-hidden` icons and arrows; reduced
    motion; the legend.
  - 45.9c The constants test against lines 61 and 62 of `build.py`;
    Vitest and axe at container widths 1,000, 790, 789, 508, 507 and
    390 px.
- [x] 45.10 The `drawings` app (Requirement 11, A drawing app, installed
  by default). 1.25-2 days.
  - 45.10a `apps/drawings/app.yaml`, declarative, `default: true`,
    `version` and `contract: 1`, panels `understood` and `flows`; the
    catalog test and `ValidateManifest`.
  - 45.10b The `understood` panel in place of "What it contains" on the
    Summary page, keeping its notes, left-out tables and link; the
    `flows` panel on the Pipeline tab; the install state read from
    `GET /apps`; with the app off, the same lists with no grid.
- [x] 45.11 `GET /families/{id}/understood` (Requirement 12, What CEAP
  understood, per family). 3.25-4.25 days.
  - 45.11a The operation in `api/openapi.yaml` with `x-ceap-right:
    read`, no MCP tool; `readUnderstanding` with parallel reads, the
    stored blobs read by key and never the engine, and a 10-second
    cache; the test with a fake query runner that fails when called; a
    demo fixture.
  - 45.11b The four lanes from 44a, 44b, 44c, 46a, 46c and 46d records;
    link-only cards with no state chip or action title; the one count
    card in "What CEAP proposes"; AI badges; dashed proposed models and
    sources; the reach rule for joined datasets with
    `access.JoinedDataset`.
- [x] 45.12 Names from the data's intent (Requirement 13). 1.5-2.25
  days.
  - 45.12a `names.go` rules for tables (calendar time, time index,
    snapshot), cube, labels, models, the proposals count and outside
    data; the row noun from `Family.Noun`; the "Not read yet" fallback;
    the length limits.
  - 45.12b The no-id and empty-span test over the six proof families.
- [x] 45.13 Engineer view of the picture (Requirement 13.5). 0.5-1 day.
  - 45.13a Service icons, table ids and join columns behind the
    `administer` check; 6 general resource icons added to the icon
    script.
- [x] 45.7c (added to 45.7, 0.5 day) On dev: the understood picture on
  taxi, telco, card, Fin, PaySim and HDFS logs, at 1,200 px and 390 px.

Human time not counted: the owner's look at the dev page, about 0.5 day
with one fix round.
