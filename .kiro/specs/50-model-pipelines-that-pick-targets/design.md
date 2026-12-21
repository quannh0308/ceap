# Design: Model pipelines that pick targets

## Overview

Milestone 50 adds one object, the **model recipe**, and runs each
recipe as three flows of blocks:

```mermaid
flowchart LR
  subgraph E[Experiment, on demand]
    E1[setup] --> E2[trial<br/>capped Glue] --> E3[compare<br/>later window] --> E4[promote<br/>new version + backup]
  end
  subgraph T[Train, weekly]
    T1[data and filters] --> T2[features] --> T3[target] --> T4[train] --> T5[judge] --> T6[accept]
  end
  subgraph S[Score, daily]
    S1[score] --> S2[store] --> S3[select] --> S4[send] --> S5[monitor] --> S6[measure]
  end
  E4 --> T1
  T6 --> S1
  S5 -- drift --> E1
```

Every block reads one input and writes one output at
`executions/{runId}/{block}/output.json` in the artifacts bucket. A
block can be run alone from a saved input, swapped for a prompt or code
version where allowed, and checked against the block before and after
it. Promotion moves a pointer to a stored recipe version and keeps a
backup of the old one; nothing edits a live recipe in place.

The recipe does not add a second training path. It compiles to the
specs CEAP already runs: the brain outcome spec (`models/brain/spec.go`)
for `classify`, the program spec and rank model (`act/program/spec.go`,
`train/job.py`) for `rank`, the forecast finder (`find/forecast/`) for
`forecast` and the segment finder (`find/segments/`) for `segment`.
The new code is the recipe store, the block runner and contracts, the
target list, the experiment flow, the prompt filler, the block apps and
the recipe page.

## What CEAP has today, and what each block reuses

| Block | Built today | File |
|---|---|---|
| data and filters | brain `Population`, program `Eligibility`, condition grammar | `models/brain/spec.go`, `understand/check` |
| features | brain default features; 44d features slot | `jobs/.../brain/generic.py`, `models/brain/slot.go` |
| target | brain `SpecLabel` (column or event in horizon); forecast measures `rides`, `speed` | `models/brain/spec.go`, `find/forecast/panel.py` |
| train | brain XGBoost in Glue; program rank trees; forecast band models | `brain/outcome.py`, `learn.py`, `train/job.py`, `find/forecast/model.py` |
| judge | 44c bins gate; program value-at-budget gate; 48b WAPE gain; 48c ARI | `trust/bins.py`, `train/job.py`, `find/forecast/model.py` |
| accept | proposals and action accept; capped first model | `platform/api`, `models/brain/first.go` |
| score | outcome score job; batch score; Go scorer | `score/outcome.py`, `score/job.py`, `services/cmd/scorer` |
| store | `ceap.ds_<id>__score_<outcome>` | `score/outcome.py` |
| select | program chooser, budget per day; 48g peak rule | `act/chooser`, `act/program/guidance.go` |
| send | route, handoff and push-plans executors | `act/executor/route`, `act/executor/handoff` |
| monitor | 40b drift and the drift challenger | `monitor/outcome_drift.py`, `models/candidate/drift.go` |
| measure | `AssignArm`, guidance pairs, `UpliftInterval`, outcome SQL | `act/chooser/holdout.go`, `models/candidate/gate.go`, `act/result` |
| trial, compare | brain search of up to 8 settings; slot judge against default | `learn.py`, `slot/judge.py` |
| budget | gate reserve, settle, release | `platform/gate/gate.go` |

What is missing: one object over these, a dated target list, a trial
flow for a person's change, versions with a pointer and backup, block
outputs at fixed paths, prompt-filled settings for every block, code
apps beyond features and model, and one page.

## Designs compared

