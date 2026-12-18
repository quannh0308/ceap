# Design: Insight a data owner can act on

## Overview

Verdict: option A, a question engine over one aggregate cube per
dataset version. A Glue step in the ingest workflow writes the cube
from the full table with the clean rules applied. CEAP tells a data
story from the cube, generates questions from the data's shape and the
owner's goal, and answers each one as far up the method ladder as the
data allows: aggregate, natural experiment, model, holdout test. Every
answer carries its strength. SQL templates supply every number. The
language model only phrases, and sees cube aggregates only.

Option A wins because it is the only design that reads all rows once
per version at a billion rows, works for every shape without a domain
pack, and keeps cause claims honest by construction.

The build has four parts, then a proof:

- 46a, the data story and clean data: clean rules, the cube step and
  its four shape grains, the story, errors apart from insights, field
  starts, the shape line, the congestion surcharge fix and "No owner
  set" (Requirements 1-4, 10).
- 46b, the question engine: the owner role, questions, the method
  ladder, strength labels, ranking and grounded wording (Requirements 5
  and 6).
- 46c, enrichment: sources and their loads, license checks, joins on
  the cube (Requirement 7).
- 46d, business actions: actions from answers, the ask check, guidance
  with matched zone pairs, and models that end in an action
  (Requirements 8, 9 and 11).

## What CEAP has today

### The NYC Yellow pages, checked in code and on dev

Dev family `nyc_yellow`, version 2, 962,681,221 rows, read on
2026-12-18 through `GET /datasets/nyc_yellow/home`, `/profile`,
`/actions`, `/brain`, `GET /families/nyc_yellow/packs` and 40 Athena
queries on `s3tablescatalog/ceap-dev-tables`.`ceap`.`ds_nyc_yellow`
(23.7 GB scanned, 0.12 USD).

| # | Defect | Cause in code | Evidence on dev | Task |
|---|---|---|---|---|
| D1 | The Summary gives counts only | `web/src/pages/data/Summary.tsx:154-156` renders `StandsOut`, `CanAnswer` and `PackCard` after the headline; the home API has no time, place or money series (`services/internal/understand/home/home.go:42`) | home JSON has `headline` (2 numbers), `standsOut` (3 facts), `answers: []` | 46a.4 |
| D2 | Data errors shown as insights | `mineOutlier` makes a fact from max/mean over 50 (`services/internal/understand/business/profile_facts.go:221-235`); `pickStandsOut` takes the top 3 of any kind (`services/internal/understand/home/answers.go:73-74`) | "largest trip distance 134,619,063", "largest tip 3,950,589": both in partitions 2014 and 2015, over the 100-mile and 500 USD bounds | 46a.5 |
| D3 | "Average congestion surcharge 2.0000 for flag Y" | `rateProbe` divides the group mean of non-empty values by `sum(score) / count(*)` over all rows (`relation_facts.go:229-232`); the miner does not skip a not-collected column (`home/numbers.go:128`) | only 30 rows hold a value, all vendor 1, flag Y, dated 2011-01 to 2014-01; 24 of them hold 2.50, so 60 / 30 = 2.00 against 60 / 962,681,221 | 46a.6 |
| D4 | `store_and_fwd_flag` (31.6%) and `improvement_surcharge` (5.6%) flagged as "ask the owner to fill" | the field-start rule needs every month before the start empty (`business/collected.go:25-29`), so a per-vendor start or an inner gap is missed; `findEmpty` then files a request (`home/quality.go:99-112`, `home/actions.go:367-380`) | flag: vendor 2 sent no value until Aug 2014 (303,961,915 of the 304,030,531 empty rows); surcharge: empty in all of Aug-Nov 2014 (53,750,360 rows) and zero before 2015 | 46a.7 |
| D5 | Actions are a data request and "write status columns" | `home/actions.go` builds only request, status, contact, segment and learn actions; none uses an aggregate answer | `/actions` returns 2 actions, both on data, none on the business | 46d.1 |
| D6 | 2,632,534 alerts and no action | the champion card shows `scores.alerts` (`api/brain_cards.go`), and no action reads the score table | `brain.models[0].card.scores.alerts = 2632534` | 46d.5 |
| D7 | Owner "Example Group" | an object with no owner falls back to the root unit (`services/internal/platform/access/reach.go:75-78`), so the web never learns there is no owner; `OwnerLine` prints that path (`web/src/components/OwnerLine.tsx:24`); on dev the root is stored org data named "Example Group" | Actions page footer | 46a.9 |

