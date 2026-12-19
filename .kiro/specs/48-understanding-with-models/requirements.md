# Requirements Document

## Introduction

Milestone 48, **Understanding with models**, makes CEAP find structure
in a dataset with trained models, test its own ideas about the data
with a language model as an analyst, and turn what the models find
into business actions a person accepts.

The owner opened the NYC Yellow page on dev and wrote: "the system is
only understanding by using SQL, but NOT really by using Bedrock /
SageMaker models". The data story is six SQL aggregates: rides fell
25.9%, speed 10.5 against 25.0 mph, the top 15 zones, card share, fare
per mile and the busiest hour. It reads like a report. It also names a
zone "pu location id 186", although milestone 46c loaded the zone
names (zone 186 is Penn Station/Madison Sq West).

### What CEAP uses today, checked in the code on 2026-12-19

- **Bedrock** words and labels, and nothing more. The default model is
  `amazon.nova-lite-v1:0` (`infra/lib/stage-config.ts:8`). It labels
  column meaning (`platform/llm/bedrock.go`), words mined questions
  (`understand/business/wording.go`), phrases answers under a number
  check (`understand/cube/phrase.go`), drafts proposals for the agent
  (`platform/agent`), and in milestone 47 writes typed query plans that
  code renders to SQL, over a knowledge base on S3 Vectors
  (`understand/askceap`, `platform/kb`). It never finds a pattern.
- **ML** learns only labelled outcomes. XGBoost 2.1.3 trains in the
  Glue jobs `ceap-dev-train` and `ceap-dev-brain` (`jobs/src/ceap_jobs/
  learn.py`, `brain/`): the taxi tip model (score table
  `ds_nyc_yellow__score_taxi_tip`), PaySim fraud and card fraud. One
  unlabelled model exists: an Isolation Forest over single rows
  (`jobs/src/ceap_jobs/anomaly`, check `anomaly:rows`, 100 trees). It
  flags odd rows, not odd days, zones or cards.
- **SageMaker** is gone. Milestone 42 moved training to Glue and removed
  the SageMaker role, states and endpoint seam. Only the word
  `sagemaker` survives as an old recipe path in the trust page.

### What the cube can and cannot feed (dev, 2026-12-19)

Small read-only Athena probes on dev 945304529654 (19 queries, about
1.3 GB scanned, under 0.01 USD):

- `ds_nyc_yellow__cube` version 2 holds 962,681,221 rides in seven
  grains. The finest is `base`: month x day type x pickup zone x hour,
  751,546 cells over 265 zones. `place_day` is zone x day x day or
  night band (1,291,224 cells). No grain holds zone x hour x date, so
  no daily zone-hour forecast can be read from the cube today.
- Yellow rides by year: 176,887,259 (2011) to 131,131,805 (2016). From
  2015 to 2016 yellow lost 14,907,426 rides while `ds_fhv_trips`
  (for-hire pickups, 24 months loaded) rose from 63,388,532 to
  132,114,083. CEAP joins neither fact to the other today.
- The busiest weekday zone-hours in 2016-12 are Upper East Side South
  at 18:00 (23,577 rides, 7.8 mph) and 14:00 (21,794 rides, 7.6 mph).
- `ds_card_history` version 8: 24,937,300 rows, 105,740 fraud rows,
  2,000 users, 6,139 cards, 1991-01-02 to 2020-03-13. Merchant code
  5045 has 5,837 fraud rows in 10,377 (56.25%). The data holds injected
  fraud scenarios, so this is a property of the data, not of real
  merchants.
- `ds_paysim_full` version 7: 6,362,620 rows, 8,213 fraud. `ds_hdfs_1b`
  version 1: 1,005,806,610 log lines in 400 templates. The telco family
  holds 5,000 subscribers, 200,000 sessions, 59,572 network rows and
  1,273 complaints. `ds_tlc_yellow` (77,072,751 rows) has no cube, no
  story, no outcome and no model.

Spec only. Milestone 48 depends on milestones 44 to 47 as built on
`develop` at 86dffc1.

## Glossary

- **Finder**: a model that finds structure with no label: a forecast,
  a segmentation, an anomaly finder or a change finder.
- **Finding**: one stored result of a finder or of a checked
  hypothesis, with its numbers, its evidence and its strength.
- **Judge**: the test a finder output must pass before CEAP shows it:
  a backtest, a stability check or a holdout.
- **Baseline**: the plain rule a model must beat, for example "same
  hour last week" for a forecast.
- **Analyst**: the Bedrock step that reads the cube summary, finder
  outputs and metadata, and proposes hypotheses. It never shows a
  number.
- **Hypothesis**: one claim the analyst proposes, with a typed check
  that code can run.
- **Evidence strength**: *measured* (exact SQL on the cube or base
  table), *model, checked* (a finder output that passed its judge),
  *proven by test* (a holdout on new data, from spec 46).
- **Run line**: the plain words on a card that say whether a step runs
  on its own, its trigger, its last run and its next run.
