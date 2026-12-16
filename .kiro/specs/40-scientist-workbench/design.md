# Design: Scientist workbench

## Overview

The workbench draws the two loops an applied scientist runs, and it
adds the backend for the steps of loop 2 that CEAP lacks. One rule
holds in every part: a number comes from a pin, and the language model
writes no digits.

Build order: 40a, then 40d, then 40b, then 40c.

| Part | New | Builds on | Main code |
|---|---|---|---|
| 40a | pipeline step table, pins (`sql`, `job`, `derived`), lineage, new menu | brief (37), recipe (38), facts (33), home (35), personal data tags (39a groups 0-3) | `services/internal/understand/pipeline`, `services/internal/prove/pin`, `web/src/pages/work/` |
| 40d | memos, reports, portfolio (no health columns), audit trail | proposals (37), readout (8), guarded client (39a) | `services/internal/prove/memo`, `services/internal/prove/report`, `services/internal/prove/audit` |
| 40b | `DatasetReady` event, reference distributions, training-serving skew, monitor gate and job, `PREV#`, shadow inference, model health view | brain job (36), trust (38), response model drift (`score/online.py`, `candidate/drift.go`) | `jobs/src/ceap_jobs/monitor`, `jobs/glue/monitor.py`, `services/internal/models/health` |
| 40c | slice error analysis, then the remedy ladder with the weekly relearn as rung 3, rung gates, roll back | monitor (40b), judge (36), brain champion pointer (`brain/job.py`), response registry (10) | `jobs/src/ceap_jobs/remedy`, `services/internal/models/remedy` |

The mockup is `docs/mockups/workbench.html`.

## Part 40a: Pipeline view, lineage and the new menu

### Step table

`services/internal/understand/pipeline/steps.go` holds one row per step. The row
names the capability state, what is planned for the missing half, the
link and the function that reads the run state. A new milestone changes
one row. Users see the capability column only in the **What CEAP can
do** fold and in Settings > About; the step cards show the run state.

| Loop | Step | Capability | Counts read from | Link | Planned for the missing half |
|---|---|---|---|---|---|
| 1 | 0 Problem framing | partial | goals, claims (`GOALS#`, `CLAIMS#`) | Brief | cost of error per goal: planned, no milestone yet |
| 1 | 1 Ingest and parse | partial | tables READY, rows, versions | Tables and links | log template mining: 39c |
| 1 | 2 EDA | built | profiled columns, Data health findings | Quality | |
| 1 | 3 Clean and resolve | partial | quality issues, status columns, personal columns tagged and masked (39a) | Quality | entity resolution: 39b |
| 1 | 4 Insights | built | mined facts, questions answered | Summary | |
| 1 | 5 Label and features | built | outcomes, examples, label checks passed, `via` and refused outcomes | What CEAP learned | |
| 1 | 6 Baseline vs model | built | champion models, rule decides, rejected, `via` outcomes | What CEAP learned | |
| 1 | 7 Decision policy | partial | actions ranked by expected outcomes, holdout share | Actions | uplift model: planned, no milestone yet |
| 2 | 1 Monitor | partial, built by 40b | features drifted, label delay | Model health | brain path drift: 40b |
| 2 | 2 Shadow inference | missing, built by 40b | shadow runs, records scored | Model health | 40b |
| 2 | 3 Gap analysis | missing, built by 40c | top slice, top feature | Where the error comes from | 40c |
| 2 | 4 Remedy ladder | partial, built by 40c | current rung, last run | Remedies | rungs 0 to 3 automatic: 40c |
| 2 | 5 Gate | built | champion bar, online check | Model health | rung gates and roll back: 40c |

The capability of a step moves to `built` in the same commit that
builds it. A test fails when a `missing` or `partial` row names a
milestone that the plan marks built.

Run states: `done` (the step ran and its output exists), `attention`
(it ran and found a problem, for example a model in `failed_checks`),
`not_run`, `failed` (the last job failed) and `blocked` (an earlier step
is not done). The card's left edge shows the run state: green `done`,
amber `attention`, red `failed` or `blocked`, grey `not_run`, each with
its text label.

