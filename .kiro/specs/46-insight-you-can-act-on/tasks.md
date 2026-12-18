# Implementation Plan: Insight a data owner can act on

Effort is in focused days. Total: 26.5-38.5 days (estimate). It counts no
wait for review or for the fix round.

Order: the fix round lands before 46b, because 46b reads model cards
and the learning strip. 46a starts after 44d ships. 46c and 46d.1
start after 46b.2. 46d.3 (guidance) needs 46b.3 (the ladder).

The risk that would double it: shape templates that hold on taxi and
telco but fail on the card, Fin, PaySim or HDFS families, so each shape
needs its own story and question grammar rework. A second risk: the
1 GB scan cap per query on tables without time partitions, which moves
the cube to a Glue step (design, Where the cube is built, A2).

## Defect tasks

Each defect from the owner's screenshots has its own task. The ids
match the design table "The NYC Yellow pages, checked in code and on
dev".

- [ ] 46a.2 D1, counts-only Summary: the data story card (below).
- [ ] 46a.3 D2, errors as insights: outliers move to Quality.
- [ ] 46a.4 D3, congestion surcharge fact: same denominator, skip not
  collected columns. Test with the 30-row case. 0.5 day.
- [ ] 46a.5 D4, field starts flagged as fills.
- [ ] 46a.7 D7, "Example Group": show "No owner set" when the family
  has no owner unit. 0.5 day.
- [ ] 46d.1 D5, data requests as the only actions.
- [ ] 46d.4 D6, alerts with no action.

Fixed in the fix round, no task here: the 0% label count, the learning
strip contradiction, drivers that follow from the label definition,
the Bank and Shop pack offer on taxi, and the "1 need you" badge.

## 46a Data story and clean data (Requirements 1-4, 10). 7.5-10.5 days

- [ ] 46a.1 Clean view (Requirement 2.1-2.3). 1.5-2 days.
  - Bounds per column role in `services/internal/understand/clean`.
  - One Quality issue per rule with count, share, months and 5 rows.
  - The view per version; tests seeded with the dev counts (179,819
    impossible rows; 951,396,937 rows kept by the full rule).
- [ ] 46a.2 Cube and data story (Requirement 1). 2.5-3.5 days.
  - The partition splitter and the cube table, under the 1 GB cap.
  - Story templates for trip, customer, transaction and log shapes.
  - Summary card with up to 6 statements and charts; SQL links.
  - On dev: the taxi cube under 0.05 USD; totals equal 962,681,221.
- [ ] 46a.3 Errors apart from insights (Requirement 2.4). 0.5-1 day.
  - `pickStandsOut` drops outlier facts; Quality shows them.
- [ ] 46a.4 Congestion surcharge fact (Requirement 2.5). 0.5 day.
- [ ] 46a.5 Field starts (Requirement 3). 1.5-2 days.
  - Empty counts by month and by low-cardinality value from the cube.
  - Per-value start, inner gap and zero-before-start rules.
  - No data request for rows a start explains. On dev: the taxi
    request goes away (303,961,915 vendor 2 rows, 53,750,360 rows in
    Aug-Nov 2014); telco's 11 tenure-0 rows read as new subscribers.
- [ ] 46a.6 Shape line (Requirement 4). 0.5-1 day.
- [ ] 46a.7 No owner set. 0.5 day.

## 46b Question engine (Requirements 5, 6). 9-13 days

- [ ] 46b.1 Goal and role per family: API, storage, the three offered
  roles per shape. 1.5-2 days.
- [ ] 46b.2 Question grammar per shape and slot filling from the cube;
  the `Question` and `Answer` records. 3-4 days.
- [ ] 46b.3 Method ladder: aggregate, the change test for natural
  experiments with year-on-year comparison and confounders, the model
  rung, the test rung. 2.5-3.5 days.
  - On dev: the 2012-09 fare change found (+18% fare per mile); the
    2015-01 surcharge read "cannot separate"; the 4-8 pm surcharge read
    "in force the whole range".
- [ ] 46b.4 Ranking with the three scores and their reasons. 0.5-1 day.
- [ ] 46b.5 Phrasing with aggregates only, the grounding check and the
  cause-word check; strength labels on every answer. 1-1.5 days.
- [ ] 46b.6 Actions page "Questions CEAP asked" shows rank, method,
  readiness, cost and strength. 0.5-1 day.

## 46c Enrichment (Requirement 7). 4-6 days

- [ ] 46c.1 Source records with license, key and refresh; refuse an
  empty license. 1-1.5 days.
- [ ] 46c.2 Propose only when a ranked question rises in readiness.
  0.5-1 day.
- [ ] 46c.3 Joins on the cube and broadcast joins under 10 million
  rows; the Glue point-to-zone join for coordinate copies. 2-3 days.
  - On dev: weather by date and zone names joined to the taxi cube.
- [ ] 46c.4 The need check: the dev copy holds zone ids for every year,
  so no point-to-zone proposal. 0.5 day.

## 46d Business actions (Requirements 8, 9, 11). 6-9 days

- [ ] 46d.1 Action cards from answers, above data requests and status
  columns. 1.5-2 days.
- [ ] 46d.2 The ask check: no person key or no contact means what is
  possible and what is not, in plain words. 0.5-1 day.
- [ ] 46d.3 Guidance program with paired held-out zones, the 95%
  report, the goal conflict warning and the half-way stop. 3-4.5 days.
  - On dev: a dry run on the taxi cube with 20 zone pairs, with no
    message sent.
- [ ] 46d.4 Models end in an action: the link or "no action uses these
  scores", and "weak: use for ranking only" under AUC 0.65. 1-1.5 days.

## Proof

- [ ] 46.P On dev, taxi and telco: the Summary story, the top 5
  questions with strength labels, and one business action each, with
  screenshots at 390 and 1280 px, and docs 12 and 13 updated. Card,
  Fin, PaySim and HDFS each show a story and at least 3 questions.
  Included in the part estimates above.
