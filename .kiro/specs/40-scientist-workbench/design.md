# Design: Scientist workbench

## Overview

The workbench draws the two loops an applied scientist runs, and it
adds the backend for the steps of loop 2 that CEAP lacks. One rule
holds in every part: a number comes from a pin, and the language model
only words text under the number guard.

| Part | New | Builds on | Main code |
|---|---|---|---|
| 40a | pipeline step table, pins, lineage, new menu | brief (37), recipe (38), facts (33), home (35) | `services/internal/pipeline`, `services/internal/pin`, `web/src/pages/work/` |
| 40b | reference distributions, monitor job, shadow inference, model health view | brain job (36), trust (38), drift (25) | `jobs/src/ceap_jobs/monitor`, `jobs/glue/monitor.py`, `services/internal/health` |
| 40c | slice error analysis, remedy ladder, rung gates, roll back | monitor (40b), judge (36), registry (10) | `jobs/src/ceap_jobs/remedy`, `services/internal/remedy` |
| 40d | memos, reports, portfolio, audit trail | proposals (37), readout (8), number guard (33) | `services/internal/memo`, `services/internal/report`, `services/internal/audit` |

The mockup is `docs/mockups/workbench.html`.

## Part 40a: Pipeline view, lineage and the new menu

### Step table

`services/internal/pipeline/steps.go` holds one row per step. The row
names the capability state, the milestone that adds the missing half,
the link and the function that reads the run state. A new milestone
changes one row.

| Loop | Step | Capability | Counts read from | Link | Missing half |
|---|---|---|---|---|---|
| 1 | 0 Problem framing | partial | goals, claims (`GOALS#`, `CLAIMS#`) | Brief | cost of error per goal: planned, no milestone yet |
| 1 | 1 Ingest and parse | partial | tables READY, rows, versions | Tables and links | log template mining: 39c |
| 1 | 2 EDA | built | profiled columns, Data health findings | Quality | |
| 1 | 3 Clean and resolve | partial | quality issues, status columns | Quality | entity resolution: 39b; personal data masking: 39a |
| 1 | 4 Insights | built | mined facts, questions answered | Summary | |
| 1 | 5 Label and features | built | outcomes, examples, label checks passed | What CEAP learned | |
| 1 | 6 Baseline vs model | built | champion models, rule decides, rejected | What CEAP learned | |
| 1 | 7 Decision policy | partial | actions ranked by expected outcomes, holdout share | Actions | uplift model: planned, no milestone yet |
| 2 | 1 Monitor | partial, built by 40b | features drifted, label delay | Model health | brain path drift: 40b |
| 2 | 2 Shadow inference | missing, built by 40b | shadow runs, records scored | Model health | 40b |
| 2 | 3 Gap analysis | missing, built by 40c | top slice, top feature | Where the error comes from | 40c |
| 2 | 4 Remedy ladder | partial, built by 40c | current rung, last run | Model health | rungs 1 to 3 automatic: 40c |
| 2 | 5 Gate | built | champion bar, online check | Model health | online check for brain models: 40c |

The capability of a step moves to `built` in the same commit that
builds it. A test fails when a `missing` row names a milestone that the
plan marks built.

Run states: `done` (the step ran and its output exists), `attention`
(it ran and found a problem, for example a model in `failed_checks`),
`not_run`, `failed` (the last job failed) and `blocked` (an earlier step
is not done).

### Pins

`PIN#<sha256>` / `V#1` in the state table. The hash covers the SQL
text, the dataset ids, versions and snapshot ids. Fields: `sql`,
`reads` (`dataset`, `version`, `snapshot`), `queryId`, `ranAt`,
`result` (at most 100 rows, else the first 100 and a row count),
`cost`. A pin is written once with a condition that it does not exist.

`pin.Run(ctx, sql, reads)` replaces the direct Athena calls in the
places that feed the workbench: home numbers, products and customers
rollups, facts, readouts and the monitor. Each API value that the
workbench shows gets the shape `{value, pin}`. Old fields stay, so
39a and 37 code keeps working; new fields end in `Pin`.

