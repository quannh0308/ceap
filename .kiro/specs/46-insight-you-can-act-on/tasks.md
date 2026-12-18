# Implementation Plan: Insight a data owner can act on

Effort is in focused days. Total: 39-57.5 days (estimate). It counts no
wait for review or for the fix round. The first estimate was 26.5-38.5
days; the review added the cube write path, four shape grains, the
personal-data rules, the weather and zone loads, the test outcome loop
and power check, and a proof of its own.

| Part | Days (estimate) |
|---|---|
| 46a Data story and clean data | 15.5-23 |
| 46b Question engine | 8.5-12.5 |
| 46c Enrichment | 4.5-7 |
| 46d Business actions | 8-11.5 |
| 46.P Proof on six families | 2.5-3.5 |
| Total | 39-57.5 |

Order:

- The fix round lands first. It owns the pack offer, the 0% label
  count, the learning strip, the drivers that follow from the label
  definition and the "N need you" badge. 46a.8 reads its pack rule as
  given. 46d.5 edits `api/brain_cards.go` after its `api/brain.go`
  edits merge. 46 adds nothing to the "N need you" count.
- 46a starts after 44d ships. 46b starts after the fix round and 46a.3.
  46c and 46d.1 start after 46b.2. 46d.3 needs 46b.3 (the ladder) and
  46c.2 (zone polygons).
