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

Revision 2 (2026-12-19) applies the spec review
(`spec-review.md`): every must-fix and should-fix item. The main
changes: the anomaly judge can pass, the forecast uses only facts
known at its origin, the analyst scores only novel ideas, personal
keys stay out of the cube, Ask CEAP and Bedrock, `CubeReady` comes
from the cube's own end handler, the Summary does not grow, and the
peak push is the spec 46d guidance program.

### What CEAP uses today, checked in the code on 2026-12-19

- **Bedrock** words and labels, and nothing more. The default model is
  `amazon.nova-lite-v1:0` (`infra/lib/stage-config.ts:8`). It labels
  column meaning (`platform/llm/bedrock.go`), words mined questions
  (`understand/business/wording.go`), phrases answers under a number
  check (`understand/cube/phrase.go`), drafts proposals for the agent
  (`platform/agent`), and in milestone 47 writes typed query plans that
  `askceap/render.go` renders to SQL, over a knowledge base on S3
  Vectors (`understand/askceap`, `platform/kb`). Spec 47 also wired
  Claude Sonnet 4.6 and Haiku 4.5 inference profiles
  (`infra/lib/understanding.ts:11-14`). Bedrock never finds a pattern.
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
- **Guidance program** (spec 46d) exists: matched non-touching zone
  pairs, a 50% holdout, a power check, a replay labelled "replay, not
  a test", route delivery and a person's start through `StartGuidance`
  (`understand/cube/guidance.go`, `act/program/guidance.go`,
  `platform/api/guidance.go`).

### What the cube can and cannot feed (dev, 2026-12-19)

Small read-only Athena probes on dev 945304529654 (about 33 queries in
total across the spec and the review, under 0.02 USD):

- `ds_nyc_yellow__cube` version 2 holds 962,681,221 rides in seven
  grains. The finest is `base`: month x day type x pickup zone x hour,
  751,546 cells over 265 zones. `place_day` is zone x day x day or
  night band (1,291,224 cells; 49% under 20 rides). No grain holds
  zone x hour x date, so no daily zone-hour forecast can be read from
  the cube today.
- 137 of 265 zones average under 20 rides a day. 54 zones hold 95% of
  all rides.
- Yellow rides by year: 176,887,259 (2011) to 131,131,805 (2016). From
  2015 to 2016 yellow lost 14,907,426 rides while `ds_fhv_trips`
  (for-hire pickups, 24 months loaded) rose from 63,388,532 to
  132,114,083. A curated Ask answer already compares the two
  (`ask_enrich.go:440-470`). The story does not.
- `ds_weather_central_park` version 2 holds observed weather from
  1869-01-01 to 2026-12-11. A forecast must not read it after its
  origin.
- `ds_card_history` version 8: 24,937,300 rows, 105,740 fraud rows,
  2,000 users, 6,139 cards, 1991-01-02 to 2020-03-13. Merchant code
  5045 has 5,837 fraud rows in 10,377 (56.25%). The data holds injected
  fraud scenarios, so this is a property of the data, not of real
  merchants.
- `ds_paysim_full` version 7: 6,362,620 rows, 8,213 fraud. `ds_hdfs_1b`
  version 1: 1,005,806,610 log lines in 400 templates, 2008-11-09 to
  2009-02-08 (13 weeks). The telco family holds 5,000 subscribers,
  200,000 sessions, 59,572 network rows and 1,273 complaints, and has
  no cube. `ds_tlc_yellow` version 2 (77,072,751 rows) has no cube, no
  story, no outcome and no model.
- `ds_ibm_telco_churn`, `ds_bank_clients` and `ds_fin_client` live in
  the personal catalog `ceap-dev-personal`.

Spec only. Milestone 48 depends on milestones 44 to 47 as built on
`develop` at f949d7a.

## Glossary

- **Finder**: a model that finds structure with no label: a forecast,
  a segmentation, an anomaly finder or a change finder.
