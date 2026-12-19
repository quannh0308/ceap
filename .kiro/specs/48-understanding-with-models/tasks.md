# Implementation Plan: Understanding with models

Effort is in focused days, estimated conservatively. Total: 45-65.5
days. It counts no wait for review. The risk that would double a part:
the forecast fails its baseline bar on most families and 48b grows a
second forecaster (option B, about 7-10 more days).

| Part | Days (estimate) |
|---|---|
| I0 Integrator contract commit | 1-1.5 |
| 48a Grain, profiles, outputs, machine, catch-up | 6.5-9.5 |
| 48b Forecast | 5.5-8 |
| 48c Segmentation | 3-4.5 |
| 48d Anomaly over time and entities | 4.5-6.5 |
| 48e Drivers and change points | 3.5-5 |
| 48f The analyst | 7.5-11 |
| 48g Model-driven actions | 3.5-5.5 |
| 48h GUI and model page | 5.5-7.5 |
| I1 Integration and merges | 1.5-2.5 |
| 48.P Proof and docs | 3-4 |
| Total | 45-65.5 |

Revision 2 moved the total from 37.5-54.5. Added: the profiles job and
telco join, origin-safe forecast bands, novelty checks and the finder
reader, the Map state checks, the model page, the flows entries, the
catch-up cube start, the contract commit and the integration. Removed:
the Bedrock access probe (already wired) and most of the peak push
build (it reuses the 46d guidance program).

Calendar with the parallel split below: 13-19 working days on the
critical path (I0, then lane G, then I1 and 48.P), if lanes B to K run
at once. Builds and deploys still run one heavy worker at a time on
the host, so authoring runs in parallel and heavy steps queue.

Cost per run (estimate, from measured dev Glue runs of 2026-12-18 and
list prices): nyc_yellow 2.0-4.7 USD (grain 0.05-0.65, forecast
1.45-2.60, others 0.40-0.90, analyst 0.10-0.60), card_history 0.5-1.4
USD, paysim_full 0.3-1.0 USD, hdfs_1b 0.6-1.8 USD, telco under 0.6
USD. Monthly at six families with one load each: 5-14 USD. Idle
month: 0 USD compute, under 0.10 USD storage. The proof runs cost
about 15-40 USD once, with reruns. The catch-up keeps 20 USD of the
60 USD stage cap free.

## Parallel build split

One integrator owns every shared file. It lands the contract commit
I0 first. After I0, each lane edits only new files or files no other
lane touches. Each lane names its hand-over: what it leaves on
develop for the integrator.

**Shared files (integrator only):** `api/openapi.yaml` and the
generated `server.gen.go`, `client.gen.go` and `web/src/api/schema.ts`;
`infra/lib/ingest-jobs.ts`; `infra/lib/control-stack.ts`;
`jobs/pyproject.toml` and `jobs/uv.lock`; `platform/api/cube.go`;
`models/pipeline/flows.go` and `testdata/bindings.json`;
`understand/cube/ask_enrich.go`; the deploy; the README and docs.