`GET /pins/{id}` returns the pin. `POST /pins/{id}/rerun` runs the
same SQL read-only, with `FOR VERSION AS OF` each snapshot, through the
milestone 27 read-only validator, and returns `same` or the new result.
It counts against the account's Athena budget.

Numbers in the brain state (AUC, gains, calibration error) come from
the Glue job, not from SQL. Their pin kind is `job`: it stores the job
run id, the recipe id and the snapshot ids, and **Run again** is
replaced by "Train again from this recipe" (milestone 38).

### Lineage

`GET /lineage?model=<ref>` or `?action=<id>` returns nodes and edges:

- source: each `recipe.data` entry (dataset, version, snapshot);
- features: `recipe.features`;
- model: model ref and version, state and decider;
- action: each action whose decider is this model (milestone 36
  "Used by"), with its last run and its readout when one exists.

The strip is a horizontal row of nodes at 1280 px and a vertical list
at 390 px.

### Menu

```text
Home        what needs you; View as Scientist | Leader
Data        families; inside a family: Pipeline, Proposals, Brief,
            Summary, Products, Customers, Quality, Actions,
            What CEAP learned, Details
Models      portfolio; inside a model: Health, Where the error comes
            from, Remedies, Recipe, Lineage
Programs    Proposals (all families), Programs, Runs, Audit trail
Reports     Memos, Reports
Apps        as today
Settings    gear
```

`web/src/ui/AppShell.tsx` gets the six places and the badges. The
**Go to** search reads `GET /search?q=` (datasets, models, programs,
memos, reports by name, at most 20 hits). `/settings/models` and
`/models` (old redirect) both open the portfolio.

The family menu adds **Pipeline** as its first entry. It is one line in
`DataHomeLayout.tsx` and one route in `App.tsx`.

## Part 40b: Model health and shadow inference

### Model reference

One id for both paths: `brain:<family>:<outcome>` and
`program:<program>`. `services/internal/health/ref.go` parses it and
reads the registry of either path.

### Reference distributions

At train time the brain job (`jobs/glue/brain.py`) and the evaluate job
(`train/job.py`) call `monitor.build_reference(examples, scores)`:

- numeric features: 10 quantile bin edges from the train split and the
  share of train rows per bin, plus the missing share;
- categorical features: top 20 values plus "other", with shares;
- chances: 10 quantile bins of the calibrated chances on the test set.

It is saved as `REF#<model>` / `V#<n>` next to the recipe. A version
without a reference cannot be monitored, and its page says so.

### Monitor job

`ceap-<stage>-monitor` is a Glue job (`jobs/glue/monitor.py`, code in
`jobs/src/ceap_jobs/monitor/`). EventBridge starts it on the existing
`DatasetReady` event, once per family, after a 15-minute quiet time so
that a family load of 5 tables starts one run. The response model path
keeps its weekly schedule and calls the same functions.

Per model the job:

1. builds today's records with `build_scoring` (brain) or the features
   job output (response model path);
2. computes PSI per feature against the reference bins, with a floor of
   0.0001 on each share so the log is defined; the KS statistic per
   numeric feature from the raw values against a 20,000-row sample of
   the train split saved with the reference; PSI of the chances; the
   missing share;
3. joins new labels: examples whose label time is after the model's
   test set end. It computes AUC, top-10% gain over the rule and the
   calibration error with 1,000 bootstrap draws (seed 7), the same code
   as `trust/intervals.py`;
4. counts label delay: the newest label time, the predictions that wait
   for a label, the horizon;
5. writes `HEALTH#<model>` / `T#<data version>` with all of the above
   and the pins, and raises `ModelDrifted` when any feature is
   `drifted`.

### Shadow inference

Also in the monitor job, before step 3. The challenger is the newest
version of the outcome with `failed_checks` false that is not the
champion. Scores go to `shadow_<family>_<outcome>` (Iceberg,
partitioned by `data_version`), with `champion_version`,
`challenger_version`, `champion_chance`, `challenger_chance` and
`decider` (`model` or `rule`). When the rule decides, the champion
column holds the band rate.

Only the monitor and the slice job read shadow tables. The infra test
checks that no action role and no program SQL validator allows a table
name that starts with `shadow_`.

