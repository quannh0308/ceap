# Design: Understanding with models

## Overview

Milestone 48 adds four kinds of model that need no label (forecast,
segmentation, anomaly, change finder), a Bedrock analyst whose every
idea CEAP checks with code, and model-driven actions such as a peak
push. All model work runs in Glue, the compute CEAP already uses for
XGBoost since milestone 42. Every output is stored per data version and
judged before it shows.

```text
ingest -> checks -> anomaly:rows -> cube (+ place_hour_day, entity_profile)
   -> CubeReady event
   -> understand-with-models (Step Functions)
        1. pick finders from shape and roles
        2. run finders in parallel (Glue), each with its judge
        3. analyst (Bedrock) proposes hypotheses as typed checks
        4. code runs every check (Athena, spec 47 plan renderer)
        5. propose model-driven actions (wait for Accept)
        6. refresh the home, picture and knowledge entries
```

The trust rule does not change. Bedrock proposes and words. Code
counts. A number on screen comes from SQL or a stored model output.

## What CEAP has today

### Checked in code (develop 86dffc1)

| Area | Where | What it does |
|---|---|---|
| Bedrock labels | `services/internal/platform/llm/bedrock.go` | Column meaning, Converse API, model `amazon.nova-lite-v1:0` by default (`infra/lib/stage-config.ts:8`) |
| Bedrock wording | `understand/business/wording.go`, `understand/cube/phrase.go` | Words mined questions and answers; `CheckPhrase` refuses a number outside the answer |
| Bedrock agent | `platform/agent`, `cmd/proposer` | Drafts proposals; own model id `proposerModelId` |
| Bedrock plans | `understand/askceap`, `platform/kb` | Spec 47: typed query plans rendered by `cube/query.go`, knowledge base on S3 Vectors |
| XGBoost | `jobs/src/ceap_jobs/learn.py`, `brain/`, `train/`, `score/` | Labelled outcomes in Glue 5.0: taxi tip, PaySim fraud, card fraud |
| Row anomaly | `jobs/src/ceap_jobs/anomaly` | Isolation Forest on single rows, check `anomaly:rows`, top 0.1% |
| Log templates | `jobs/src/ceap_jobs/logmine` | Template mining for logs (400 templates on hdfs_1b) |
| Drift | `jobs/src/ceap_jobs/monitor` | Feature and outcome drift for live models |
| SageMaker | none | Removed in milestone 42 (role, states, endpoint seam) |

### The NYC Yellow story

`understand/cube/trip.go` builds the story from six aggregates. The
places statement writes `words(p.Place) + " " + pl.id` (`trip.go:252`),
so zone 186 reads "pu location id 186". The zone names are already read
for answers in `ask_enrich.go:283` (`zoneNames`) and are not reused in
the story. 48h moves that reader into the story and the picture.

### The picture

`services/internal/models/pipeline/understood.go` draws four lanes:
"Your data", "What CEAP read", "What CEAP can predict", "What CEAP
proposes". Outside sources are cards at the end of the "What CEAP read"
lane (`readLane`, `sourceCard`), so they read as later steps. The
proposal card's engineer names hold `GET /datasets/{id}/actions`
(`proposeLane`). No card says when it runs. Spec 45 built the Flows
reader (`Flow.triggers`, `lastRun`, `nextRun`) for the Pipeline tab;
the picture does not use it.

## Designs compared

### Where the models train and score

Cost is not a concern for the owner. The choice is on fit and
simplicity. Prices are us-east-1 list prices, estimates: Glue 0.44 USD
per DPU-hour, Athena 5 USD per TB scanned.