Steps 5 and 6 count 39a `via` outcomes (a pack routes them to another
check) and refused outcomes as their own lines, so a bank family such as
PaySim shows "2 outcomes routed to the fraud check" and not missing
work.

### Pins

`PIN#<sha256>` / `V#1` in the state table, written once with a
condition that the key does not exist. Three kinds:

| Kind | Hash covers | Stores | Source panel |
|---|---|---|---|
| `sql` | SQL text, dataset ids, versions, snapshot ids | `sql`, `reads` (`dataset`, `version`, `snapshot`), `queryId`, `ranAt`, `result`, `cost` | SQL, versions, **Run again** |
| `job` | job name, run id, input snapshots, output key | `job`, `runId`, `reads`, `params` (for example the recipe id), `value`, `ranAt` | job run link, recipe, "Train again from this recipe" |
| `derived` | formula, input pin ids | `formula` (for example `52 * rate`), `inputs`, `value` | formula with links to each input pin |

Where each number of the workbench gets its pin:

| Numbers | Made by | Pin kind |
|---|---|---|
| home, products, customers and facts counts | Athena from Go | `sql` |
| profile, Data health findings, records complete, orders to fix, rollups | Glue jobs (profile, checks, rollup) into DynamoDB | `job` |
| AUC, gains, calibration error, band rates, base rate | brain and train jobs | `job` |
| PSI, KS, null quantiles, label delay, shadow points, slices | monitor and slice jobs | `job` |
| expected outcomes, per-week values, memo intervals, drift impact | Go arithmetic | `derived` |

Rules for the pin writer (`services/internal/prove/pin/write.go`):

- It stores aggregates only. It refuses SQL whose select list names a
  column that 39a tags as personal outside an aggregate function. This
  keeps the per-column personal-data grants of 39a; the Source panel
  never shows a personal value.
- It refuses SQL that calls `now()`, `current_date`,
  `current_timestamp`, `rand()` or `random()`, so **Run again** is
  deterministic.
- A result above 32 KB goes to S3 at
  `s3://<data bucket>/<account>/pins/<id>.json`; the item keeps the key,
  the size and the row count. This keeps each item far below the
  DynamoDB limit of 400 KB.

`pin.Run(ctx, sql, reads)` extends the existing evidence field: home
already stores SQL as evidence (`Evidence` in
`services/internal/understand/home/actions.go`, `SQL` in
`services/internal/understand/home/customers.go`). `pin.Run` writes the pin and
sets that field to the pin id, so there is one path, not two. Each API
value that the workbench shows gets the shape `{value, pin}`. Old
fields stay, so 39a and 37 code keeps working; new fields end in `Pin`.

`GET /pins/{id}` returns the pin. `POST /pins/{id}/rerun` (kind `sql`
only) runs the same SQL read-only, with `FOR VERSION AS OF` each
snapshot, through the milestone 27 read-only validator, and returns
`same` or the new result. It counts against the account's Athena
budget.