### Defects fixed in the fix round

A separate fix round owns these. Milestone 46 builds none of them. It
reads their results as given and edits the shared files after them
(Order and hand-offs, below).

| Defect | Where it shows |
|---|---|
| "0 of 962,681,221 examples have this outcome (0%)" against 63.5-72.5% window rates | What CEAP learned card (`api/brain.go:330` sets no positives on a spec model) |
| "Predict outcomes: Waiting" while a model is In use | learning strip (`api/brain.go:453-457` reads the family brain state, not the spec model) |
| Top drivers that follow from the label definition | What moves it list |
| Bank and Shop packs offered for taxi data (4 of 19 columns each) | How CEAP reads this data (`understand/packs/suggest.go:76-79`) |
| "N need you" with no explanation | left menu (`web/src/pages/data/DataHomeLayout.tsx:48-51`) |

### What already exists and is reused

- Fact mining with SQL probes and a pinned version
  (`understand/business/mine.go:60`, `sql_facts.go:26`).
- The grounding check that every number in model text is in the fact
  (`understand/business/wording.go:142-145`), and retrieval over
  passages (`wording.go:112`).
- Field starts per month for mostly empty columns
  (`understand/business/collected.go`).
- The ingest workflow's gated Glue step pattern: a cost gate, a sized
  run with a busy retry, and a catch that records the step as skipped
  with its reason (`infra/lib/ingest-workflow.ts:199-214`,
  `recordChecksSkipped` in `infra/lib/checks-workflow.ts:51`).
- The 43 heavy workgroup and its gated runner (`infra/lib/data-stack.ts:159-175`,
  `infra/lib/heavy-query.ts`, `services/cmd/heavyquery`).
- The brief's goals and proposals per goal (`/datasets/{id}/brief`,
  `/datasets/{id}/proposals`, `api/openapi.yaml:1699`, `:1769`).
- Action kinds ask, auto_fill, enrich, fix, hold and route
  (`services/internal/act/program/rules.go:28`), programs with
  holdouts, and the run gate with cost caps.
- Outcome learning, judging and batch scoring from 44c.

## What the taxi data says (dev, 2026-12-18)

Clean rules used for these numbers: duration 60 s to 3 h, distance
0.1 to 100 miles, fare 2.50 to 500 USD, speed at most 80 mph. They keep
951,396,937 of 962,681,221 rows (98.83%). Of the rows they drop,
179,819 are impossible (negative or huge distance, fare, tip or
duration); the rest are very short or very slow rides.

Two cautions, both checked on dev by the review:

- 2011 and 2012 are already clipped at the source: `fare_amount` min
  2.5 and `trip_distance` max 100 (and 100.5). 2013-2016 hold the raw
  extremes. So the clean rules drop rows mostly in later years, and the
  story states the drop per year (Requirement 2.6).
- Of the 55,661 rows with a negative fare in 2016, 52,492 have
  `payment_type` 3 (no charge, 32,873) or 4 (dispute, 19,619). They are
  reversals, not errors (Requirement 2.2).

| Statement | Number | Source |
|---|---|---|
| Rides fall | 176,887,259 (2011) to 131,131,805 (2016), -25.9%; year on year 2013 +0.3%, 2014 -3.7%, 2015 -11.7%, 2016 -10.2% | story queries, by month |
| Trip speed falls | 13.97 mph (2012) to 12.48 mph (2016), -10.7% | sum of clean distance over sum of clean duration |
| Weekday day vs night | 10.51 mph at 9:00, 11.03-11.61 mph at 16:00-18:00, 23.38-25.01 mph at 4:00-5:00 | by hour, weekdays |
| Busiest hours | 19:00 holds 6.48% of weekday rides, 18:00 and 20:00 6.18% each | by hour, weekdays |
| Zones | the top 15 of 265 pickup zones hold 47.9% of 2016 weekday rides; zone 237 moves at 8.0 mph by day and 20.6 mph at night | zone queries, 2016 |
| Fare per mile | ratio of sums: 3.50 USD (Aug 2012); the median of per-ride ratios is 4.20 USD for the same month, about 20% higher. The yearly series (3.60 USD in 2011 to 4.34 USD in 2016) was read as a mean of per-ride ratios and is remeasured as a ratio of sums in task 46a.4 | by month |
| Payment | card 43.1% (2011) to 65.7% (2016); tip on card rides 19.1-20.5% of fare | by month |
| Zones known | pickup zone 264 or 265 (unknown): 2.71% (2011), 1.99% (2013), 1.64% (2015), 1.49% (2016) | zone check by year |

