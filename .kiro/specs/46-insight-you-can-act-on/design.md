# Design: Insight a data owner can act on

## Overview

Verdict: option A, a question engine over one aggregate cube per
dataset version. CEAP builds the cube from the full clean view with
cheap Athena aggregates, tells a data story from it, generates
questions from the data's shape and the owner's goal, and answers each
one as far up the method ladder as the data allows: aggregate, natural
experiment, model, holdout test. Every answer carries its strength.
SQL supplies every number. The language model only phrases, and sees
aggregates only.

Option A wins because it is the only design that is cheap at a billion
rows (0.045 USD for the taxi cube on dev), works for every shape
without a domain pack, and keeps cause claims honest by construction.

The build has four parts:

- 46a, the data story and clean data: the cube, the story, errors
  apart from insights, field starts, the shape line and the congestion
  surcharge fix (Requirements 1-4).
- 46b, the question engine: goals, roles, questions, the method ladder,
  strength labels, ranking and grounded wording (Requirements 5 and 6).
- 46c, enrichment: when to propose it, license checks, joins on the
  cube (Requirement 7).
- 46d, business actions: actions from answers, guidance with held-out
  zones, the ask check, and models that end in an action
  (Requirements 8, 9 and 11).

## What CEAP has today

### The NYC Yellow pages, checked in code and on dev

Dev family `nyc_yellow`, version 2, 962,681,221 rows, read on
2026-12-18 through `GET /datasets/nyc_yellow/home`, `/profile`,
`/actions`, `/brain`, `GET /families/nyc_yellow/packs` and 40 Athena
queries on `s3tablescatalog/ceap-dev-tables`.`ceap`.`ds_nyc_yellow`
(23.7 GB scanned, 0.12 USD).

| # | Defect | Cause in code | Evidence on dev | Owner |
|---|---|---|---|---|
| D1 | The Summary gives counts only | `web/src/pages/data/Summary.tsx:154-156` renders `StandsOut`, `CanAnswer` and `PackCard` after the headline; the home API has no time, place or money series (`services/internal/understand/home/home.go:42`) | home JSON has `headline` (2 numbers), `standsOut` (3 facts), `answers: []` | 46a.2 |
| D2 | Data errors shown as insights | `mineOutlier` makes a fact from max/mean over 50 (`services/internal/understand/business/profile_facts.go:221-235`); `pickStandsOut` takes the top 3 of any kind (`services/internal/understand/home/answers.go:73-74`) | "largest trip distance 134,619,063", "largest tip 3,950,589": both in partitions 2014 and 2015, over the 100-mile and 500 USD bounds | 46a.3 |
| D3 | "Average congestion surcharge 2.0000 for flag Y" | `rateProbe` divides the group mean of non-empty values by `sum(score) / count(*)` over all rows (`relation_facts.go:229-232`); the miner does not skip a not-collected column (`home/numbers.go:128`) | only 30 rows hold a value, all vendor 1, flag Y, dated 2011-01 to 2014-01; 24 of them hold 2.50, so 60 / 30 = 2.00 against 60 / 962,681,221; no column is misread at file level | 46a.4 |
| D4 | `store_and_fwd_flag` (31.6%) and `improvement_surcharge` (5.6%) flagged as "ask the owner to fill" | the field-start rule needs every month before the start empty (`business/collected.go:25-29`), so a per-vendor start or an inner gap is missed; `findEmpty` then files a request (`home/quality.go:99-112`, `home/actions.go:367-380`) | flag: vendor 2 sent no value until Aug 2014 (303,961,915 of the 304,030,531 empty rows); surcharge: empty in all of Aug-Nov 2014 (53,750,360 rows) and zero before 2015 | 46a.5 |
| D5 | Actions are a data request and "write status columns" | `home/actions.go` builds only request, status, contact, segment and learn actions; none uses an aggregate answer | `/actions` returns 2 actions, both on data, none on the business | 46d.1 |
| D6 | 2,632,534 alerts and no action | the champion card shows `scores.alerts` (`api/brain_cards.go`), and no action reads the score table | `brain.models[0].card.scores.alerts = 2632534`, AUC 0.581 | 46d.4 |
| D7 | Owner "Example Group" | `OwnerLine` prints the org path (`web/src/components/OwnerLine.tsx:24`); the dev org is the seeded default (`platform/org/orgtest/mem.go:242`) | Actions page footer | 46a.7 |