| Lane | Owns (only these files) | Tasks | Hand-over |
|---|---|---|---|
| A. Grain and profiles | `jobs/src/ceap_jobs/cube/*`, new `jobs/src/ceap_jobs/profiles/*` | 48a.1, 48a.2 | Cube job with `place_hour_day` and derived `place_day`; profiles job entry point; tests on the taxi probe, card and telco fixtures |
| B. Forecast | new `jobs/src/ceap_jobs/find/forecast/*` | 48b.1, 48b.2 | Job entry point that writes `__find_forecast` with judge and peaks, tested on I0 fixtures |
| C. Groups | new `jobs/src/ceap_jobs/find/segments/*` | 48c.1, 48c.2 | Job entry point that writes `__find_segments` (sizes, centres; members in personal scope) |
| D. Anomalies | new `jobs/src/ceap_jobs/find/anomaly/*` | 48d.1, 48d.2 | Job entry point that writes `__find_anomalies` with the injected judge and label share |
| E. Changes | new `jobs/src/ceap_jobs/find/changes/*` | 48e.1, 48e.2 | Job entry point that writes `__find_changes` with the split and sum check |
| F. Machine and catch-up | new `infra/lib/understand-models.ts`, new `services/cmd/catchup/*`, new `services/internal/understand/finders/pick.go` | 48a.4, 48a.5, 48a.6 | Machine construct, PickFinders and catch-up Lambdas; the integrator wires them into the stack |
| G. Analyst | new `services/internal/understand/analyst/*` (brief, schema, checker, finder reader, novelty) | 48f.1, 48f.2, 48f.3 | Analyst and CheckHypotheses handlers; uses `askceap` read-only |
| H. Actions | `understand/cube/guidance.go`, `act/program/guidance.go`, new `platform/store/policy.go`, new `platform/api/policies.go` | 48g.1, 48g.2, 48g.3 | Peak inputs and send time on `Guidance`; fee policy store and handler; card warning records |
| J. Summary and picture (Go) | `models/pipeline/understood.go`, `understand/cube/trip.go`, new `understand/cube/zonenames.go`, the home Summary build, new `platform/api/models_page.go` | 48h.1, 48h.2 server, 48h.3, 48h.4 server, 48h.5 server | Summary order and text, picture lanes, run lines in the home refresh, model page handler |
| K. Web | `web/src/pages/data/Summary.tsx`, `Understood.tsx`, the Pipeline page, new `FindingsCard.tsx`, new `ModelPage.tsx`, e2e tests | 48h.2 to 48h.5 client | Pages and e2e tests, including the word count and 1,900 px tests |

Lane rules:

- Lanes A to K can all run at once after I0. No lane waits on another
  lane's code: B to E build against I0's fixture Parquet, G and J
  against I0's API and finder schemas.
- H only writes action records. J alone decides Summary order and
  text.
- J copies `zoneNames`; the integrator deletes the old copy at merge.
- At most 2 heavy builds at once; dev deploys one at a time under the
  lock, by the integrator only.

Order:

| Step | Who | Tasks | Needs |
|---|---|---|---|
| 1 | Integrator | I0 | develop at f949d7a or later |
| 2 | Lanes A to K, at once | all lane tasks | I0 |
| 3 | Integrator | I1.1 deploy A, then F with B to E | A to F hand-overs |
| 4 | Integrator | I1.2 run finders on nyc_yellow and card_history | step 3 |
| 5 | Integrator | I1.3 deploy G | step 4 (real finder outputs) |
| 6 | Integrator | I1.4 deploy H | step 4 (forecast peaks) |
| 7 | Integrator | I1.5 deploy J and K, check word count and height | steps 5, 6 |
| 8 | Integrator | 48.P | step 7 |

## I0 Integrator contract commit

- [ ] I0.1 `api/openapi.yaml` for findings, hypotheses, model pages,
  runs, the fee policy and `StepCard.runs`; regenerate the server,
  client and web schema; handlers return 501. (0.5 day)
- [ ] I0.2 In `infra/lib/ingest-jobs.ts`, Glue job shells for the four
  finders and the profiles job; pins for statsmodels and ruptures in
  `jobs/pyproject.toml` and `uv.lock`, cp311 wheels checked, module
  lists per job. (0.25-0.5 day)
- [ ] I0.3 Output table schemas and grants (`__find_*`,
  `__hypotheses`, `__profiles` in both catalogs); `CubeReady` from
  `endCube` on SUCCEEDED; the flows template and bindings for
  `understand_with_models`; shared `jobs/src/ceap_jobs/find/common.py`
  (read a grain, write a finder table, judge record) with fixture
  Parquet of the new schemas. _Requirements 1.5, 8.1, 8.5_ (0.25-0.5
  day)

## 48a Grain, profiles, outputs, machine, catch-up