| | A. Recipe over today's specs (preferred) | B. New unified trainer | C. No recipe, more slot apps |
|---|---|---|---|
| Pros | Reuses every gate and job that is proven on dev; migration keeps champions; one place to read a model | One code path for all purposes; simpler to explain | Least new code |
| Cons | Recipe must map to four existing shapes; compile code to test | Rewrites proven gates (44c, 48b); loses parity history; long proof | No target list, no versions, no single page; prompt apps have nowhere to land |
| Effort (agent days) | 41-61.5 (tasks.md) | 60-90 (estimate) | 10-15, and misses Requirements 1, 4, 6, 8 |
| Cost to run | as today plus trials (capped 2 USD each) | unknown until rebuilt | as today |
| Verdict | **Preferred** | Not now | Does not meet the ask |

## The recipe

### Shape

Typed JSON, schema version 1. Example: the TLC yellow demand recipe
(values are the planned defaults; numbers not measured yet are marked).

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
    "data":     {"source": "default", "version": 3, "settings": {"zoneShare": 0.95, "filters": []}},
    "features": {"source": "default", "version": 1, "settings": {"lags": [7, 14, 28], "calendar": true, "holidays": true}},
    "target":   {"source": "default", "version": 1, "settings": {"measure": "rides", "horizonDays": 7}},
    "train":    {"source": "default", "version": 1, "settings": {"schedule": "weekly MON 03:00"}},
    "judge":    {"source": "default", "version": 1, "settings": {"bar": "wape_gain >= 0.10 both bands"}},
    "score":    {"source": "default", "version": 1, "settings": {"schedule": "daily 02:00"}},
    "select":   {"source": "default", "version": 2, "settings": {"rule": "top_n_per_group", "n": 10, "group": "day", "minGapHours": 2, "peak": {"ridesAtLeastPct": 90, "speedAtMostPct": 25}}},
    "send":     {"source": "default", "version": 1, "settings": {"kind": "route", "route": "push-plans", "leadMinutes": 45}},
    "measure":  {"source": "default", "version": 1, "settings": {"control": "pairs", "share": 0.5, "measure": "rides", "windowDays": 28}}
  },
  "holdout": 0.5
}
```

`train`, `judge`, `store`, `monitor` and the experiment blocks have
settings but no `source` other than `default`; the API refuses another.

### Rules checked on save

- `purpose` is one of `forecast`, `rank`, `classify`, `segment`.
- `unit.kind` is one the family has a key for. Kinds: `zone_hour`
  (trip shape with `place_hour_day` grain), `customer`, `subscriber`,
  `card`, `account`, `order` (from the 44b table roles and the 39b
  shared entities). Else: "This data has no <unit> key".
- Every filter and feature expression passes the condition grammar the
  brain spec uses (`understand/check`). No free SQL.
- No leakage column is a feature (brain `AddLeakage`).
- `select.rule` is `top_n`, `top_n_per_group`, `score_at_least`,
  `score_at_most`; `n` at most 100,000.
- `send.kind` is `route`, `handoff` or `list_only`. A `zone_hour` recipe
  allows `route` and `list_only` only.
- `holdout` is 0.05 to 0.5; pairs force 0.5.
- Schedules are `weekly <DAY> <HH:MM>`, `monthly <D> <HH:MM>`,
  `daily <HH:MM>` or `on_new_version`, in UTC.
- Any word on fees or prices in send text passes the 48g fee check.

### Compile

| Purpose | Train flow runs | Score flow runs | Bar |
|---|---|---|---|
| `forecast` | `find/forecast` job with recipe settings (measure, zones, lags, horizon) in a new `--recipe` mode that writes a model file, not findings | forecast from the stored band models at the run day; select on forecast values | WAPE gain >= 0.10 both bands, 8 folds |
| `classify` | brain learn with the compiled `brain.Spec` | outcome score job | 44c gate |
| `rank` | `train/job.py` with the compiled program `Rank` | batch score job or Go scorer | value at budget, `min_gain_at_budget` 0.02 |
| `segment` | `find/segments` with recipe settings | assign segments; select a segment or the top N by segment value | ARI >= 0.8 |

The forecast finder today trains at each data version and writes
findings. The recipe mode keeps the same model code
(`find/forecast/model.py`), saves the two band models as files under
`models/<recipeId>/<version>/`, and the score flow loads them. The
finder keeps running for the brief; the recipe adds a schedule and a
target list.

### Storage

State table items:

| PK | SK | Holds |
|---|---|---|
| `RECIPE#<id>` | `LIVE` | pointer: live version, champion ref, accepted by, accepted at |
| `RECIPE#<id>` | `VERSION#<n>` | the whole recipe JSON, who made it (person, prompt, app, migration), from which version |
| `RECIPE#<id>` | `BLOCK#<block>#<v>` | one block version: source, settings or app ref, contract version, checks passed |
| `RECIPE#<id>` | `MOVE#<time>` | pointer moves: from, to, by, reason |
| `RECIPE#<id>` | `RUN#<flow>#<runId>` | flow runs: state, cost, block states |