### Defects fixed in the fix round

A separate fix round owns these. Milestone 46 builds none of them and
only depends on them being fixed before 46b.

| Defect | Where it shows |
|---|---|
| "0 of 962,681,221 examples have this outcome (0%)" against 63.5-72.5% window rates | What CEAP learned card (`api/brain.go:330` sets no positives on a spec model) |
| "Predict outcomes: Waiting" while a model is In use | learning strip (`api/brain.go:453-457` reads the family brain state, not the spec model) |
| Top driver `fare_amount` follows from the label `tip_amount >= 0.2 * fare_amount` | What moves it list |
| Bank and Shop packs offered for taxi data (4 of 19 columns each) | How CEAP reads this data (`understand/packs/suggest.go:76-79`) |
| "1 need you" with no explanation | left menu (`web/src/pages/data/DataHomeLayout.tsx:48-51`) |

### What already exists and is reused

- Fact mining with SQL probes and a pinned version
  (`understand/business/mine.go:60`, `sql_facts.go:26`).
- The grounding check that every number in model text is in the fact
  (`understand/business/wording.go:142`), and retrieval over passages
  (`wording.go:112`).
- Field starts per month for mostly empty columns
  (`understand/business/collected.go`).
- Action kinds ask, auto_fill, enrich, fix, hold and route, programs
  with holdouts, and the run gate with cost caps.
- Outcome learning, judging and batch scoring from 44c.

## What the taxi data says (dev, 2026-12-18)

Clean view rule used for these numbers: duration 60 s to 3 h, distance
0.1 to 100 miles, fare 2.50 to 500 USD, speed at most 80 mph. It keeps
951,396,937 of 962,681,221 rows (98.83%). Of the rows it drops, 179,819
are impossible (negative or huge distance, fare, tip or duration); the
rest are very short or very slow rides.

| Statement | Number | Source |
|---|---|---|
| Rides fall | 176,887,259 (2011) to 131,131,805 (2016), -25.9%; year on year 2013 +0.3%, 2014 -3.7%, 2015 -11.7%, 2016 -10.2% | story queries, by month |
| Traffic slows | 13.97 mph (2012) to 12.48 mph (2016), -10.7% | clean distance over clean duration |
| Weekday day vs night | 10.51 mph at 9:00, 11.03-11.61 mph at 16:00-18:00, 23.38-25.01 mph at 4:00-5:00 | by hour, weekdays |
| Busiest hours | 19:00 holds 6.48% of weekday rides, 18:00 and 20:00 6.18% each | by hour, weekdays |
| Zones | the top 15 of 265 pickup zones hold 47.9% of 2016 weekday rides; zone 237 moves at 8.0 mph by day and 20.6 mph at night | zone queries, 2016 |
| Price per mile | 3.60 USD (2011) to 4.34 USD (2016), mean of clean rides | by month |
| Payment | card 43.1% (2011) to 65.7% (2016); tip on card rides 19.1-20.5% of fare | by month |
| Zones known | pickup zone 264 or 265 (unknown): 2.71% (2011), 1.99% (2013), 1.64% (2015), 1.49% (2016) | zone check by year |

Dated price changes, tested before use:

- **2012-09 fare change.** Fare per mile went from 3.50 USD (Aug 2012)
  to 4.13 USD (Sep) and 4.22 USD (Oct), +18% to +20%. Rides year on
  year were -2.81% for Jan-Aug 2012 and -0.98% for Sep 2012-Aug 2013
  (+0.15% without Oct-Nov, the Hurricane Sandy months). Strength:
  *estimated from a change*. Rides did not fall measurably. Confounders:
  the trend, Sandy, and no data on wait times.
- **2015-01 improvement surcharge (0.30 USD).** The column holds 0
  before 2015 (at most 157 positive values in any 2014 month). Rides
  were -6.1% year on year in Dec 2014, -7.6% in Jan 2015 and -4.8% in
  Feb 2015. A 2% price step inside a -4% to -12% trend cannot be
  separated. Strength: none; CEAP says "cannot separate".