- [ ] 48a.1 Cube grain `place_hour_day` (rows, clean_rows, distance
  and duration sums), `place_day` derived from it; not in the 47 grain
  list; tests on the taxi probe. _Requirements 1.3_ (1-1.5 days)
- [ ] 48a.2 Profiles job into `ds_<id>__profiles`, personal catalog
  for personal keys, label columns excluded, telco join of
  subscribers, sessions and complaints; a test that no key reaches the
  cube or the 47 grain list. _Requirements 1.4, 10.3_ (1.5-2.5 days)
- [ ] 48a.3 (in I0.3) Output tables and `CubeReady`.
  _Requirements 1.5, 8.1_ (counted in I0)
- [ ] 48a.4 Machine `understand-with-models`: PickFinders, GateFinders
  (kind `finder`), BuildProfiles, RunFinders, Analyst, CheckHypotheses
  as a Map state with heavy-query waits, ProposeActions, Refresh; a
  failed finder does not stop the others. _Requirements 8.1, 8.3_
  (1.5-2 days)
- [ ] 48a.5 Shape rules in PickFinders: 20-week history, baseline-only
  case, volume rule, one-line skip reasons; tests that ibm_telco_churn
  skips the time finders and hdfs_1b gets baseline only.
  _Requirements 1.1, 1.2_ (0.5-1 day)
- [ ] 48a.6 Catch-up Lambda: newest READY version per family table,
  lookups and probes skipped, a cube started through the
  `PostDatasetCube` path when missing, one version at a time, 20 USD
  reserve under `CEAP_DATA_JOBS_USD`, waits for user ingests, daily at
  04:00 UTC. _Requirements 8.2, 8.4_ (1-1.5 days)
- [ ] 48a.7 (integrator, in I0.3) Flows registry entries and the card
  to flow map. _Requirements 8.5_ (counted in I0)

## 48b Forecast

- [ ] 48b.1 Two direct global XGBoost models per measure (days 1-7,
  days 8-14) on the driver, features known at the origin only (lags
  7/14/28 and 14/21/28, calendar, holidays, no weather after origin),
  zones holding 95% of rides; a test that no feature reads after the
  origin. _Requirements 2.1, 2.2_ (2.5-4 days)
- [ ] 48b.2 Rolling-origin backtest (8 weekly folds, origin rule per
  fold), WAPE per band against the last observed week repeated, the
  10% bar, 80% intervals, peak marks, baseline-only label.
  _Requirements 2.3-2.5, 7.1_ (3-4 days)

## 48c Segmentation

- [ ] 48c.1 Profiles in, scikit-learn KMeans with k by silhouette among
  k whose smallest group holds 20 entities. _Requirements 3.1, 3.2_
  (1.5-2 days)
- [ ] 48c.2 Stability judge (5 reruns, 80%, ARI 0.8); group names
  checked against centres; sizes and centres only for personal keys.
  _Requirements 3.3-3.5_ (1.5-2.5 days)

## 48d Anomaly over time and entities

- [ ] 48d.1 Eligible series (95% of the measure, MAD above 0, MAD = 0
  counted as too sparse); STL with robust z at 4; Isolation Forest on
  profiles with 1 to 20 flags. _Requirements 4.1, 4.2_ (2-3 days)
- [ ] 48d.2 Injected-spike judge (50 spikes at 1.5 to 3 times the
  threshold, recall 0.8), label share among flags, 20-flag monthly
  budget, flag words, entity flags as counts and shares.
  _Requirements 4.3-4.5_ (2.5-3.5 days)

## 48e Drivers and change points

- [ ] 48e.1 PELT change points on monthly and weekly series,
  leave-one-out judge. _Requirements 5.1, 5.3_ (1.5-2 days)
- [ ] 48e.2 Split by one dimension at a time: additive for counts,
  midpoint mix and rate for rates; sum check; tests on both formulas.
  _Requirements 5.2_ (2-3 days)

## 48f The analyst

