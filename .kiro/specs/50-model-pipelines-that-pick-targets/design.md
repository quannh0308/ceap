# Design: Model pipelines that pick targets

## Overview

Milestone 50 adds one object, the **model recipe**, with one live
pointer, and runs each recipe as three batch flows of blocks and one
event lane:

```mermaid
flowchart LR
  subgraph E[Experiment, on demand]
    E1[setup] --> E2[trial<br/>capped Glue] --> E3[compare<br/>same rows or folds] --> E4[promote<br/>new version]
  end
  subgraph T[Train, weekly]
    T1[data and filters] --> T2[features] --> T3[target] --> T4[train] --> T5[judge] --> T6[accept]
  end
  subgraph S[Score, daily]
    S1[score] --> S2[store] --> S3[monitor] --> S4[filter] --> S5[select] --> S6[send] --> S7[measure]
  end
  E4 --> T1
  T6 -- live pointer --> S1
  S3 -- drift --> E1
```

```mermaid
flowchart LR
  subgraph R[Reactive, per event]
    R1[event<br/>dedup] --> R2[online score<br/>Go scorer] --> R3[filter] --> R4[arm] --> R5[send]
  end
  P[(live pointer)] --> R2
```

Every block reads its main input (the output of the block before) and
the side inputs its contract declares, and writes one output at
`executions/{runId}/{block}/output.json` in the artifacts bucket. A
block can be run alone from a saved input and swapped for a prompt or
code version where allowed. The order of blocks is fixed by their
contracts. Every change to what runs is a move of the live pointer
{recipe version, champion model version}, with a backup and a `MOVE#`
record, and can be rolled back in one click.

The recipe adds no second training path. It compiles to the shapes CEAP
already runs: brain column outcomes (`models/brain/spec.go`), brain plan
and goal custom outcomes for event labels (`models/brain/plan.go`),
program rank models (`act/program/spec.go`, `train/job.py`), the
forecast finder (`find/forecast/`) and the segment finder
(`find/segments/`). The new code is the recipe store and pointer, the
block runner and contracts, the filter block, the target list, the
experiment flow, the prompt filler, the block app path, the reactive
lane and the recipe page.

## What CEAP has today, and what each block reuses

| Block | Built today | File |
|---|---|---|
| data and filters | brain `Population`, condition grammar; forecast `read_cells` | `models/brain/spec.go`, `understand/check`, `find/forecast/job.py` |
| features | brain default features; 44d features slot; forecast per-fold features | `jobs/.../brain/generic.py`, `models/brain/slot.go`, `find/forecast/model.py` |
| target | brain column label; plan and custom event labels; forecast measures `rides`, `speed` | `models/brain/spec.go`, `plan.go`, `brain/goal.py`, `find/forecast/panel.py` |
| train | brain XGBoost in Glue; program rank trees; forecast band models | `brain/outcome.py`, `learn.py`, `train/job.py`, `find/forecast/model.py` |
| judge | 44c bins gate; program value-at-budget gate; 48b WAPE gain; 48c ARI | `trust/bins.py`, `train/job.py`, `find/forecast/model.py` |
| accept | proposals and action accept; capped first model; brain `settle_champion` | `platform/api`, `models/brain/first.go`, `brain/job.py` |
| score | outcome score job; batch score; Go scorer | `score/outcome.py`, `score/job.py`, `services/cmd/scorer` |
| store | `ceap.ds_<id>__score_<outcome>` | `score/outcome.py` |
| monitor | 40b drift and the drift challenger | `monitor/outcome_drift.py`, `models/candidate/drift.go` |
| filter | program `Eligibility` (exclude, cool-down); opt-out store; anomaly finder entities | `act/program/spec.go`, `platform/store/optouts.go`, `find/anomaly` |
| select | program chooser, budget per day; `PickPeaks`, `MatchPairs` | `act/chooser`, `understand/cube/guidance.go` |
| arms | `AssignArm`, `AssignLiveArm`, guidance pair arms | `act/chooser/holdout.go` |
| send | route, handoff executors; arbiter; app-call token bucket | `act/executor/route`, `act/executor/handoff`, `act/arbiter`, `act/executor/appcall/ratelimit.go` |
| measure | `UpliftInterval`, guidance pair measure, outcome SQL | `models/candidate/gate.go`, `cube/guidance.go`, `act/result` |
| trial, compare | brain search of up to 8 settings; slot judge against default | `learn.py`, `slot/judge.py` |
| budget | gate reserve, settle, release | `platform/gate/gate.go` |
| repair | remedy ladder | `models/remedy/ladder.go` |
| online | `ScoreRecord` | `services/cmd/scorer/online.go` |

What is missing: one object over these with one champion pointer, a
dated target list, a candidate filter with reason codes, a trial flow
with a running cost total, block outputs at fixed paths with side
inputs, prompt-filled settings for every block, an install path for
customer code, event dedup, and one page.

## Designs compared

| | A. Recipe over today's shapes (preferred) | B. New unified trainer | C. No recipe, more slot apps |
|---|---|---|---|
| Pros | Reuses every gate, job, arm and send path that is proven on dev; migration keeps champions and arms; one place to read a model | One code path for all purposes; simpler to explain | Least new code |
| Cons | Recipe must compile to five shapes; compile code to test; one pointer replaces three champion writers | Rewrites proven gates (44c, 48b); loses parity history; long proof | No target list, no versions, no single page; prompt apps have nowhere to land |
| Effort (agent days) | 64-93 (tasks.md) | 90-130 (estimate) | 10-15, and misses Requirements 1, 4, 6, 8 |
| Cost to run | as today plus trials (capped 2 USD each) | unknown until rebuilt | as today |
| Verdict | **Preferred** | Not now | Does not meet the ask |