- **Finding**: one stored result of a finder or of a checked
  hypothesis, with its numbers, its evidence and its strength.
- **Judge**: the test a finder output must pass before CEAP shows it:
  a backtest, a stability check or an injected test.
- **Baseline**: the plain rule a model must beat, for example "same
  hour last week" for a forecast.
- **Forecast origin**: the last date whose data the forecast may read.
- **Profile**: one row per entity (zone, card, customer, template) of
  behaviour measures, stored in `ds_<id>__profiles`, never in the cube.
- **Analyst**: the Bedrock step that reads a brief built by code and
  proposes hypotheses. It never shows a number.
- **Hypothesis**: one claim the analyst proposes, with a typed check
  that code can run.
- **Novel**: a held hypothesis whose checked fact the brief did not
  hold and the page does not already show.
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

1. CEAP SHALL run finders per family, on the family's story table and
   its entity tables, and SHALL pick finders from the shape and roles
   that milestone 44b stores. A finder runs only when its inputs
   exist:
   - forecast: a time column and at least 20 weeks of data (8 weekly
     backtest folds, a 28-day lag and an 8-week training window);
     with 8 to 20 weeks CEAP shows the baseline only, labelled
     "Baseline only: <n> weeks of data, a model needs 20.";
   - segmentation: an entity with at least 20 rows each, for at least
     30 entities (zones, cards, customers, templates);
   - anomaly over time: a time column and at least one series that
     passes the volume rule of Requirement 4.1; anomaly over entities:
     a profile table with at least 30 entities;
   - change finder: a time column and at least 24 time points.
2. A finder that cannot run SHALL say why in one line, for example
   "No forecast: this data has no time column."
3. The cube SHALL gain one grain, `place_hour_day` (place x date x
   hour), for trip and event shapes with a place column. It SHALL hold
   only `rows`, `clean_rows` and the distance and duration sums.
   `place_day` SHALL be derived from it in the same pass. The new grain
   SHALL NOT be added to the spec 47 grain list
   (`askceap/plan.go:71`), so 47 plans do not move to it.
4. Profiles SHALL be built by their own job into `ds_<id>__profiles`,
   never into `ds_<id>__cube` and never into the spec 47 grain list.
   When the entity key is a personal column (cube `hidden()` rule,
   `cube/plan.go:97-114`) the table SHALL live in the personal catalog.
   A label column (for example `is_fraud`) SHALL NOT be a profile
   measure.
5. Each finder SHALL write its output to one table per dataset,
   `ds_<id>__find_<finder>`, with a `_dataset_version` column. A new
   version never overwrites an older one.

## Requirement 2: Forecast

1. For trips CEAP SHALL forecast rides and speed for each zone and
   hour for the next 14 days after the forecast origin, for the zones
   that hold 95% of rides. For logs it SHALL forecast lines per hour,
   and per template for the 20 largest templates. For transactions it
   SHALL forecast count and amount per day.
2. Every feature SHALL be known at the forecast origin: calendar
   (hour, weekday, month), holidays, and lags of the target that end
   at or before the origin. CEAP SHALL train one direct model per
   horizon band: days 1 to 7 with lags of 7, 14 and 28 days, and days
   8 to 14 with lags of 14, 21 and 28 days. Observed weather after the
   origin SHALL NOT be a feature. The method is a global XGBoost
   2.1.3 regressor per band, trained on the driver.
3. The baseline SHALL be "same hour, same weekday, last observed
   week", repeated for days 8 to 14.
4. The judge SHALL be a rolling-origin backtest over the last 8 weeks,
   with the same feature rule at each fold origin. The forecast is
   shown only when its weighted absolute percentage error (WAPE) beats
   the baseline by at least 10% relative. Otherwise CEAP shows the
   baseline, named as such.
5. Each forecast row SHALL carry an 80% interval from the backtest
   errors of its series and band.

## Requirement 3: Segmentation