- Spec 45 builds after 46. Its design carries the two hand-off lines
  this spec adds (the cube's ingest states and the `guidance` kind).

The risk that would double it: shape grains that hold on taxi and telco
but fail on the card, Fin, PaySim or HDFS families, so each shape needs
its own story and question grammar rework.

## Defect tasks

Each defect from the owner's screenshots has its own task. The ids
match the design table "The NYC Yellow pages, checked in code and on
dev".

- [x] 46a.4 D1, counts-only Summary: the data story card.
- [x] 46a.5 D2, errors as insights: outliers move to Quality.
- [x] 46a.6 D3, congestion surcharge fact.
- [x] 46a.7 D4, field starts flagged as fills.
- [x] 46a.9 D7, "Example Group": "No owner set".
- [x] 46d.1 D5, data requests as the only actions.
- [x] 46d.5 D6, alerts with no action.

## 46a Data story and clean data (Requirements 1-4, 10). 15.5-23 days

- [x] 46a.1 Clean rules as data (Requirement 2.1-2.6). 1.5-2 days.
  - Bounds per column role in `services/internal/understand/clean`,
    each rule stored as data and inlined as `WHERE` predicates. No view.
  - A negative amount with a void, refund or dispute code reads as a
    reversal; a balance role allows signed values.
  - One Quality issue per rule with count, share and months; five
    example rows from `ds_<id>__sample`, masked by the 39a grants, or
    from the months the counts found.
  - Tests seeded with the dev counts: 179,819 impossible rows;
    951,396,937 kept; 52,492 taxi reversals in 2016; 2,999 signed Fin
    balances.
- [x] 46a.2 Cube Glue step (Requirement 1.1, 1.3-1.5, 1.12). 4-5.5
  days.
  - The `cube` Glue job and the states `GateCube`, `RunCube`,
    `CubeFailed` after the anomaly check, through `runGlueStep`.
  - Pinned to the version's snapshot; the totals check before commit;
    "Story not built: <reason>" and `POST /datasets/{id}/cube` for
    "Build again".
  - Append datasets cube only new partitions.
  - On dev: the taxi cube totals equal 962,681,221; cost and run time
    measured, and the 0.40 USD per billion rows target confirmed or
    replaced by the measured value.
- [x] 46a.3 Grains per shape (Requirement 1.2, 1.6, 1.8). 3-5 days.
  - Trip, customer snapshot, transaction and log grains with their
    rollups, as in the design table "Cube grain per shape".
  - PaySim `step` as hour index and day index, no calendar month.
  - t-digest centroids per cell and the read-time merge.
  - The repeated-data rule. On dev: `ds_hdfs_1b` reads "9 copies of
    one 10.6-day window".
- [x] 46a.4 Data story (Requirement 1.7-1.11, 1.13, 6.1, 6.2). 2-3
  days.
  - Story templates for the four shapes; Summary card with up to 6
    statements and charts; SQL links.
  - Rates as ratios of sums; the clean-rule drop per year; "matched
    rides, not demand" and "taxi trip speed, not road speed".
  - The cause-word check scoped to claims about a metric.
  - Remeasure taxi fare per mile by year as a ratio of sums.
- [x] 46a.5 Errors apart from insights (Requirement 2.7). 0.5-1 day.
  - `pickStandsOut` drops outlier facts; Quality shows them.
- [x] 46a.6 Congestion surcharge fact (Requirement 2.8). 0.5 day.
  - Same denominator, skip not-collected columns; the 30-row test.
- [x] 46a.7 Field starts (Requirement 3). 2-2.5 days.
  - Empty counts by month from the cube; one rollup per column with at
    most 10 values.
  - Per-value start, inner gap, zero-before-start and "not set while"
    rules.
  - No data request for rows they explain. On dev: the taxi request
    goes away (303,961,915 vendor 2 rows, 53,750,360 rows in Aug-Nov
    2014); telco's 11 empty `total_charges` rows read "not set while
    tenure is 0".
- [x] 46a.8 Shape line (Requirement 4). 0.5 day.
  - No change to the pack offer; read the fix round's rule.
- [x] 46a.9 No owner set (Requirement 10.2). 0.5-1 day.
  - The owner API returns `found`; `OwnerLine` shows "No owner set" on
    `found = false`.
- [x] 46a.10 Personal data in the cube (Requirement 5.7). 1-2 days.
  - The cube step is the only reader of personal tables, under the
    ingest role; no key or personal column as a dimension; cell row
    counts kept for the minimum cell size. Tests on card and Fin.

## 46b Question engine (Requirements 5, 6). 8.5-12.5 days

- [x] 46b.1 Owner role per family on the brief's goals; the three
  offered roles per shape. 0.5-1 day.
- [x] 46b.2 Question grammar per shape; SQL templates and slot filling
  from the cube; the `Question`, `Answer` and `Band` records; derived
  numbers stored in `Answer.Numbers`. 3-4 days.
- [x] 46b.3 Method ladder (Requirement 5.9, 6.3-6.6). 3-4 days.
  - Aggregate; the change test with year-on-year comparison, the noise
    band and confounders; the model rung; the test rung.
  - The expected effect only from a rung that tested the same lever.
  - On dev: the 2012-09 fare change found (+18% fare per mile) and read
    "no change larger than X% found", with X from the band under the
    full clean rules; the 2015-01 surcharge read "cannot separate"; the
    4-8 pm surcharge read "in force the whole range"; a peak fee read
    "effect unknown, needs a test".
  - Built 2026-12-18 without the model rung; the model rung followed in
    46c the same day: a family's outcome model that passed its judge asks
    which rows it ranks highest, with its AUC against the rule, observed,
    confidence 0.3 times its AUC skill, "use it for ranking only" under
    AUC 0.65. On dev: the taxi tip model (AUC 0.58) and PaySim fraud
    (AUC 1.00, synthetic).
- [x] 46b.4 Ranking with the three scores and their reasons. 0.5-1 day.
- [x] 46b.5 Phrasing from aggregates only, the grounding check over
  `Answer.Numbers`, the minimum cell size and the scoped cause-word
  check; strength labels on every answer. 1-1.5 days.
- [x] 46b.6 Actions page "Questions CEAP asked" shows rank, method,
  readiness, cost and strength. 0.5-1 day.

## 46c Enrichment (Requirement 7). 4.5-7 days

- [x] 46c.1 Source records with license, key, date range and refresh;
  "public domain" allowed; refuse an empty license. 1-1.5 days.
  - Built 2026-12-18: `cube.Source` and `CheckSource` (a named license,
    "public domain" or an https terms link; never empty), kept per family
    as `ENRICH#<family>` / `SOURCE#<id>` only after the check.
- [x] 46c.2 Loads. 1.5-2.5 days.
  - GHCN-Daily `USW00094728`, 2011-01-01 to 2016-12-31 (about 2,192
    days); size it and record its license.
  - Public holidays and events by date.
  - The TLC zone lookup and zone polygons, with a table of which zones
    touch.
  - Holidays built 2026-12-18 (46d round): `us_holidays`, the US federal
    holidays of 5 U.S.C. 6103 by the day they are kept, worked out in the
    api Lambda from the rules of the law (public domain, the law's page as
    terms): 59 days in 2011-2016. 53 of them match the Nager.Date calendar;
    the other 6 are Columbus Day, which Nager.Date lists by state. Events by
    date are not loaded: no source with a license CEAP can name was found.
  - Built 2026-12-18 without the holidays and events table. Weather
    (S3 open bucket import), the zone lookup (URL import) and the
    for-hire trips (URL import of 24 files) load as datasets; the zone
    polygons load from the TLC zip in the api Lambda as 651 pairs of
    touching zones among 263. The NYC Open Data polygon export was refused
    by the copier: its ETag changes between the check and the copy.
- [x] 46c.3 Propose only when a ranked question rises in readiness;
  show the overlap months. 0.5-1 day.
- [x] 46c.4 Joins on the cube and broadcast joins under 10 million
  rows; the Glue point-to-zone join for coordinate copies. 1-1.5 days.
  - On dev: weather by date and zone names joined to the taxi cube.
  - Built 2026-12-18 with a day grain in the trip cube. The point-to-zone
    join is not built: the need check finds no copy that needs it.
- [x] 46c.5 The need check: no point-to-zone proposal for the dev copy;
  for-hire trips overlap 2015-2016 at most, with the dates checked on the
  TLC page. 0.5 day.
  - TLC page read 2026-12-18: for-hire files start 2015-01 (2014-12 gives
    403), high-volume app files 2019-02.

## 46d Business actions (Requirements 8, 9, 11). 8-11.5 days

- [x] 46d.1 Business actions as proposals under the brief's goals,
  shown as cards above data requests and status columns; no action in
  two places. 1.5-2 days.
  - Built 2026-12-18: `cube.BusinessActions` makes one action per lever
    the role or another party pulls, led by its best-ranked answer, with
    the other answers of that lever as evidence. An answer that still
    needs outside data makes none. `GET /datasets/{id}/proposals` returns
    them as `business`, each under its goal (a brief goal or the role's
    goal). The Actions page shows them first; data requests and status
    columns follow under their own heading.
- [x] 46d.2 The ask check: key and contact means Ask; key and no
  contact means Route; no key means what is possible and what is not,
  in plain words. 0.5-1 day.
  - Built 2026-12-18: `cube.CheckAsk`. A contact column must hold more
    than 1,000 values, so a yes or no service flag is no contact.
- [x] 46d.3 Guidance program (Requirement 9.1-9.6, 9.8, 9.9). 4-5.5
  days.
  - Built 2026-12-18: the trip cube's `place_day` grain; 30 busiest zones
    paired into 15 pairs that do not touch, matched on weekday daytime
    rides and trip speed over the last 20 weeks with holiday weeks left
    out; a seeded coin holds out one zone per pair; the A/A read on the
    last 8 weeks; the `guidance` kind in programs with the route executor
    and gaps rows that name each zone's arm; `POST /datasets/{id}/guidance`
    starts the test after the power and goal checks; a test reads only
    weeks dated inside its window.
  - The `guidance` kind with the `route` executor.
  - Matched pairs of zones that do not touch, at a 50% share.
  - The A/A power check that refuses an unseeable test.
  - The outcome read from each new version, by data date inside the
    test window; the 95% interval over pairs.
  - "A test needs new data"; the goal conflict warning; the half-way
    stop.
- [x] 46d.4 Replay on dev (Requirement 9.7). 1-1.5 days.
  - Pairs chosen on 2016-01 to 2016-05, 2016-06 read as "after",
    labelled "replay, not a test". No message sent.
- [x] 46d.5 Models end in an action (Requirement 11): the link or "no
  action uses these scores", the alert budget, and "weak: use for
  ranking only" under AUC 0.65. After the fix round. 1-1.5 days.
  - Built 2026-12-18: a transaction or customer model leads its own
    business action; a trip or log model says why no action reads its
    scores. `GET /datasets/{id}/brain` gives each model its action line and
    alert budget.

## Proof

- [x] 46.P Proof on dev. 2.5-3.5 days.
  - Taxi and telco: the Summary story, the top 5 questions with
    strength labels, and one business action each.
  - Card, Fin, PaySim and HDFS: each shows a story in its own grain and
    at least 3 questions; HDFS shows the repeated-data line.
  - Screenshots at 390 and 1280 px for all six families.
  - Docs 12 and 13 updated.
  - Built 2026-12-18: all six families pass on dev with every shown number
    checked in Athena. The proof fixed the 503 on the first read (the run
    now goes to the background), the where lines, the model name, Fin and
    HDFS with 1 question each, two wrong phrasings, the average amount and
    a score that counted a shared key twice. Card and PaySim are full again.
