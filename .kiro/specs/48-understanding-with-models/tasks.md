# Implementation Plan: Understanding with models

Effort is in focused days, estimated conservatively. Total: 37.5-54.5
days. It counts no wait for review. The risk that would double it: the
forecast fails its baseline bar on most families and 48b grows a
second forecaster (option B, about 7-10 more days).

| Part | Days (estimate) |
|---|---|
| 48a Model outputs, run machine, catch-up | 4-6 |
| 48b Forecast | 5-7.5 |
| 48c Segmentation | 3-4.5 |
| 48d Anomaly over time and entities | 4-6 |
| 48e Drivers and change points | 3.5-5 |
| 48f The analyst | 6-8.5 |
| 48g Model-driven actions | 5-7.5 |
| 48h GUI | 4-5.5 |
| 48.P Proof and docs | 3-4 |
| Total | 37.5-54.5 |

Cost per run (estimate, from measured dev Glue runs of 2026-12-18 and
list prices): nyc_yellow 1.7-4.3 USD (cube grains 0.10-0.90, forecast
1.10-1.85, others 0.40-0.90, analyst 0.10-0.60), card_history 0.4-1.2
USD, paysim_full 0.3-1.0 USD, hdfs_1b 1.0-2.5 USD, telco under 0.5
USD. Monthly at six families with one load each: 4-12 USD. Idle month:
0 USD compute, under 0.10 USD storage. The proof runs cost about 15-40
USD once, with reruns.

Rounds. No two tasks in one round hand work to each other:

| Round | Tasks | Needs |
|---|---|---|
| 1 | 48a.1, 48a.2, 48f.1, 48h.1 | develop at 86dffc1 or later |
| 2 | 48a.3, 48b.1, 48c.1, 48d.1, 48e.1 | 48a.1, 48a.2 |
| 3 | 48b.2, 48c.2, 48d.2, 48e.2, 48f.2 | round 2 |
| 4 | 48a.4, 48f.3, 48g.1 | round 3 |
| 5 | 48g.2, 48g.3, 48h.2, 48h.3 | 48f.3, 48g.1 |
| 6 | 48h.4, 48a.5 | round 5 |
| 7 | 48.P | all |

## 48a Model outputs, run machine, catch-up

- [ ] 48a.1 Cube grains `place_hour_day` and `entity_profile` in the
  cube job and `cube-step.ts`; minimum cell size kept; tests on the
  taxi probe and card fixtures. _Requirements 1.3_ (1.5-2 days)
- [ ] 48a.2 Output tables `ds_<id>__find_*` and `ds_<id>__hypotheses`
  with version, run id, judge and code version; lake table grants.
  _Requirements 1.4, 10.1_ (0.5-1 day)
- [ ] 48a.3 `CubeReady` event after the cube step; state machine
  `understand-with-models` with PickFinders, GateFinders (kind
  `finder`), RunFinders, Analyst, CheckHypotheses, ProposeActions,
  Refresh; a failed finder does not stop the others.
  _Requirements 8.1, 8.3_ (1-1.5 days)
- [ ] 48a.4 Shape rules in PickFinders with one-line skip reasons;
  test that ibm_telco_churn skips forecast, time anomaly and change.
  _Requirements 1.1, 1.2_ (0.5 day)
- [ ] 48a.5 Catch-up Lambda: newest version first, builds a missing
  cube first, one machine at a time, daily at 04:00 UTC, stops at the
  budget. _Requirements 8.2_ (0.5-1 day)

## 48b Forecast

- [ ] 48b.1 Global XGBoost forecaster per dataset and measure, lags 1,
  7, 28 days, calendar, holiday and weather features, 14-day horizon,
  per-series pandas UDF scoring. _Requirements 2.1, 2.2_ (2.5-3.5 days)
- [ ] 48b.2 Rolling-origin backtest (8 weekly folds), WAPE against the
  weekly baseline, the 10% bar, 80% intervals, peak marks.
  _Requirements 2.3, 2.4, 7.1_ (2.5-4 days)

## 48c Segmentation

- [ ] 48c.1 Behaviour profiles per shape; Spark ML KMeans with k by
  silhouette. _Requirements 3.1, 3.2_ (1.5-2 days)