1. CEAP SHALL group entities by their profile: zones by their 24-hour
   weekday and weekend ride shape, speed, fare per mile and card share;
   cards by merchant code mix, amount band, hour and chip use;
   customers by tenure, spend and service mix; templates by hourly
   shape and level.
2. The method SHALL be k-means on standardized profiles, with k from 3
   to 8 chosen by the silhouette score, among the k whose smallest
   group holds at least 20 entities.
3. The judge SHALL be stability: 5 reruns on 80% subsamples with other
   seeds. CEAP shows the groups only when the adjusted Rand index
   between runs is at least 0.8.
4. The analyst MAY name each group from its centre. CEAP SHALL check
   each name's claim against the centre, for example "night-heavy"
   only when the group's night share is above the overall night share.
5. For a personal key, CEAP SHALL show groups as sizes and centres
   only, never as member lists.

## Requirement 4: Anomaly over time and over entities

1. Over time, CEAP SHALL decompose each eligible series (zone x hour
   rides, template x hour lines, card spend per day) into trend,
   weekly season and residual (STL), and flag points whose robust
   z-score of the residual, (x - median) / (1.4826 x MAD), passes 4.
   A series is eligible when it belongs to the entities that hold 95%
   of the measure (for taxi, the 54 zones that hold 95% of rides) and
   its MAD is above 0. A series with MAD = 0 SHALL be skipped and
   counted as "too sparse to judge".
2. Over entities, CEAP SHALL score profiles with an Isolation Forest
   (scikit-learn 1.5.2, already pinned), and flag the top 0.1%, with
   at least 1 and at most 20 flags.
3. The judge SHALL be an injected test: CEAP adds 50 synthetic spikes
   to a copy of the eligible series, each of 1.5 to 3 times the flag
   threshold (4 x 1.4826 x MAD of its series), and SHALL find at least
   80% of them. Where a label exists (card, PaySim), CEAP SHALL also
   report the label share in the flagged entities against the overall
   share, on the model page.
4. A time flag SHALL name what is odd in words, in the form "<zone> at
   <hour> on <date> had <n> rides, against about <m> expected". CEAP
   SHALL send at most 20 time flags a month per dataset to the
   Summary.
5. Entity flags SHALL show as counts and shares, for example "6 cards
   of 6,139 look unusual; 4 of them hold fraud rows", never as an id.

## Requirement 5: Drivers and change points

1. CEAP SHALL find change points in monthly and weekly series with a
   penalized change method (PELT, `ruptures`), and name the date.
2. For each change larger than the noise band of spec 46, CEAP SHALL
   split the change into its parts by one dimension at a time (zone,
   borough, hour band, payment type, merchant code):
   - a count measure (rides) SHALL split additively by value: part_i
     = after_i - before_i;
   - a rate measure (speed, fare per mile) SHALL split into a mix part
     and a rate part with midpoint weights, so the parts sum to the
     total exactly.
   CEAP SHALL check the sum against the total.
3. The judge SHALL be stability: the same change point within 1 period
   when one period at a time is left out.

## Requirement 6: Bedrock as an analyst, not a writer

**User story:** As a data owner, I want CEAP to propose explanations
and test them, so that I read reasons, not only totals.

1. The analyst brief SHALL hold coarse facts only: the month and year
   grains, the family's roles, the outside data loaded, the spec 47
   knowledge entries, finder outputs that passed their judge, and
   group centres of groups of at least 20 members with flag counts.
   For a family with a time column the brief SHALL stop at a cut date
   T, the start of the last 25% of the data. The brief SHALL NOT hold
   raw rows, entity keys, profile rows or cells under 20 rows.
2. The analyst SHALL return at most 12 hypotheses per dataset version.
   Each check SHALL be one of two typed inputs: a spec 47 plan as built
   (`askceap/plan.go:24-32`, rendered by `askceap/render.go:30`), or a
   finder read with its own schema (finder, dataset, measure, filters,
   expected direction). A comparison with for-hire trips SHALL use the
   curated yellow vs for-hire answer (`ask_enrich.go:440-470`).