## The recipe

### Shape

Typed JSON, schema version 1. Example: the NYC yellow demand recipe
(values are the planned defaults).

```json
{
  "schema": 1,
  "recipeId": "nyc-yellow-busy-zone-hours",
  "title": "Busy zone-hours in the next 7 days",
  "family": "nyc_yellow",
  "table": "nyc_yellow",
  "purpose": "forecast",
  "unit": {"kind": "zone_hour", "key": ["place", "day", "hour"]},
  "blocks": {
    "data":     {"source": "default", "version": 1, "settings": {"zoneShare": 0.95}},
    "features": {"source": "default", "version": 1, "settings": {"lags": {"1-7": [7, 14, 28], "8-14": [14, 21, 28]}, "calendar": true, "holidays": true}},
    "target":   {"source": "default", "version": 1, "settings": {"measures": ["rides", "speed"], "horizonDays": 14}},
    "train":    {"source": "default", "version": 1, "settings": {"schedule": "none"}},
    "judge":    {"source": "default", "version": 1, "settings": {"bar": "wape_gain >= 0.10 every measure and band"}},
    "score":    {"source": "default", "version": 1, "settings": {"schedule": "none"}},
    "filter":   {"source": "default", "version": 1, "settings": {"rules": []}},
    "select":   {"source": "default", "version": 1, "settings": {"rule": "peak"}},
    "send":     {"source": "default", "version": 1, "settings": {"kind": "route", "route": "push-plans", "leadMinutes": 45}},
    "measure":  {"source": "default", "version": 1, "settings": {"measure": "rides", "windowDays": 28}}
  },
  "arms": {"kind": "pairs", "holdout": 0.5},
  "approve": "every_run",
  "rateLimit": {"perSecond": 5, "burst": 10}
}
```

The peak rule has no settings: its numbers are the Go constants
`PeakSlots = 10`, `PeakDays = 7`, `PeakGapHours = 2` and the 90th and
25th percentiles of `model.py`, so the recipe cannot drift from them.
The schedules are `none` because nyc_yellow data ends in 2016 and every
run is practice. `train`, `judge`, `store`, `monitor` and the
experiment blocks take no `source` other than `default`; the API
refuses another.

### Rules checked on save

- `purpose` is one of `forecast`, `rank`, `classify`, `segment`.
- `unit.kind` is one the family has a key for: `zone_hour` (trip shape
  with `place_hour_day` grain), `customer`, `subscriber`, `card`,
  `account`, `order` (from the 44b table roles and the 39b shared
  entities). Else: "This data has no <unit> key".
- Every filter, feature and business rule expression passes the
  condition grammar the brain spec uses (`understand/check`). No free
  SQL.
- No leakage column is a feature (brain `AddLeakage`).
- For `forecast`, `data` and `features` have source `default` or
  `prompt` and settings only from the forecast setting schema (zone
  share, lags per band, calendar, holidays).
- `select.rule` is `top_n`, `top_n_per_group`, `score_at_least`,
  `score_at_most`, `peak` (zone-hour `forecast` with both rides and
  speed measures only) or `segment_in` (`segment` only); `n` at most
  100,000.
- `send.kind` is `route`, `handoff` or `list_only`. A `zone_hour`
  recipe allows `route` and `list_only` only. A `code` send source is
  allowed only when the unit is not a person unit.
- `arms.kind` is `pairs` for zone-hours (holdout fixed at 0.5) and
  `salted` for person units (holdout 0.05 to 0.5); `program` only on a
  migrated program (unsalted, keeps its arms).
- `approve` is `every_run` or `accepted_version`; a peak push is
  `every_run`.
- Schedules are `weekly <DAY> <HH:MM>`, `monthly <D> <HH:MM>`,
  `daily <HH:MM>`, `on_new_version` or `none`, in UTC.
- Any word on fees or prices in send text passes the 48g fee check.

### Compile

| Purpose and label | Train flow runs | Score flow runs | Bar |
|---|---|---|---|
| `forecast` | `find/forecast` job with recipe settings in a new `--recipe` mode that saves the band models of each measure | forecast from the saved band models at the origin; select on the forecast values | WAPE gain >= 0.10 for every measure and band, 8 folds |
| `classify`, column label | brain learn with a compiled `brain.Spec` | outcome score job | 44c gate |
| `classify`, event label | brain learn with a compiled goal `Custom` outcome (or the matching shop `Plan` outcome on a shop family) | outcome score job | 44c gate |
| `rank` | `train/job.py` with the compiled program `Rank` | batch score job or Go scorer | value at budget, `min_gain_at_budget` 0.02 |
| `segment` | `find/segments` with recipe settings | assign segments; `segment_in` selects whole named segments | ARI >= 0.8 |

Each purpose also compiles a program spec, which carries eligibility,
holdout, approve mode and destination, so send runs through the program
executors as today.