Cost: the job records its Glue DPU seconds. At $0.44 per DPU-hour, the
199-second brain learn on 2 DPU is about $0.05; the monitor is planned
to cost less, as it trains nothing (estimate, to be measured in task
40b.5). `SHADOWCOST#<family>` / `M#<yyyy-mm>` sums the month; at the
cap the job skips shadow scoring and writes `shadowSkipped: "cap"`.

### Model health API and view

- `GET /models` lists refs with health (portfolio, 40d uses it).
- `GET /models/{ref}/health?from=&to=` returns the newest health
  record, the series of champion vs challenger points and the loop 2
  step states.
- `GET /models/{ref}/drift` returns the features with PSI, KS, missing
  share, importance and state.

The page draws loop 2 as five cards, then four panels: Data drift (a
sorted bar chart of PSI per feature, with a 0.1 and a 0.2 line and the
KS value in the row), Prediction drift (two bin bars: test set vs
today), Labels (newest label time, waiting count, horizon), Champion vs
challenger (a line chart over data versions with interval bands).

## Part 40c: Slice error analysis and the remedy ladder

### Slice job

`jobs/src/ceap_jobs/remedy/slices.py`, run by the monitor job when a
health record has drift or concept drift. Input: new labelled examples
with both chances, else the test set. Slices as in Requirement 7. Per
slice: `n`, `positives`, AUC, the calibration gap and its error share:

```text
error share = slice log loss sum / total log loss sum
```

Log loss is used because it adds up over slices, unlike AUC. CEAP
shows AUC per slice for reading, and ranks by the error share minus
the slice's row share, so a slice ranks high only when it holds more
error than rows. Bootstrap intervals: 200 draws per slice (time cap).
Output: `GAPS#<model>` / `T#<data version>`.

Drift impact per feature: importance share (doc 13) × PSI, normalised
to sum to 1.

### Remedy ladder

`services/internal/remedy/ladder.go` is a pure function:

```text
Decide(health, gaps, trust, budget, mode, history) -> Rung, reason
```

It returns the lowest rung whose trigger holds (Requirement 8.1), or
`none`. The API calls it on each health record; the result is stored
as `REMEDY#<model>` / `T#<data version>`.

| Rung | Who runs it | Work | Gate | Cap per model per month |
|---|---|---|---|---|
| 1 Recalibrate | CEAP in `auto`, else proposal | refit isotonic (or Platt) on the oldest 70% of new labels (`trust/calibrate.py`) | error at most 0.05 on the newest 30% | $0.10 |
| 2 Retune the threshold | CEAP in `auto`, else proposal | pick k or the risk cut that keeps expected outcomes per cost on new labels | expected outcomes at budget, lower 95% bound, not lower than today | $0.05 |
| 3 Retrain with replay | CEAP in `auto`, else proposal | same recipe, train window = newest 180 days (repurchase: 365), plus a 30% replay sample of older examples, seed 7 | champion bar vs the rule, and AUC gap over the current champion with lower bound above 0 on the newest window | $2.00, at most 1 a week |
| 4 Fix features | a person | proposal naming the feature, its drift impact, its slices | person accepts | none (no compute) |
| 5 New model | a person | proposal with the evidence and a new recipe draft | person accepts, then the existing bar | none |

Rung 3 is a normal brain or SageMaker train with recipe fields
`window` and `replayShare`. The label checks of milestone 38 run first.

The remedy step for each family also has a monthly cap across models,
default $10.00, in Settings. The cost of a rung is estimated from the
last run of the same rung, or from the learn run when none exists,
before it starts; the estimate is shown in the proposal.

### Gate and roll back

A passed rung writes a new version (calibration map version, threshold
version or model version) and moves the pointer. `PREV#<model>` keeps
the old pointer. **Roll back** moves it back and writes an audit entry.
For 14 days the shadow comparison keeps the old version as the
challenger. When the old version wins with the lower 95% bound of its
AUC gap above 0, CEAP rolls back on its own.