| | A. Glue: Spark plus Python libraries (preferred) | B. SageMaker training and batch transform jobs, no endpoint | C. Bedrock only | D. Athena SQL statistics only |
|---|---|---|---|---|
| How | Finders are Glue 5.0 jobs that read the cube, train with XGBoost 2.1.3, scikit-learn 1.5.2, statsmodels and ruptures, and write Iceberg tables | DeepAR or Chronos for forecasts, built-in k-means and Random Cut Forest, batch transform to S3, then a load job into Iceberg | The model reads cube numbers and states patterns | Window functions: seasonal naive forecast, z-scores, shares |
| Pros | Same compute, IAM, cost check, run records and Flows reader as today; no data export; outputs land next to the cube | Strong built-in time-series models; managed training | No new jobs; fast to build | Cheapest; exact |
| Cons | We own the model code; Spark ML has no forecaster, so forecasts run per series in pandas UDFs | Brings back the role, states and parity work milestone 42 removed; data export to CSV or RecordIO; a second run record path | Breaks the trust rule: numbers and patterns come from model text and cannot be judged | No clustering, no learned forecast, no change finder; a report, not understanding |
| Effort (days, estimate) | 37.5-54.5 (all of 48) | 45-65 (adds 7-10 for the SageMaker path) | 15-20, but cannot meet Requirement 10 | 10-14, but cannot meet Requirements 2, 3 and 5 |
| Monthly cost, 6 families, 1 load each | 4-12 USD | 8-25 USD | 2-10 USD | 1-3 USD |
| Idle month | 0 USD compute; under 0.10 USD storage | 0 USD compute (no endpoint); under 0.10 USD storage | 0 USD | 0 USD |

**Verdict:** A. It fits the jobs, state machines and cost check CEAP
already runs, and it keeps one training path. D's rules are kept inside
A as the baselines every model must beat. B stays open for one case: a
forecaster that A cannot beat the baseline with on two families; then
48b may add a Chronos batch transform job, decided in the 48.P report.
Amazon Forecast is not an option: it closed to new customers in 2024.

## Part 48a: Model outputs and the run machine

### New cube grains

The cube Glue step (`infra/lib/cube-step.ts`) gains two grains in the
same pass over the base table:

- `place_hour_day`: place x date x hour, with `rows`, `clean_rows` and
  the `sums` map. For nyc_yellow at most 13,941,120 cells (265 zones x
  2,192 days x 24 hours); fewer in practice, since `base` fills 20.0
  hours per zone-month on average.
- `entity_profile`: one row per entity key (card, customer, template)
  with its profile measures. card_history has 6,139 cards.

Cost: measured cube runs on dev on 2026-12-18 used 2,693 to 17,905
DPU-seconds on 20 G.1X workers (0.33 to 2.19 USD). The two grains add
an estimated 20-40% to a run: 0.10 to 0.90 USD.

### Output tables

One Iceberg table per finder and dataset version, in the tables
catalog: `ds_<id>__find_forecast`, `__find_segments`,
`__find_anomalies`, `__find_changes`, and `ds_<id>__hypotheses`. Every
row holds `_dataset_version`, `finder`, `run_id`, `judge` (name,
value, passed) and the code version. A new version never overwrites an
older one.

### The machine

`understand-with-models` is a Step Functions machine started by a new
EventBridge event `CubeReady`, which the ingest workflow sends after
the cube step (`ingest-workflow.ts:126`, before `mineQuestions`).
The review of spec 47 found that `DatasetReady` fires before the cube
exists; `CubeReady` closes that gap for 48 and for the 47 refresh.

1. `PickFinders` (Lambda): reads shape and roles, writes the finder
   list and the skip reasons.
2. `GateFinders`: the cost check of spec 43b with step kind `finder`.
3. `RunFinders` (Parallel): one Glue run per finder, sized by the
   ingest sizing rules.
4. `Analyst` (Lambda): Bedrock call, then `CheckHypotheses` (Lambda
   with Athena through the heavy-query path).
5. `ProposeActions` (Lambda): model-driven proposals (48g).
6. `Refresh`: the home, the picture and the spec 47 knowledge entries.

A failed finder does not stop the others. Its card shows the failure.

### Catch-up

A Lambda `catch-up` lists every dataset version with no
`__find_*` output, newest first. For a version with no cube it first
starts the cube step (`tlc_yellow` version 1 is such a case). It starts
one machine at a time and stops at the monthly budget of spec 43b. It
runs once at deploy and then daily at 04:00 UTC; it does nothing when
all versions are done.

## Part 48b: Forecast

- **Input:** `place_hour_day` for trips; `hour_level` and `template`
  grains for logs; `day` for transactions.
- **Method:** one global XGBoost regressor per dataset and measure,
  features: zone id as a category, hour, weekday, month, holiday flag,
  weather (46c), lags of 1, 7 and 28 days at the same hour, the 4-week
  mean at the same weekday and hour. Speed is forecast as distance per
  hour from the `sums` map. Horizon: 14 days.
- **Judge:** rolling origin, 8 weekly folds at the end of the data.
  WAPE against "same hour, same weekday, last week". Shown when the
  model beats the baseline by at least 10% relative; else the baseline
  shows, named.