Rides here are matched trips, not demand: the data holds no unmet
requests. Trip speed by pickup zone is taxi trip speed, not road speed.
The story labels both (Requirement 6.1, 6.2).

Dated price changes, tested before use:

- **2012-09 fare change.** Fare per mile went from 3.50 USD (Aug 2012)
  to 4.13 USD (Sep) and 4.22 USD (Oct), +18% to +20%. Rides year on
  year were -2.81% for Jan-Aug 2012 and -0.98% for Sep 2012-Aug 2013.
  The noise band is wide: with only the distance rule (0.1-100 miles),
  monthly rides for 2012 against 2011 ranged from -9.6% (May) to +8.5%
  (Aug). The rule choice alone moves the Jan-Aug figure by 0.8 points
  (-2.0% against -2.81%), against a before/after gap of 1.8 points. So
  the answer reads "no change in rides larger than about 10% found",
  with X computed under the full clean rules in task 46b.3. Strength:
  *estimated from a change*. Confounders: the trend, Hurricane Sandy
  (Oct-Nov 2012), fixed medallion supply, and no data on wait times.
- **2015-01 improvement surcharge (0.30 USD).** The column holds 0
  before 2015 (at most 157 positive values in any 2014 month). Rides
  were -6.1% year on year in Dec 2014, -7.6% in Jan 2015 and -4.8% in
  Feb 2015. A 2% price step inside a -4% to -12% trend cannot be
  separated. Strength: none; CEAP says "cannot separate".
- **Weekday 4-8 pm surcharge in `extra`.** On weekdays 90.8-94.9% of
  rides at 16:00-19:00 carry an `extra` of 1.00 to 1.49, and 86-98% of
  rides at 20:00-5:00 carry 0.50 to 0.99. It is in force for the whole
  range, so it is not a natural experiment. CEAP proposes a test.

None of these is an hourly peak fee. A proposal to change a peak fee
therefore reads "effect unknown, needs a test" (Requirement 6.5).

## Designs compared

| | A. Cube plus question engine with a method ladder (preferred) | B. LLM analyst: the model writes SQL over the raw table | C. Domain packs: a taxi pack, a telco pack with written questions | D. Extend today's fact miner: more probe kinds on the profile |
|---|---|---|---|---|
| Pros | one full-data pass per version; every shape through one engine; strength labels and cause rules in code; numbers from SQL templates only; reuses probes, grounding, the gated Glue step and programs | flexible wording; few templates to write | best questions for the domains it covers; easy to demo | least new code; no new table |
| Cons | four shape grains to write and test; a cube per version to store; the engine is new code to own | each question scans raw rows (about 0.7 GB per half year of taxi data, and the 1 GB cap); the model sees rows and writes SQL; numbers and cause claims need the same checks as A anyway; results vary by run | a pack per domain; nothing for a new domain; written questions go stale; spec 44b removed default packs for this reason | no time series or place breakdown; still mines errors; no method ladder, so no honest answers on effect |
| Effort (days, estimate) | 39-57.5 | 25-35, plus the checks of A | 10-14 per domain | 6-9 |
| Cost per family version | cube about 0.20-0.40 USD per billion rows (estimate); engine at most 1 USD per run | 0.10-1 USD per question at a billion rows, plus model calls | as A for the cube | as today |

Verdict: A. B's model use folds into A as the phrasing step. C stays
out: spec 44b removed default packs, and the trip shape covers taxi.
D does not answer the owner's questions.