CEAP runs no snapshot expiry today. A test asserts that no job or
table property expires snapshots, so a pinned snapshot stays readable.
If an expiry job is added later, it must keep every snapshot that a pin
reads.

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
Settings    gear; About holds "What CEAP can do"
```

`web/src/ui/AppShell.tsx` gets the six places and the badges. The
**Go to** search reads `GET /search?q=` (datasets, models, programs,
memos, reports by name, at most 20 hits). Today `web/src/App.tsx`
redirects `/models` to `/settings/models`; 40a turns this around, so
`/models` is the portfolio and `/settings/models` redirects to it.

Leader Home reads the family Summary's opening sentence as the meaning
line and 4 headline numbers from it (for Olist: orders, people, bad
review rate, delivered orders without a review), each with its pin.

The family menu adds **Pipeline** as its first entry. It is one line in
`DataHomeLayout.tsx` and one route in `App.tsx`.

## Part 40b: Model health and shadow inference

### Model reference

One id for both paths: `brain:<family>:<outcome>` and
`program:<program>`. `services/internal/models/health/ref.go` parses it. The
brain champion pointer is the `CHAMPION` item that `settle_champion`
writes in `jobs/src/ceap_jobs/brain/job.py`. The response model
champion is in `services/internal/models/model/registry.go`.

### The `DatasetReady` event

Today the ingest workflow writes status `READY` and ends in a Succeed
state (`infra/lib/ingest-workflow.ts`); it publishes no event. 40b.0
adds a `PutEvents` step after `MarkReady` that sends `DatasetReady`
(`account`, `family`, `dataset`, `version`) to the CEAP bus. An infra
test checks the step and its IAM.

### Features by kind

The monitor reads the 13 brain features by kind, from one table in
`jobs/src/ceap_jobs/monitor/kinds.py`:

| Kind | Features | Bins | KS |
|---|---|---|---|
| continuous | `days_to_delivery`, `days_late`, `freight_share`, `price`, `description_length`, `days_since_prev` | 10 quantile bins, duplicate edges removed | yes |
| count (many ties) | `item_count`, `photos`, `past_orders`, `past_reviews`, `past_written` | one bin per value 0 to 5, then "6 or more" | no |
| categorical | `category`, `region` (raw strings) | top 20 plus "other" | no |

`category_code` and `region_code` are `dense_rank` over the whole data
version (`jobs/src/ceap_jobs/brain/examples.py`), so one new category
moves every later code. The monitor reads the raw strings instead. A
response model program names its feature kinds in its program spec; a
feature with no kind is read as continuous when it has more than 20
distinct values, else as count.

### Reference distributions and training-serving skew

At train time the brain job and the evaluate job (`train/job.py`) call
`monitor.build_reference(scoring, train_split, scores)`. `scoring` is
`build_scoring` on the data version the model trained on: the open
records at the newest order time. Most open orders have no delivery
date yet, so they differ from the labelled train split. Comparing
today's scoring records with these reference scoring records keeps the
populations equal.

- Per feature: the bins of its kind, the share per bin and the missing
  share, on the reference scoring records.
- Chances: 10 quantile bins of the chances on the reference scoring
  records.
- A KS sample of at most 20,000 reference scoring records per
  continuous feature, saved to
  `s3://<data bucket>/<account>/monitor/ref/<model>/v<n>.parquet`, not
  in the state table.
- Training-serving skew: PSI and missing share between the train split
  and the reference scoring records, computed once and stored in the
  reference. On Olist it shows `days_to_delivery` and `days_late` as
  skewed, which doc 13 Known limits names. The health view shows it
  once, as skew.

It is saved as `REF#<model>` / `V#<n>` next to the recipe. A version
without a reference cannot be monitored, and its page says so.

### Monitor gate and job

EventBridge sends `DatasetReady` to `ceap-<stage>-monitor-gate`, a small
Lambda in `infra/lib/monitor-job.ts`. The gate waits for a 15-minute
quiet time per family (so a load of 5 tables starts one run), then
reads `MONITORCOST#<family>` / `D#<yyyy-mm-dd>` and `M#<yyyy-mm>`. When
the family has 2 runs today or has reached its monthly cap (default
$5.00), the gate writes `monitorSkipped: "cap"` to the health record and
starts nothing. Else it starts the Glue job `ceap-<stage>-monitor`
(`jobs/glue/monitor.py`, code in `jobs/src/ceap_jobs/monitor/`). The
response model path keeps its weekly schedule and calls the same
functions.

Per model the job:

1. builds today's scoring records with `build_scoring` (brain) or the
   features job output (response model path);
2. when fewer than 500 records exist, writes "too few records" and
   skips steps 3 and 4. With 10 bins, noise alone gives PSI of about
   (10 − 1) / n, about 0.17 at n = 52, and the 95% KS limit is about
   1.36 / √n, about 0.19 at n = 52 (estimates from standard formulas);
3. computes per feature PSI (floor 0.0001 per share so the log is
   defined), KS for continuous features against the S3 sample, the
   missing share, and PSI of the chances;
4. computes the null quantiles: 500 permutation draws of n records from
   the reference, the 95th percentile of PSI and KS per feature (seed
   7). A feature is `watch` or `drifted` only above both its limit and
   its null quantile;