- **Interval:** the 10th and 90th percentile of fold errors per series.
- **Peaks:** a zone-hour is a peak when forecast rides are at or above
  the zone's 90th percentile hour and forecast speed is at or below its
  25th percentile, both from the last 8 weeks.
- **Cost (estimate):** nyc_yellow 10 G.1X workers for 15-25 minutes,
  1.10-1.85 USD a run with the backtest. card_history and paysim_full
  2 workers, 5-10 minutes, 0.07-0.15 USD. hdfs_1b 0.15-0.30 USD.

## Part 48c: Segmentation

- **Profiles:** zones: 48 hourly shares (24 weekday, 24 weekend),
  speed, fare per mile, card share. Cards: merchant code shares (top 30
  codes), amount band shares, night share, chip share. Telco customers:
  tenure, monthly spend, service count, sessions per week, complaints.
  Templates: 24 hourly shares, level mix.
- **Method:** Spark ML `KMeans` on standardized profiles, k from 3 to 8
  by silhouette.
- **Judge:** 5 reruns on 80% subsamples with seeds 1 to 5; adjusted
  Rand index at least 0.8.
- **Names:** the analyst names each group from its centre. A name is
  kept only when its claim passes a check against the centre (night
  share, speed, top codes).
- **Cost (estimate):** under 0.10 USD a run on any dev family; zones
  are 265 rows and cards 6,139.

## Part 48d: Anomaly over time and over entities

- **Time:** STL with a weekly season per series, robust z-score of the
  residual (median and MAD), flag at 4. Series: zone x hour rides,
  template x hour lines, card spend per day, PaySim count per step.
- **Entities:** Isolation Forest (100 trees, as `anomaly/model.py`) on
  `entity_profile`, top 0.1%.
- **Judge:** 50 injected spikes of 3 to 6 times the residual MAD on a
  copy; recall at least 0.8. Where a label exists, the fraud share in
  the top 1% of entities against the overall share is stored and shown
  on the model page. card_history overall: 105,740 of 24,937,300 rows
  (0.42%).
- **Budget:** at most 20 flags a month per dataset reach the Summary,
  largest residual first.
- **Cost (estimate):** nyc_yellow 0.20-0.45 USD; others under 0.15 USD.

## Part 48e: Drivers and change points

- **Change points:** PELT (`ruptures`, cost `l2`, penalty by BIC) on
  monthly and weekly series of the main measure.
- **Drivers:** for each change beyond the spec 46 noise band, a
  shift-share split of the change by one dimension at a time (zone,
  borough, hour band, payment type, merchant code): mix part plus rate
  part per value. Code checks that the parts sum to the total within
  0.5 rides or 0.01 of the unit.
- **Judge:** leave one period out; the change point moves at most 1
  period.
- **Cost (estimate):** under 0.10 USD a run; it reads the cube only.

## Part 48f: The analyst

### Input

A JSON brief, built by code, at most 30,000 tokens: dataset meaning and
roles (44b), the story statements, the cube's monthly and zone
summaries (cells of 20 rows or more), the finder outputs that passed
their judge, the outside data loaded (46c) and the spec 47 entries.

### Output

At most 12 hypotheses, each:

```json
{
  "claim": "Yellow rides fell from 2015 to 2016 while for-hire pickups rose.",
  "kind": "compare",
  "checks": [
    { "plan": { "dataset": "nyc_yellow", "measure": "rides", "by": ["year"], "filter": { "year": ["2015", "2016"] } }, "expect": "down" },
    { "plan": { "dataset": "fhv_trips", "measure": "rides", "by": ["year"], "filter": { "year": ["2015", "2016"] } }, "expect": "up" }
  ]
}
```

Kinds: `compare`, `trend`, `share`, `contribution` (reads a 48e split),
`forecast` (reads 48b), `group` (reads 48c), `flag` (reads 48d). Plans
use the spec 47 typed plan and `cube/query.go`. A plan the renderer
refuses makes the hypothesis *cannot check*.

### Verdicts

Code runs every check and sets the verdict (Requirement 6.3). The
noise band is the spec 46 band where one exists; for a share it is a
two-proportion test at 5%. The worked example, from the probes above:
yellow 146,039,231 to 131,131,805 (down 10.2%); for-hire 63,388,532 to
132,114,083 (up 108.4%). Verdict *held*, strength *measured*. CEAP
writes the sentence from a template with these numbers. The analyst's
words are used only when `CheckPhrase` passes on them.