Versions are immutable: a put uses `attribute_not_exists(SK)`. A move
first copies `VERSION#<old>` to
`s3://<artifacts>/recipes/<id>/backup/<old>.json`, then moves `LIVE`
with a condition on the old version, then writes `MOVE#`. Roll back is a
move to an earlier version.

## Flows and blocks

### Runner

One Step Functions state machine per flow: `ceap-<stage>-recipe-
experiment`, `-recipe-train`, `-recipe-score`. Each takes
`{recipeId, version, runId, runDay, mode}`. Before the first block it
runs the chain check: each block's input contract must equal the output
contract of the block before it (contract ids and versions from the
block table below). A failed check stops the run before any spend.

Each block state:

1. resolves the block version from the recipe version;
2. reserves cost at the budget gate (Glue steps);
3. runs the block: a Lambda for small blocks, a Glue job for heavy ones,
   the block app's Glue job for a code block;
4. validates the output JSON against the block's schema;
5. writes it to `executions/{runId}/{block}/output.json` and the block
   state to `RUN#`;
6. settles the gate.

`mode` is `run`, `practice` (replay data: send is skipped and says so)
or `single` (run one block from a saved input, for tests and the
"run this block" button).

Large data never sits in the JSON. Outputs hold table names with their
Iceberg snapshot ids, S3 keys, counts, numbers, cost and one sentence.

### Common output envelope

```json
{
  "contract": "features/1",
  "recipeId": "nyc-yellow-busy-zone-hours",
  "recipeVersion": 7,
  "block": "features",
  "blockVersion": 1,
  "source": "default",
  "runId": "r-2026-12-22-0300-1a2b",
  "startedAt": "2026-12-22T03:00:04Z",
  "endedAt": "2026-12-22T03:09:51Z",
  "costUsd": 0.31,
  "state": "passed",
  "sentence": "Built 9 features for 7,104,000 zone-hours from Jan 2011 to Jun 2016.",
  "data": { }
}
```

Values in the example are invented.

## Block contracts

`data` holds the block's own fields. Input is always the envelope of
the block before (or the flow input for the first block).

