# Design: Understanding with models

## Overview

Milestone 48 adds four kinds of model that need no label (forecast,
segmentation, anomaly, change finder), a Bedrock analyst whose every
idea CEAP checks with code on facts the analyst did not see, and
model-driven actions such as a peak push. All model work runs in Glue,
the compute CEAP already uses for XGBoost since milestone 42. Every
output is stored per data version and judged before it shows.

```text
ingest -> checks -> anomaly:rows -> cube (+ place_hour_day)
any cube start (ingest, POST /datasets/{id}/cube, catch-up)
   -> Glue end handler endCube, SUCCEEDED only
   -> CubeReady event
   -> understand-with-models (Step Functions)
        1. pick finders from shape and roles
        2. gate (cost check, kind finder)
        3. build profiles (own job, own table)
        4. run finders in parallel (Glue), each with its judge
        5. analyst (Bedrock) proposes hypotheses from a coarse brief cut at T
        6. code checks each one after T or at a finer grain (Map state)
        7. propose model-driven actions (wait for Accept)
        8. refresh the home, picture, run lines and knowledge entries
```

The trust rule does not change. Bedrock proposes and words. Code
counts. A number on screen comes from SQL or a stored model output.

## What CEAP has today

### Checked in code (develop f949d7a)

| Area | Where | What it does |
|---|---|---|
| Bedrock labels | `services/internal/platform/llm/bedrock.go` | Column meaning, Converse API, model `amazon.nova-lite-v1:0` by default (`infra/lib/stage-config.ts:8`) |
| Bedrock wording | `understand/business/wording.go`, `understand/cube/phrase.go` | Words mined questions and answers; `CheckPhrase` refuses a number outside the answer |
| Bedrock agent | `platform/agent`, `cmd/proposer` | Drafts proposals; own model id `proposerModelId` |
| Bedrock plans | `understand/askceap`, `platform/kb` | Spec 47: typed plans `{table, grain, join, measures[], groups, filters[{column, op, value}], order, limit}` (`askceap/plan.go:24-32`) rendered by `askceap/render.go:30`; Sonnet 4.6 and Haiku 4.5 profiles (`infra/lib/understanding.ts:11-14`, `CEAP_ASK_MODEL_ID` in `control-stack.ts`) |
| XGBoost | `jobs/src/ceap_jobs/learn.py`, `brain/`, `train/`, `score/` | Labelled outcomes in Glue 5.0: taxi tip, PaySim fraud, card fraud (`ingest-jobs.ts:17`) |
| Row anomaly | `jobs/src/ceap_jobs/anomaly` | Isolation Forest on single rows, scikit-learn 1.5.2 (`anomaly-job.ts:11`), top 0.1% |
| Log templates | `jobs/src/ceap_jobs/logmine` | 400 templates on hdfs_1b |
| Guidance | `understand/cube/guidance.go:38-106`, `act/program/guidance.go:23`, `platform/api/guidance.go:43` | Spec 46d: `Guidance` with `Hours`, `Schedule`, `Pairs`, `Power`, `Replay`; `StartGuidance` |
| Cube end | `platform/api/cube.go:304-341` | `endCube` sees every cube run end; `tellAfterCube` tells the story |
| Flows | `models/pipeline/flows.go`, `flows_read.go:117-125` | `Triggers`, `Last`, `Next` per flow, cached 10-60 s |
| SageMaker | none | Removed in milestone 42 |

### The NYC Yellow story

`understand/cube/trip.go` builds the story from six aggregates. The
places statement writes `words(p.Place) + " " + pl.id` (`trip.go:252`),
and the slow-zone sentence prints the id too (`trip.go:255`). The zone
names are read for answers in `ask_enrich.go:283` (`zoneNames`) and
are not reused in the story.

### The picture

`models/pipeline/understood.go:14-17` draws four lanes: "Your data",
"What CEAP read", "What CEAP can predict", "What CEAP proposes".
Outside sources are cards at the end of "What CEAP read", so they read
as later steps. The proposal card names `GET /datasets/{id}/actions`
(`understood.go:224`), added on purpose in spec 45 (commit cf2f55e).
The picture is drawn inside the Summary (`web/src/pages/data/
Summary.tsx:55`, `UnderstoodPanel`), whose height budget is 1,900 px
(`web/e2e/demo.datahome.spec.ts:15`).