- **Weekday 4-8 pm surcharge in `extra`.** On weekdays 90.8-94.9% of
  rides at 16:00-19:00 carry an `extra` of 1.00 to 1.49, and 86-98% of
  rides at 20:00-5:00 carry 0.50 to 0.99. It is in force for the whole
  range, so it is not a natural experiment. CEAP proposes a test.

## Designs compared

| | A. Cube plus question engine with a method ladder (preferred) | B. LLM analyst: the model writes SQL over the raw table | C. Domain packs: a taxi pack, a telco pack with written questions | D. Extend today's fact miner: more probe kinds on the profile |
|---|---|---|---|---|
| Pros | one cheap full-data pass per version; every shape through one engine; strength labels and cause rules in code; numbers from SQL only; reuses probes, grounding and programs | flexible wording; few templates to write | best questions for the domains it covers; easy to demo | least new code; no new table |
| Cons | shape templates to write and test (4 shapes); a cube per version to store; the engine is new code to own | each question scans raw rows (about 0.7 GB per half year of taxi data, and the 1 GB cap); the model sees rows; numbers and cause claims need the same checks as A anyway; cost and results vary by run | a pack per domain; nothing for a new domain; written questions go stale; spec 44b removed default packs for this reason | no time series or place breakdown; still mines errors; no method ladder, so no honest answers on effect |
| Effort (days) | 26.5-38.5 | 18-26, plus the checks of A | 10-14 per domain | 6-9 |
| Cost per family version | cube 0.05 USD per billion rows; engine at most 1 USD per run | 0.10-1 USD per question at a billion rows, plus model calls | as A for the cube | as today |

Verdict: A. B's model use folds into A as the phrasing step. C stays
out: spec 44b removed default packs, and the trip shape covers taxi.
D does not answer the owner's questions.

### Where the cube is built

| | A1. Athena aggregates split by partition (preferred) | A2. A Glue step in the profile job | A3. Aggregates on the 43c sample |
|---|---|---|---|
| Pros | measured on dev: 12 queries, 8.9 GB, 0.045 USD for 962,681,221 rows; no new job; each query under the 1 GB cap | one pass with the profile; no cap | cheapest |
| Cons | the workgroup cap (`BytesScannedCutoffPerQuery` 1,073,741,824) forces one query per half year; needs a splitter | adds minutes and DPU to every profile; slower to change | sample counts in the story; tails and rare zones lost |
| Effort (days) | 2-3 | 3-4 | 1-2 |
| Cost | 0.05 USD per billion rows | about 0.20-0.40 USD per billion rows (estimate) | under 0.01 USD |

Verdict: A1. The splitter reads the table's partition spec, the way the
dev checks did by `tpep_pickup_datetime` years.

## Part 46a: Data story and clean data

### Clean view

`services/internal/understand/clean` (new) derives bounds per column
role: duration, distance, money, counts, speed. Each bound is one rule
with a name ("negative fare", "ride over 24 hours"). The view is
`CREATE VIEW ds_<id>__clean_v<n>` with one `WHERE` per rule. Quality
gets one issue per rule: count, share, months and 5 example rows. The
dev counts for taxi seed the tests: 179,819 impossible rows,
951,396,937 kept by the full clean rule.

### Cube

One Iceberg table per version, `ds_<id>__cube`, written by
`CREATE TABLE AS` per partition range and `INSERT INTO` for the rest.
Groups: month, hour, day type, and place when the shape has one. Per
group: rows, clean rows, sums of distance, duration and money, card
and cash counts, empty counts per column, and approximate medians and
p99 by `approx_percentile`. Taxi: 72 months x 24 hours x 2 day types x
265 zones is at most 915,840 rows. Medians across groups combine by
the weighted median of group medians; the story labels that as
"about".

Field starts read from the cube's empty counts, so they cost no second
scan. The per-value split (Requirement 3.2) adds the low-cardinality
column to the group only for columns with empty values.

### Data story

Templates per shape pick at most six statements. Each statement is a
cube query, a number, a denominator and a chart. Ranking: size of the
change over the range, then share of rows covered. The wording check
refuses "because", "leads to", "causes" and "drives".

### Shape line