5. builds new labelled examples with `build_examples` on the new
   version, keeps those whose label time is after the version's test
   set end, and computes AUC, top-10% gain over the rule and the
   calibration error. It bootstraps the difference to the test-set
   values (1,000 draws, seed 7, `trust/intervals.py`). After a relearn
   the new champion's test set covers the newest labels, so concept
   drift shows "not measured yet" until later labels arrive;
6. counts label delay: the newest label time, the predictions that wait
   for a label, the horizon;
7. writes `HEALTH#<model>` / `T#<data version>` with all of the above
   and the pins. The health state needs the same flag on 2 versions in
   a row before `attention`. It raises `ModelDrifted` only when the
   state differs from `HEALTHSTATE#<model>`, then updates that item.
   `ModelDrifted` is an attention kind (`infra/lib/ops-agent.ts`) and
   starts an ops agent session, so one raise per state change keeps the
   agent's daily budget for real changes.

The order on a new data version is fixed: monitor first, then the
ladder (40c), then any learn. The weekly brain schedule calls the gate
first when the newest version has no health record.

### Shadow inference

Also in the monitor job, after step 4. 40b.1 adds `PREV#` to
`settle_champion`: each time it moves the `CHAMPION` pointer, it writes
the old version to `PREV#` (`version`, `movedAt`, `reason`). The
challenger is the `PREV#` version when it exists, else the newest
version with `failed_checks` false that is not the champion, else none.

Scores go to `shadow_<family>_<outcome>` (Iceberg, partitioned by
`data_version`), with `champion_version`, `challenger_version`,
`champion_chance`, `challenger_chance` and `decider` (`model` or
`rule`). When the rule decides, the champion column holds the band
rate.

Two label joins exist, and the design keeps them apart:

- **Concept drift** (step 5) uses examples rebuilt as for training. It
  compares them with the test set, which is built the same way.
- **Champion vs challenger** uses the stored shadow scores on open
  records, joined to their labels when the labels arrive. It compares
  the two models with each other only, never with the test-set
  interval.

Only the monitor and the slice job read shadow tables. The infra test
checks that no action role and no program SQL validator allows a table
name that starts with `shadow_`.

Cost: the job records its Glue DPU seconds. At $0.44 per DPU-hour, the
199-second brain learn on 2 DPU is about $0.05; the monitor is planned
to cost less, as it trains nothing (estimate, measured in task 40b.2.5).

### Model health API and view

- `GET /models` lists refs with health (the portfolio uses it).
- `GET /models/{ref}/health?from=&to=` returns the newest health
  record, the series of champion vs challenger points and the loop 2
  step states.
- `GET /models/{ref}/drift` returns the features with PSI, KS, null
  quantiles, missing share, importance and state.

The page leads with the verdict sentence, then the five loop 2 cards,
then four panels: Data drift (a sorted bar chart of PSI per feature,
with a 0.1 and a 0.2 line, the null quantile as a tick and the KS value
in the row), Prediction drift (two bin bars: reference vs today),
Training-serving skew (one line per skewed feature) and Labels (newest
label time, waiting count, horizon), then Champion vs challenger (a
line chart over data versions with interval bands). Slice error
analysis and the ladder show as one line each with a link.

## Part 40c: Slice error analysis and the remedy ladder

40c ships slice error analysis first (40c.1). The ladder follows.

### Slice job

`jobs/src/ceap_jobs/remedy/slices.py`, run by the monitor job when a
health record has drift or concept drift. Input: new labelled examples
with both chances, else the test set. Slices as in Requirement 7.2.

```text
excess log loss (slice) = mean model log loss in the slice
                        - mean log loss of a constant at the slice's base rate
error share (slice)     = slice model log loss sum / total model log loss sum
```

Log loss is higher where the base rate is near 0.5, even for a perfect
model. The excess over the slice's own constant removes that effect, so
CEAP ranks by it. Error shares sum to 1 within one feature's slices,
because each feature has an "other" slice.