- **Fee policy**: a price rule the owner sets in CEAP, with zones,
  hours and an amount. Without one, CEAP knows no fee.

## Requirement 1: Finders chosen from the data's shape

**User story:** As a data owner, I want CEAP to run the models that fit
my data, so that I learn what SQL totals cannot show.

1. CEAP SHALL pick finders from the shape and roles that milestone 44b
   stores. A finder runs only when its inputs exist:
   - forecast: a time column and at least 8 weeks of data;
   - segmentation: an entity with at least 20 rows each, for at least
     30 entities (zones, cards, customers, templates);
   - anomaly over time: a time column; anomaly over entities: an entity;
   - change finder: a time column and at least 24 time points.
2. A finder that cannot run SHALL say why in one line, for example
   "No forecast: this data has no time column."
3. The cube SHALL gain a grain `place_hour_day` (place x date x hour)
   for trip and event shapes with a place column, and an entity
   profile grain `entity_profile` for shapes with an entity key. The
   new grains SHALL keep the minimum cell size of 20 rows for anything
   sent to Bedrock.
4. Each finder SHALL write its output to one table per dataset version,
   `ds_<id>__find_<finder>`, pinned to the `_dataset_version` it read.

## Requirement 2: Forecast

1. For trips CEAP SHALL forecast rides and speed for each zone and
   hour for the next 14 days after the last date in the data. For logs
   it SHALL forecast lines per hour, and per template for the 20
   largest templates. For transactions it SHALL forecast count and
   amount per day.
2. The method SHALL be a global gradient-boosted regressor (XGBoost
   2.1.3, already pinned) with calendar, lag (1, 7 and 28 days, same
   hour), holiday and weather features where 46c loaded them.
3. The judge SHALL be a rolling-origin backtest over the last 8 weeks.
   The forecast is shown only when its weighted absolute percentage
   error (WAPE) beats the baseline "same hour, same weekday, last week"
   by at least 10% relative. Otherwise CEAP shows the baseline, named
   as such.
4. Each forecast row SHALL carry an 80% interval from the backtest
   errors of its series.

## Requirement 3: Segmentation

1. CEAP SHALL group entities by a behaviour profile: zones by their
   24-hour weekday and weekend ride shape, speed, fare per mile and card
   share; cards by merchant code mix, amount band, hour and chip use;
   customers by tenure, spend and service mix; templates by hourly
   shape and level.
2. The method SHALL be k-means on standardized profiles, with k from 3
   to 8 chosen by the silhouette score.
3. The judge SHALL be stability: 5 reruns on 80% subsamples with other
   seeds. CEAP shows the groups only when the adjusted Rand index
   between runs is at least 0.8.
4. The analyst MAY name each group in words from its centre numbers.
   CEAP SHALL check each name's claim against the centre, for example
   "night-heavy" only when the group's night share is above the
   overall night share.

## Requirement 4: Anomaly over time and over entities

1. Over time, CEAP SHALL decompose each series (zone x hour rides,
   template x hour lines, card spend per day) into trend, weekly season
   and residual (STL), and flag points whose robust z-score of the
   residual passes 4.
2. Over entities, CEAP SHALL score entity profiles with an Isolation
   Forest (scikit-learn, already pinned), and flag the top 0.1%.
3. The judge SHALL be an injected test: CEAP adds 50 synthetic spikes
   to a copy of the series and SHALL find at least 80% of them. Where a
   label exists (card, PaySim), CEAP SHALL also report the label share
   in the top flagged entities against the overall share.
4. Each flag SHALL name what is odd in words, in the form "<zone> at
   <hour> on <date> had <n> rides, against about <m> expected", and CEAP SHALL send at most 20 flags a month per dataset
   to the Summary.

## Requirement 5: Drivers and change points

1. CEAP SHALL find change points in monthly and weekly series with a
   penalized change method (PELT, `ruptures`), and name the date.
2. For each change larger than the noise band of spec 46, CEAP SHALL
   split the change into its parts: by zone, hour, payment type or
   merchant code, as mix and rate (shift-share). The parts SHALL sum to
   the total change exactly, and CEAP SHALL check that sum.
3. The judge SHALL be stability: the same change point within 1 period
   when one period at a time is left out.

## Requirement 6: Bedrock as an analyst, not a writer

**User story:** As a data owner, I want CEAP to propose explanations
and test them, so that I read reasons, not only totals.

1. The analyst SHALL read the cube summary (cells of at least 20
   rows), the finder outputs, the roles, the joined outside data and
   the spec 47 knowledge entries. It SHALL NOT read raw rows.
2. It SHALL return at most 12 hypotheses per dataset version, each as a
   typed check: a spec 47 query plan, a comparison of two plans, or a
   reference to a finder output with the expected direction.
3. CEAP SHALL run each check with code and give each hypothesis one
   verdict: *held* (direction right and beyond the noise band),
   *did not hold* (direction wrong or inside the noise band), or
   *cannot check* (no data, small cells or over the cost check).
4. CEAP SHALL keep every hypothesis and verdict, rejected ones
   included, and show their counts, for example "CEAP tested 12 ideas:
   7 held, 4 did not, 1 could not be checked."