Online check: when an action that uses the model keeps a holdout, the
readout (milestone 8) for runs after the change is shown next to the
offline gate. CEAP does not split the treated group by model version;
that would change the holdout design of milestone 8.

## Part 40d: Memos, reports, portfolio and audit trail

### Memo

`MEMO#<id>` / `V#<n>`: `source` (goal, proposal or model ref), `pins`,
`blocks` (the six parts) and `state` (`draft`, `shared`, `decided`).
`memo.Build` fills each part:

| Part | From |
|---|---|
| Problem | the goal and its top 2 facts (37, 33) |
| Evidence | up to 3 charts: the fact charts, the rule bands or the model health series |
| Proposal | the proposal's actions, limits and decider (37) |
| Expected outcome | expected outcomes with a range: the sum over treated records of the observed rate range of their reliability bin (Wilson 95%), or the readout uplift and interval |
| Risks | proposal risks, trust line (38), health and label delay (40b) |
| Ask | the decision the memo needs and who decides |

The stage model words Problem and the one-line summary, under
`GroundStory` with the memo's pins as the facts. Print CSS gives one
page.

### Report

`REPORT#<id>` / `V#<n>`: ordered `blocks` (`heading`, `text`,
`number`, `chart`, `memo`), each with its pin or `typed: true`, and a
`layout` hint per block (`full`, `half`, `title`) that a slide export
can read. **Pin to report** is a menu on each chart and number
(`web/src/ui/Chart.tsx`, the number chip). Export PDF is the browser
print with a print stylesheet; no server rendering. Slides later: one
block becomes one 16:9 slide from the same JSON, by a small job with an
open-source slide library. Not built here.

### Portfolio

`GET /models` (40b) plus, per model, the actions it ranks with
expected outcomes per week (milestone 36 `valueAction`), the readout
when one exists, and the trust flags (`failed_checks`, simulated
labels). Health: `attention` when a feature is drifted or concept drift
holds, `watch` when a feature is in watch or labels are older than the
horizon, `not_monitored` before 40b runs, else `healthy`.

### Audit trail

`AUDIT#<account>` / `T#<time>#<ulid>`, written with a condition that
the key does not exist. The API has no update or delete route, and the
API role has no `DeleteItem` on the `AUDIT#` prefix (IAM condition on
the leading key). Fields: `actor` (the token subject), `verb`,
`object`, `pins`, `before`, `after`. **What happened after** is a read
at view time: the readout, the health record 14 days later or the run
results. A one-time copy job (`services/cmd/auditcopy`) reads
proposal decisions, run approvals and registry changes.

## API summary

- 40a: `GET /families/{id}/pipeline`, `GET /pins/{id}`,
  `POST /pins/{id}/rerun`, `GET /lineage`, `GET /search`
- 40b: `GET /models`, `GET /models/{ref}/health`,
  `GET /models/{ref}/drift`
- 40c: `GET /models/{ref}/gaps`, `GET/PUT /models/{ref}/remedy`
  (mode), `POST /models/{ref}/remedy/{rung}/run`,
  `POST /models/{ref}/rollback`
- 40d: `GET/POST /memos`, `GET/PUT /memos/{id}`,
  `GET/POST /reports`, `GET/PUT /reports/{id}`, `GET /audit`
- MCP read tools: `get_pipeline`, `get_model_health`, `list_models`,
  `get_memo`, `list_audit`.

## Files and overlap

### New files milestone 40 owns

- `services/internal/pipeline/`, `pin/`, `health/`, `remedy/`,
  `memo/`, `report/`, `audit/` (with tests)
- `services/cmd/auditcopy/`
- `jobs/src/ceap_jobs/monitor/`, `jobs/src/ceap_jobs/remedy/`,
  `jobs/glue/monitor.py`, `jobs/tests/monitor/`, `jobs/tests/remedy/`
- `infra/lib/monitor-job.ts`, `infra/test/monitor-job.test.ts`
- `web/src/pages/work/` (Pipeline, ModelHealth, Gaps, Portfolio,
  Memo, Report, Audit, Lineage, SourcePanel, GoTo)

### Existing files milestone 40 edits