Multiple testing: one feature set gives more than 100 slices. CEAP
splits the examples into halves A and B (seed 7), ranks all slices on
A, and confirms only the top 10 on B with a 99.5% bootstrap interval
(Bonferroni over 10, 2,000 draws). A slice is shown only when its
lower bound is above 0. Output: `GAPS#<model>` / `T#<data version>`.

Drift impact per feature: importance share (doc 13) × PSI, for features
above their null quantile, normalised to sum to 1.

### Remedy ladder

`services/internal/models/remedy/ladder.go` is a pure function:

```text
Decide(path, decider, health, gaps, trust, budget, mode, history) -> Rung, reason
```

It returns the lowest rung whose trigger holds and that applies on the
path (Requirement 8.3), or `none`. The API calls it on each health
record and on the weekly schedule; the result is stored as
`REMEDY#<model>` / `T#<data version>`.

| Rung | Paths | Who runs it | Work | Gate (on records the repair did not see) | Roll back metric | Cap per model per month |
|---|---|---|---|---|---|---|
| 0 The rule decides | brain, champion model | CEAP in `propose` and `auto` | set the decider to the rule | trigger: rule beats champion, lower 95% bound of the top-10% gain above 0 | top-10% gain | none (no compute) |
| 1 Recalibrate | brain, champion model | CEAP in `auto`, else proposal | refit isotonic (or Platt) on the oldest 70% of new labels (`trust/calibrate.py`) | error at most 0.05 on the newest 30%, and lower bound of (current error minus new error) above 0 | calibration error | $0.10 |
| 2 Retune the threshold | all | CEAP in `auto`, else proposal | pick k or the risk cut on the oldest 70% | on the newest 30%, lower bound of (new minus today) positives in the top k at least 0 | positives in the top k | $0.05 |
| 3 Retrain with replay | all | CEAP in `auto`, else proposal; also the weekly schedule | same recipe, train window = newest 180 days (repurchase: 365), plus a 30% replay sample of older examples, seed 7 | champion bar vs the rule, and AUC gap over the current champion with lower bound above 0, on the retrain's own held-out test split | AUC and top-10% gain | $2.00, at most 1 a week |
| 4 Fix features | all | a person | proposal naming the feature, its drift impact, its slices | person accepts | none | none (no compute) |
| 5 New model | all | a person | proposal with the evidence and a new recipe draft | person accepts, then the existing bar | none | none |

### The weekly relearn becomes rung 3

`infra/lib/brain-schedule.ts` relearns every family each Monday at
03:00, and today `settle_champion` promotes the winner with no other
gate. In 40c:

- The weekly rule still starts the brain job. For each outcome with a
  champion, the job asks `remedy.Decide` first. The schedule is a rung
  3 trigger, so the job trains with the rung 3 window and replay, and
  then applies the rung 3 gate.
- In `auto` mode a passed gate moves the pointer and writes `PREV#`. In
  `propose` mode (the default) a passed gate makes a proposal and the
  champion stays. In `off` mode the job trains nothing for that
  outcome.
- An outcome with no champion yet is loop 1: the weekly learn promotes
  by the champion bar, as today.
- The weekly run counts as the one retrain a week, so a drift-triggered
  rung 3 in the same week becomes a proposal.

Rung 3 on the response model path is a normal SageMaker train with
recipe fields `window` and `replayShare`. The label checks of milestone
38 run first on both paths.

The held-out test split of a retrain is time-based: the newest 20% of
its window by label time. It is outside the train window and outside
the replay sample, which comes only from before the window. A test
asserts that no example id is in both.

The remedy step for each family also has a monthly cap across models,
default $10.00, in Settings. The cost of a rung is estimated from the
last run of the same rung, or from the learn run when none exists,
before it starts; the estimate is shown in the proposal.

### Gate and roll back

A passed rung writes a new version (decider, calibration map version,
threshold version or model version) and moves the pointer. `PREV#`
keeps the old pointer. **Roll back** moves it back, writes `PREV#` with
the version it left, and writes an audit entry.

After a change the shadow comparison keeps the old version as the
challenger. CEAP rolls back on its own when the old version wins on the
rung's own metric (table above), with the lower 95% bound of the gap
above 0. The window is at least 500 newly labelled shadow-scored
records, within at most 3 data versions; with fewer records the change
stays and the view says "Not judged yet". Repurchase labels arrive after
180 days, so repurchase has no automatic roll back; its page offers
**Roll back** to a person.