`understand/business/roles.go` already gives column roles. 46a adds a
shape rule: start time plus place plus amount reads as trip or event;
one row per key plus a two-valued column reads as customer snapshot;
key plus time plus amount reads as transaction; time plus level plus
message reads as log. The Summary shows one line, and the pack card
only shows a pack at 50% or more matched columns.

### The congestion surcharge fact

`rateProbe` computes the overall mean with the same denominator as the
group mean (`avg` on both sides), and the miner skips columns that
`notCollected` marks. A test uses the 30-row case.

## Part 46b: The question engine

### Model

```go
type Question struct {
	ID, Goal, Role, Shape string
	Text       string   // phrased by the model, checked
	Metric     string   // "rides per hour", "mph = sum(distance) / sum(duration)"
	Columns    []string
	Enrichment []string // source ids from 46c
	Method     string   // aggregate | natural_experiment | model | holdout_test
	CostUSD    float64
	Readiness  string   // ready | needs_enrichment | needs_test | cannot_answer
	Value, Confidence, Actionability float64
	Why        [3]string // one reason per score
}

type Answer struct {
	QuestionID string
	Strength   string // observed | estimated_from_change | proven_by_test
	SQL        []string
	Numbers    map[string]float64
	Text       string // checked: every number in Text is in Numbers
	Limits     []string
}
```

### From goal and role to questions

Each shape has a question grammar: dimension sets times metrics times
goal verbs. Trip shape: {hour, day type, zone, month} x {rides, speed,
fare per mile, tip share} x {raise, lower, move, explain}. Customer
shape: {segment, tenure band, plan} x {outcome rate, money at risk} x
{keep, win back}. Transaction shape: {key, time, amount band} x {rate,
amount}. Log shape: {level, component, hour} x {errors, latency}. The
role filters the verbs: a regulator sets fees, an operator moves
drivers, a fleet owner places cars.

The engine fills each slot from the cube, drops slots with too few
rows (under 1,000 rows or 20 events), and asks the model only to
phrase the top 20 in the owner's words. The model sees the slot, the
metric and the aggregate numbers, never rows.

### Method ladder

For each question the engine takes the first rung that can answer it:

1. Aggregate: a cube query. Strength *observed*.
2. Natural experiment: a dated change found by a change test on the
   price or rule columns (month means that step by more than 5% and
   stay). The answer compares the metric against the same months one
   year earlier, and lists confounders. Strength *estimated from a
   change*.
3. Model: an outcome from 44c, used for ranking only. Strength
   *observed*, with the model's AUC.
4. Holdout test: a program from 46d. Readiness "needs a test" until it
   reports, then *proven by test*.

### Ranking

Score = value x confidence x actionability. Value: share of rows or
money the question covers. Confidence: 1 for a test, 0.6 for a change,
0.3 for an aggregate, scaled by row support. Actionability: 1 when the
owner's role can act on the answer, 0.3 when another party must (the
regulator for fares), 0 when nothing can change it. Each score shows
its reason.

### Worked example: taxi, role operator, goal "more rides per hour"

| Rank | Question | Method | Answer today | Strength |
|---|---|---|---|---|
| 1 | Which weekday hours and zones are slowest? | aggregate | 9:00-18:00 at 10.5-11.6 mph; zone 237 8.0 mph by day against 20.6 mph at night | observed |
| 2 | Did rides fall after the 2012 fare rise? | natural experiment | fare per mile +18%; rides year on year -2.81% before, -0.98% after | estimated from a change |
| 3 | Does the 4-8 pm surcharge cut demand? | holdout test | in force the whole range, so no change to read; the regulator sets it | needs a test, actionability 0.3 |
| 4 | Do riders tip more at some hours? | aggregate | card tip share 19.1-20.5% of fare by year; by hour from the cube | observed |
| 5 | Does a "busy here now" message raise rides in held-out zones? | holdout test | program in 46d | needs a test |

Cannot answer, said plainly: anything about one rider (no rider id),
wait times (no request data), and lost rides to app services (needs
the for-hire enrichment).

### Worked example: telco, role retention lead, goal "keep subscribers"

Dev `ibm_telco_churn`, 7,043 subscribers, 3 Athena queries:

| Rank | Question | Method | Answer today | Strength |
|---|---|---|---|---|
| 1 | Which contract churns most? | aggregate | month-to-month 42.71% of 3,875; one year 11.27% of 1,473; two year 2.83% of 1,695 | observed |
| 2 | How much monthly revenue leaves with churners? | aggregate | 139,131 USD of monthly charges; 68,954 USD from tenure 0-12 months (47.44% churn of 2,186) | observed |
| 3 | Does a one-year offer to new month-to-month subscribers keep them? | holdout test | program with a 10% holdout | needs a test |

The same engine also removes a wrong action on telco: all 11 empty
`total_charges` rows have tenure 0, so they are new subscribers, not
missing data. The data request "Ask the source owner to fill total
charges" goes away under Requirement 3.

## Part 46c: Enrichment

A source is a small table in the CEAP catalog with an id, a license
field, a join key and a refresh rule. CEAP proposes one only when a
ranked question names it and readiness rises. It refuses a source with
an empty license field.

| Source | Join key | Size | Unlocks | Need in the dev copy |
|---|---|---|---|---|
| Weather by date (NOAA daily, Central Park station; CEAP already holds `noaa_weather`) | date | about 2,200 days | rides and speed in rain and snow | yes |
| Public holidays and events by date | date | about 100 rows a year | peaks that are not routine | yes |
| Zone names and boroughs (the TLC zone lookup, 265 rows) | zone id | 265 rows | readable zone names; borough totals | yes |
| Point to zone lookup | latitude, longitude | 265 polygons | zones for copies before mid-2016 that hold coordinates | no: the dev copy holds zone ids for every year |
| Public for-hire trips by zone and hour | zone id, hour, date | aggregated to the cube grain | share lost to app services | optional, with its own terms |

Joins run against the cube (at most 915,840 rows for taxi) or as a
broadcast of a table under 10 million rows. A point-to-zone join runs
once per version in Glue on the clean view, writes a zone column and
is the only row-level join.

NYC open data is published under the City's terms of use, not an open
license. The source record cites the terms page, and the proposal
shows them before the owner accepts.

## Part 46d: Business actions

### Actions from answers

Each ranked answer with actionability over 0 makes one action card:
what to do, for which hours or places, the expected effect with its
strength, who can do it, and the next rung (usually a test). Data
requests and status columns move below the business actions.

### Ask: who can be asked

The ask check reads roles from 44b. Taxi has no person key and no
contact column. The card says: "This data has no rider id. CEAP cannot
message or follow one rider. It can publish guidance by zone and hour,
send operator app messages by zone and hour, and give drivers a
where-to-wait list." Telco has a key and no contact column, so the ask
routes through the owner's system with the existing Route action.

### Guidance with held-out zones

A guidance program is a 46d program template: schedule (hourly), target
(zones and hours from the answer), message, held-out zones and the
metric. Zones pair by volume; one of each pair is held out at random
and stays out. The report compares the metric in treated against held-
out zones with a 95% interval after the duration. Before the start the
card warns when the goal and the message conflict: "Avoid these hours"
moves rides away, so with the goal "revenue" CEAP shows "This may lower
revenue: shifted rides may not come back" and asks the owner to pick
the goal metric. The program stops at the half-way read when the 95%
upper bound on the goal metric is below zero.

### Models that end in an action

A champion model links to the action that reads its score table, or
shows "no action uses these scores" with the reason. For the taxi tip
model (AUC 0.581) the card reads "weak: use for ranking only" and offers
the operator-side action "rank zones by expected tip for driver
where-to-wait lists", with a test.

## Correctness properties

1. Every number in a story, question or answer text appears in the SQL
   result that made it.
2. No text with strength *observed* or *estimated from a change*
   contains a cause word.
3. No outlier or impossible value appears in a story or "stands out"
   fact.
4. No data request covers a row that a field start explains.
5. The language model input holds no row of the raw table.
6. Cube totals equal the table's row count for the version.

## Risks

- The 1 GB scan cap per query in `ceap-dev` forces split queries; a
  table without time partitions needs a different splitter. Mitigation:
  fall back to A2 (a Glue step) for unpartitioned tables over 1 GB.
- Shape templates may miss real shapes in customer data. Mitigation:
  the general shape gives volume by time and the strongest segment.
- Natural experiments mislead when the trend is strong. Mitigation:
  year-on-year comparison, listed confounders, and the label never
  says "caused".