## Designs compared

### Where the models train and score

Cost is not a concern for the owner. The choice is on fit and
simplicity. Prices are us-east-1 list prices, estimates: Glue 0.44 USD
per DPU-hour, Athena 5 USD per TB scanned.

| | A. Glue: Spark plus Python libraries (preferred) | B. SageMaker training and batch transform jobs, no endpoint | C. Bedrock only | D. Athena SQL statistics only |
|---|---|---|---|---|
| How | Finders are Glue 5.0 jobs that read the cube and profile tables, train with XGBoost 2.1.3, scikit-learn 1.5.2, statsmodels and ruptures, and write Iceberg tables | DeepAR or Chronos for forecasts, built-in k-means and Random Cut Forest, batch transform to S3, then a load job into Iceberg | The model reads cube numbers and states patterns | Window functions: seasonal naive forecast, z-scores, shares |
| Pros | Same compute, IAM, cost check, run records and Flows reader as today; no data export; outputs land next to the cube | Strong built-in time-series models; managed training | No new jobs; fast to build | Cheapest; exact |
| Cons | We own the model code; two new Python pins (statsmodels, ruptures) | Brings back the role, states and parity work milestone 42 removed; data export; a second run record path | Breaks the trust rule: numbers and patterns come from model text and cannot be judged | No clustering, no learned forecast, no change finder; a report, not understanding |
| Effort (days, estimate) | 45-65.5 (all of 48) | 52-76 (adds 7-10 for the SageMaker path) | 15-20, but cannot meet Requirement 10 | 10-14, but cannot meet Requirements 2, 3 and 5 |
| Monthly cost, 6 families, 1 load each | 5-14 USD | 9-27 USD | 2-10 USD | 1-3 USD |
| Idle month | 0 USD compute; under 0.10 USD storage | 0 USD compute (no endpoint); under 0.10 USD storage | 0 USD | 0 USD |

**Verdict:** A. It fits the jobs, state machines and cost check CEAP
already runs, and it keeps one training path. D's rules are kept inside
A as the baselines every model must beat. B stays open for one case: a
forecaster that A cannot beat the baseline with on two families; then
48b may add a Chronos batch transform job, decided in the 48.P report.
Amazon Forecast is not an option: it closed to new customers in 2024.

### Where per-entity profiles live

| | A. Own table `ds_<id>__profiles` (preferred) | B. A cube grain `entity_profile` | C. Computed inside each finder |
|---|---|---|---|
| Pros | The cube keeps its rule that no key or personal column is a dimension (`cube/plan.go:97-114`); Ask CEAP never sees it; can live in the personal catalog | One pass with the cube | No new table |
| Cons | One more job (0.05-0.30 USD a run) | Per-card rows become askable through spec 47 (`askceap/plan.go:71`), which defeats "questions about one person are declined" (commit 4bd7382) | Three finders build the same profile three ways; no single place to check what leaves |
| Effort (days, estimate) | 1.5-2.5 | 1-1.5 | 2-3 |

**Verdict:** A.

## Part 48a: Grain, profiles, outputs, the run machine

### New cube grain

The cube job (`jobs/src/ceap_jobs/cube/aggregate.py`, `infra/lib/
cube-step.ts`) gains `place_hour_day`: place x date x hour, with
`rows`, `clean_rows` and the distance and duration sums only. It is a
row grain, so it costs one more full shuffle over 962M rows on
nyc_yellow. `place_day` is then derived from it in the same job, which
saves the `place_day` pass. Estimated size: 5-9 million cells, mostly
small (estimate from `place_day`, not a base-table count). The grain is
not added to the spec 47 grain list, so no 47 plan moves to it
(commit d55c8c7 picks the finest fitting grain).

Cost: measured cube runs on dev on 2026-12-18 used 2,693 to 17,905
DPU-seconds on 20 G.1X workers (0.33 to 2.19 USD). The grain adds an
estimated 10-30% net of the saved pass: 0.05 to 0.65 USD.

### Profiles

A Glue job `ceap-<stage>-profiles` writes `ds_<id>__profiles`: one row
per entity, with the measures of Part 48c. For a key that `hidden()`
marks personal, the table goes to the personal catalog
(`ceap-<stage>-personal`) with the same grants as the source table.
Label columns from 44b roles are excluded. For the telco family, the
job joins subscribers, sessions and complaints on the subscriber key;
this is why profiles are not a cube grain (the cube job reads one
table).