Online check: when an action that uses the model keeps a holdout, the
readout (milestone 8) for runs after the change is shown next to the
offline gate, worded "before and after, not a test", because it mixes
the model change with time and season. CEAP does not split the treated
group by model version; that would change the holdout design of
milestone 8. For an action with no holdout (for example
`watch-late-orders`) the view shows only the outcomes.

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
| Expected outcome | expected outcomes with a 95% predictive interval, or the readout uplift and interval |
| Risks | proposal risks, trust line (38), health and label delay (40b), Known limits that apply |
| Ask | the decision the memo needs and who decides |

**Predictive interval.** For each treated record CEAP takes the rate of
its reliability bin (or rule band) as Beta(k + 1, n − k + 1) and draws
the outcome as Bernoulli of a draw of that rate. 10,000 draws (seed 7)
give the 2.5th and 97.5th percentiles of the count. For Olist
`watch-late-orders`: 52 open orders at a band rate of 59.8% on 9,315
reviewed orders give about 31, range about 24 to 38 (simulated here,
not on dev). The rate uncertainty alone (Wilson) would give 30 to 32,
which hides the binomial spread of 52 orders. The interval is a
`derived` pin over the band pin.

**Known limits.** When the band or chance is named in doc 13 Known
limits, the expected outcome line adds "likely too high" and the
reason. For the band "not delivered when reviewed": open orders get the
rate of reviewed orders that were reviewed before delivery, so the
count is likely too high.

**Text.** The stage model words Problem and the one-line summary
through the guarded client (39a `services/internal/platform/llm/guard.go`). Its
prompt holds the facts with pin ids, and it must write `{pin:<id>}`
where a number goes and no digits. `memo.Fill` replaces each
placeholder with the pinned value in its display format. When the text
holds any digit, or a pin id that is not in the memo, CEAP uses its own
template text. A test feeds a text that swaps the champion and
challenger AUC as digits and expects the fallback. `GroundStory` stays
as it is for the dataset story.

Print CSS gives one page.

### Report

`REPORT#<id>` / `V#<n>`: ordered `blocks` (`heading`, `text`,
`number`, `chart`, `memo`), each with its pin or `typed: true`, and a
`layout` hint per block (`full`, `half`, `title`) that a slide export
can read. Worded text follows the memo rule above. **Pin to report**
is a menu on each chart and number (`web/src/ui/Chart.tsx`, the number
chip). Export PDF is the browser print with a print stylesheet; no
server rendering. Slides later: one block becomes one 16:9 slide from
the same JSON, by a small job with an open-source slide library. Not
built here.

### Portfolio

`GET /models` lists every model. 40d ships it with the columns verdict,
name, decider, drives, at stake and trust; 40b adds health.

- **Verdict sentence:** one template per case, from the model card
  (36, 38): champion and its gain over the rule; the rule decides and
  why; untrusted labels; the action is blocked and why.
- **At stake:** expected outcomes per week of the actions the model
  ranks: the action's expected outcomes (`valueAction`) divided by its
  window in days, times 7, as a `derived` pin. A blocked action gives
  0 and its reason. When a readout exists, its uplift per week.
- **Health** (40b): `attention` when a feature is drifted on 2 versions
  in a row, concept drift holds, or the newest version failed its label
  checks; `watch` when a feature is in watch or labels are older than
  the horizon; `not_monitored` before 40b runs or below 500 records;
  else `healthy`. Health never shows an action's state.

### Audit trail

`AUDIT#<account>` / `T#<time>#<ulid>`, written with a condition that
the key does not exist. The API has no update or delete route. The API
role has no `UpdateItem` or `DeleteItem` on the `AUDIT#` prefix (IAM
condition on the leading key). `PutItem` must stay for new entries, so
IAM cannot stop an overwrite. A DynamoDB stream on the prefix copies
each entry to `s3://<audit bucket>/<account>/<time>-<ulid>.json`, a
bucket with Object Lock in governance mode and 400 days of retention.
An overwrite then shows as a second, different object for the same key.