The forecast finder today trains and forecasts in one run and writes
findings. The recipe mode keeps the same model code
(`find/forecast/model.py`), saves the band models of each measure under
`models/<recipeId>/<modelVersion>/`, and the score flow loads them.
The finder keeps running for the brief on each new data version.

### Storage and the live pointer

State table items:

| PK | SK | Holds |
|---|---|---|
| `RECIPE#<id>` | `LIVE` | the live pointer: `recipeVersion`, `championModel` (path, model version, model ref), accepted by, accepted at, `armSalt` kind |
| `RECIPE#<id>` | `VERSION#<n>` | the whole recipe JSON, who made it (person, prompt, app, migration), from which version |
| `RECIPE#<id>` | `MODEL#<m>` | one trained model version: recipe version, judge output key, model files, trained at |
| `RECIPE#<id>` | `BLOCK#<block>#<v>` | one block version: source, settings or app ref, contract version, checks passed |
| `RECIPE#<id>` | `MOVE#<time>` | pointer moves: kind (`accept`, `auto_promote`, `rollback`), from, to, by, reason |
| `RECIPE#<id>` | `RUN#<flow>#<runId>` | flow runs: state, cost, block states, counts |
| `RECIPE#<id>` | `FAILS#<flow>` | consecutive failures of a scheduled flow |
| `EXPERIMENT#<id>` | `COST` | running cost total and cap of one experiment |
| `EVENT#<recipeId>#<eventId>` | `SEEN` | reactive dedup, TTL 24 hours |

Versions and model versions are immutable: a put uses
`attribute_not_exists(SK)`. A move:

1. writes the old `LIVE` item, and for a recipe version change the old
   `VERSION#`, to `s3://<artifacts>/recipes/<id>/backup/<time>.json`;
2. moves `LIVE` with a condition on the old pointer;
3. writes `MOVE#`;
4. writes the read copies the old paths use: the brain `CHAMPION` item
   and the program champion item.

The brain, program train and forecast jobs no longer write their own
champion pointer. They write `MODEL#` and ask the recipe store to move.
`settle_champion` in `brain/job.py` becomes a call to that move. Roll
back is a move to an earlier `VERSION#` or an earlier `MODEL#`.

### Arm secret

Person arms are `HMAC-SHA256(armSecret, unitKey) mod 10,000 < holdout *
10,000`. The secret is 32 random bytes per recipe in Secrets Manager
at `ceap/<stage>/recipe-arms/<recipeId>`. Only the runner's arm step
role may read it; block roles and app roles have an explicit deny. A
migrated program keeps `AssignArm(programID, unit, share)`; such a
recipe refuses a code score or select app, because its arms can be
worked out from the public code.

## Flows and blocks

### Runner

One Step Functions state machine per flow: `ceap-<stage>-recipe-
experiment`, `-recipe-train`, `-recipe-score`. Each takes the flow
input `{recipeId, recipeVersion, modelVersion, runId, runDay, origin,
mode}`, read from `LIVE` when the run starts, so a move during a run
does not change it.

Before the first block it runs the chain check: each block's main input
contract equals the output contract of the block before it, and each
declared side input can be resolved for this recipe. A failed check
stops the run before any spend.

Each block state:

1. resolves the block version from the recipe version, and its side
   inputs;
2. reserves cost at the budget gate (Glue steps), with the remaining
   experiment cap in the experiment flow;
3. runs the block: a Lambda for small blocks, a Glue job for heavy ones,
   the block app job for a code block;
4. validates the output JSON against the block's schema;
5. writes it to `executions/{runId}/{block}/output.json` and the block
   state to `RUN#`;
6. settles the gate and publishes the block metrics.

Errors: a block reports `error.kind`. `transient` (Glue
`ConcurrentRunsExceeded`, throttling, 5xx, S3 503) retries with
backoff 30 s, 2 min, 8 min. `permanent` (schema mismatch, S3 403 or
404, refused read, failed check) fails the block. A scheduled flow
that fails 3 times in a row pauses its schedule (`FAILS#`). A
semaphore item allows at most 4 recipe flows at once per account; a
run over it waits.