| Flow | Block | Input contract | Output `data` | Default code | Sources allowed | Checks on the output |
|---|---|---|---|---|---|---|
| Train | data and filters | flow input | `rows` table + snapshot, `rowCount`, `timeColumn`, `from`, `to`, `filtersApplied` | brain population, forecast `read_cells` | default, prompt | filters pass the grammar; rows > 0; time column present |
| Train | features | `data/1` | `features` table + snapshot, `columns[]` (name, type), `keyColumns`, `asOf` column | brain `generic.py`, forecast `features()` | default, prompt, code | one row per input key; number or text only; leak check on 3 cuts (44d); single-feature AUC <= 0.98 |
| Train | target | `features/1` | `examples` table (key, as-of, features, label or value), `positives`, `negatives` or `valueStats`, `horizonDays` | brain `SpecLabel`, forecast `targets()` | default, prompt | label strictly after as-of; 500 positives and 500 negatives (classify), 8 weeks (forecast) |
| Train | train | `target/1` | `model` S3 key (trees.json or band files), `params`, `trainWindow`, `calWindow`, `testWindow` | `learn.py`, `train/job.py`, `forecast/model.py` | default only | test window after all train rows |
| Train | judge | `train/1` | `metrics` (per purpose), `bar`, `passed`, `championMetrics`, `gapLow`, `sentence` | `trust/bins.py`, `forecast.backtest`, `train.decide_promotion` | default only | same test rows for challenger and champion |
| Train | accept | `judge/1` | `decision` (`auto`, `waiting`, `accepted`, `kept`), `champion` ref, `by` | proposals accept, brain `settle_champion` | default only | Accept needed when the recipe version is new or a block changed |
| Score | score | flow input + live champion | `scores` table + snapshot, `rows`, `scoredAt`, `modelRef` | `score/outcome.py`, `score/job.py`, scorer, forecast recipe mode | default, code | one score per unit; score in [0,1] for classify and rank, >= 0 for forecast; holdout test before Accept (code) |
| Score | store | `score/1` | `scoreTable`, `snapshot`, `rows` | outcome score writer | default only | rows equal score rows |
| Score | select | `store/1` | `targetList` table + snapshot, `listDate`, `targets`, `controls`, `rule`, `threshold` | chooser, 48g peak rule | default, prompt, code | target list schema (below); rule and threshold from the recipe; units known; controls never chosen by the app (CEAP assigns arms after select) |
| Score | send | `select/1` | `sent`, `skipped`, `destination`, `messageIds` S3 key, `practice` | route, handoff, push-plans executors | default, prompt, code | only `arm = target` rows; practice sends nothing; fee check on text |
| Score | monitor | `send/1` | `psiScore`, `psiTop[]`, `flag`, `experimentStarted` | `monitor/outcome_drift.py` | default only | reads the champion's reference |
| Score | measure | `monitor/1` + earlier target lists | `listsMeasured[]`, `effect`, `ci95`, `windowDone`, `sentence` | `UpliftInterval`, guidance pair measure, outcome SQL | default, prompt | only lists whose window ended; target and control from the same list |
| Experiment | setup | proposed version | `proposed` recipe JSON, `changedBlocks[]`, `trialPlan` (settings grid) | new | default only (a person, a prompt or an app makes the proposal) | recipe save rules; contracts fit |
| Experiment | trial | `setup/1` | `trials[]` (settings, model key, cost) | the train flow's blocks in `trial` mode on a sample | default only | at most 8 trials, cap 2.00 USD, each through the gate |
| Experiment | compare | `trial/1` | `rows` of trial against live: metric, gap low, passed | judge code on the live champion's test rows | default only | same later-window rows for all |
| Experiment | promote | `compare/1` | `promoted` version or `none`, `backupKey`, `reason` | new | default only | at least one trial passed; backup written before the move |

A code or prompt block that changes only its settings keeps its
contract. A contract change (a new version of `features/1`) is a CEAP
code change, never a customer change.

### Target list

One table per recipe in S3 Tables, appended per run:
`ceap.ds_<family>__targets_<recipeId>`. For people units it lives in
the personal table bucket (`ceap-<stage>-personal`) and is read in the
personal scope; pages read counts only.

| Column | Type | Meaning |
|---|---|---|
| `list_date` | date | the run day |
| `recipe_version` | int | the version that picked it |
| `run_id` | string | the score flow run |
| `unit_kind` | string | `zone_hour`, `customer`, ... |
| `unit_key` | string | `161#2016-06-30#18` or the customer key |
| `arm` | string | `target` or `control` |
| `score` | double | chance, rank score or forecast value |
| `rank` | int | 1 is first |
| `reason` | string | one plain phrase, for example "rides expected 2,140, slow" |
| `practice` | boolean | replay data |
| `sent_at` | timestamp | null for control and practice |