- [ ] 48f.1 Brief builder: month and year grains cut at T, roles,
  outside data, judged finder outputs as of T, group centres of 20 or
  more, flag counts, 47 entries, "already shown" numbers, no keys; at
  most 30,000 tokens; Sonnet 4.6 with Haiku 4.5 repairs; a test that
  no key or profile row is in a brief. _Requirements 6.1, 10.3_
  (2-3 days)
- [ ] 48f.2 Hypothesis schema with two typed inputs (47 plans as built
  and finder reads) plus `curated`; up to 2 repair calls.
  _Requirements 6.2_ (1.5-2.5 days)
- [ ] 48f.3 CheckHypotheses: checks after T or finer than the brief,
  minimum effect size, verdicts, repeats dropped, all stored, novel
  count line, template sentences, `CheckPhrase`, `causeWords` refused
  below *proven by test*, system principal `ceap-analyst`. Trap sets:
  40 false claims give 0 held; 20 already-shown claims give 0 novel.
  _Requirements 6.3-6.8, 10.1_ (4-5.5 days)

## 48g Model-driven actions

- [ ] 48g.1 Fee policy record `PUT /families/{id}/policies/peak-fee`
  and the text check: currency signs, money amounts and the fee word
  list, with a word-list test. _Requirements 7.5_ (1-1.5 days)
- [ ] 48g.2 Peak push as the 46d guidance program: treated zones and
  `Hours` from 48b peaks, send time on `Schedule`, pairs, power check
  and replay kept, audience "rides expected, not people reached",
  route delivery, nothing before Accept. _Requirements 7.1-7.4,
  7.6, 7.7_ (1-1.5 days)
- [ ] 48g.3 Risky merchant warning records for card data with a 50%
  card holdout; audience as a count. _Requirements 7.8_ (1.5-2.5 days)

## 48h GUI and model page

- [ ] 48h.1 Shared zone-name reader `zonenames.go`; story, findings,
  actions and picture show names; id in the engineer view only.
  _Requirements 9.3_ (0.5-1 day)
- [ ] 48h.2 Summary card "What the models found" (at most 4 items,
  chip, evidence link); it replaces the places and busiest hour
  sentences; ideas line on the evidence page; top model action first
  on Suggested actions; e2e tests for the nyc_yellow word count (not
  above pre-48) and the 1,900 px height. _Requirements 7.9, 9.1, 9.2,
  9.9_ (1.5-2 days)
- [ ] 48h.3 Picture: new lane, outside data in "Your data" with join
  lines, no API path on the proposal card. _Requirements 9.4, 9.7,
  9.8_ (1-1.5 days)
- [ ] 48h.4 Run lines in the home refresh from the flows reader;
  hover, focus or engineer view on the Summary picture; full on every
  Pipeline `StepCard` (`runs`). _Requirements 9.5, 9.6_ (1-1.5 days)
- [ ] 48h.5 Model page: judge, bar, pass or fail, label share, skip
  reason, runs per version, "Run for an older version".
  _Requirements 8.2, 10.2_ (1.5 days)

## I1 Integration and merges

- [ ] I1 Merge lanes in the order above, wire F's machine into the
  stack, delete the old `zoneNames` copy, deploy each step on dev
  under the lock, run the finders on nyc_yellow and card_history
  before G and H. (1.5-2.5 days)

## 48.P Proof and docs

- [ ] 48.P Run on dev for nyc_yellow, card_history, paysim_full,
  hdfs_1b (baseline only), the telco family and ibm_telco_churn; the
  catch-up run for `tlc_yellow` version 2; the peak push replay with
  origin 2016-11-30 to a test SNS topic with a test queue subscriber;
  screenshots at 1280 and 390 px; report with finders run and skipped,
  judges, verdicts (novel, repeat, rejected), actions, cost and run
  time per dataset, the cube grain's DPU-seconds, and the Summary word
  count and height; README and docs updated. _Requirements 11_ (3-4
  days)