`mode` is `run`, `practice` (past origin: send is skipped and says so)
or `single` (run one block from a saved input, for tests and the "run
this block" button).

`runDay` and `origin`: in `run` mode the origin is the last complete
day, as today. In `practice` mode the person or the proof picks a past
origin, which maps to `--origin` for forecast and to the as-of day for
classify and rank.

Metrics: namespace `CEAP/Recipes`, dimensions recipe and block: `Runs`,
`Failures`, `DurationSeconds`, `RowsIn`, `RowsOut`, `Rejected` (with a
`reason` dimension on the filter block). One alarm per recipe on
failed flow runs.

### Common output envelope

```json
{
  "contract": "features/1",
  "recipeId": "nyc-yellow-busy-zone-hours",
  "recipeVersion": 1,
  "modelVersion": 3,
  "block": "features",
  "blockVersion": 1,
  "source": "default",
  "runId": "r-2026-12-22-0300-1a2b",
  "startedAt": "2026-12-22T03:00:04Z",
  "endedAt": "2026-12-22T03:01:51Z",
  "costUsd": 0.03,
  "state": "passed",
  "counts": {"in": 34944, "out": 34944, "rejected": 0},
  "error": null,
  "carry": {"data": "executions/r-2026-12-22-0300-1a2b/data/output.json"},
  "sentence": "Built features for 52 zones over 103.7 weeks.",
  "data": { }
}
```

The zone count, weeks and rows match the nyc_yellow version 2 forecast
run of 2026-12-20; the times, ids and cost are invented. `carry` holds
the output keys of earlier blocks in the run, so a side input from an
earlier block is a pointer, not a copy.

## Block contracts

`data` holds the block's own fields. The main input is the envelope of
the block before (or the flow input for the first block).

| Flow | Block | Main input | Side inputs | Output `data` | Default code | Sources | Checks on the output |
|---|---|---|---|---|---|---|---|
| Train | data and filters | flow input | none | `rows` table + snapshot (raw rows, or the cube cells for forecast), `rowCount`, `timeColumn`, `from`, `to`, `filtersApplied` | brain population, forecast `read_cells` | default, prompt | filters pass the grammar; rows > 0; time column present |
| Train | features | `data/1` | none | `features` table + snapshot, `columns[]`, `keyColumns`, `asOf` column; for forecast the settings only (built per fold in train) | brain `generic.py`, forecast `features()` | default, prompt; code for classify and rank | one row per input key; number or text only; leak check on 3 cuts (44d); single-feature AUC <= 0.98 |
| Train | target | `features/1` | none | `examples` table (key, as-of, features, label or value), `positives`, `negatives` or `valueStats`, `horizonDays` | brain column label, `Custom` event label, forecast `targets()` | default, prompt | label strictly after as-of; 500 positives and 500 negatives (classify); 8 weeks (forecast) |
| Train | train | `target/1` | none | `model` S3 keys (trees.json or band files per measure), `params`, `trainWindow`, `calWindow`, `testWindow` or `folds` | `learn.py`, `train/job.py`, `forecast/model.py` | default only | test window after all train rows; forecast features rebuilt per fold |
| Train | judge | `train/1` | `champion` (live `MODEL#`) | `metrics` per measure and band, `bar`, `passed`, `championMetrics`, `gapLow`, `sentence` | `trust/bins.py`, `forecast.backtest`, `train.decide_promotion` | default only | same test rows or folds for challenger and champion |
| Train | accept | `judge/1` | `live` pointer | `decision` (`auto_promote`, `waiting`, `accepted`, `kept`), `move` key, `by` | recipe store move | default only | Accept needed when the recipe version is new or a block changed |
| Score | score | flow input | `champion` model files; for `peak` both measures | `scores` table + snapshot, `rows`, `scoredAt`, `modelRef` | `score/outcome.py`, `score/job.py`, scorer, forecast recipe mode | default; code for classify and rank | one score per unit; score in [0,1] for classify and rank, >= 0 for forecast |
| Score | store | `score/1` | none | `scoreTable`, `snapshot`, `rows` | outcome score writer | default only | rows equal score rows |
| Score | monitor | `store/1` | `championReference` | `psiScore`, `psiTop[]`, `flag`, `experimentStarted` | `monitor/outcome_drift.py` | default only | reads the champion's reference |
| Score | filter | `monitor/1` | `scoreTable` (carry), `eligibility`, `optOuts`, `anomalyEntities` | `kept` table + snapshot, `rejects` table + snapshot, `rejectedBy` {reason: count} | new; `Eligibility`, `FindOptedOut`, anomaly finder | default; prompt for business rules | every rejected unit has one reason code; kept + rejected = in |
| Score | select | `filter/1` | for `peak`: `pairs`, `zoneMap`, `forecast` (rides and speed); for people: none | `targetList` table + snapshot, `listDate`, `treated`, `holdout`, `rule` | `blockrun select` in Go: chooser rules, `PickPeaks`, `MatchPairs` | default, prompt; code for classify and rank | target list schema; units known; app output holds treated candidates only, never arms |
| Score | send | `select/1` | `approval` (for `every_run`), `rateLimit` | `delivered` and `failed` S3 keys, `sent`, `deferred` (arbiter), `failed`, `retried`, `practice` | program executors through the arbiter | default, prompt; code for non-person lists | only `arm = treated` rows; practice sends nothing; fee check on text |
| Score | measure | `send/1` | `targetLists` (earlier lists whose window ended) | `listsMeasured[]`, `effect`, `ci95` (real only), `pickQuality` (practice only), `windowDone`, `sentence` | `UpliftInterval`, guidance pair measure, outcome SQL | default, prompt | real: treated and holdout from the same list; practice: no interval |
| Experiment | setup | proposed version | `live` pointer | `proposed` recipe JSON, `changedBlocks[]`, `trialPlan` | new | default only (a person, a prompt or an app makes the proposal) | recipe save rules; chain check passes |
| Experiment | trial | `setup/1` | `experimentCost` | `trials[]` (settings, model key, cost), `costSoFar` | the train flow's blocks in `trial` mode on a sample | default only | at most 8 trials; running total under the cap |
| Experiment | compare | `trial/1` | `champion` setting | `rows` of trial against live: metric, gap low, passed | judge code, live setting re-run on the same sample and folds | default only | same rows or folds for all |
| Experiment | promote | `compare/1` | `live` pointer | `promoted` version or `none`, `reason` | recipe store | default only | at least one trial passed |

The order is fixed by these contracts: a swapped block keeps its
contract, so a person swaps, never reorders. A contract change (a new
version of `features/1`) is a CEAP code change, never a customer
change.

### Target list

One table per recipe in S3 Tables, appended per run:
`ceap.ds_<family>__targets_<recipeId>`. For person units it lives in
the personal table bucket (`ceap-<stage>-personal`) and is read in the
personal scope; pages read counts only. Rejected units go to
`ceap.ds_<family>__rejects_<recipeId>` in the same bucket, kept 90 days.

| Column | Type | Meaning |
|---|---|---|
| `list_date` | date | the run day |
| `recipe_version` | int | the version that picked it |
| `model_version` | int | the champion that scored it |
| `run_id` | string | the score flow run, or the event id |
| `trigger` | string | `schedule`, `manual` or `event` |
| `unit_kind` | string | `zone_hour`, `customer`, ... |
| `unit_key` | string | `161#2016-06-30#18` or the customer key |
| `arm` | string | `treated` or `holdout` |
| `score` | double | chance, rank score or forecast value |
| `rank` | int | 1 is first; null for holdout twins |
| `reason` | string | one plain phrase, for example "rides expected 2,140, slow" |
| `practice` | boolean | past origin |
| `sent_at` | timestamp | null for holdout, practice and not yet sent |
| `send_status` | string | `delivered`, `failed`, `deferred`, `dropped`, null |
| `drop_reason` | string | for example `opted_out` after the list was written |

### Arms

- **Zone-hours.** `MatchPairs` runs once per recipe version on the
  pair window (as 48g) and its pairs are a side input. Select gets the
  treated zones only, as `PickPeaks` does with its `held` map. CEAP then
  writes, for each picked zone-hour, the held twin zone at the same
  hour as an `arm = holdout` row. No app sees or sets an arm.
- **Person units.** After select, CEAP's arm step (outside the block
  role) assigns each picked unit with the salted hash. The holdout
  share is of the picked units, so treated and holdout come from the
  same selection.