3. CEAP SHALL check each hypothesis only on facts the brief did not
   hold: after T, or at a finer grain than the brief (zone, hour, day).
   It gives one verdict:
   - *held*: direction right and the effect at or above the minimum
     effect size (the spec 46 noise band where one exists, else 5%
     relative, with at least 20 rows on each side);
   - *did not hold*: direction wrong or the effect below that size;
   - *cannot check*: no data, small cells, a plan the renderer refuses
     or over the cost check.
   No significance test SHALL decide a verdict.
4. A held hypothesis whose result is a number the brief, the story or
   the Summary already shows SHALL be dropped as a repeat.
5. CEAP SHALL keep every hypothesis and verdict, repeats and rejected
   ones included. The count line SHALL count only novel held ideas, for
   example "CEAP tested 12 ideas: 4 new ones held, 5 did not, 2
   repeated what the page shows, 1 could not be checked." It SHALL
   show on the evidence page, not on the Summary.
6. CEAP SHALL show only novel held hypotheses as findings. Every number
   in the text SHALL come from the check's result, never from the
   model's text. The `CheckPhrase` guard of spec 46 SHALL run on every
   sentence. Cause words (`askceap/ask.go:46` `causeWords`) SHALL be
   refused unless the strength is *proven by test*.
7. Each finding SHALL show its evidence strength and the check that
   produced it.
8. Checks SHALL run as a system principal `ceap-analyst` that holds the
   family owner's unit and may read no personal table.

## Requirement 7: Suggested actions driven by models

**User story:** As a data owner, I want CEAP to propose a concrete
action from what the models predict, so that I can act before a peak.

1. For trips with a shown forecast (or the named baseline), CEAP SHALL
   propose a **peak push** as the spec 46d guidance program: its
   zones and hours SHALL come from the forecast's peaks (forecast
   rides at or above the zone's 90th percentile hour and forecast
   speed at or below its 25th percentile), and it SHALL add a send
   time (default 45 minutes before the peak hour, owner can set 15 to
   120).
2. The proposal SHALL keep the guidance program's matched pairs, its
   50% holdout, its power check, its replay label and its measurement.
   Only treated zones that are peaks and have a pair SHALL be used. A
   plan whose power check fails SHALL say so and not offer Accept.
3. The taxi data has no rider id. The audience size SHALL be stated as
   forecast rides in the target zone-hours, labelled "rides expected,
   not people reached". CEAP SHALL NOT claim to message any person it
   cannot see.
4. CEAP SHALL send the accepted plan to the owner's own route through
   the guidance program's route delivery: the route webhook, or an SNS
   topic in the install that the owner's backend subscribes to. The
   owner's app sends the pushes. CEAP holds no device token.
5. The message text SHALL come from a fixed template, with no analyst
   rewording. CEAP SHALL NOT tell riders a fee will rise unless the
   owner has set a fee policy that covers the target zone and hour.
   Without one, the text check SHALL refuse a currency sign, a number
   followed by a money unit, and the words fee, price, surcharge,
   toll, charge, extra, surge, rate and cost, with a word-list test.
6. After the window, CEAP SHALL measure rides and speed per zone-hour
   from new data versions. Wait time is not in the taxi data: CEAP
   SHALL say so and read waits only if the owner's route sends them
   back.
7. The action SHALL be proposed and SHALL wait for a person's Accept.
   Nothing is sent before Accept.
8. For card data CEAP SHALL propose a **risky merchant warning** to
   cardholders whose cards were used at a merchant pattern the anomaly
   and segmentation finders flag, through the issuer's own route, with
   a 50% card holdout. The text SHALL NOT say a card is stolen. The
   GUI SHALL show the audience as a count, never card ids.