Arms come from `AssignArm(recipeId, unit_key, holdout)` for people, and
from the 48g matched pairs for zone-hours, after select. A select app
returns ranked units; CEAP assigns arms, so no app can pick its own
control.

## The experiment flow

- **Setup.** A proposal is a recipe version not yet live: a person's
  edit, a prompt's filled blocks, a code app swapped in, or the drift
  challenger (same recipe, fresh data). Setup writes the trial plan: the
  changed settings and at most 8 settings to try (for example the brain
  search of up to 8 XGBoost settings, or lags 7/14/28 against
  7/14/21/28).
- **Trial.** Each trial runs the train flow's blocks on the trial
  sample in Glue Flex: classify and rank on the train and calibration
  sample of 44c, forecast on the last 20 weeks of the zones that hold
  95% of rides. Cap 2.00 USD per experiment and 8 trials, set per team;
  the gate refuses a trial over the cap.
- **Compare.** The live champion and every trial are judged on the same
  later-window rows with the purpose's bar. A code app's own numbers are
  shown beside, never used.
- **Promote.** The best passing trial becomes a new version; the old
  live version is backed up; the train flow starts on the new version;
  its champion waits for Accept.

## Judge bars

| Purpose | Bar | Shown in words |
|---|---|---|
| forecast | WAPE gain over "same hour, same weekday, last week" >= 0.10 in both bands, 8 rolling folds | "Off by A% on rides a zone-hour; last week's pattern is off by B%" |
| classify, rare (< 5%) | lower bounds of PR-AUC gap and recall-at-0.5% gap > 0, calibration error <= base rate / 5, Brier skill low > 0 | "Finds C% of buyers in its top 10%; the rule finds D%" |
| classify, other | AUC gap, top-10% gain >= 10%, calibration error <= 0.05 | same |
| rank | value at budget gain >= 0.02 over champion or rule | "At N a day it picks E right; the rule picks F" |
| segment | ARI >= 0.8 between halves | "Groups stay the same in G% of rows" |

Plain accuracy is never a bar.

## Prompt to recipe

As the 47 query plan: Bedrock (Sonnet, temperature 0) gets the recipe
JSON schema, the family's tables with column meanings and roles, the
units the family has, and the existing recipes. It returns a recipe or
one block's settings. Code checks it with the save rules. One retry on a
parse failure, then "CEAP could not turn this into a recipe: <reason>".

- A unit the data cannot name is mapped to the nearest one it has: "Text
  riders before rush hour" becomes zone-hours sent to the owner's route,
  and the page says "Your data has no rider id. CEAP picks zone-hours;
  your app reaches its riders."
- A fee or price word without an owner fee policy is refused (48g).
- Fields left empty are listed: "CEAP did not fill: the send time."
- The plain-words view is rendered from the JSON by code, not by the
  model, so what the person reads is what runs.
- Cost: about 0.01-0.03 USD per prompt (estimate, Sonnet, about 6,000
  tokens in and 800 out).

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

- **Role.** `ceap-<stage>-block-<region>` extends the slot role: it
  reads the block input tables, which CEAP copies into the slot table
  bucket per run (as 44d does), and writes only
  `ceap_slot.run_<id>_out` and `block-out/<runId>/`. Explicit denies on
  landing, `models/`, the lake bucket and the personal store stay. No
  internet. This gives the app read access to the family's tables it
  needs through the copy, and write access to its own output only.
- **People keys.** For people units the copy carries the `__h` hashed
  key, never the raw key. CEAP maps hashed keys back after the contract
  check.
- **Send apps.** A send app is a Lambda app (spec 21 install saga), not
  Glue, because it must reach a host. It reaches only the hosts its
  manifest names and the person approved, and receives only target rows.
- **Contract check.** Output columns and types against the block
  schema; extra columns dropped; one row per unit; units must exist in
  the input.
- **Holdout test.** Score and select apps run in the experiment flow on
  the same later window as the default: score apps are judged by the
  purpose's bar; select apps by the outcome of their picks against the
  default's picks on past rows (value at budget). Both must have a gap
  low above 0.