- **Migrated programs.** The arm step calls `AssignArm(programID, …)`,
  so running programs keep their arms and their measures.

### Filter block

Steps run in this order and stop at the first rejection of a unit:

| Step | Reason code | Person units | Zone-hours | Source |
|---|---|---|---|---|
| eligibility: exclude list | `ineligible` | yes | no | CEAP |
| eligibility: cool-down days since the last send | `cooldown` | yes | no | CEAP |
| opt-out | `opted_out` | yes | no | CEAP |
| quality: missing or out-of-range score | `bad_score` | yes | yes | CEAP |
| trust: unit is an anomaly-finder entity on this data version | `trust_hold` | yes | no | CEAP |
| business rule | `rule:<name>` | yes | yes | default or prompt (condition grammar) |

The arbiter's per-person cap is checked later, at send, because it
spans all programs and recipes of the day.

## Send and delivery

- Send compiles to the recipe's program and hands treated rows to the
  program executors (route, handoff, list only) through
  `ArbitrateBatch`, so `DefaultPersonCap = 1` per person per day holds
  across all programs and recipes. Deferred rows keep their arbiter
  reason in `send_status`.
- **Approve mode.** `every_run` makes send wait in `waiting for
  approval` until a person approves this run's list on the recipe page.
  `accepted_version` sends once the recipe version is accepted. Peak
  pushes are `every_run`, as `PeakPushPlan` is today.
- **Rate limit.** The recipe's `rateLimit` feeds the app-call token
  bucket (`appcall/ratelimit.go`) with a key per recipe.
- **Delivered and failed.** The executor's per-action result is written
  to the delivered and failed lists. A transient failure retries 3
  times with backoff; the rest stays failed with its reason.
- **Code send.** Only for lists that name no person (zone-hours): the
  app reads the written list, after approval, through the same rate
  limit. Person lists have no code send (no runtime egress control
  exists for apps).

## The experiment flow

- **Setup.** A proposal is a recipe version not yet live: a person's
  edit, a prompt's filled blocks, a code app swapped in, or the drift
  challenger. Setup writes the trial plan: at most 8 settings to try
  (for example the brain search of up to 8 XGBoost settings, or other
  lags in one band).
- **Trial.** Each trial runs the train flow's blocks on the trial
  sample in Glue Flex: classify and rank on the train and calibration
  sample of 44c, forecast on the last 20 weeks of the zones that hold
  95% of rides. Before each trial the gate gets `CapUSD = cap - costSoFar`
  from the `EXPERIMENT#<id>` `COST` item; the total settles there.
  The caps (8 trials, 2.00 USD) are team settings.
- **Compare.** The live setting is re-run on the same sample (and, for
  forecast, the same folds) as the trials, so both sides are judged on
  the same rows. A code app's own numbers are shown beside, never used.
- **Promote.** The best passing trial becomes a new recipe version; the
  train flow starts on it and judges it on the full window; its
  champion waits for Accept.

## Judge bars

| Purpose | Bar | Shown in words |
|---|---|---|
| forecast | WAPE gain >= 0.10 for every measure in both bands, 8 rolling folds; baseline "same hour, same weekday, 7 days earlier" (days 1-7) and "14 days earlier" (days 8-14) | "Off by A% on rides a zone-hour; the same hour a week earlier is off by B%" |
| classify, rare (< 5%) | lower bounds of PR-AUC gap and recall-at-0.5% gap > 0, calibration error <= base rate / 5, Brier skill low > 0 | "Finds C% of buyers in its top 10%; the rule finds D%" |
| classify, other | AUC gap, top-10% gain >= 10%, calibration error <= 0.05 | same |
| rank | value at budget gain >= 0.02 over champion or rule | "At N a day it picks E right; the rule picks F" |
| segment | ARI >= 0.8 between halves | "Groups stay the same in G% of rows" |