9. The Summary's Suggested actions card SHALL lead with the top
   model-driven business action when one exists.

## Requirement 8: Runs after each cube, older data included

1. A new state machine, `understand-with-models`, SHALL start on a new
   event `CubeReady`. The Glue end handler `endCube` SHALL send it on
   `SUCCEEDED` only, for every cube, whoever started it. The ingest
   chain SHALL NOT send it.
2. A catch-up run SHALL take the newest READY version of each family's
   story and entity tables that has no finder output. When it has no
   cube it SHALL start one through the `PostDatasetCube` path; the
   machine then starts from `CubeReady`. Lookups, probes and fixtures
   SHALL be skipped. Older versions SHALL run on a person's request
   only.
3. Each run SHALL pass the cost check of spec 43b with a step kind
   `finder`. A run over its estimate stops and says so.
4. The catch-up SHALL keep a reserve of 20 USD under the stage cap
   `CEAP_DATA_JOBS_USD`, and SHALL wait while a user ingest waits.
5. The new machine and its states SHALL be in the flows registry
   (`models/pipeline/flows.go`, `testdata/bindings.json`), drawn or
   hidden, so run lines can read them.

## Requirement 9: GUI, no more text

1. The Summary SHALL gain a card **What the models found** with at most
   4 items. Each item is one sentence with names, not ids, a chip with
   the model and its evidence, and a link to the evidence.
2. The card SHALL replace the story statements it repeats (the places
   sentence and the busiest hour sentence). The ideas count line SHALL
   sit on the evidence page.
3. Every place in the story, the findings and the actions SHALL show
   its name and borough when a lookup with names is loaded. The id
   shows only in the engineer view. This fixes "pu location id 186".
4. The "What CEAP understood" picture SHALL gain a lane **What the
   models found**, between "What CEAP read" and "What CEAP can
   predict".
5. Every step and model card SHALL have a run line in plain words:
   whether it runs on its own, its trigger or schedule, its last run
   and its next run, with a link to the Pipeline tab. On the Summary's
   picture the run line SHALL show on hover, focus or in the engineer
   view only. The Pipeline tab SHALL show it in full.
6. Run lines SHALL be read once per family into the home refresh, not
   from live AWS reads on each Summary load.
7. Outside data (weather, holidays, zones, for-hire trips) SHALL sit in
   the "Your data" lane, joined by labelled lines to the tables they
   join. The picture SHALL NOT draw them as steps in the pipeline
   order.
8. The proposal card SHALL NOT show an API path, also not in the
   engineer view. This reverses spec 45's choice (commit cf2f55e) on
   the owner's request of 2026-12-19.
9. The Summary SHALL hold no more words than before 48, measured on
   nyc_yellow, and SHALL stay within the 1,900 px height budget
   (`web/e2e/demo.datahome.spec.ts:15`).

## Requirement 10: Trust

1. Every number CEAP shows SHALL come from SQL or a stored model output
   of the shown data version, never from model text.
2. A finder output that failed its judge SHALL NOT show as a finding.
   Its failure SHALL show on the model's own page, with the judge
   value, the bar and, for anomaly finders, the label share.
3. No entity key, profile row or group member list SHALL reach Bedrock,
   the cube, Ask CEAP or the Summary.

## Requirement 11: Proof

1. CEAP SHALL run the machine on dev for nyc_yellow, card_history,
   paysim_full, hdfs_1b (baseline only) and the telco family, and on
   ibm_telco_churn as the "no time column" case.
2. The proof report SHALL list, per dataset: the finders run and
   skipped, each judge result, the hypotheses and verdicts (novel,
   repeat, rejected), the actions proposed, the cost per run and the
   run time, and the Summary word count and height.
3. The peak push SHALL be proven as a replay: forecast with origin
   2016-11-30, propose for 2016-12, send the plan to a test SNS topic
   with a test queue subscriber, and read December as "after". The
   result SHALL be labelled "replay, not a test".