5. CEAP SHALL show only held hypotheses as findings. Every number in the
   text SHALL come from the check's result, never from the model's text.
   The `CheckPhrase` guard of spec 46 SHALL run on every sentence.
6. Each finding SHALL show its evidence strength and the check that
   produced it.

## Requirement 7: Suggested actions driven by models

**User story:** As a data owner, I want CEAP to propose a concrete
action from what the models predict, so that I can act before a peak.

1. For trips with a forecast, CEAP SHALL propose a **peak push**: a
   geo- and time-targeted push for the zone-hours the forecast marks as
   peaks (forecast rides at or above the zone's 90th percentile hour and
   forecast speed at or below its 25th percentile).
2. The proposal SHALL hold the message text, the send time (default 45
   minutes before the peak hour), the target zones and hours, an
   audience size estimate, the control zones and the measurement plan.
3. The taxi data has no rider id. The audience size SHALL be stated as
   forecast rides in the target zone-hours, labelled "rides expected,
   not people reached". CEAP SHALL NOT claim to message any person it
   cannot see.
4. CEAP SHALL send the accepted plan to the owner's own route: the
   existing route webhook, or an SNS topic in the install that the
   owner's backend subscribes to. The owner's app sends the pushes
   (AWS End User Messaging push or SNS mobile push). CEAP holds no
   device token.
5. CEAP SHALL NOT tell riders a fee will rise unless the owner has set
   a fee policy that covers the target zone and hour. Without one, the
   text SHALL hold no fee, price or surcharge word, and the check
   SHALL refuse a text that has one.
6. Control zones SHALL be the matched, non-touching zone pairs of spec
   46d, with one zone of each pair held out. The holdout zones get no
   push.
7. After the window, CEAP SHALL measure rides and speed per zone-hour
   from new data versions. Wait time is not in the taxi data: CEAP
   SHALL say so and read waits only if the owner's route sends them
   back.
8. The action SHALL be proposed and SHALL wait for a person's Accept.
   Nothing is sent before Accept.
9. The same pattern SHALL work for card data: a **risky merchant
   warning** to cardholders whose cards were used at a merchant
   pattern the anomaly and segmentation finders flag, through the
   issuer's own route, with a 50% card holdout. The text SHALL NOT say
   a card is stolen.
10. The Summary's Suggested actions card SHALL lead with the top
    model-driven business action when one exists.

## Requirement 8: Runs after each load, older versions included

1. A new state machine, `understand-with-models`, SHALL start on a new
   event `CubeReady`, sent after the cube step finishes. It SHALL run
   the finders, then the analyst, then the action proposals.
2. A catch-up run SHALL find every dataset version that has no finder
   output, newest version first, build its cube first when it has none
   (for example `tlc_yellow`), and run the machine for it.
3. Each run SHALL pass the cost check of spec 43b with a step kind
   `finder`. A run over its estimate stops and says so.

## Requirement 9: GUI, less text

1. The Summary SHALL gain a card **What the models found** with at most
   4 items. Each item is one sentence with names, not ids, a chip with
   the model and its evidence, and a link to the evidence.
2. Every place in the story, the findings and the actions SHALL show
   its name and borough when a lookup with names is loaded. The id
   shows only in the engineer view. This fixes "pu location id 186".
3. The "What CEAP understood" picture SHALL gain a lane **What the
   models found**, between "What CEAP read" and "What CEAP can
   predict".
4. Every step and model card on the picture and the Pipeline tab SHALL
   show a run line in plain words: whether it runs on its own, its
   trigger or schedule, its last run and its next run, with a link to
   the Pipeline tab. Example: "Runs on its own after each load. Last
   run 18 Dec 22:20. Next: after the next load."
5. Outside data (weather, holidays, zones, for-hire trips) SHALL sit in
   the "Your data" lane, joined by labelled lines to the tables they
   join. The picture SHALL NOT draw them as steps in the pipeline
   order.
6. The proposal card SHALL NOT show an API path, also not in the
   engineer view.
7. No card SHALL gain more than one line of text. The Summary SHALL hold
   no more words than before 48 (measured on nyc_yellow).

## Requirement 10: Trust

1. Every number CEAP shows SHALL come from SQL or a stored model output
   of the shown data version, never from model text.
2. A finder output that failed its judge SHALL NOT show as a finding.
   Its failure SHALL show on the model's own page.

## Requirement 11: Proof

1. CEAP SHALL run the machine on dev for nyc_yellow, card_history,
   paysim_full, hdfs_1b and the telco family, and on ibm_telco_churn
   as the "no time column" case.
2. The proof report SHALL list, per dataset: the finders run and
   skipped, each judge result, the hypotheses and verdicts, the
   actions proposed, the cost per run and the run time.
3. The peak push SHALL be proven as a replay: forecast from data up to
   2016-11-30, propose for 2016-12, send the plan to a test SNS topic
   with a test queue subscriber, and read December as "after". The
   result SHALL be labelled "replay, not a test".