### Where the cube is built

Athena cannot write the cube in the S3 Tables catalog from CEAP's
workgroups. `CREATE VIEW` is not supported on S3 Tables, and `INSERT`,
`UPDATE`, `DELETE` and `MERGE` are not supported in workgroups with
SSE-KMS results
([Athena S3 Tables limits](https://docs.aws.amazon.com/athena/latest/ug/gdc-register-s3-table-bucket-cat.html)).
Every CEAP workgroup sets SSE-KMS results (`infra/lib/data-stack.ts`: the personal workgroup at `:143`, the heavy one at `:159`, the main one at `:177`).
All table writes today are Glue jobs with S3 Tables grants
(`infra/lib/slot-role.ts:24-25`, `infra/lib/lake-tables.ts:261-263`).

| | A2. A Glue step in the ingest workflow (preferred) | A1. Athena `UNLOAD` per split to Parquet in the artifacts bucket | A3. Aggregates on the 43c sample |
|---|---|---|---|
| Pros | writes `ds_<id>__cube` with the existing job grants; one pass, no scan cap, no splitter; reuses the gated step, sizing and skip record; reads personal tables under the ingest role | cheapest scan (measured: 0.045 USD for the taxi cube in 12 queries, 8.9 GB) | cheapest; no new job |
| Cons | adds minutes and DPU to every ingest; t-digests need a Spark-side writer | the cube lives outside `s3tablescatalog` and outside the 39a grants; a splitter sized by bytes from `$partitions`; personal tables need one query each through the personal workgroup | sample counts in the story; tails and rare zones lost; totals cannot equal the version's rows |
| Effort (days, estimate) | 4-5.5 | 4-5 | 1-2 |
| Cost per billion rows | about 0.20-0.40 USD (estimate; Glue Flex lowers it) | about 0.05 USD | under 0.01 USD |

Verdict: A2. It is the only option that writes inside the catalog the
grants protect, and it fails and retries like the steps around it.

**Why the heavy workgroup is not used for the build.** The Glue step
reads the tables through Spark and the S3 Tables catalog, not Athena,
so no workgroup cap applies to it. Its cost passes the existing cost
gate of the gated step. Reads of the cube are small (taxi: at most
915,840 base rows plus rollups). A cube read that would pass the
`ceap-dev` 1 GB cap goes through the 43 heavy query gate, like any
other large query.

## Part 46a: Data story and clean data

### Clean rules

`services/internal/understand/clean` (new) derives bounds per column
role: duration, distance, money, counts, speed. Each bound is one rule
stored as data, with a name ("negative fare", "ride over 24 hours") and
a predicate. A money role excludes a negative value only when the row
has no void, refund or dispute code (for taxi, `payment_type` 3 or 4).
A balance role allows signed values (in `ds_fin_trans`, 2,999 of
1,056,320 rows hold a negative balance).

Every generated query inlines the rules as `WHERE` predicates. There is
no view. Quality gets one issue per rule: count, share, months and five
example rows from `ds_<id>__sample`, masked by the 39a grants. When the
sample holds no row of a rare rule (179,819 of 962,681,221 rows), the
examples come from one query limited to the months the counts found,
through the heavy gate if needed. The dev counts for taxi seed the
tests: 179,819 impossible rows, 951,396,937 kept.

### Cube step

A new Glue job, `cube`, runs as a gated step after the anomaly check
and before `MineQuestions` in the ingest workflow
(`infra/lib/ingest-workflow.ts:125`). It follows `runGlueStep`: the
state ids are `GateCube`, `RunCube` and `CubeFailed`.

- **Pin.** The job reads the table at the version's snapshot, so a new
  version during the build does not mix in.
- **Write.** It writes `ds_<id>__cube` and its rollups with the
  existing job grants. Each row carries the version and, for append
  datasets, the partition it came from.
- **Totals check.** Before it commits, the job checks that the base
  grain's row count (clean plus not clean) equals the version's rows.
  On a mismatch it writes nothing and fails with "counts do not match".
- **Not built.** On any failure, `CubeFailed` records the step as
  skipped with its reason (`recordChecksSkipped`). The ingest goes on.
  The Summary shows "Story not built: <reason>" and a "Build again"
  button. The button calls `POST /datasets/{id}/cube`, which starts
  the same job once for the same version.
- **Append datasets.** A new version cubes only its new partitions and
  appends their cube rows. Counts, sums and digests are additive, so
  totals over partitions stay correct.
- **Personal data.** The job runs under the ingest role and is the only
  reader of personal tables in this milestone. No key or personal
  column becomes a cube dimension. Each cell keeps its row count, so
  the engine can drop cells under the minimum cell size (20 rows)
  before anything goes to the model.
- **Run time.** The step is sized by `tableWorkers` and `tableMinutes`
  from the version's row count. Task 46a.2 measures the taxi cube and
  sets the target (Requirement 1.12).

### Cube grain per shape

| Shape | Base grain | Measures per cell | Rollups the story reads |
|---|---|---|---|
| Trip or event (taxi) | month x hour x day type x place; taxi: 72 x 24 x 2 x 265, at most 915,840 rows | rows, clean rows, sums of distance, duration and money, card and cash counts, empty counts per column, t-digests of distance, duration, money and fare per mile | month; hour x day type; place x day type x hour band |
| Customer snapshot (telco) | each segment column with at most 10 values x tenure band, and each pair of the 5 segment columns with the widest outcome spread x tenure band; no time | rows, outcome count, sums and t-digests of money columns, empty counts | segment; tenure band |
| Transaction (PaySim, card, Fin) | time bucket x type x amount band (powers of 10). Calendar time gives day x hour. An hour index from an unknown start (PaySim `step`) gives hour index and day index, and no month or day type | rows, sums and t-digests of amount, outcome count when a label exists, empty counts | day; type; amount band |
| Log (HDFS) | hour x level x source x template | rows, rows per level | hour x level; template |

Notes on two families, checked on dev by the review:

- `ds_card_history` (25,214,042 rows) has a time column and no place,
  so it uses the transaction grain.
- `ds_hdfs_1b` (1,005,806,610 rows) is 9 copies of one 10.6-day HDFS
  log, each `_run` shifted by 10 days, 111,756,290 rows per run. The
  repeated-data rule (Requirement 1.6) makes its story say "The data
  repeats: 9 copies of one 10.6-day window". The HDFS columns hold no
  latency, so the log grammar has none.

Empty counts by value of a low-cardinality column (Requirement 3.2) go
to one rollup per such column: month x value x empty counts, at most 72
x 10 rows for taxi. They do not widen the base grain.

### Percentiles

Each cell stores a t-digest per measure as an array of centroids (mean,
weight), compression 100. Spark cannot write Athena's `tdigest`
binary, so the cube keeps the centroids as plain arrays. A read merges
the selected cells at read time: it unnests their centroids and reads
the weighted quantile from the cumulative weight. Rollups carry their
own digests, built from the rows, so most story reads merge few cells.
The review measured on dev that merged digests track the direct
percentile closely (telco median: merged `tdigest` 70.05, direct
`approx_percentile` 70.69). The story labels no percentile "about".

### Data story

Templates per shape pick at most six statements. Each statement is a
cube query from a template, a number, a denominator and a chart.
Ranking: size of the change over the range, then share of rows
covered. A rate is a ratio of sums. The story names the rows the clean
rules drop per year.

The wording check refuses "because", "leads to", "causes" and "drives"
in a sentence that makes a claim about a metric. A sentence that only
states why CEAP cannot answer passes.

### Shape line

`understand/business/roles.go` already gives column roles. 46a adds a
shape rule: start time plus place plus amount reads as trip or event;
one row per key plus a two-valued column reads as customer snapshot;
key plus time plus amount reads as transaction; time plus level plus
message reads as log. The Summary shows one line. The pack card keeps
the fix round's rule.

### The congestion surcharge fact

`rateProbe` computes the overall mean with the same denominator as the
group mean (`avg` on both sides), and the miner skips columns that
`notCollected` marks. A test uses the 30-row case.

### Field starts

Field starts read from the cube's empty counts and the per-value
rollups, so they cost no second scan. A new rule covers a column empty
only where another column holds one value. It compares the empty rows
against each column's value counts in the cube: in telco, all 11 empty
`total_charges` rows have `tenure = 0`, so the column reads "not set
while tenure is 0" and the data request goes away.

### No owner set

The owner API returns `found = false` when no owner unit is set on the
object, instead of the root unit (`reach.go:75-78`). `OwnerLine` shows
"No owner set" on `found = false`.

## Part 46b: The question engine

### Model

```go
type Question struct {
	ID, Goal, Role, Shape string
	Text       string
	Template   string
	Slots      map[string]string
	Metric     string
	Columns    []string
	Enrichment []string
	Method     string
	CostUSD    float64
	Readiness  string
	Value, Confidence, Actionability float64
	Why        [3]string
}

type Answer struct {
	QuestionID string
	Strength   string
	SQL        []string
	Numbers    map[string]float64
	Band       *Band
	Text       string
	Limits     []string
}

type Band struct {
	LowPct, HighPct float64
	Months          int
}
```

`Method` is aggregate, natural_experiment, model or holdout_test.
`Readiness` is ready, needs_enrichment, needs_test or cannot_answer.
`Strength` is observed, estimated_from_change or proven_by_test.
`Numbers` holds every number the text may use, including derived ones
such as -25.9%, so the grounding check (`wording.go:142-145`) finds
them.

### Goals and roles

Goals come from the brief (`/datasets/{id}/brief`). 46b adds one
field, the owner role, per family. Until the owner picks, CEAP offers
three roles per shape (taxi: operator, regulator, fleet owner) and uses
the first.

### From goal and role to questions

Each shape has a question grammar: dimension sets times metrics times
goal verbs.

- Trip: {hour, day type, zone, month} x {rides, trip speed, fare per
  mile, tip share} x {raise, lower, move, explain}.
- Customer: {segment, tenure band} x {outcome rate, money at risk} x
  {keep, win back}.
- Transaction: {time bucket, type, amount band} x {rate, amount}.
- Log: {level, source, hour, template} x {error rows, rows}.

The role filters the verbs: a regulator sets fees, an operator moves
drivers, a fleet owner places cars. No key or personal column is a
dimension.

Every slot maps to a SQL template. The engine fills slots from the
cube, drops slots with too few rows (under 1,000 rows or 20 events, and
any cell under the minimum cell size), and asks the model only to
phrase the top 20 in the owner's words. The model sees the slot, the
metric and the aggregate numbers, never rows, and writes no SQL,
filter or group. Today's wording prompt asks the model for a `filter`
and `group_by` drill-down (`wording.go:160-166`); 46 questions do not
use that path.

### Method ladder

For each question the engine takes the first rung that can answer it:

1. Aggregate: a cube query. Strength *observed*.
2. Natural experiment: a dated change found by a change test on the
   price or rule columns (month values that step by more than 5% and
   stay). The answer compares the metric against the same months one
   year earlier. It computes the noise band from the 12 months before
   the change: the lowest and highest month-on-same-month difference.
   A change inside the band reads "no change larger than X% found",
   where X is the larger absolute end of the band. It lists the
   confounders. Strength *estimated from a change*.
3. Model: an outcome from 44c, used for ranking only. Strength
   *observed*, with the model's AUC.
4. Holdout test: a program from 46d. Readiness "needs a test" until it
   reports on new data, then *proven by test*.

A proposal's expected effect comes only from a rung that tested the
same lever. Otherwise the proposal reads "effect unknown, needs a
test". For taxi, the confounders always include fixed medallion supply.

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
| 1 | Which weekday hours and zones are slowest? | aggregate | 9:00-18:00 at 10.5-11.6 mph; zone 237 8.0 mph by day against 20.6 mph at night (taxi trip speed) | observed |
| 2 | Did rides change after the 2012 fare rise? | natural experiment | fare per mile +18%; no change in rides larger than about 10% found; confounders: trend, Sandy, fixed medallion supply | estimated from a change |
| 3 | Would a peak-hour fee move rides out of 16:00-19:00? | holdout test | no peak fee change in the data; the 4-8 pm surcharge is in force the whole range; the regulator sets fees; effect unknown, needs a test | needs a test, actionability 0.3 |
| 4 | Do riders tip more at some hours? | aggregate | card tip share 19.1-20.5% of fare by year; by hour from the cube | observed |
| 5 | Does "busy here now" guidance raise rides in treated zones? | holdout test | program in 46d; needs new data | needs a test |

Cannot answer, said plainly: anything about one rider (no rider id),
wait times (no request data), and lost rides to app services (needs
the for-hire enrichment, 2015-2016 only).

### Worked example: telco, role retention lead, goal "keep subscribers"

Dev `ibm_telco_churn`, 7,043 subscribers, no time column, so the
customer snapshot grain:

| Rank | Question | Method | Answer today | Strength |
|---|---|---|---|---|
| 1 | Which contract churns most? | aggregate | month-to-month 42.71% of 3,875; one year 11.27% of 1,473; two year 2.83% of 1,695 | observed |
| 2 | How much monthly revenue leaves with churners? | aggregate | 139,131 USD of monthly charges; 68,954 USD from tenure 0-12 months (47.44% churn of 2,186) | observed |
| 3 | Does a one-year offer to new month-to-month subscribers keep them? | holdout test | a test needs a new telco version; this copy is one snapshot | needs a test |

The rule in Requirement 3.8 also removes a wrong action: all 11 empty
`total_charges` rows have `tenure = 0`. The data request "Ask the
source owner to fill total charges" goes away.

## Part 46c: Enrichment

A source is a small table in the CEAP catalog with an id, a license
field, a join key, its date range and a refresh rule. The license
field holds a named license, "public domain" or a terms page link. CEAP
refuses a source with an empty license field. It proposes a source only
when a ranked question names it and readiness rises, and it shows the
months the source overlaps the dataset.

| Source | Join key | Size | License | Unlocks | Need in the dev copy |
|---|---|---|---|---|---|
| Daily weather, Central Park, GHCN-Daily `USW00094728`, 2011-01-01 to 2016-12-31 | date | about 2,192 days, a few elements each | public domain (US government data) | rides and speed in rain and snow | yes; a load task, because `ds_noaa_weather` holds 1800-1809 European stations and `ds_noaa_2023` holds Central Park for 2023 only (6,428 rows) |
| Public holidays and events by date | date | about 100 rows a year | per source | peaks that are not routine | yes |
| TLC zone lookup and zone polygons | zone id | 265 rows, 263 polygons | City terms of use | readable zone names; borough totals; which zones touch, for test pairs | yes |
| Point to zone lookup | latitude, longitude | 263 polygons | City terms of use | zones for copies that hold coordinates | no: the dev copy holds zone ids for every year |
| Public for-hire trips by zone and hour | zone id, hour, date | aggregated to the cube grain | City terms of use | share lost to app services | optional; overlaps the dev copy for 2015-2016 at most (for-hire records start in 2015, high-volume app trips in 2019; dates to verify on the TLC page in task 46c.5) |

Joins run against the cube (at most 915,840 base rows for taxi) or as
a broadcast of a table under 10 million rows. A point-to-zone join runs
once per version in Glue on the clean rows, writes a zone column and is
the only row-level join.

NYC open data is published under the City's terms of use, not an open
license. The source record cites the terms page, and the proposal
shows it before the owner accepts.

## Part 46d: Business actions

### Actions from answers

Each ranked answer with actionability over 0 makes one proposal under
its goal (`/datasets/{id}/proposals`). The Actions page shows these
proposals as cards: what to do, for which hours or places, the expected
effect with its strength (or "effect unknown, needs a test"), who can
do it, and the next rung. Data requests and status columns move below
the business actions. The same action never shows in two places.

### Ask: who can be asked

The ask check reads roles from 44b:

- No person key (taxi): "This data has no rider id. CEAP cannot message
  or follow one rider. It can send guidance by zone and hour to your
  system, and give drivers a where-to-wait list."
- A person key and a contact column: the Ask action with a holdout.
- A person key and no contact column (telco): the Route action to the
  owner's system.

### Guidance with matched zone pairs

A guidance program is a program template with the action kind
`guidance`. Its executor is the existing `route` kind: each hour it
sends the target zone and hour list to the owner's system. CEAP sends
no message to riders.

1. **Pairs.** CEAP pairs zones by pre-period volume and trip speed. It
   pairs only zones that do not touch, read from the zone polygons. In
   each pair it holds out one zone at random, a 50% share. The pairs
   stay fixed. This keeps guidance from moving rides into a held-out
   zone next door.
2. **Power check.** Before the start, CEAP runs an A/A read with the
   same pairs on the last 8 pre-period weeks. From the spread of the
   per-pair differences it computes the minimum detectable effect for
   the stated duration (80% power, 5% two-sided). It refuses a test
   whose target effect is below that minimum and says how many weeks
   would be needed.
3. **Outcome.** The metric is read from each new version of the
   dataset, by zone and hour. Only rows whose data dates fall inside
   the test window count. A version with rows outside the window adds
   nothing to the test.
4. **Report.** After the duration, the effect is the mean of the
   per-pair differences with a 95% interval over pairs (t with pairs -
   1 degrees of freedom), labelled *proven by test*.
5. **No new data.** The card says "A test needs new data". When no new
   version arrives inside the window, the card reads "This test cannot
   report: no new data".
6. **Goal conflict.** Before the start the card warns when the goal and
   the message conflict: "Avoid these hours" moves rides away, so with
   the goal "revenue" CEAP shows "This may lower revenue: shifted rides
   may not come back" and asks the owner to pick the goal metric.
7. **Stop.** The program stops at the half-way read when the 95% upper
   bound on the goal metric is below zero.

**Dev proof is a replay.** The taxi data ends 2016-12-31 and no new
version will arrive. Task 46d.4 replays a past window: it picks pairs
on 2016-01 to 2016-05 and reads 2016-06 as "after". The result is
labelled "replay, not a test", never *proven by test*. It proves the
pairing, the power check and the report, not an effect.

### Models that end in an action

A champion model links to the action that reads its score table, or
shows "no action uses these scores" with the reason. An alert count
shows its alert budget and the action it feeds. A champion with AUC
under 0.65 reads "weak: use for ranking only". 46d.5 reads the champion
after the fix round, so no model is named here.

## Order and hand-offs

- **Fix round first.** The fix round edits `api/brain.go:330` and
  `:453-457`, `understand/packs/suggest.go:76-79` and
  `DataHomeLayout.tsx:48-51`. 46d.5 edits `api/brain_cards.go` after
  those edits merge. 46a.8 reads the fix round's pack rule as given.
- **"N need you".** 46 adds nothing to the count. Its question
  readiness is not a "need you" item.
- **Spec 45.** 45's two-way binding check needs every ingest state
  bound or hidden, and its kind map sends unknown action kinds to
  "title only, no steps" (45 design, `ReadFlows` step 3). 46 adds the
  ingest states `GateCube`, `RunCube` and `CubeFailed`, and the action
  kind `guidance`. 46 adds a line for each to the 45 design.

## Correctness properties

1. Every number in a story, question or answer text is in
   `Answer.Numbers`, and each of those numbers came from a template's
   SQL result or a stored formula over them.
2. No claim about a metric with strength *observed* or *estimated from
   a change* contains a cause word.
3. No outlier or impossible value appears in a story or "stands out"
   fact. A reversal with a void or dispute code is not an outlier.
4. No data request covers a row that a field start or the
   "not set while" rule explains.
5. The language model input holds no raw row, no key or personal
   column value, and no cell under the minimum cell size.
6. The cube's base grain totals equal the version's row count, or no
   story shows.
7. No replay result carries the label *proven by test*.

## Risks

- Shape grains may miss real shapes in customer data. Mitigation: the
  general shape gives volume by time and the strongest segment. This is
  the risk that would double the effort.
- The Glue cube step adds minutes and DPU to every ingest. Mitigation:
  the cost gate, Glue Flex, and append datasets that cube new
  partitions only.
- Centroid arrays may make base-grain reads pass the 1 GB cap.
  Mitigation: rollups with their own digests for the story, and the
  heavy gate for the rest.
- Natural experiments mislead when the trend is strong. Mitigation:
  year-on-year comparison, the noise band, listed confounders, and the
  label never says "caused".
- A test cannot report on a dataset that gets no new versions. The UI
  says so, and the dev proof is a labelled replay.