### Python pins

`statsmodels` and `ruptures` are not pinned today. The integrator
adds both to `jobs/pyproject.toml` and `jobs/uv.lock`, confirms cp311
wheels for Glue 5.0, and passes them per job in a module list like
`ANOMALY_MODULES` (`infra/lib/anomaly-job.ts`).

### Output tables

One Iceberg table per finder and dataset: `ds_<id>__find_forecast`,
`__find_segments`, `__find_anomalies`, `__find_changes`, and
`ds_<id>__hypotheses`. Every row holds `_dataset_version`, `finder`,
`run_id`, `judge` (name, value, bar, passed) and the code version. A
new version never overwrites an older one. For a personal entity key,
`__find_segments` and `__find_anomalies` keep member keys in the
personal catalog only; the tables catalog copy holds sizes, centres and
counts.

### CubeReady

`endCube` (`platform/api/cube.go:306`) sends `CubeReady` (dataset,
version, family, cube run id) on `SUCCEEDED` only, next to
`tellAfterCube`. Every cube passes there: the ingest cube step,
`POST /datasets/{id}/cube` (`cube.go:95-124`) and the catch-up. The
ingest chain does not send it, because it moves failed and skipped
cube runs to the same next state as a success (`cube-step.ts:39-42,
52-53`). `CubeReady` also closes the gap spec 47 found, where
`DatasetReady` fires before the cube exists.

### The machine

`understand-with-models` (new `infra/lib/understand-models.ts`):

1. `PickFinders` (Lambda): reads shape, roles, history length and
   series volume; writes the finder list and the skip reasons.
2. `GateFinders`: the cost check of spec 43b with step kind `finder`.
3. `BuildProfiles` (Glue), when an entity table exists.
4. `RunFinders` (Parallel): one Glue run per finder, sized by the
   ingest sizing rules. A failed finder does not stop the others; its
   card shows the failure.
5. `Analyst` (Lambda): builds the brief, calls Bedrock, validates the
   JSON.
6. `CheckHypotheses` (Map state, at most 4 at once): each check starts
   a cube query or a heavy query (`infra/lib/heavy-query.ts:70`) and
   waits for it, then a Lambda sets the verdict.
7. `ProposeActions` (Lambda): model-driven proposals (48g).
8. `Refresh`: the home (with run lines), the picture and the spec 47
   knowledge entries.

The machine, `BuildProfiles` and the finder states go into the flows
registry (`models/pipeline/flows.go`, `testdata/bindings.json`) as a
flow `understand_with_models` with trigger "after each cube". Card to
flow map: cube cards -> `new_data`; finder and model cards ->
`understand_with_models`; trained outcome cards -> `train_score` or
`relearn`; outside data -> `import`; proposals -> their program flow.

### Catch-up

A Lambda `catch-up` (new `services/cmd/catchup`) runs once at deploy
and daily at 04:00 UTC:

1. List the newest READY version of each family's story and entity
   tables. Skip lookups (taxi_zones, weather, fhv_trips), probes and
   fixtures. Dev today: about 8 families, out of 51 READY versions.
2. Skip a version that has finder output.
3. A version with no cube (for example `tlc_yellow` version 2, the
   telco tables) starts one through the same code path as
   `PostDatasetCube`; the machine then starts on its `CubeReady`.
   A version with a cube starts the machine directly.
4. One version at a time. Before each, it checks that the stage cap
   `CEAP_DATA_JOBS_USD` (60 USD on dev) has at least 20 USD left after
   the estimate, and that no user ingest is waiting at the gate.
   Otherwise it stops for the day and says so.

Older versions run on a person's request from the model page.

## Part 48b: Forecast

- **Input:** `place_hour_day` for trips, for the zones that hold 95%
  of rides; `hour_level` and `template` grains for logs; `day` for
  transactions.
- **Origin rule:** every feature is known at the forecast origin.
  Calendar (hour, weekday, month), the holiday calendar of 46c and lags
  of the target that end at or before the origin. No weather after the
  origin (`ds_weather_central_park` holds observed weather to
  2026-12-11, so reading it would leak the future in any backtest).