- **Stop.** A block run past twice its estimate is stopped by the
  state machine timeout set from the estimate.

## Measure

- **People.** After `windowDays`, for each target list whose window
  ended: success rate of target rows against control rows on the
  recipe's measure (for repeat buyers: a purchase in the window),
  effect and 95% interval from `UpliftInterval`.
- **Zone-hours.** The 48g matched-pair measure: rides in treated against
  held zones, in the window.
- **Practice.** On replay data the window already lies in the data, so
  the measure runs at once and says "practice: measured on past rows,
  nothing was sent". Its effect is the model's pick quality, not a
  campaign's effect.

## The recipe page

`/data/<family>/recipes` lists recipes. `/data/<family>/recipes/<id>`:

```text
Busy zone-hours in the next 7 days        Live: version 7, accepted 22 Dec by you
Forecast · zone-hours · picks 10 a day · sends to your dispatch route

Train, weekly Mon 03:00                    [ data ]-[ features ]-[ target ]-[ train ]-[ judge ]-[ accept ]
Score, daily 02:00                         [ score ]-[ store ]-[ select ]-[ send ]-[ monitor ]-[ measure ]
Experiment                                 [ setup ]-[ trial ]-[ compare ]-[ promote ]     Try a change
```

Each block card: name, source chip ("CEAP default", "Your prompt",
"Your code"), state, last run and next run, last cost, the output
sentence, and "Change" on swappable blocks (default, prompt, code).
Opening a block shows its settings in words, its versions with "Roll
back", the diff of live against proposed, and "Run this block" in
single mode. At 390 px the chains stack as one column. The recipe list
and the Pipeline tab (spec 45) link both ways: each block run is a step
of the flow there.

Words: no API paths, no ids beyond the version number, no "SageMaker".

## API

| Route | Does |
|---|---|
| `GET /families/{id}/recipes` | list with purpose, unit, live version, champion metric, last list size |
| `GET /families/{id}/recipes/{rid}` | recipe, live pointer, block states, last runs |
| `POST /families/{id}/recipes` | create from JSON or `{prompt}`; returns the checked recipe or the problems |
| `POST /families/{id}/recipes/{rid}/blocks/{block}` | propose a block version: `{source, settings}` or `{source: code, app}` or `{prompt}` |
| `POST /families/{id}/recipes/{rid}/experiments` | start the experiment flow on a proposed version |
| `POST /families/{id}/recipes/{rid}/accept` | accept a version: moves the pointer with backup |
| `POST /families/{id}/recipes/{rid}/rollback` | move to an earlier version |
| `GET /families/{id}/recipes/{rid}/runs/{runId}/blocks/{block}` | the block output JSON |
| `GET /families/{id}/recipes/{rid}/lists` | dated lists with counts and measure state |

All routes check the 41b team scope. The MCP server gets
`list_recipes` and `get_recipe` (read only).

## Migration

A one-off job writes a recipe version 1 for each existing model, with
`source: default` and the settings it runs with today, and points
`LIVE` at it with the current champion. Brain outcomes become
`classify`; program rank models `rank`; the forecast finder per dataset
with a place grain `forecast` on rides; segments `segment`. Migrated
recipes have `send: list_only` unless a program already sends, which
keeps its destination. Score and train schedules keep their crons; the
old schedules are removed only after the recipe flows ran green twice.

## First proofs

1. **TLC yellow zone-hour demand.** Forecast recipe on nyc_yellow, rides,
   horizon 7 days, select the 48g peaks: top 10 zone-hours a day,
   2 hours apart, rides at or above the zone's 90th percentile hour and
   speed at or below its 25th, matched-pair controls, send to the
   push-plans route in practice mode. The brief action "busy here now"
   reads its measured numbers from the recipe's judge output (today:
   gain 23.2% for days 1-7 and 28.6% for days 8-14 on rides, version 2)
   and the WAPE itself, and the playbook state for this practice becomes
   checked on the data. Data ends in 2016, so every run is practice.