Fields: `actor` (the token subject), `verb`, `object`, `pins`,
`before`, `after`. **What happened after** is a read at view time: the
readout, the health record 14 days later or the run results, worded as
in the online check above. A one-time copy job
(`services/cmd/auditcopy`) reads proposal decisions, run approvals and
champion changes.

## API summary

- 40a: `GET /families/{id}/pipeline`, `GET /pins/{id}`,
  `POST /pins/{id}/rerun`, `GET /lineage`, `GET /search`,
  `GET /about/capabilities`
- 40d: `GET /models` (no health), `GET/POST /memos`,
  `GET/PUT /memos/{id}`, `GET/POST /reports`, `GET/PUT /reports/{id}`,
  `GET /audit`
- 40b: health fields on `GET /models`, `GET /models/{ref}/health`,
  `GET /models/{ref}/drift`
- 40c: `GET /models/{ref}/gaps`, `GET/PUT /models/{ref}/remedy`
  (mode), `POST /models/{ref}/remedy/{rung}/run`,
  `POST /models/{ref}/rollback`
- MCP read tools: `get_pipeline`, `list_models`, `get_memo`,
  `list_audit`, `get_model_health`.

## Files and overlap

### New files milestone 40 owns

- `services/internal/understand/pipeline/`, `pin/`, `health/`, `remedy/`,
  `memo/`, `report/`, `audit/` (with tests)
- `services/cmd/auditcopy/`
- `jobs/src/ceap_jobs/monitor/`, `jobs/src/ceap_jobs/remedy/`,
  `jobs/glue/monitor.py`, `jobs/tests/monitor/`, `jobs/tests/remedy/`
- `infra/lib/monitor-job.ts` (gate Lambda, Glue job, rule),
  `infra/lib/audit-archive.ts`, `infra/test/monitor-job.test.ts`,
  `infra/test/audit-archive.test.ts`
- `web/src/pages/work/` (Pipeline, ModelHealth, Gaps, Remedies,
  Portfolio, Memo, Report, Audit, Lineage, SourcePanel, GoTo,
  Capabilities)

### Existing files milestone 40 edits

Checked on 2026-12-15: the milestone 37 worktree (branch `m37` at
`4142886`) and the 39a file lists in
`.kiro/specs/39a-bank-meaning-and-personal-data/design.md`. 39a groups
0 to 3 (detect and enforce personal data) are built.

| File | Milestone 37 (in flight) | 39a groups 4-6 | Milestone 40 edit | Rule |
|---|---|---|---|---|
| `api/openapi.yaml`, `services/internal/platform/api/server.go`, generated code (`api/gen`, `client/gen`, `mcp/tools_gen.go`, `web/src/api/schema.ts`) | done on `develop` | packs, `personal`, `answers` (4.1) | pipeline, pins, models, memos, reports, audit | 39a first; 40 adds its paths below and runs `make generate`; never hand-merge generated files |
| `services/cmd/api/main.go` | done | guarded client (5.6) | wire the new handlers | 39a first; 40 adds lines below |
| `services/internal/platform/llm/guard.go` | none | edits it (5.6) | none; memo and report text call the guarded client | 40 does not edit it |
| `infra/lib/control-stack.ts`, `api-access.ts` | done | packs routes and IAM (5.6) | new routes; `AUDIT#` deny | 39a first; 40 adds rows below |
| `infra/lib/ingest-workflow.ts` | none | none | `DatasetReady` `PutEvents` step after `MarkReady` | 40 only |
| `infra/lib/brain-schedule.ts` | none | none | none in 40b; 40c changes nothing in the rule, only the job's input | 40 only |
| `web/src/pages/data/DataHomeLayout.tsx` | done | hide Products and Customers (5.4) | add Pipeline as the first entry | 39a first; 40 adds one entry and never moves 39a's |
| `web/src/pages/data/Brain.tsx` | none | plan outcomes only (5.4) | a link from each model card to its health page | 39a first; 40 adds the link only |
| `web/src/pages/data/Summary.tsx` | done | two cards (5.4) | none | 40 does not edit it |
| `jobs/src/ceap_jobs/brain/job.py` | `goal.py` only (in flight) | skip `via` outcomes (5.1) | `build_reference` call; `PREV#` in `settle_champion` (40b); rung 3 window, replay and gate (40c) | 39a first; 40 edits only after `learn_outcome` and in `settle_champion` |
| `services/internal/understand/brain/plan.go`, `state.go` | done | pack outcomes (5.1) | `state.go`: health and remedy fields | 39a first; 40 adds fields only |
| `services/internal/understand/home/actions.go`, `customers.go` | done | Fraud check suggestion (5.3) | `pin.Run` sets the existing `Evidence` and `SQL` fields to a pin id | 39a first; 40 changes only the evidence lines |
| `services/internal/understand/brief/` | `read.go` (in flight) | none | none (40 reads proposals through `brief` functions) | 40 does not edit it |
| `docs/02`, `04`, `06`, `12`, `README.md` | task 5.3 | task 6.5 | own sections | 37 first, then 39a, then 40; each adds its own section |
| `docs/13-how-ceap-learns.md` | +12 lines on branch `m37` | none | new terms; the PSI pointer moves to `score/online.py`; remove "No drift check on the brain path" | 37 first; 40 rebases on it and adds its own lines |
| `docs/04-implementation-plan.md` | its row | its row | rows 40a-40d (this spec) | append or edit 40 rows only, never another milestone's row |