- **Method:** two direct global XGBoost regressors per dataset and
  measure, one per horizon band:
  - days 1-7: lags of 7, 14 and 28 days at the same hour, and the
    4-week mean at the same weekday and hour;
  - days 8-14: lags of 14, 21 and 28 days, and the same 4-week mean.
  Zone id is a category. Training runs on the Glue driver (about 7
  million rows for nyc_yellow, one G.1X driver), not in per-series
  UDFs. Speed is forecast as distance per hour from the sums.
- **Baseline:** same hour, same weekday, last observed week, repeated
  for days 8-14.
- **History:** at least 20 weeks (8 weekly folds, a 28-day lag and an
  8-week training window). With 8 to 20 weeks the baseline shows,
  labelled "Baseline only". hdfs_1b (13 weeks) is such a case.
- **Judge:** rolling origin, 8 weekly folds at the end of the data,
  with the origin rule at each fold. WAPE per band against the
  baseline. Shown when the model beats the baseline by at least 10%
  relative in both bands; else the baseline shows, named.
- **Interval:** the 10th and 90th percentile of fold errors per series
  and band.
- **Peaks:** a zone-hour is a peak when forecast rides are at or above
  the zone's 90th percentile hour and forecast speed is at or below its
  25th percentile, both from the 8 weeks before the origin.
- **Cost (estimate):** nyc_yellow 10 G.1X workers for 20-35 minutes,
  1.45-2.60 USD a run with the backtest. card_history and paysim_full
  2 workers, 5-10 minutes, 0.07-0.15 USD. hdfs_1b baseline only, under
  0.05 USD.

## Part 48c: Segmentation

- **Profiles:** zones: 48 hourly shares (24 weekday, 24 weekend),
  speed, fare per mile, card share. Cards: merchant code shares (top 30
  codes), amount band shares, night share, chip share. Telco customers:
  tenure, monthly spend, service count, sessions per week, complaints.
  Templates: 24 hourly shares, level mix. No label column.
- **Method:** scikit-learn `KMeans` on the driver (265 zones, 6,139
  cards, 5,000 subscribers all fit), standardized, k from 3 to 8 by
  silhouette among the k whose smallest group holds at least 20
  entities.
- **Judge:** 5 reruns on 80% subsamples with seeds 1 to 5; adjusted
  Rand index at least 0.8.
- **Names:** the analyst names each group from its centre. A name is
  kept only when its claim passes a check against the centre.
- **Cost (estimate):** under 0.10 USD a run on any dev family.

## Part 48d: Anomaly over time and over entities

- **Eligible series:** the entities that hold 95% of the measure (54
  zones for nyc_yellow, by query 5920b658), each zone x hour. A series
  with MAD = 0 is skipped and counted as "too sparse to judge".
- **Time:** STL (statsmodels) with a weekly season per series. Robust
  z = (x - median) / (1.4826 x MAD) of the residual; flag at 4.
- **Entities:** Isolation Forest (100 trees, as `anomaly/model.py`) on
  `ds_<id>__profiles`, top 0.1%, with at least 1 and at most 20 flags.
- **Judge:** 50 injected spikes on a copy of the eligible series, each
  of 1.5 to 3 times its series' threshold (4 x 1.4826 x MAD). A spike
  of 1.5 times the threshold has a robust z of about 6, so a working
  finder finds it. Recall at least 0.8. Where a label exists, the
  fraud share among flagged entities against the overall share is
  stored and shown on the model page. card_history overall: 105,740 of
  24,937,300 rows (0.42%).
- **Budget:** at most 20 time flags a month per dataset reach the
  Summary, largest residual first. Entity flags reach it only as
  counts and shares: "6 cards of 6,139 look unusual; 4 of them hold
  fraud rows."
- **Cost (estimate):** nyc_yellow 0.20-0.45 USD; others under 0.15 USD.

## Part 48e: Drivers and change points

- **Change points:** PELT (`ruptures`, cost `l2`, penalty by BIC) on
  monthly and weekly series of the main measure.
- **Drivers:** for each change beyond the spec 46 noise band, a split
  by one dimension at a time (zone, borough, hour band, payment type,
  merchant code):
  - count measure C = sum of c_i: part_i = c_i(after) - c_i(before).
    The parts sum to the total exactly.
  - rate measure R = sum of w_i r_i, with w_i the share of value i:
    mix_i = (w_i1 - w_i0) x (r_i0 + r_i1) / 2 and
    rate_i = (r_i1 - r_i0) x (w_i0 + w_i1) / 2. With these midpoint
    weights mix plus rate sums to R1 - R0 exactly.
  Code checks the sum within 0.5 rides or 0.01 of the unit.