The judge output stores every measure and band. The forecast job's
`Outcome.gains` moves into the judge output as it is, instead of only
`min(gains[main])`. Plain accuracy is never a bar.

## Measure

- **Real, person units.** After `windowDays`, for each real list whose
  window ended: success rate of treated against holdout rows on the
  recipe's measure (for repeat buyers: an invoice in the window), effect
  and 95% interval from `UpliftInterval`.
- **Real, zone-hours.** The 48g matched-pair measure: rides in treated
  against held zones in the window.
- **Practice.** The origin is in the past, so rows after it are in the
  data. The measure is pick quality: the measure on the units this
  recipe picked against the units the default picked (for a default
  block: the baseline's picks, for example "same hour last week" for a
  forecast, or the rule for classify), same count, on rows after the
  origin. It reads "practice: how well it picks on past rows, nothing
  was sent" and has no uplift interval. The arms of a practice list are
  not compared.

## The reactive lane

- Events arrive on `POST /families/{id}/recipes/{rid}/events` or the
  recipe's SQS queue, each with an `eventId`, a unit key and the record
  fields the champion needs.
- The reactive Lambda puts `EVENT#<recipeId>#<eventId>` with
  `attribute_not_exists` and a 24-hour TTL; a put that fails is a
  duplicate and is counted, not scored.
- It calls the Go online scorer (`ScoreRecord`), which reads the
  champion from the recipe's `LIVE` item instead of the program's own
  pointer, then the filter steps, the arm step, the arbiter, the approve
  mode and the rate limit, and writes one target list row with `trigger
  = event`.
- An opted-out unit is refused before scoring.
- Reached only by `rank` and `classify` recipes on person units with an
  online-capable champion. It is the last lane of the build.

## The recipe page

`/data/<family>/recipes` lists recipes. `/data/<family>/recipes/<id>`:

```text
Busy zone-hours in the next 7 days        Live: version 1, model 3, accepted 22 Dec by you
Forecast · zone-hours · picks up to 10 a week · sends to your dispatch route after you approve each run

Train, by hand                             [ data ]-[ features ]-[ target ]-[ train ]-[ judge ]-[ accept ]
Score, by hand                             [ score ]-[ store ]-[ monitor ]-[ filter ]-[ select ]-[ send ]-[ measure ]
Experiment                                 [ setup ]-[ trial ]-[ compare ]-[ promote ]     Try a change

Changes
  Retrained Mon 22 Dec, now model 3. Roll back to 2
  Accepted version 1, 21 Dec, by you
```

Each block card: name, source chip ("CEAP default", "Your prompt",
"Your code"), state, last run and next run, last cost, counts, the
output sentence, and "Change" on swappable blocks. The filter card
shows rejections by reason in words ("12 opted out, 40 in cool-down").
The send card shows "waiting for your approval" with an Approve button
when `every_run`. Opening a block shows its settings in words, its
versions with "Roll back", the diff of live against proposed, and
"Run this block" in single mode. At 390 px the chains stack as one
column.

The Pipeline tab gets three flow kinds, `recipe-train`, `recipe-score`
and `recipe-experiment`, plus `recipe-events` when the reactive lane is
on, wired in `models/pipeline/flows_kinds.go`. Each block run is a step
there, and both pages link to each other.

Words: no API paths, no ids beyond version numbers, no "SageMaker".

## API

| Route | Does |
|---|---|
| `GET /families/{id}/recipes` | list with purpose, unit, live pointer, champion metric, last list size |
| `GET /families/{id}/recipes/{rid}` | recipe, live pointer, moves, block states, last runs |
| `POST /families/{id}/recipes` | create from JSON or `{prompt}`; returns the checked recipe or the problems |
| `POST /families/{id}/recipes/{rid}/blocks/{block}` | propose a block version: `{source, settings}` or `{source: code, app}` or `{prompt}` |
| `POST /families/{id}/recipes/{rid}/experiments` | start the experiment flow on a proposed version |
| `POST /families/{id}/recipes/{rid}/accept` | accept a version: a move with backup |
| `POST /families/{id}/recipes/{rid}/rollback` | `{recipeVersion}` or `{modelVersion}`: a move back |
| `POST /families/{id}/recipes/{rid}/runs/{runId}/approve` | approve one run's send (`every_run`) |
| `POST /families/{id}/recipes/{rid}/events` | one event for the reactive lane |
| `GET /families/{id}/recipes/{rid}/runs/{runId}/blocks/{block}` | the block output JSON |
| `GET /families/{id}/recipes/{rid}/lists` | dated lists with counts, send status and measure state |
| `POST /families/{id}/apps` | upload an app bundle (Requirement 13.3) |

All routes check the 41b team scope. The MCP server gets
`list_recipes` and `get_recipe` (read only).

## Code apps for blocks

Manifest: `provides.blocks` replaces `provides.stages` for new apps;
`stages` stays read for 44d apps (`features` maps to the features
block, `model` stays a 44d slot).

```yaml
app: my-select
version: 1.0.0
contract: 2
provides:
  blocks:
    - block: select
      purposes: [classify, rank]
      runtime: glue
      entry: select/job.py
      cost: {rowsPerWorkerSecond: 50000}
```