- [ ] 48c.2 Stability judge (5 reruns, 80%, ARI 0.8); group names
  checked against centres. _Requirements 3.3, 3.4_ (1.5-2.5 days)

## 48d Anomaly over time and entities

- [ ] 48d.1 STL per series with robust z at 4; Isolation Forest on
  `entity_profile`. _Requirements 4.1, 4.2_ (2-3 days)
- [ ] 48d.2 Injected-spike judge (50 spikes, recall 0.8), label share
  where a label exists, 20-flag monthly budget, flag words.
  _Requirements 4.3, 4.4_ (2-3 days)

## 48e Drivers and change points

- [ ] 48e.1 PELT change points on monthly and weekly series, leave-one-
  out judge. _Requirements 5.1, 5.3_ (1.5-2 days)
- [ ] 48e.2 Shift-share split by one dimension at a time with the sum
  check. _Requirements 5.2_ (2-3 days)

## 48f The analyst

- [ ] 48f.1 Probe Bedrock model access for a Sonnet-class inference
  profile on dev; setting `CEAP_ANALYST_MODEL_ID` with the Nova Lite
  fallback. _Requirements 6.1_ (0.5 day)
- [ ] 48f.2 The brief builder (cells of 20 or more, finder outputs that
  passed, roles, outside data, 47 entries, at most 30,000 tokens) and
  the hypothesis JSON schema with up to 2 repair calls.
  _Requirements 6.1, 6.2_ (2.5-3.5 days)
- [ ] 48f.3 CheckHypotheses: typed plans through `cube/query.go`,
  verdicts held, did not hold, cannot check; all stored; counts;
  template sentences; `CheckPhrase` on analyst words; "because"
  refused below *proven by test*. A trap set of 40 false claims across
  five families must give 0 *held*.
  _Requirements 6.3-6.6, 10.1_ (3-4.5 days)

## 48g Model-driven actions

- [ ] 48g.1 Fee policy record `PUT /families/{id}/policies/peak-fee`
  and the text check that refuses fee, price and surcharge words
  without a covering policy. _Requirements 7.5_ (1-1.5 days)
- [ ] 48g.2 Peak push proposal: peaks, pairs from 46d, text, send time,
  audience estimate labelled "rides expected, not people reached",
  route by webhook or the SNS topic `ceap-<stage>-push-plans`, measure
  and stop rules; nothing leaves before Accept.
  _Requirements 7.1-7.4, 7.6-7.8_ (2.5-3.5 days)
- [ ] 48g.3 Risky merchant warning for card data with a 50% card
  holdout and masked ids; top model action first on Suggested actions.
  _Requirements 7.9, 7.10_ (1.5-2.5 days)

## 48h GUI

- [ ] 48h.1 Shared zone-name reader from `ask_enrich.go`; story,
  findings, actions and picture show names; id in the engineer view
  only. _Requirements 9.2_ (0.5-1 day)
- [ ] 48h.2 Summary card "What the models found" (at most 4 items,
  chip, evidence link, ideas-tested line); the places sentence leaves
  the story when a place finding shows; word count on nyc_yellow not
  above the pre-48 count. _Requirements 9.1, 9.7_ (1.5-2 days)
- [ ] 48h.3 Picture: new lane, outside data in "Your data" with join
  lines, no API path on the proposal card. _Requirements 9.3, 9.5,
  9.6_ (1-1.5 days)
- [ ] 48h.4 Run lines from the Flows reader on every picture card and
  on every Pipeline `StepCard` (`runs` field in the API), linked to
  the Pipeline tab. _Requirements 9.4_ (1 day)

## 48.P Proof and docs

- [ ] 48.P Run on dev for nyc_yellow, card_history, paysim_full,
  hdfs_1b, the telco family and ibm_telco_churn; the catch-up run for
  `tlc_yellow`; the peak push replay over 2016-12 to a test SNS topic
  with a test queue subscriber; screenshots at 1280 and 390 px; report
  with finders run and skipped, judges, verdicts, actions, cost and run
  time per dataset; README and docs updated. _Requirements 11_ (3-4
  days)