- **Judge:** leave one period out; the change point moves at most 1
  period.
- **Cost (estimate):** under 0.10 USD a run; it reads the cube only.

## Part 48f: The analyst

### Brief

Built by code, at most 30,000 tokens:

- dataset meaning and roles (44b) and the outside data loaded (46c);
- the month and year grains only, cut at T (the start of the last 25%
  of the data; nyc_yellow: T = 2015-07-01);
- finder outputs that passed their judge, as of T: group sizes and
  centres for groups of at least 20 members, flag counts, change
  dates;
- the spec 47 knowledge entries;
- the numbers the story and the Summary show, marked "already shown".

It never holds raw rows, entity keys, profile rows or cells under 20
rows. Model: the spec 47 Sonnet 4.6 profile (`ASK_PROFILE`), with
Haiku 4.5 for repair calls. No Nova Lite fallback. One call a version,
up to 2 repair calls when the JSON fails its schema.

### Output

At most 12 hypotheses. Each check is one of two typed inputs.

A spec 47 plan as built, for example "after T, weekday evening rides
in Upper East Side South fell more than the city total":

```json
{
  "claim": "After mid-2015, weekday evening rides in Upper East Side South fell faster than in the city as a whole.",
  "kind": "compare",
  "checks": [
    {
      "plan": {
        "table": "ds_nyc_yellow__cube",
        "grain": "place_day",
        "measures": [{ "name": "rides", "measure": "rows" }],
        "groups": ["year"],
        "filters": [
          { "column": "place", "op": "=", "value": "237" },
          { "column": "day_type", "op": "=", "value": "weekday" },
          { "column": "day", "op": ">=", "value": "2015-07-01" }
        ],
        "limit": 10
      },
      "expect": "down",
      "against": "city"
    }
  ]
}
```

A finder read, with its own schema:

```json
{ "finder": "forecast", "dataset": "nyc_yellow", "measure": "rides",
  "filters": [{ "column": "zone", "op": "=", "value": "237" }],
  "expect": "up", "after": "origin" }
```

Kinds: `compare`, `trend`, `share` (47 plans), `contribution`,
`forecast`, `group`, `flag` (finder reads), and `curated` for the
yellow vs for-hire answer (`ask_enrich.go:440-470`), since
`fhv_trips` is an enrich source and no 47 plan can read it
(`freeask_scope.go:71-89`). A plan the renderer refuses makes the
hypothesis *cannot check*.

### Verdicts

Code runs every check after T or at a finer grain than the brief
(zone, hour, day), and sets one verdict:

- *held*: direction right and the effect at or above the minimum
  effect size: the spec 46 noise band where one exists
  (`cube/ladder.go:167`, monthly), else 5% relative, with at least 20
  rows on each side;
- *did not hold*: direction wrong or the effect smaller;
- *cannot check*: no data, small cells, refused plan or over the cost
  check.

There is no significance test: at 100 million rows any difference is
significant. Then a held idea whose result matches a number marked
"already shown" (same measure, grain and filter, within rounding) is
marked *repeat* and dropped. Only novel held ideas count and show.

CEAP writes each finding sentence from a template with the check's
numbers. The analyst's words are used only when `CheckPhrase` passes.
Cause words (`askceap/ask.go:46` `causeWords`: cause, because, raises,
affects, why, reasons, lead to, drives, makes) are refused unless the
strength is *proven by test*. "While" and "at the same time" are
allowed.

### Who runs the checks

Checks run with a system principal `ceap-analyst`. It holds the family
owner's unit (`freeask.go:145` decides access from the caller) and has
no grant on the personal catalog.

### Trap set

40 false claims across five families must give 0 *held*. A second set
of 20 claims, each a number the page already shows, must give 0 novel
ideas. 48.P reports the novel held share per family.

### Cost

Analyst: 0.10 to 0.60 USD a version (estimate). Cube checks: under
0.01 USD each; a heavy check on a base table scans about 0.5-2 GB
(0.003-0.01 USD).

## Part 48g: Model-driven actions

### Peak push (taxi) as a guidance program