Files that 40 edits and no other open milestone edits:
`web/src/App.tsx` (turn the `/models` redirect around),
`web/src/ui/AppShell.tsx`, `web/src/ui/Chart.tsx`,
`web/src/pages/SettingsPage.tsx` (Models moves out, About gains the
capability table), `services/internal/models/model/registry.go` (response
model `PREV#`), `services/internal/act/candidate/drift.go` (shared health
record), `jobs/src/ceap_jobs/score/online.py` (writes the shared health
record), `jobs/src/ceap_jobs/train/job.py` (reference),
`infra/lib/ml-stack.ts`.

## Testing

- Go: the step table (a missing row with a built milestone fails), run
  states per step on fixtures including `via` and refused outcomes, pin
  hash and write-once for the three kinds, the personal-column and
  `now()` refusals, the 32 KB spill to S3, rerun read-only validation,
  no snapshot expiry, lineage from a recipe, the ladder decision table
  (one case per rung, per path and per gate, rung 0 in `propose`),
  caps and the weekly retrain limit, roll back by rung metric and
  record window, no automatic roll back for repurchase, memo
  placeholders (a digit or an unknown pin falls back; swapped AUC
  digits fall back), the predictive interval against a simulated
  value, the audit trail write-once and no update or delete route.
- Python: PSI and KS against known values (two equal samples give 0; a
  shifted normal gives a known PSI), floor on empty bins, duplicate
  edges removed, a point-mass count feature is not flagged, n = 52 with
  no shift flags nothing ("too few records"), n = 5,000 with no shift
  flags nothing above the null quantile, a raw new category does not
  move other values, the reference built from scoring records, skew
  stored once, label delay counts, `PREV#` written on each pointer
  move, shadow scores never read by action SQL, slice confirmation on
  half B, a planted bad slice ranks first and is confirmed, error
  shares sum to 1 within a feature with "other", too-small slices
  skipped, the retrain's test split shares no example with the train
  window or the replay sample.
- Infra: the `DatasetReady` step and its IAM, the gate Lambda and the
  Glue job, no action role reads `shadow_*`, the API role has no
  `UpdateItem` or `DeleteItem` on `AUDIT#`, the audit bucket has Object
  Lock.
- Web: pipeline cards (run state edge plus text label, no capability
  or milestone on a card, the What CEAP can do fold), model health
  panels, portfolio rows (verdict first, one unit), memo print layout,
  report blocks, the menu, Go to search, 390 px without sideways
  scroll, axe checks.
- Dev: Olist replayed as 6 monthly versions (March to August 2018) plus
  one planted-shift version; numbers into `docs/12-real-data.md`.