2. **Trip time in slow zone-hours.** Forecast recipe on speed (from
   distance and seconds sums, as 48b), select the 10 slowest zone-hours a
   day among zones with at least 50 rides that hour (chosen floor), list
   only. Measured speed gain today: 21.3% and 28.4%.
3. **Repeat buyers.** Classify recipe on online_retail_full: unit
   customer, label "an invoice in the 90 days after the as-of day"
   (event label), features the brain defaults per customer, select the
   top 500 (chosen) with a 20% control, send `list_only`. Data ends in
   Dec 2011, so the measure runs as practice. Falls back to Olist when
   retail's customer view is still not ready (walk-through 7, M2).

## Cost (estimate)

| Run | Estimate | From |
|---|---|---|
| nyc_yellow forecast train | 1.45-2.60 USD a week | 48b estimate |
| nyc_yellow forecast score and select | 0.05-0.15 USD a day | 2 G.1X workers, 5-10 min |
| retail repeat-buyer train | 0.10-0.40 USD a week | 44c PaySim runs 0.14-0.31 USD on 6.4M rows; retail 1.07M rows |
| retail score and select | under 0.05 USD a day | same |
| experiment | at most 2.00 USD each | cap |
| prompt | 0.01-0.03 USD | Bedrock estimate |
| block outputs and target lists | under 0.10 USD a month | S3 and S3 Tables |

Three proof recipes: about 15-30 USD a month on daily schedules.

## Correctness properties

1. A stored recipe version never changes (put-if-absent; property test).
2. Every pointer move has a backup file and a `MOVE#` item.
3. A target list never holds a control row with `sent_at` set.
4. A select app's output never changes arms.
5. No block reads an output other than the one before it.
6. A swapped block cannot reach Accept without a passed contract check
   and holdout test in the same version.
7. A zone-hour recipe never has a people unit or a people destination.
8. Compile of a migrated recipe gives back the spec it came from.

## Risks

- The forecast finder's recipe mode needs saved band models; today it
  trains and forecasts in one run. Saving and reloading may need a
  version pin for XGBoost (2.1.3 today).
- Retail's customer view is not ready; proof 3 may need Olist, where
  repeat buying is rare and the bar may fail.
- Block outputs add one S3 read and write per block; small, but the
  chain check must stay fast enough for a daily run.
- Code apps on people units see hashed keys only; an app that needs the
  raw key cannot run, by design.

## Files and owners

| Area | Files (new unless marked) |
|---|---|
| Recipe store and compile | `services/internal/models/modelrecipe/{recipe,check,compile,store,move}.go` |
| Block contracts | `services/internal/models/modelrecipe/contracts/*.json`, `jobs/src/ceap_jobs/blocks/contract.py` |
| Runner | `infra/lib/recipe-states.ts`, `services/cmd/blockrun` |
| Forecast recipe mode | `jobs/src/ceap_jobs/find/forecast/job.py` (changed), `jobs/src/ceap_jobs/blocks/forecast.py` |
| Target list and select | `jobs/src/ceap_jobs/blocks/select.py`, `infra/lib/lake-tables.ts` (changed) |
| Measure | `jobs/src/ceap_jobs/blocks/measure.py` |
| Experiment | `services/internal/models/modelrecipe/experiment.go`, `infra/lib/recipe-states.ts` |
| Prompt | `services/internal/models/modelrecipe/prompt.go` |
| Block apps | `services/internal/platform/app/manifest.go` (changed), `infra/lib/block-role.ts` |
| API | `api/openapi.yaml` (changed), `services/internal/platform/api/recipes.go` |
| Web | `web/src/pages/data/Recipes.tsx`, `RecipePage.tsx`, `BlockCard.tsx` |
| Brief link | `services/internal/understand/writeup/pick.go` (changed), `understand/domain` (changed) |
| Docs | `docs/13-how-ceap-learns.md`, `docs/08-app-store.md` (changed) |