The peak push is the spec 46d `Guidance` program with two inputs
changed:

1. **Zones and hours.** `Hours` and the treated zones come from the
   48b peaks: the top 10 zone-hours by forecast rides in the next 7
   days, at least 2 hours apart in the same zone. Only peak zones that
   have a matched pair (`MatchPairs`) are treated; each pair's other
   zone is held out.
2. **Send time.** `Schedule` gains a send time: the peak hour start
   minus 45 minutes (owner can set 15 to 120).

Everything else is the existing program: the fixed non-touching pairs,
the 50% holdout, `PowerCheck`, the replay labelled "replay, not a
test", the measurement and stop rule, route delivery and the person's
start through `StartGuidance`. A plan whose power check fails says so
and has no Accept.

- **Text.** A fixed template, no analyst rewording: "Heavy traffic
  expected in {zone} around {hour}. Trips may be slow. Leave earlier or
  plan another way."
- **Fee line.** Only when a fee policy covers the zone and hour:
  "A peak fee of {amount} applies from {from} to {to}." The amount is
  read from the policy. A fee policy is a new owner record:
  `PUT /families/{id}/policies/peak-fee` with zones, hours and amount.
  CEAP never computes or guesses a fee.
- **Fee check.** Without a covering policy the text check refuses
  `[$€£¥]`, a number followed by a money unit (`\d+(\.\d+)?\s*(usd|
  dollars?|cents?)`), and the words fee, price, surcharge, toll,
  charge, extra, surge, rate and cost. A word-list test covers each.
- **Audience.** Sum of forecast rides in the target zone-hours with
  its 80% interval, labelled "rides expected, not people reached".
- **Route.** The guidance program's route delivery: the route webhook
  (`act/executor` kind `route`) or the SNS topic
  `ceap-<stage>-push-plans`, which the owner's backend subscribes to.
  The owner's app sends the pushes (AWS End User Messaging push or SNS
  mobile push). CEAP holds no device token.
- **Wait time.** Not in the data. The card says "Wait times: not in
  this data. Your app can send them back."

### Risky merchant warning (card)

1. **Pick.** A merchant code or pattern flagged by 48d or 48c whose
   fraud share is at least 5 times the overall share, with at least 20
   fraud rows. In dev data merchant code 5045 qualifies (56.25% against
   0.42%), from injected scenarios.
2. **Audience.** Cards with a transaction at that pattern in the last
   30 days of data, read in the personal scope. The GUI shows the
   count only. Card ids go only to the issuer's route.
3. **Control.** 50% of cards held out at random, fixed per plan.
4. **Text.** Fixed: "We saw unusual activity at some {merchant type}
   sellers. Check your recent payments and tell us if one is not
   yours." It never says a card is stolen.
5. **Measure.** Fraud rows and disputed rows per card in the next 30
   days of new data, target against holdout.

### Suggested actions card

48g writes action records only. The Summary build (48h) puts the top
model-driven action first, then the spec 46 actions.

## Part 48h: GUI

### Summary: What the models found

At most 4 items, one sentence each, then a chip and a link:

| Text | Chip | Link |
|---|---|---|
| Upper East Side South is busiest on weekdays at 18:00 and moves at 7.8 mph then. | Measured | Evidence |
| Three kinds of zone: daytime office, night life, airport. | Groups, stable | Model |
| Forecast for the next 14 days beats "same as last week" by {x}%. | Forecast, backtest | Model |
| 6 cards of 6,139 look unusual; 4 of them hold fraud rows. | Unusual cards | Model |

Rows show shape only; the numbers come from the build.

**Word budget.** The card replaces the story statements it repeats:
the places sentence (about 45 words) and the busiest hour sentence.
The ideas count line moves to the evidence page. Picture run lines
show on hover, focus or in the engineer view only. 48h.2 measures the
nyc_yellow Summary word count before and after, and adds the result to
the e2e test next to the 1,900 px height test.

### Names, not ids

J copies `zoneNames` into a shared reader `understand/cube/
zonenames.go`, used by the story, the findings, the actions and the
picture. A place shows "Penn Station/Madison Sq West (Manhattan)". The
id shows in the engineer view only. The integrator removes the old
copy in `ask_enrich.go` at merge.

### The picture

- Lanes: "Your data", "What CEAP read", **"What the models found"**,
  "What CEAP can predict", "What CEAP proposes".