The analyst never states a cause. "While" and "at the same time" are
allowed; "because" is refused unless the strength is *proven by test*.

### Model and cost

A new setting `CEAP_ANALYST_MODEL_ID`, default a Claude Sonnet-class
model through a cross-region inference profile, checked for access in
task 48f.1; fallback `amazon.nova-lite-v1:0`. One call a version, up to
2 repair calls when the JSON fails its schema. Cost (estimate): 0.10 to
0.60 USD a version with a Sonnet-class model, under 0.01 USD with Nova
Lite. Checks run on the cube: under 0.01 USD each; a check on a base
table such as `ds_fhv_trips` scans about 0.53 GB (0.003 USD).

## Part 48g: Model-driven actions

### Peak push (taxi)

1. **Pick.** From 48b peaks, the top 10 zone-hours by forecast rides in
   the next 7 days, at least 2 hours apart in the same zone.
2. **Control.** The spec 46d matched pairs: zones paired by volume and
   speed, never touching, one of each pair held out. Only target zones
   that have a pair are used. The held-out zones get no push.
3. **Text.** From a template:
   "Heavy traffic expected in {zone} around {hour}. Trips may be slow.
   Leave earlier or plan another way." The analyst may reword it; the
   check keeps zone, hour and meaning, and refuses any fee, price or
   surcharge word.
4. **Fee line.** Only when a fee policy covers the zone and hour, the
   line "A peak fee of {amount} applies from {from} to {to}." is added,
   with the amount read from the policy. A fee policy is a new owner
   record: `PUT /families/{id}/policies/peak-fee` with zones, hours and
   amount. CEAP never computes or guesses a fee.
5. **Timing.** Send at the peak hour start minus 45 minutes (owner can
   set 15 to 120).
6. **Audience estimate.** Sum of forecast rides in the target
   zone-hours with its 80% interval, labelled "rides expected, not
   people reached". The owner's route may send back the number of
   devices it reached; CEAP shows that number when it arrives.
7. **Route.** On Accept, CEAP sends one plan JSON (zones, hours, send
   times, text, control zones, plan id) to the owner's route:
   - the existing route webhook (`act/executor` kind `route`), or
   - a new SNS topic `ceap-<stage>-push-plans` in the install, which
     the owner's backend subscribes to.
   The owner's backend knows which app users are in or heading to the
   zones. It sends the pushes with AWS End User Messaging push
   (`SendMessages` with device tokens; the Pinpoint segments,
   campaigns and stored endpoints ended on 2026-10-30) or SNS mobile
   push (platform endpoints and topics). CEAP holds no device token and
   sends no message itself.
8. **Measure.** From each new data version, rides and speed per target
   and control zone-hour in the window; the effect is the mean of pair
   differences with a 95% interval (spec 46d). Wait time is not in the
   data: the card says "Wait times: not in this data. Your app can send
   them back."
9. **Stop.** At the half-way read when the 95% upper bound on the goal
   metric is below zero (spec 46d rule).

### Risky merchant warning (card)

1. **Pick.** A merchant code or merchant pattern flagged by 48d whose
   fraud share is at least 5 times the overall share, with at least 20
   fraud rows. In dev data merchant code 5045 qualifies (56.25% against
   0.42%), from injected scenarios.
2. **Audience.** Cards with a transaction at that pattern in the last
   30 days of data. card_history has card ids and no contact column,
   so CEAP routes card ids to the issuer's own system; the GUI masks
   them.
3. **Control.** 50% of cards held out at random, fixed per plan.
4. **Text.** "We saw unusual activity at some {merchant type} sellers.
   Check your recent payments and tell us if one is not yours." It
   never says a card is stolen.
5. **Measure.** Fraud rows and disputed rows per card in the next 30
   days of new data, target against holdout.

### Suggested actions card

The Summary's Suggested actions card puts the top model-driven action
first, then the spec 46 actions. One line each: what, where and when,
the expected effect or "effect unknown, needs a test", and Accept.

## Part 48h: GUI

### Summary: What the models found

At most 4 items, one sentence each, then a chip and a link:

| Text | Chip | Link |
|---|---|---|
| Yellow rides fell 10.2% from 2015 to 2016 while for-hire pickups doubled (up 108.4%). | Measured, 2 SQL checks | Evidence |
| Upper East Side South is busiest on weekdays at 18:00 and moves at 7.8 mph then. | Measured | Evidence |
| Three kinds of zone: daytime office, night life, airport. | Groups, stable 0.9 | Model |
| Forecast for the next 14 days beats "same as last week" by {x}%. | Forecast, backtest | Model |

The last two rows show their shape only; the numbers come from the
build. A line "CEAP tested 12 ideas: 7 held, 4 did not, 1 could not be
checked" links to the full list. The Summary removes the story's
places sentence when the findings card holds a place item, so the page
does not grow (Requirement 9.7).

### Names, not ids

`zoneNames` moves from `ask_enrich.go` to a shared reader used by the
story, the findings, the actions and the picture. A place shows "Penn
Station/Madison Sq West (Manhattan)". The id shows in the engineer
view only.

### The picture

- Lanes: "Your data", "What CEAP read", **"What the models found"**,
  "What CEAP can predict", "What CEAP proposes".
- The new lane has one card per finder: Forecast, Groups, Unusual
  days, What changed, Ideas tested. A skipped finder shows its one-line
  reason as a dashed card.
- **Outside data** moves to the "Your data" lane as a group under the
  tables, with a labelled line to the table it joins ("joins on
  pickup zone"). No arrow runs from an outside card into a read step,
  so no order is implied.
- **Run line** on every card from the Flows reader of spec 45:
  - after each load: "Runs on its own after each load. Last run
    18 Dec 22:20. Next: after the next load."
  - on a schedule: "Runs on its own every Monday 03:00 UTC. Last run
    14 Dec. Next 21 Dec."
  - by a person: "Runs when a person accepts it."
  - never run: "Not run yet."
  Each run line links to the Pipeline tab.
- The proposal card's engineer names show the flow name, not an API
  path.

### The Pipeline tab

Every `StepCard` gains `runs` with the same words (who starts it,
trigger or schedule, last run, next run), read from the Flows reader.
The Pipeline page shows it under the step name. A step with no flow
says "Runs inside the load" and names the flow it belongs to.

## Worked example: nyc_yellow

Finders run: forecast (rides, speed), groups (zones), unusual days,
what changed. Skipped: none. The change finder is expected to find the
2015 step and split it by borough and hour band. The analyst is
expected to propose the for-hire contrast above; it holds. The peak
push picks weekday evening hours in Upper East Side zones, pairs them
with held-out zones, and states rides expected, not people. On dev this
is a replay over 2016-12.

## Worked example: card_history

Finders run: forecast (count and amount per day), groups (cards),
unusual cards and days, what changed. The anomaly finder is expected to
flag the injected scenarios; its label check reports the fraud share
in the top 1% of cards. The action is the risky merchant warning,
routed to the issuer's system.

## Correctness properties

1. Every number on a finding equals the value in its stored check or
   model output for the shown `_dataset_version`.
2. A finder output whose judge failed never appears on the Summary.
3. Every hypothesis has exactly one verdict and is stored, held or not.
4. A message text without a covering fee policy holds no fee, price or
   surcharge word.
5. No push or warning plan leaves CEAP before Accept.
6. Driver parts sum to the total change within the stated tolerance.
7. A place shows a name whenever the zone lookup holds its id.
8. Every picture card has a run line; no outside-data card has an
   arrow into a step card.
9. A dataset with no time column (ibm_telco_churn) runs no forecast,
   no time anomaly and no change finder, and says why.

## Risks

- **Main risk: the forecast does not beat "same as last week".** Taxi
  demand is very regular, so the 10% bar may fail on most zones. Then
  the baseline shows, named, and the peak push still works from it;
  the forecast card says so. If it fails on two families, 48.P decides
  on the Chronos batch transform path (option B).
- The analyst proposes trivial or untestable ideas. The typed kinds
  limit it to checks code can run; 48.P reports the held share, and a
  family with under 3 held ideas shows only the finder findings.
- Dev data is historical (taxi ends 2016-12-31). Pushes and warnings
  can only be replayed; the label "replay, not a test" stays.
- `place_hour_day` adds rows to the cube; Athena reads by version and
  grain, and partitions keep the cost down.
- Card data is synthetic with injected fraud; findings describe the
  data, and the card says so.