Checked on 2026-12-15: the milestone 37 worktree
(branch `m37` at `3ad1e7a`, task 5 open) and the 39a groups 4 to 6
file lists in `.kiro/specs/39a-bank-meaning-and-personal-data/design.md`.

| File | Milestone 37 (in flight) | 39a groups 4-6 | Milestone 40 edit | Rule |
|---|---|---|---|---|
| `api/openapi.yaml`, `services/internal/api/server.go`, generated code (`api/gen`, `client/gen`, `mcp/tools_gen.go`, `web/src/api/schema.ts`) | done on `develop` | packs, `personal`, `answers` (4.1) | pipeline, pins, models, memos, reports, audit | 39a first; 40 adds its paths below and runs `make generate`; never hand-merge generated files |
| `services/cmd/api/main.go` | done | guarded client (5.6) | wire the new handlers | 39a first; 40 adds lines below |
| `infra/lib/control-stack.ts`, `api-access.ts` | done | packs routes and IAM (5.6) | new routes; `AUDIT#` deny | 39a first; 40 adds rows below |
| `web/src/pages/data/DataHomeLayout.tsx` | done | hide Products and Customers (5.4) | add Pipeline as the first entry | 39a first; 40 adds one entry and never moves 39a's |
| `web/src/pages/data/Brain.tsx` | none | plan outcomes only (5.4) | a link from each model card to its health page | 39a first; 40 adds the link only |
| `web/src/pages/data/Summary.tsx` | done | two cards (5.4) | none | 40 does not edit it |
| `jobs/src/ceap_jobs/brain/job.py` | `goal.py` only (in flight) | skip `via` outcomes (5.1) | `build_reference` call; rung 3 `window` and `replayShare` | 39a first; 40 edits only after `learn_outcome` |
| `services/internal/brain/plan.go`, `state.go` | done | pack outcomes (5.1) | `state.go`: health and remedy fields | 39a first; 40 adds fields only |
| `services/internal/home/actions.go` | done | Fraud check suggestion (5.3) | none (40 reads actions through the API) | 40 does not edit it |
| `services/internal/brief/` | `read.go` (in flight) | none | none (40 reads proposals through `brief` functions) | 40 does not edit it |
| `docs/02`, `04`, `06`, `12`, `README.md` | task 5.3 | task 6.5 | own sections | 37 first, then 39a, then 40; each adds its own section |
| `docs/13-how-ceap-learns.md` | none | none | new terms, the monitor and the remedy ladder | 40 only; if 39a adds terms, 40 rebases |
| `docs/04-implementation-plan.md` | its row | its row | rows 40a-40d (this spec) | append rows only, never edit another milestone's row |

Files that 40 edits and no other open milestone edits:
`web/src/App.tsx`, `web/src/ui/AppShell.tsx`, `web/src/ui/Chart.tsx`,
`web/src/pages/SettingsPage.tsx` (Models moves out),
`services/internal/model/registry.go` (pointer history),
`services/internal/candidate/drift.go` (shared health record),
`jobs/src/ceap_jobs/train/job.py` (reference), `infra/lib/ml-stack.ts`.

## Testing

- Go: the step table (a missing row with a built milestone fails), run
  states per step on fixtures, pin hash and write-once, rerun read-only
  validation, lineage from a recipe, the ladder decision table (one
  case per rung and per gate), caps and the weekly retrain limit, roll
  back, memo assembly, the number guard on memo text, the audit trail
  write-once and no delete route.
- Python: PSI and KS against known values (two equal samples give 0;
  a shifted normal gives a known PSI), floor on empty bins, label delay
  counts, shadow scores never read by action SQL, slice error shares sum
  to 1, too-small slices skipped, retrain with replay keeps the recipe
  seed.
- Infra: the monitor job and its event rule; no action role reads
  `shadow_*`; the API role cannot delete `AUDIT#` items.
- Web: pipeline cards (edge colour plus text label, links, missing
  milestone text), model health panels, portfolio rows, memo print
  layout, report blocks, the menu, Go to search, 390 px without
  sideways scroll, axe checks.
- Dev: Olist with 6 replayed monthly versions; numbers into
  `docs/12-real-data.md`.