- The new lane has one card per finder: Forecast, Groups, Unusual
  days, What changed, Ideas tested. A skipped finder shows its one-line
  reason as a dashed card.
- **Outside data** moves to the "Your data" lane as a group under the
  tables, with a labelled line to the table it joins ("joins on
  pickup zone"). No arrow runs from an outside card into a read step.
- **Run line** on every card, from the flows map above:
  - after each cube: "Runs on its own after each load. Last run
    18 Dec 22:20. Next: after the next load."
  - on a schedule: "Runs on its own every day 04:00 UTC. Last run
    18 Dec. Next 19 Dec."
  - by a person: "Runs when a person accepts it."
  - never run: "Not run yet."
  On the Summary it shows on hover, focus or in the engineer view.
  Each run line links to the Pipeline tab.
- The proposal card's engineer names show the flow name, not an API
  path. This reverses spec 45 (commit cf2f55e) at the owner's request.

Run lines are read once per family in the home refresh (from the
flows reader, `flows_read.go:117-125`: `Triggers`, `Last`, `Next`) and
stored with the home, so the Summary does no live AWS read.

### The Pipeline tab

Every `StepCard` gains `runs` with the full words (who starts it,
trigger or schedule, last run, next run). A step with no flow says
"Runs inside the load" and names the flow it belongs to.

### The model page

`/families/{id}/models/{finder}`: the judge, its value and bar, pass
or fail, the label share for anomaly finders, the skip reason, the
runs per version, and a button "Run for an older version".

## Worked example: nyc_yellow

Finders run: forecast (rides, speed, 54 zones), groups (zones),
unusual days (54 zones), what changed. The change finder is expected
to find the 2015 step and split it by borough and hour band. The
analyst sees month and year grains up to 2015-07-01 and is checked on
zone and hour facts and on the months after. The peak push picks
weekday evening hours in Upper East Side zones, uses their 46d pairs,
passes or fails the power check, and states rides expected, not
people. On dev this is a replay over 2016-12 with origin 2016-11-30.

## Worked example: card_history

Finders run: profiles (cards, personal catalog), forecast (count and
amount per day), groups (cards, sizes and centres only), unusual cards
(counts) and days, what changed. The anomaly finder is expected to flag
the injected scenarios; its label check reports the fraud share among
flagged cards. The action is the risky merchant warning, routed to the
issuer's system.

## Correctness properties

1. Every number on a finding equals the value in its stored check or
   model output for the shown `_dataset_version`.
2. A finder output whose judge failed never appears on the Summary.
3. Every hypothesis has exactly one verdict and is stored, held, repeat
   or not.
4. No forecast feature reads data after its origin.
5. No entity key, profile row or member list reaches Bedrock, the
   cube, Ask CEAP or the Summary.
6. A message text without a covering fee policy matches no fee word,
   currency sign or money amount.
7. No push or warning plan leaves CEAP before Accept.
8. Driver parts sum to the total change within the stated tolerance.
9. A place shows a name whenever the zone lookup holds its id.
10. Every picture card has a run line; no outside-data card has an
    arrow into a step card.
11. `CubeReady` fires only after a cube run that SUCCEEDED.
12. A dataset with no time column (ibm_telco_churn) runs no forecast,
    no time anomaly and no change finder, and says why.
13. The nyc_yellow Summary word count and height do not grow.

## Risks

- **Main risk: the forecast does not beat "same as last week".** Taxi
  demand is very regular, so the 10% bar may fail. Then the baseline
  shows, named, and the peak push still works from it. If it fails on
  two families, 48.P decides on the Chronos batch transform path.
- **Few novel ideas.** With the brief cut at T and repeats dropped,
  the analyst may hold few ideas. A family with under 2 novel held
  ideas shows only the finder findings. 48.P reports the share.
- **The power check fails for peak pushes.** Peak zone-hours are a
  subset of the 46d pairs, so power may drop. The plan then says so
  and offers no Accept, as 46d does.
- `place_hour_day` adds a shuffle to the nyc_yellow cube; 48.P
  reports its measured DPU-seconds.
- Dev data is historical (taxi ends 2016-12-31). Pushes and warnings
  can only be replayed; the label "replay, not a test" stays.
- Card data is synthetic with injected fraud; findings describe the
  data, and the card says so.