- **Install.** `POST /families/{id}/apps` takes a zip. CEAP checks the
  manifest, runs the contract test, and stores the bundle at
  `apps/<app>/<sha256>/` in the artifacts bucket. A block version names
  the app and the SHA-256; nothing else runs.
- **Job.** One Glue job, `ceap-<stage>-block-app`, with
  `maxConcurrentRuns: 3`, whose fixed loader script downloads the pinned
  bundle and runs its entry. A start refused with
  `ConcurrentRunsExceeded` is a transient wait. The 44d slot job stays
  for 44d apps.
- **Role.** `ceap-<stage>-block-<region>` extends the slot role: it
  reads the block's input tables, which CEAP copies into the slot table
  bucket per run (as 44d does), and writes only
  `ceap_slot.run_<id>_out` and `block-out/<runId>/`. Explicit denies on
  landing, `models/`, the lake bucket, the personal store and the arm
  secrets. No internet.
- **People keys.** For person units the copy carries the `__h` hashed
  key, never the raw key. CEAP maps hashed keys back after the contract
  check.
- **Send apps.** Only for lists that name no person (above). They run
  in the same job and role, reading the written list, and post through
  a CEAP route Lambda with the recipe's approve mode and rate limit.
- **Contract check.** Output columns and types against the block
  schema; extra columns dropped; one row per unit; units must exist in
  the input; a select app's output has no arm column.
- **Holdout test.** Score and select apps run in the experiment flow on
  the same later window as the default: score apps by the purpose's
  bar; select apps by the outcome of their picks against the default's
  picks on past rows (value at budget). Both must have a gap low above
  0.
- **Stop.** A block run past twice its estimate is stopped by the
  state machine timeout set from the estimate.

## Prompt to recipe

As the 47 query plan: Bedrock (Sonnet, temperature 0) gets the recipe
JSON schema, the family's tables with column meanings and roles, the
units the family has, and the existing recipes. It returns a recipe or
one block's settings. Code checks it with the save rules. One retry on
a parse failure, then "CEAP could not turn this into a recipe:
<reason>".

- A unit the data cannot name is mapped to the nearest one it has:
  "Text riders before rush hour" becomes zone-hours sent to the owner's
  route, and the page says "Your data has no rider id. CEAP picks
  zone-hours; your app reaches its riders."
- For `forecast`, the schema offers only the forecast settings.
- A fee or price word without an owner fee policy is refused (48g).
- Fields left empty are listed: "CEAP did not fill: the send time."
- The plain-words view is rendered from the JSON by code, not by the
  model, so what the person reads is what runs.
- Cost: about 0.01-0.03 USD per prompt (estimate, Sonnet, about 6,000
  tokens in and 800 out).

## Migration

A one-off job writes recipe version 1 and model version 1 for each
existing model, with `source: default` and the settings it runs with
today, and points `LIVE` at them.

| Today | Recipe | Schedules | Send and arms |
|---|---|---|---|
| brain column outcome | `classify`, column label | train as `BRAIN_CRON`, score as today | `list_only` unless a program sends |
| shop plan outcome (`low-score-risk`, `review-writer`, `repurchase`) | `classify`, event label, `Plan` shape | same | same |
| goal custom outcome | `classify`, event label, `Custom` shape | same | same |
| pack outcome | none: the recipe names the path that learns it | as today | as today |
| program rank model | `rank` | train `cron(0 3 ? * MON *)`, score `cron(0 2 * * ? *)` | program executors, `arms.kind = program`, approve mode kept |
| guidance program (peak push) | `forecast` with `peak` | none | route, pairs, `every_run` |
| forecast, segments, anomaly, changes finders per dataset | `forecast`, `segment`; anomaly and changes as finder recipes with no select | `on_new_version`, no score schedule | `list_only` |

Old schedules are removed only after the recipe flows ran green twice.
Old champion items become read copies at migration.

## First proofs

All three run in practice mode on a past origin, with no schedule.

1. **NYC yellow zone-hour demand.** Forecast recipe on nyc_yellow,
   measures rides and speed, horizon 14 days, select by the peak rule:
   at most 10 zone-hours in the 7 days after the origin, at least
   2 hours apart in one zone, rides at or above the zone's 90th
   percentile hour and speed at or below its 25th, in zones with a held
   pair; held twins as the holdout arm; send to the push-plans route,
   skipped in practice. Origin 2016-06-02 (a chosen past day, 28 days
   before the data ends). The brief action "busy here now" keeps
   "Industry practice, not checked on your data." and gets a separate
   fact with the measured error and gain (today on version 2: 23.2% for
   days 1-7 and 28.6% for days 8-14 on rides).
2. **Trip time in slow zone-hours.** Forecast recipe on speed (from
   distance and seconds sums, as 48b), select the 10 slowest zone-hours
   a day among zones with at least 50 rides that hour (chosen floor),
   list only. Measured speed gain today: 21.3% and 28.4%.
3. **Repeat buyers.** Classify recipe on online_retail_full: unit
   customer, event label "an invoice in the 90 days after the as-of
   day", compiled to a goal `Custom` outcome, features the brain
   defaults per customer, select the top 500 (chosen) with a 20%
   salted holdout, send `list_only`. As-of day 2011-09-01 (chosen, so
   90 days of rows follow before the data ends in Dec 2011).

No proof covers `segment`: nyc_yellow segments fail the bar (ARI 0.772
in walk-through 8) and retail segments are skipped. The segment path
is tested on fixtures only.

## Cost

| Run | Cost | From |
|---|---|---|
| nyc_yellow forecast train with backtest | about 0.12 USD a run | measured: 475 s, 951 DPU-seconds, dev run of 2026-12-20 22:30Z (read by the review) |
| block split overhead | about 1 minute of Glue start-up per Glue block | estimate |
| nyc_yellow forecast score and select | 0.02-0.05 USD a run | estimate, 2 G.1X workers, 3-5 min |
| retail repeat-buyer train | 0.10-0.40 USD a run | estimate from 44c PaySim runs of 0.14-0.31 USD on 6.4M rows; retail has 1.07M rows |
| retail score and select | under 0.05 USD a run | estimate |
| experiment | at most 2.00 USD each | cap, running total |
| prompt | 0.01-0.03 USD | Bedrock estimate |
| reactive event | under 0.0001 USD | estimate, one Lambda and one scorer call |
| block outputs and target lists | under 0.10 USD a month | S3 and S3 Tables |

The three proofs cost about 1-3 USD in total, because they run by
hand. A daily score and weekly train schedule on one model recipe
like retail costs about 2-4 USD a month (estimate).

## Correctness properties

1. A stored recipe version or model version never changes
   (put-if-absent; property test).
2. Every pointer move has a backup file and a `MOVE#` item; every
   auto-promotion can be rolled back to the model it replaced.
3. Only the recipe store writes `LIVE`; the brain and program champion
   items equal their read copy of `LIVE` after every move.
4. A target list never holds a holdout row with `sent_at` set.
5. No app output carries an arm, and no block role can read an arm
   secret.
6. No block reads anything but its main input and its declared side
   inputs.
7. Every rejected unit has exactly one reason code; kept plus rejected
   equals scored.
8. No send passes without the arbiter, and an `every_run` recipe never
   sends without that run's approval.
9. A practice measure never has an uplift interval.
10. A swapped block cannot reach Accept without a passed contract check
    and holdout test in the same version.
11. A zone-hour recipe never has a person unit or a person destination;
    a person recipe never has a code send.
12. Compile of a migrated recipe gives back the spec or plan it came
    from.
13. An event id is scored at most once in 24 hours.

## Risks

- The forecast recipe mode needs saved band models; today it trains and
  forecasts in one run. Saving and reloading may need a version pin for
  XGBoost (2.1.3 today).
- One pointer for three champion writers touches the brain job, the
  program train job and the remedy ladder at once; a bug there can
  leave a model without a champion. Mitigation: read copies are written
  in the same move, and migration runs only after two green recipe runs.
- Repeat buying in online_retail_full may be common enough that the
  rule baseline is hard to beat; then proof 3 shows a failed bar, which
  is a valid result.
- The per-run copy of input tables for apps is unmeasured on nyc_yellow.
- Code apps on person units see hashed keys only; an app that needs the
  raw key cannot run, by design.

## Files and owners

| Area | Files (new unless marked) | Lane |
|---|---|---|
| Recipe store, pointer, compile | `services/internal/models/modelrecipe/{recipe,check,compile,store,move,arms}.go` | Integrator |
| Block contracts and side inputs | `services/internal/models/modelrecipe/contracts/*.json`, `jobs/src/ceap_jobs/blocks/contract.py` | Integrator |
| Runner | `infra/lib/recipe-states.ts`, `services/cmd/blockrun` | Integrator |
| Champion through the pointer | `jobs/src/ceap_jobs/brain/job.py` (changed), `jobs/src/ceap_jobs/train/job.py` (changed), `models/remedy` (changed) | T |
| Forecast recipe mode | `jobs/src/ceap_jobs/find/forecast/job.py`, `model.py` (changed), `jobs/src/ceap_jobs/blocks/forecast.py` | T |
| Filter, select, arms, target list | `services/cmd/blockrun/{filter,select}.go`, `understand/cube/guidance.go` (exports only), `infra/lib/lake-tables.ts` (changed) | S |
| Send and delivery | `services/cmd/blockrun/send.go`, `act/arbiter` (changed), `act/executor/appcall` (changed) | S |
| Measure | `jobs/src/ceap_jobs/blocks/measure.py` | S |
| Experiment | `services/internal/models/modelrecipe/experiment.go` | T |
| Prompt | `services/internal/models/modelrecipe/prompt.go` | P |
| Block apps | `services/internal/platform/app/manifest.go` (changed), `infra/lib/block-app.ts`, `services/internal/platform/api/apps_upload.go` | P |
| Reactive lane | `services/cmd/recipeevents`, `services/cmd/scorer/online.go` (changed) | R |
| API | `api/openapi.yaml` (changed), `services/internal/platform/api/recipes.go` | Integrator |
| Web and Pipeline tab | `web/src/pages/data/Recipes.tsx`, `RecipePage.tsx`, `BlockCard.tsx`, `models/pipeline/flows_kinds.go` (changed) | W |
| Brief fact | `services/internal/understand/writeup/pick.go` (changed) | W |
| Migration | `services/cmd/recipemigrate` | M |
| Docs | `docs/13-how-ceap-learns.md`, `docs/08-app-store.md` (changed) | Proof |
