# Design: Data that reads right

## Overview

Verdict: fix the numbers and the shop defaults first (44a, 44b), then
make the brain learn any named outcome on any family with one default
batch pipeline that runs gated and sized (44c). Plug-and-play is needed only in a narrow form: two slots
(features and model) with a fixed contract, judged by the same gates
(44d). Clean already has its apps (data-fix, catalog-fill), and tuning
belongs inside the default train stage. 44d starts only after 44c has a
champion on two non-shop families, so the slots have a default to beat:
card fraud and PaySim fraud, or PaySim fraud and the taxi tip outcome
when card fraud does not pass. The Fraud check app and its `fraud-risk`
model stay as they are in 44.

| Part | New | Builds on | Main code |
|---|---|---|---|
| 44a | family numbers, whole families, table names and denominators, no false gaps | data home (35), checks (27), profile (43c) | `services/internal/understand/home`, `services/internal/understand/business/discover.go`, `web/src/pages/data/` |
| 44b | table roles from the data, row nouns per table, pack suggestion from evidence, label columns, next steps by pack | packs (39a), proposals (37), mining (33) | `home/family.go`, `understand/packs`, `understand/business/next.go`, `understand/brief` |
| 44c | outcome specs, default features, sampled Glue training, scoring at size, model card | brain (36), recipe and trust (38), one train path (42), sample and sizing (43c) | `models/brain`, `jobs/src/ceap_jobs/brain`, `jobs/src/ceap_jobs/learn.py`, `jobs/src/ceap_jobs/score/outcome.py`, `jobs/src/ceap_jobs/monitor`, `infra/lib/brain-states.ts` |
| 44d | `provides.stages` in the manifest, the slot contract, the judge of a slot app | apps (14-17), gates (36, 38, 43b), units (41c) | `services/internal/platform/app`, `apps/`, `infra/lib/slot-states.ts`, `infra/lib/slot-role.ts` |

## What CEAP has today

Read on dev on 2026-12-17 (`GET /datasets/{id}/home`, `/profile`) and
in `origin/develop` at `60026ed`. A spec review re-read every code
path at `98d3c17`; its findings are folded in below.

### Fin family, the bugs on the owner's screenshots

| What the page shows | Cause | Code path |
|---|---|---|
| "4,500 rows from Jan 1993 to Dec 1997, in 6 linked tables" | the first line and the headline count the main table only (`fin_account`); the range is the main table's time column only | `home/home.go` `describeFamily` (line 67), `timeSpan` (87), `buildHeadline` (148); `home/actions.go` `mainRows` (252) |
| 6 linked tables, while the data has 8 | discovery stops at a fixed cap; `fin_loan` and `fin_district` fall out | `business/discover.go` `MaxTables = 6` (line 17), loop at 115 |
| Opening `fin_loan` shows a different family: 682 "orders" with `fin_trans`, no `fin_disp` | each table's family, pack choice, stored result and confirmed schema are read by the opened id, not from the placement the list uses | `platform/api/datahome.go` `loadFamily` calls `home.LoadFamily(..., id, stored.Result)` (line 62), `activePacks(ctx, id)` (56), `readStored` (40), `readConfirmed` (52); the list uses `home.PlaceTables` |
| "Events" 3 times, "Records" twice, no table names | the label is the shop role word only; `fin_account`, `fin_trans` and `fin_card` all have a time column, so all are `events` | `home/home.go` `roleLabels` (46), `describeMember`, `Contains` (58); `home/family.go` `classifyByColumns` (107, `case t.Time != ""` at 122) |
| 83% complete | each column weighted by its rows over all tables, so `fin_trans` (98% of rows) sets it, which is right for a value share; the label says "of records" and no table's own value is shown | `home/quality.go` `Completeness` (150); `web/src/pages/data/Summary.tsx` and `Quality.tsx` text |
| "782,812 rows (74.1%)" under a 4,500 headline | the count and share are of `fin_trans`, which the card does not name; the unit is the role word "rows" | `home/quality.go` `findEmpty` (103), `unitOf` (45); `Summary.tsx` `Quality` |
| "Ask the source owner to fill 3 row columns" | the noun is `unitOf(role)` minus "s"; for `events` that is "row" | `home/actions.go` `describeRequest` (390, noun at 398) |
| "782,812 rows (74.1%) miss bank, k symbol or operation" | the count is the largest single column, not the rows that miss at least one | `home/actions.go` `requestCount` (381) |
| "6 rows, 0.1%" (and 1,049 rows, 0.1%) | 6 of 6,471 `fin_order` rows is 0.093%, 1,049 of 1,056,320 is 0.099%; `percent` rounds both up to 0.1%, and neither row names its table | `web/src/lib/format.ts` `percent` (25); `home/quality.go` `convertFindings` (123) |
| "to Dec 1997", then a fact on 1998-06-30 | range from `fin_account` only; the fact is from `fin_trans` | as row 1; `business/profile_facts.go` line 130 |
| "9269 rows" | `%d` with no separator | `business/profile_facts.go` line 130 |
| "1,379 transactions have no k symbol" under `fin_order` | the row noun is one word the language model picked per table at confirm; `fin_order` rows are standing payment orders | `services/internal/understand/check/story.go` `DescribeFinding` (179), `plural` (294); `Schema.RowNoun` from `services/internal/platform/llm/bedrock.go` line 212 |
| "Write status columns on every record ... 4,500 rows" | the action counts the main table | `home/actions.go` line 120, `mainRows` (252) |
| "17 of 39 columns match the bank pack", not applied | suggestion by column name share only; until a person confirms, the default packs (`general` and `shop`) are active, so bank is only suggested and shop is always on | `packs/suggest.go` `Suggest` (32), `MinScore 0.3`, `MinMargin 0.15`; `packs/pack.go` `Defaults` (17); `platform/api/packs.go` `activeIDs` (114-118) |

### The same class of bug on other families

| Family | What the page shows | Cause |
|---|---|---|
| card (`card_episodes` main) | "15,500 rows" while `card_history` has 24,937,300 | main table only, as Fin |
| card | `card_history` role "orders", "24,937,300 orders" | a single key (`row_id`), a time column and `merchant_state`, which matches the status name rule `status|state` (`home/family.go` line 120) |
| card | brain: low-score-risk, review-writer, repurchase, all "needs an orders table with an order time" | `brain/plan.go` `shopActive` (161) is true through the default shop pack, so shop outcomes are listed on any data; `missing` (221) |
| card | top questions' next step "Ask for reviews after delivery" | `business/next.go` line 41 maps every `relation` fact with action `explain` to `review-request` |
| card, PaySim | cards and payers called "champions", "loyal" | `business/rfm.go` `RFMSegments` (17), question at 92; `platform/api/datahome.go` `segmentLabels` (369) |
| card | proposals "Fill the empty columns" and "More repeat buyers" only | `brief/goals.go` (121, 145) offers the three shop goals; nothing reads a label column |
| card | `is_fraud` read right, never an outcome | no code turns a label column into an outcome; pack outcomes need an active pack (`brain/plan.go` `packOutcomes`, 166) |
| card | `merchant_city` "shaped unlike the others" in 9.1M rows | the shape mask keeps word length (`A` per letter), so city names of other lengths fail (`jobs/src/ceap_jobs/checks/plan.py` `find_shape`, `find_dominant_shapes`) |
| card | "24,466,074 rows have no errors" | `errors` is empty when a payment had no error; the not-empty check counts empty strings |
| card | "No stolen at" 14,519 of 15,500 (93.7%), ask the owner | `stolen_at` is empty when the card was not stolen (`home/quality.go` `findEmpty`) |
| `nyc_yellow` | "No congestion surcharge 962,681,191 rows (100.0%)", ask the owner | the column started in 2019; 2011-2016 rows cannot have it. 30 rows hold a value. Same for `airport_fee` (1 row) |
| PaySim | "Flagged fraud is 11.9 times as common ...: 0.0% of 532,909 rows, against 0.0%" | one decimal hides both shares |
| PaySim | "A dataset: 6,362,620 rows, in 1 table." with no fraud word | no pack active; the 39a bank line shows only when the bank pack is active |
| Olist | right | shop roles have shop evidence; the regression check keeps it |

### Learn and score

- `POST /datasets/{id}/brain/learn` answers 400 "the family has no
  outcome to learn" (`platform/api/brain.go` line 54) when `Supported()`
  is empty, and `Supported` counts only shop outcomes and goals on an
  orders table (`brain/plan.go` `WithGoals`, 187).
- Brain learn runs outside the 43b gate. `models/brain/state.go`
  `StartLearning` (142-151) starts the Glue job straight from the API
  with its own cap (`MaxLearnUSD = 2.0`, line 26) and estimate
  (`EstimateCost`, line 124: 6 + rows/50,000 minutes on 2 workers). The
  job has `GLUE_WORKERS = 2` G.1X and `BRAIN_TIMEOUT_MINUTES = 40`
  (`infra/lib/ingest-jobs.ts` 14, 17, 126). The weekly rule
  (`infra/lib/brain-schedule.ts`) calls the same Lambda path. At
  24,937,300 rows the estimate is about 504 minutes, so the cap refuses
  it.
- The brain job builds examples from a fixed shop feature list
  (`jobs/src/ceap_jobs/brain/examples.py` `FEATURES`, line 23; also
  `brain/job.py` 97, 112, 116, 137, 166, 228), collects them to the
  driver as Python lists (`brain/job.py` `to_matrix`, 115) and sets
  `scale_pos_weight = neg/pos` (199-206). `learn.py` `train_xgboost`
  (27-35) takes Python lists and no weights.
- The 42 train workflow (`infra/lib/train-states.ts`, built from
  `ml-stack.ts`) runs gated, sized Glue steps through `gatedGlue`
  (line 131). The brain job is not in it.
- The score job (`jobs/src/ceap_jobs/score/job.py` line 80) collects
  program features to the driver and predicts in Python. There is no
  Spark scorer for brain outcomes.
- 40b drift is shop only: `jobs/src/ceap_jobs/monitor/job.py` 429-502
  reads `ordered`, `category` and `region`, calls `build_examples`, and
  collects to the driver (278, 431, 500, 502). `score/job.py` 175
  `watch_drift` collects the train columns.
- The judge (`brain/judge.py`) holds the gates: AUC gap lower bound
  above 0, `MIN_GAIN_AT_TOP = 0.10`, `MAX_CALIBRATION = 0.05`.
  `trust/intervals.py` bootstraps with 1,000 numpy resamples of the test
  set.
- 43c gives a sample table per version (`ingest/sample.py`,
  `MIN_SAMPLE = 1_000_000`, trimmed time edges `EDGES = [0.001,
  0.999]`) and sizes ingest, profile and checks; "sizing of score,
  outcomes and replay" is left (plan row 43c). 44c sizes its own
  outcome score job and does not wait for that item.
- The Fraud check app ranks online: `services/cmd/scorer/checker.go`
  `CheckPayment` (76-81) reads the `fraud-risk` champion from the
  program model registry (`cmd/scorer/main.go` 62) and scores 7 fixed
  PaySim fields (`buildFraudFeatures`, 164-174). Its program is
  `dataset: paysim`. `infra/lib/ml-schedules.ts` trains `fraud-risk` on
  a schedule. 44 changes none of this.
- 39b Requirement 4 (account outcomes for dormant and cross-sell) is
  specified, not built. 44c's outcome spec can express both (dormant is
  an `event` label with `match: none`); building them stays in 39b with
  record matching and the data map. The bank pack's loan default
  (`packs/bank/outcomes/loan-default.yaml`) is `learn: {via: refused}`:
  loan status is read once at the end of the data. 44 keeps that.

## Part 44a: True numbers

### One family number set

A new `home.Numbers` is built once per read from the family:

```go
type TableNumbers struct {
	Dataset, Noun, Role string
	Rows                int64
	Filled, Cells       int64
	From, To            string
}

type Numbers struct {
	Rows     int64
	Tables   []TableNumbers
	Largest  string
	From, To string
	FromBy   string
	ToBy     string
	Trimmed  int64
}
```

`Noun` and `Role` come from 44b.1, so 44a.2 is built after 44b.1 (see
the build order in tasks.md). Every count on the Summary, Quality,
Actions, Products and Customers pages names a `Dataset` and reads its
denominator from `Numbers`. The API adds `numbers` to the home
response; `headline`, `contains`, `quality.issues[*]` and `actions[*]`
gain `dataset` and `of` (the denominator rows) where they lack them.
`make generate` updates the clients.

Words:

- First line: "Bank data: 1,079,680 rows in 8 tables, Jan 1993 to Dec
  1998. Most are transactions (1,056,320 in fin_trans)."
- Contains: "fin_trans, transactions, 1,056,320".
- Issue: "No bank: 782,812 of 1,056,320 transactions in fin_trans
  (74.1%)".
- Share under 0.1%: "6 of 6,471 standing orders in fin_order (under
  0.1%)". `percent` gains a `floor` mode: a share in (0, 0.001) is
  "under 0.1%", never "0.1%"; two compared shares get as many decimals
  as it takes to differ, at most 3.
- Trimmed range: "`nyc_yellow`: Jan 2011 to Dec 2016 (N rows dated
  outside these months are left out of the range)". The edges are the
  43c trimmed edges (`ingest/sample.py` `EDGES`, the 0.1% and 99.9%
  points of the time column), and N is read from the profile.

### Whole families

`MaxTables` goes from 6 to a cap of 20. Above 20, discovery keeps the
tables with the highest key overlap and lists the rest by name.

`loadFamily` reads the family from `PlaceTables`: it resolves the
opened id to its placement's main table. The same main id then keys
`activePacks`, `readPackChoice`, `readStored` and `readConfirmed`
(`platform/api/datahome.go` 40, 52, 56, 62), so `fin_loan` opens the
Fin family with Fin's pack choice. A pack confirmed while a non-main
table is open is stored on the main table. A family view of a non-main
table keeps the table selected in the header.

Cost: discovery runs `OverlapSQL` (`business/discover.go` line 81) for
every candidate pair (loop at 154). That is an Athena `SELECT DISTINCT`
on the two key columns, not a profile read. In 44a:

- the probe reads only the two key columns (Athena reads columns, so
  the scan is the key columns' bytes from the profile);
- when a side has more than 10,000,000 rows, both sides keep only keys
  with `xxhash64(key) % 100 = 0`; both sides keep the same keys, so the
  overlap share holds;
- the probes of one discovery run go through the 43b gate as one
  reservation, with the estimate from the summed column bytes.

On `card_history` a key column of 24.9M rows is about 200 MB, so a
probe costs about 0.001 USD (estimate).

### Completeness

`home/quality.go` `Completeness` (150-163) already weighs each column
by its rows, which is right for a share of filled values. 44a does not
change the formula. It changes the label to "83% of values filled" and
lists each table's own value on the quality page, so a reader sees that
`fin_trans` sets the family number.

### No false gaps

The profile (43c) reads per-partition rows and nulls from `$files`. A
column is **not collected before D** when all partitions before D have
it empty and later ones do not, or when it is filled in at most 1 in
100,000 rows. Such a column leaves the issue list and completeness and
shows as a note: "congestion surcharge: not collected in this data (30
of 962,681,221 rows have a value)". For `nyc_yellow` (2011-2016) both
`congestion_surcharge` and `airport_fee` take this path.

Fin and card tables are not partitioned by month, so `$files` gives
per-file nulls, not per-date nulls. For those tables CEAP runs one
grouped count by month on the 43c sample (filled and rows per month for
the columns that are mostly empty), gated by 43b. On a 1,000,000-row
sample this is one small Athena query.

**Empty means none:** CEAP proposes this reading when the empty share
of a column moves with a two-value column by at least 0.9 agreement
(`stolen_at` empty where `kind` is not stolen), or the column name
reads as a list of problems (`errors`, `warnings`, `flags`). The person
confirms it in the column panel. A confirmed column is a 0/1 feature
("had an error") and never a gap. The not-empty check treats `''` as
empty only for columns that are not "empty means none".

**Pattern check:** `find_shape` collapses letter runs to one `A`, and
the check skips columns with a natural-word role (`city`, `state`,
`name`, `street`) or a mean of more than 1 space-separated word.

### Facts as stored text

Mined facts are stored as text (`business/profile_facts.go` line 130
writes `%d` into `Finding`). Thousands separators therefore need a new
mining result. 44a.3 changes the format, and the one re-mine of 44b.1
(below) rewrites every stored fact. Until a dataset is mined again, the
page rewrites bare numbers of 4 or more digits in fact text at read
time.

### How long the load took

Requirement 19, How long the load took. Verdict: CEAP already reads
every number it needs at the moment a step ends, and then drops the
times. 44a.5 keeps them on the version item, next to the costs, and the
Summary reads them. No new store and no AWS read at page time.

**What the code keeps today:**

- The gate writes `costs.<step>` on the version item with `estimateUsd`
  and the reservation (`platform/store/costs.go:46-54`). At the end it
  adds `actualUsd` and `dpuSeconds` (`costs.go:56-59`). The read drops
  `dpuSeconds` (`platform/store/datasets.go:194-197`). No time is kept.
- A Glue step settles from its event. `Settle` calls `GetJobRun`
  (`services/cmd/api/limits.go:106-128`). That call already returns
  `StartedOn`, `CompletedOn`, `ExecutionTime` and `Attempt`. CEAP keeps
  only `DPUSeconds`.
- A copy or a size step settles at the end of its state with its
  estimate (`infra/lib/gate-state.ts:124-131`, `gate/gate.go:136-141`).
- `SizeInput` returns `Sizing` with `Ingest.Hours` and `Profile.Hours`
  (`ingest/source/size.go:29-38`, 82-84). The workflow keeps it only in
  the state variable `$size` (`infra/lib/ingest-workflow.ts:168`). Each
  timeout is twice the estimate, at least 30 minutes (`size.go:49-52`).
  The estimate is not stored.
- Each status write sets only `updatedAt` (`ingest-workflow.ts:331-332`),
  so a later status wipes the time of the one before.
- `MarkReady` runs before the checks and the anomaly scan
  (`ingest-workflow.ts:151-152`; the checks and anomaly states follow,
  117-118). READY is not the end of the first load.
- Mining is an async Lambda call (`ingest-workflow.ts:236`). Its record
  holds only `minedAt` (`platform/store/questions.go:25`).
- Ingest, profile, checks and anomaly retry on
  `Glue.ConcurrentRunsExceededException` up to 6 times, at most 5
  minutes apart (`ingest-workflow.ts:40-47`, 179, 371). The Glue jobs
  have `maxRetries: 0` (`infra/lib/ingest-jobs.ts:129`,
  `infra/lib/anomaly-job.ts:60`).
- A skipped checks or anomaly step adds `{step, reason}` to `skipped`
  (`infra/lib/checks-workflow.ts:49-65`, `ingest/dataset/dataset.go:102`).

**The measured case.** `nyc_yellow` v2, 962,681,221 rows on dev
(`docs/10-scale-and-availability.md:182-197`): copy 56 s, size 3 s,
ingest 1,759 s, profile 1,226 s, checks 304 s, anomaly 240 s. The steps
add up to 3,588 s (59.8 minutes). The wall time was 4,305 s, 72 minutes
(03:48:09Z to 04:59:54Z). The other 717 s are Glue start-up, the `.sync`
poll lag of up to 5 minutes per run (`docs/10`, line 194) and short
states. The estimate held 113 minutes each for ingest and profile
(timeouts of 226 minutes on 5 and 3 workers). The stage rates give that
number: 962,681,221 rows over 5 workers at 30,000 rows per worker-second
is 107 minutes, plus 6 minutes of start. So the load took 26% of its
estimate, and the profile 18%. The estimate is not an upper bound: a
wide 6 GiB CSV in 43d loaded in 4,080 s against an estimate of 41
minutes, 1.7 times the estimate (68 of its 82-minute timeout,
`docs/10`, lines 215-221). The page shows the estimate, the measured
time and the timeout, and claims no bound.

**Kept on the version item:**

| Field | Written by | Source |
|---|---|---|
| `costs.<step>.reservedAt`, `runs` | gate reserve (`costs.go` `RecordEstimate`); `runs` counts reserves of the same step on the version | gate clock |
| `costs.<step>.startedAt`, `endedAt`, `runSeconds`, `attempt` | `Settle` (`limits.go:106`), from the `GetJobRun` it already makes | Glue `StartedOn`, `CompletedOn`, `ExecutionTime`, `Attempt` |
| `costs.<step>.startedAt`, `endedAt` for copy and size | the state settle (`gate.go:136`) | reservation time and settle time |
| `expected.<step>` minutes and `expected.rows` | a new state `RecordSizing` after `SizeInput` | `Sizing`: `Ingest.Hours`, `Profile.Hours`; checks and anomaly from the same table rate on the counted rows |
| `flowStartedAt` | the import `COPYING` update (`import-workflow.ts:309`), or `MarkIngesting` for an upload, with `if_not_exists` | `$states.context.Execution.StartTime` |
| `mineStartedAt` | the mining handler, at start | handler clock; `minedAt` stays the end |

Versions loaded before 44a.5 have none of these fields. Their Summary
says "Times are not recorded for this version" and shows the costs only.

**Read.** `home.Timing` is built once per read from version 1 and the
latest version of each family table: one `GetItem` each, at most 20
tables. The home response gains `timing`:

```json
{
  "first": {
    "dataset": "nyc_yellow", "version": 1, "rows": 962681221,
    "wallSeconds": 4305, "waitSeconds": 717, "costUsd": 1.81,
    "steps": [
      { "step": "ingest", "state": "done", "seconds": 1759, "expectedSeconds": 6780,
        "rows": 962681221, "costUsd": 1.08, "estimateUsd": 4.14, "waitedSeconds": 0,
        "runs": 1, "source": "glue_job_run" }
    ]
  },
  "latest": null,
  "tables": [{ "dataset": "nyc_yellow", "firstSeconds": 4305, "latestSeconds": 4305 }]
}
```

The values follow the measured case; the version is shown as 1 to match
a first load. `state` is `done`, `running`, `failed`, `skipped` or
`not_started`. `source` is `glue_job_run`, `state_times` or
`mining_record`. For a running step, `seconds` is the time since
`startedAt`, or since `reservedAt` before Glue starts the run.

**Words.** One line under the headline: "First load: 72 minutes for
962,681,221 rows, about 1.81 USD. The estimate for load and profile was
3 h 46 min." A second line when a later version exists: "Latest
version (v3): 8 minutes." The fold "How long each step took" lists one
row per step:

```text
Import (copy)          56 s     12.5 GB                   0.08 USD
Load                   29 min   962,681,221 rows          1.08 USD   estimate 1 h 53 min
Profile                20 min   962,681,221 rows          0.45 USD   estimate 1 h 53 min
Checks                 5 min    28 checks                 0.11 USD
Anomaly scan           4 min    10,000,000 sampled rows   0.09 USD
Mining                 not recorded
Waiting and start-up   12 min
```

- Running: "Profile: running for 14 minutes (estimate 1 h 53 min)".
  Past the estimate: "taking longer than the estimate; it stops at 3 h
  46 min", the run's timeout.
- Failed: the version's `reason`, for example "Profile failed after 20
  minutes: ...".
- Skipped: the `skipped` reason, as Data health shows it.
- Waited: when `startedAt` is more than 60 s after `reservedAt`, "waited
  4 minutes for a free Glue slot".
- Ran more than once: when `runs` is above 1, "ran 2 times; the latest
  took 5 minutes".

**Before the start.** An upload shows the estimate a few seconds after
it starts: `SizeInput` took 3 s on 962,681,221 rows. An import estimate
(`ImportEstimate`, `api/openapi.yaml:4129-4143`) gains `expectedMinutes`
for Parquet sources, from the same footer count run on the listed
source objects. A CSV import says "The time shows a few seconds after
Start, once CEAP counts the rows", because the CSV count reads the
landed bytes.

The Summary stays one or two screens tall at 1280 px (42 Requirement
5.1, a short dataset page): one line, with the fold closed by default.
Spec 45 shows the same flow's typical time on the Pipeline tab and links
here for one version's steps. This page does not show other flows.

## Part 44b: Meaning from the data

### No default shop pack

`packs.Defaults` (`services/internal/understand/packs/pack.go` line 17)
becomes `["general@1.0.0"]`. Shop comes from the suggestion: it is
active when confirmed, or when `packs.Suggest` suggests it with every
other pack at least the margin (`MinMargin 0.15`) below it and its
score at least `MinScore 0.3`. `shopActive` in `brain/plan.go` then is
false on card, PaySim and taxi data.

The change of defaults changes `samePacks` (`platform/api/packs.go`
line 121, used at `questions.go` 83), so every stored mining result is
stale and is mined again. The re-mine:

- runs once per dataset through the existing mining path, which now
  runs its overlap probes through the 43b gate (44a.1);
- is started by a one-time admin call per stage, after the deploy, with
  the summed estimate shown first;
- costs under 2 USD on dev for all datasets (estimate: mining reads
  profiles; the probes read key columns only).

Regression: Olist and Online Retail must still get the shop pack
through `Suggest`. Online Retail gets its orders only through
`brain/plan.go` `invoiceOrders`, so it joins the stored copies and the
regression test. If either family does not reach the margin, 44b.1
adds shop evidence for it (an order id with order lines, a product
code with a price), never a shop default.

### Table roles

`classifyByColumns` is replaced by a role finder that does not use shop
names:

| Role | Rule |
|---|---|
| `entity` | one key column, at most one row per key, and other tables link to the key |
| `event` | a time column and either no key or a key that repeats per linked entity |
| `link` | two or more foreign keys and few other columns |
| `reference` | at most 1,000 rows and only linked from others |

Shop roles are set by `findShop` only when the shop pack is active. The
status rule drops `state` (it matched `merchant_state`).

### Row nouns

Per table: the active pack's table role noun; else a noun from the key
column name (`account_id` gives "account", `trans_id` "transaction",
`disp_id` the pack's word "account link"); else the language model's
`RowNoun` from confirm; else "row". The table panel shows the noun with
an edit button.

### Packs from evidence

`packs.Suggest` adds value evidence to the name score: a label column
whose name matches a pack's label role counts 3, a column whose
meaning tag matches a pack role counts 1 (as today). With no winner,
the general pack is active and the page offers the top two packs with
their reasons.

The shop pack's `flag` role (`packs/shop/pack.yaml`) drops "fraud
marker" from its description, so a fraud label never counts for shop.
The bank pack gains card roles (`card`, `card_index`, `merchant_id`,
`mcc`, `use_chip`, `merchant_city`) and a card payment table role. A
separate card pack is not needed: card payments are bank events.

### Label columns

A label finder runs at mining time on profiles:

- two values (0/1, true/false, Y/N), or a status column with 2-10
  values, and
- a name or meaning that reads as an outcome (fraud, default, churn,
  cancel, return, fail, chargeback), or a pack label role.

One label per table:

1. a column whose name matches a pack label role exactly (the bank
   pack's `fraud_flag` names `isfraud`, `fraud`) comes first;
2. then the candidate whose positive rate is between 0.01% and 50%;
3. a column whose name has `flagged` or `rule` (PaySim
   `isFlaggedFraud`) is a source rule flag, not a label;
4. the other candidates are listed under the suggested action for a
   person to choose.

On PaySim this picks `isFraud` and marks `isFlaggedFraud` as the rule
baseline.

Each label becomes a suggested action and `Proposal` input for 37:
"Learn which transactions are fraud: `is_fraud` marks 105,740 of
24,937,300 payments (0.42%)", with the outcome spec of 44c ready.
Nothing trains until a person accepts it (44c). A label with too few
positives says why it cannot be learned yet. The positive count here
is the profile's overall count; the per-window counts come in 44c.

**Leakage list:** per label, CEAP marks as leakage:

- the columns the label condition reads, and any column that sums or
  contains them (a total that includes the label amount);
- copies of the label;
- generator columns set from the label or its scenario: `scenario`,
  `scenario_id`, `episode`, `is_probe`, `split` and `origin` in
  `card_history`;
- every column of `card_episodes` that describes the episode (`kind`,
  `compromised_at`, `stolen_at` and the others the profile lists),
  because the generator sets them from the scripted fraud;
- columns of linked tables whose time is after the row's time, and
  columns the pack names.

These are refused. A source rule flag is not leakage. The
single-feature check for suspected leakage needs row reads, so it runs
in the 44c baseline job (Requirement 12.9), not at mining time.

### Next steps and words

- `business/next.go`: `relation` + `explain` maps to `review-request`
  only when the family has a review table and a delivery time; else to
  "Start a program from this" with the fact as the goal.
- RFM segments take the pack's segment words. The shop pack keeps
  "champions", "loyal"; the bank and general packs use "most active",
  "regular", "new", "slowing", "inactive" and the entity noun. RFM is
  offered only on an entity a person can act on (pack roles `client`,
  `account`, `card` holder, or a shop customer).
- `brief/goals.go` offers shop goals only under the shop pack. Label
  outcomes and pack outcomes come first on other data.

### As built (44b, 2026-12-18)

- **Pack versions.** Released pack files never change, so the bank and
  shop changes ship as `bank@1.1.0` and `shop@1.1.0` (`packs/bank-1.1.0`,
  `packs/shop-1.1.0`). The old versions stay loadable for choices that
  name them. `Suggest` and `GET /packs` read the newest version of each
  pack only (`packs.Latest`).
- **One pack choice.** `packs.Choose` gives the confirmed choice, else
  general and the pack `Suggest` picks. `home.ChoosePacks` reads the
  family's tables (discovery plus the tables its mining result read)
  with no pack, so the evidence never depends on the pack it chooses.
  The API, the copies test and the re-mine all use it.
- **Stored results.** A result that recorded no packs was mined with the
  old defaults, general and shop, so `samePacks` reads it that way and
  every such result is stale after the deploy.
- **Re-mine.** `POST /families/remine` (right `administer`) lists each
  family whose stored packs differ from the packs it reads now, with an
  Athena estimate per family (`business.MineUSD`: each probe scans a few
  columns of every table, at least the billed minimum, and each table's
  count by month bills twice the minimum). `dryRun: true` only lists;
  `dryRun: false` starts the existing mining path once per family.
- **Label finder.** `business.FindLabels` lives next to mining, not in
  `packs`, because it reads profiles. Positive counts come from the top
  values (`1`, `true`, `y`, `yes`), else from the mean of a 0/1 column.
  A status column with a bad value is not read yet: no pack marks bad
  values. Leakage at mining time covers generator columns, copies (the
  same positive count) and every column of a table joined on a
  generator column except the shared keys. Sums of the label amount and
  columns known only after the label time need row reads, so they come
  with the 44c baseline job.
- **Review step.** `business.AsksForReviews` needs the shop pack, a review
  score column and a delivery time column. `PickQuestions` takes it, so
  the next step of a relation fact is "Ask for reviews after delivery"
  only then.
- **Shop pages.** Products and Customers apply only under the shop pack;
  the customers blob is not read on other data.

## Part 44c: Learn any outcome

### Choice of learning path

| | A. One default batch pipeline in the brain, any outcome spec (preferred) | B. Send every non-shop outcome through apps (fraud-check style) | C. A managed AutoML service per outcome |
|---|---|---|---|
| Pros | one path for all data; reuses the 36/38 judge, the 42 Glue train and `trees.json`, the 43b gate; any label column works | no brain change; apps own their domain | strong models with no feature code |
| Cons | a generic feature builder is weaker than a hand-built one for some domains; the brain job needs a gated workflow, a generic feature list and a Spark scorer | a new app per outcome; `POST /programs` does not take `features.sql` (scale report break 3); learn stays 400 | 42 just removed the managed training path; cost per run is high; no `trees.json`, so a second scorer; features still needed for event outcomes |
| Effort (days) | 19.5-23 | 4-6 per domain, and the 400 stays | 9-12, plus undoing 42 |
| Cost per run (estimate) | Glue: about 2-6 USD per baseline run at 24.9M rows; score at 1B rows about 5-15 USD | as A per app | 10-50 USD per training job (to check) |

Verdict: A.

### Brain learn in a gated workflow

A new Step Functions workflow `ceap-<stage>-brainlearn` in
`infra/lib/brain-states.ts`, built like `infra/lib/train-states.ts`:

1. **Plan:** a Lambda reads the accepted outcomes and the pinned
   version's rows, and writes an estimate per step (features, sample,
   train with the search, judge).
2. **Gate:** the 43b check reserves the run's largest cost on the
   outcome's unit. A refusal ends the run with the reason.
3. **Features, sample, train, judge:** `gatedGlue` steps sized from the
   rows (workers and timeout from the estimate, worker type G.2X for
   train), on the brain job with the step as an argument.
4. **Record:** the champion and the model card go to the brain state
   table as today.

`StartLearning` (`models/brain/state.go` 142-151) starts this workflow
instead of the Glue job. `MaxLearnUSD`, `GLUE_WORKERS = 2` and
`BRAIN_TIMEOUT_MINUTES = 40` for the brain job are removed. The weekly
rule (`infra/lib/brain-schedule.ts`) starts the same workflow. Shop
outcomes run through it too, and Olist and Online Retail keep their
results (stored model cards compared in the regression test).

### Outcome spec

```json
{
  "name": "card-fraud",
  "label": {"kind": "column", "table": "card_history", "condition": "is_fraud = 1"},
  "entity": {"table": "card_history", "key": "row_id", "time": "timestamp"},
  "history": {"key": "card"},
  "leakage": ["scenario", "scenario_id", "episode", "is_probe", "split", "origin"]
}
```

```json
{
  "name": "taxi-tip",
  "label": {"kind": "column", "table": "nyc_yellow", "condition": "tip_amount >= 0.2 * fare_amount"},
  "entity": {"table": "nyc_yellow", "key": "row_id", "time": "tpep_pickup_datetime"},
  "population": "payment_type = 1",
  "leakage": ["tip_amount", "total_amount"]
}
```

```json
{
  "name": "dormant-account",
  "label": {"kind": "event", "table": "fin_trans", "condition": "true", "match": "none", "at": "date"},
  "entity": {"table": "fin_account", "key": "account_id"},
  "cutoff": "monthly",
  "horizonDays": 180
}
```

- `column` outcomes label each row of the population; the history key
  gives per-key windows (the same card before this payment).
- `event` outcomes label an entity at a cutoff t. With `match: any` the
  label is positive when a matching event falls in (t, t + horizon];
  with `match: none` it is positive when none does. `horizonDays` must
  be above 0. The dormant spec above shows that 39b's outcomes fit; 39b
  builds them.
- `population` limits the rows the outcome is about. It applies to the
  labels, the sample, the judge and the score job. History features
  still read all rows of the key.
- Conditions use the 36 grammar (`brain/goal.py`). The spec lives in
  the plan as `Outcome.Spec`; `Supported()` counts specs that pass their
  checks.

Fin loan default stays the bank pack's refused outcome. The page shows
it with the pack's reason ("Loan status is read once at the end of the
data, so no example has a label time before its features") and the
counts: loans in `fin_loan` and loans with `status` B or D.

Checks before spend, each refusal with its reason and counts:

- columns exist in the pinned version;
- conditions pass the grammar; horizon above 0 and at most a third of
  the span;
- leakage list applied;
- at least 500 positives and 500 negatives in the train window, and at
  least 100 positives in the test window. These counts come from one
  gated Athena count by window on the pinned table (not the profile),
  run when the proposal card opens.

### Features

A new Spark module `jobs/src/ceap_jobs/brain/generic.py`:

- row columns: numbers that are not keys, foreign keys, id-like
  columns, `__h` columns or raw times; categories with at most 1,000
  values by frequency code; time parts (hour, weekday). Id-like means a
  name ending in `id`, `_index` or `_key`, or a number column with one
  value per row in the profile;
- history per key: count, sum, mean and max of each amount column, and
  days since the previous row, over 1, 7, 30 and 90 days. Frames are
  time ranges on epoch seconds that end strictly before the row:
  `Window.partitionBy(key).orderBy(t).rangeBetween(-W, -1)`. Rows with
  the same time on the same key never see each other;
- distinct counts per key (merchants, categories): Spark has no
  distinct window aggregate. For 1 and 7 days, `size(array_distinct(
  collect_list(c)))` over the frame; for 30 and 90 days,
  `approx_count_distinct` over the frame, or daily sets merged per key
  when that is not allowed in a frame. 44c.0.1 measures both and
  records the choice; when neither fits, the 30 and 90-day distinct
  counts are dropped and the model card says so;
- for `event` outcomes: the same aggregates per entity from every linked
  event table, filtered to rows before t;
- at most 200 features, ranked by variance on the train window, the
  list stored in the recipe (38).

The brain job, the recipe, the drivers and the checks read the feature
list from the recipe. The fixed `FEATURES` in `brain/examples.py` and
its uses in `brain/job.py` (97, 112, 116, 137, 166, 228) become the
shop outcomes' stored list.

Order: history features are built in one window pass over all rows of
the pinned version (24.9M card payments, one shuffle by card), written
to `ceap.ds_<id>__feat_<outcome>`, and only then sampled. 44c.0.1 sizes
this pass.

The leak test (Requirement 11.6) builds a fixture where a future row
holds the label, and a same-time row on the same key, and fails when
any feature changes. It also fails when a key, an id or a raw time is a
feature.

### Windows, sample and training at size

| Window | Rows | Sampled |
|---|---|---|
| train | oldest months, about 60% of rows | yes: every positive (up to 1,000,000) and negatives capped at 20 times the positives or 5,000,000 rows in all; weight = inverse sampling rate |
| calibration | next months, about 20% of rows | yes, the same way, with weights |
| test | newest months, at least 100 positives and about 20% of rows | never |

For `event` outcomes the sample keeps whole entities by
`xxhash64(key) mod 2^31` under a threshold, every entity with a
positive kept. The 43c sample table is not used: it holds 1,000,000
rows (`MIN_SAMPLE`), which keeps about 1,290 of PaySim's 8,213 frauds.

Training (44c.3):

- `learn.py` `train_xgboost` takes a numpy matrix (from Arrow, via
  `toArrow` or `mapInArrow`, not Python lists) and a weight vector.
  With weights it does not set `scale_pos_weight`, so the class balance
  is corrected once.
- 5,000,000 × 200 float32 values are 4 GB. The train step runs on one
  G.2X driver (32 GB). 44c.0.2 measures memory and time; it is a hard
  gate. When it fails, the fallback is `xgboost.spark` on the same
  workers, writing the same `trees.json`, and 44c grows by about half.
- Tuning searches at most 8 settings (depth 4-8, learning rate
  0.05-0.2, trees 200-600), picked on the weighted calibration window.
  The step's estimate and timeout are 8 times the single-fit time from
  44c.0.2, plus 20%.
- Calibration (isotonic) is fit on the weighted calibration window.

The judge is `brain/judge.py` with the rare-outcome gate added (next
section). The rule baseline per outcome: a source rule flag when the
family has one (`isFlaggedFraud` on PaySim); a pack rule when the pack
has one (the card rules below); else for `column` outcomes the label
rate by the category column with the highest single-column AUC (not on
the leakage list), and for `event` outcomes recency of the last event.
The model card shows which rule was used.

### The judge on the full test window

The model and the rule score every row of the test window in Spark (the
outcome scorer below). The judge never collects the rows. It computes:

- PR-AUC and recall at the alert budget (the top 0.5% of test rows by
  score) from score bins: each of 10,000 quantile bins holds its
  positive and negative counts for the model and for the rule. The bin
  error on PR-AUC is under 0.001 (to measure in 44c.0.4);
- bootstrap bounds from the bins: 1,000 draws, each a multinomial
  resample of the bin counts, on the driver (10,000 numbers per draw,
  not 5M rows). This replaces the row resample of `trust/intervals.py`
  for large test windows;
- calibration error over 20 score bins, and the Brier skill score
  against the base rate, with its bootstrap lower bound.

Rare outcome (positive rate under 5%) passes when the lower bounds of
the PR-AUC gap and the recall gap are above 0, the calibration error is
at most a fifth of the test base rate, and the Brier skill score lower
bound is above 0. A fixed 0.05 bound is met by any model on a 0.42%
outcome, so it is not used for rare outcomes. Accuracy is never shown
as a gate.

**Suspected leakage:** the baseline job computes each feature's AUC
alone on the train window (one Spark pass). A feature above 0.98 is
left out and listed; a person may keep it with a reason.

### Scoring at size

A new job `jobs/src/ceap_jobs/score/outcome.py`:

- reads the champion's `trees.json`, broadcasts it, and predicts with a
  pandas UDF (`mapInPandas`) over the feature table of the pinned
  version, limited to the population;
- writes `ceap.ds_<id>__score_<outcome>` (key, chance, band, alert flag
  at the budget, model version), partitioned by model version;
- is sized from rows: workers = rows / (rows per worker-hour from
  44c.0.3), capped by the 43b reservation; it runs as a `gatedGlue`
  step in `ceap-<stage>-outcomescore` (in `infra/lib/brain-states.ts`),
  started by the run workflow on each new version or append run.

At 962,681,221 rows and up to 600 trees the estimate is 1-3 hours on 10
workers (to measure in 44c.0.3). The program score job
(`score/job.py`) does not change.

### Drift for outcome models

40b's monitor is shop only. 44c adds a drift step for outcome models in
`jobs/src/ceap_jobs/monitor/outcome_drift.py`:

- reads the new score table and the champion's training score
  distribution, and the recipe's feature list;
- computes the population stability index of the score and of the top
  20 features in Spark (`approxQuantile` bins, then grouped counts), no
  rows on the driver;
- writes the 40b health record the model health page already reads.

40c slices and 40d memos are checked in 44c.0.5: if they read shop
columns, outcome models are left out of them in 44 and the model card
says so.

### Capped first model on settle

CEAP trains a cheap first model by itself, so a person decides on
measured numbers. Every effect waits for Accept.

| | A. Capped first model on settle, effects after Accept (preferred) | B. Train only on Accept (the spec before this change) | C. Train and score on settle, Accept only for actions |
|---|---|---|---|
| Pros | the card shows measured numbers; a person decides on evidence; cost is bounded per version; nothing acts without a person | no spend without a person; simplest | numbers and scores ready at once |
| Cons | a small spend on outcomes nobody accepts; one more trigger and one Settings switch | the card shows a promise; a person accepts blind, then waits for the run | scoring at 1B rows costs 5-15 USD with no person; score tables nobody asked for |
| Effort (days) | 2-2.5 on top of A in "Choice of learning path" | 0 | 2.5-3 |
| Cost per settled version (estimate) | at most 0.50 USD per outcome (hard cap) | 0 until Accept | 0.50 USD plus the score run |

Verdict: A.

The flow, now built, is drawn in the first lane of [How CEAP learns, repairs and scores](../../../docs/figures/models.svg).

How it runs:

1. **Trigger.** A version settles when ingest, checks and mining end.
   For each label outcome that meets the positive bar, mining starts
   `ceap-<stage>-brainlearn` with `mode: first` and a 0.50 USD cap. A
   conditional put on `FIRST#<outcome>#<version>` in the brain state
   table allows one run per outcome and version.
2. **Cap.** The plan Lambda sizes the run and asks the 43b check to
   reserve it with `cap_usd = 0.50`. To fit the cap it first shrinks the
   negative sample to 5 times the positives. Then it cuts the search to 1
   setting. It never samples the test window. A refusal ends the run
   with the reason and the estimate.
3. **Run.** The steps of the baseline run: features over all rows, the
   weighted sample, XGBoost in Glue, isotonic calibration, the judge on
   the full test window against the rules, the suspected leakage report.
4. **Record.** `trees.json` goes to
   `s3://<bucket>/models/<outcome>/first-<version>/`. The judge numbers
   and the settled cost go to a `FIRST#` item. Nothing else is written.
5. **Card.** The proposal card reads the `FIRST#` item. It shows the
   numbers of Requirement 10.8, or the refusal with its counts.
6. **Accept.** On a pass, Accept makes the first model the champion with
   no retrain. After a cap refusal, Accept starts the gated baseline run.
   From then on the pipeline below runs.
7. **Off switch.** The team setting `auto_train_first_model` in
   Settings > Limits is on by default. Off, the card shows the counts
   and the estimate only.

No SageMaker. Milestone 42 removed it. The model is `trees.json` in S3.
`jobs/src/ceap_jobs/learn.py` trains it in Glue. The Glue outcome score
job scores it in batch. The Go scorer reads the same file.

Cost (estimate): `card_history` (24.9M rows) fits the cap with a 5x
negative sample. `nyc_yellow` (962M rows) may not. Its card then shows
the estimate against the cap and waits for Accept.

### From suggested action to a running pipeline

The card fraud case, step by step:

1. Mining finds `is_fraud` (2 values, 105,740 of 24,937,300 are 1, a
   fraud name). The Summary shows the suggested action "Learn which
   transactions are fraud" with a proposal (37).
2. The settled version runs one gated count by window on
   `card_history`: positives and negatives in the train, calibration
   and test windows, the cut dates, the leakage list, the gate, and the
   43b estimate of the baseline run. Accept is disabled with the reason
   when train has under 500 positives or 500 negatives, or test under
   100 positives.
3. With the bar met and auto-train on, CEAP starts
   `ceap-<stage>-brainlearn` in `mode: first`, through the 43b gate
   with the 0.50 USD cap:
   - features: the history window pass over all 24,937,300 payments;
   - rules baseline: the rank average of the amount over the card's
     own 90-day mean, the merchant code's fraud rate in the train
     window, and the distinct merchants on the card in the last 24
     hours;
   - sample: in the train and calibration windows, every positive and
     negatives capped at 20 times that, weighted;
   - model: XGBoost on the sample with the search, calibrated on the
     weighted calibration window;
   - suspected leakage report.
4. The judge scores the whole test window with the model and the rule
   and computes PR-AUC, recall at the top 0.5% of test rows, the
   calibration error, the Brier skill score and their bootstrap bounds
   from bins.
5. The card shows the measured numbers. Nothing scores yet. A
   person's Accept on a pass makes the model the champion. A fail shows
   the numbers and the rules stay the decision. On card data the next action is a
   program on the payments with the alert flag (batch). "Hold risky
   payments with the Fraud check app" is not offered: the card payments
   do not fit the app's PaySim payment schema.
6. After Accept, each new version (or append run) of `card_history`
   starts `ceap-<stage>-outcomescore`, sized and gated. The drift step
   runs on each scored version. The weekly learn (36) and a drift flag
   start a challenger; it replaces the champion only by the same gate on
   the newest test window.

### Fraud check app: keep it as it is in 44

| | A. Keep `fraud-risk`, its schedule and online holds; new outcomes batch only (preferred) | B. Fold now: the app ranks with an outcome champion through a registry bridge and a fixed online feature list | C. Remove the app; the brain also runs holds |
|---|---|---|---|
| Pros | no risk to the online hold path; new outcomes ship without online features; the fold waits for a real online feature path | one model path and one gate | fewest parts |
| Cons | two training paths for a while (`fraud-risk` and PaySim `is_fraud`) | `CheckPayment` scores 7 fixed PaySim fields from one request; generic history features cannot be built from one request; brain champions are not in the registry the scorer reads; online scoring of new models is out of scope | the brain would own actions, which 6 and 15 give to programs; holds are online |
| Effort (days) | 0.5 (the offer rule) | 2-3 plus online features | 3-4 plus online features |
| Cost | the existing `fraud-risk` training | none extra | none extra |

Verdict: A. `apps/fraud-check/template/program.yaml`,
`features.sql`, `infra/lib/ml-schedules.ts` and
`services/cmd/scorer/checker.go` do not change. "Hold risky payments
with the Fraud check app" is offered only when a passed fraud outcome's
payment table has the columns `buildFraudFeatures` reads (the PaySim
`gen.Payment` fields). **Later step, not a 44 task:** fold the app's
model into outcomes once online generic features exist: a registry
bridge from the brain state table, a champion trained on the online
feature set, and a rule for holds on a feature mismatch.

### Model card

On the brain page, one card per outcome:

- "Predicts: the card payment is fraud. On 24,937,300 payments in
  card_history (version 2). 105,740 positives (0.42%)." With a
  population, it names it ("card-paid trips, `payment_type = 1`").
- PR-AUC and recall at the alert budget (rare outcomes) or AUC and gain
  in the top 10% (others), each with its 95% interval against the
  rule's; calibration error and Brier skill score.
- Top 8 drivers, leakage columns left out and suspected ones, examples
  used and the sample share of the train and calibration windows (the
  test window is always full), cost and time of the run.
- Limits: the training window, entities with no history, distinct
  counts left out (if any), and "a synthetic dataset" when the data is
  labelled synthetic in its source.

### As built (44c, 2026-12-18)

- **Plan sizing.** The API sizes each run in Go (`brain.SizeOutcome`, `SizeShop`, `SizeScore`) from the rows and positives with the 44c.0 rates, and passes the sized steps in the workflow input. There is no plan Lambda.
- **First model as one step.** A first model is one Flex Glue step (`--step all`: features, sample, train, judge). The gate gets `capUsd` and refuses when the step's largest cost (workers for the whole timeout) passes 0.50 USD, so the cap holds on the reservation, not on an estimate. Card reserved 0.41 USD on 3 G.1X Flex workers for 28 minutes.
- **Window counts.** The run counts its own windows before it trains, and the card shows them. With auto-train off, the settled version runs a count-only step instead, so the card still shows the counts before Accept. There is no separate Athena count.
- **Frequency codes.** Categories take their share of the train window, joined after the cut dates are known, and the champion keeps the code map for scoring. An expanding count of the value before each row (the first build) grew with time, so the code drifted between windows.
- **Score bins.** Half the 10,000 edges sit at row quantiles and half at the positives' quantiles (44c.0.4).
- **Calibration error.** It weights each of the 20 chance bins by its rows. Tied chances merge quantile edges, so the bins are not equal, and an unweighted mean let a small top bin count as a twentieth of the test window.
- **Suspected leakage.** The single-feature AUC is measured on the weighted train sample, not on every train row.
- **Rules baseline for a named spec.** A spec may name its rule column (`ruleColumn`), such as `pu_location_id` for the taxi tip. A card family uses the card rules; a family with a source flag uses the flag.
- **Score job.** The score step is a step of the brain job (`--step score`), after a features step on the new version, and it writes the 40b health record of the version in the same run.
- **History key.** The label table's link column to another family table, when it repeats on at least two rows on average (`card` on `card_history`). `nyc_yellow` has none: a window keyed by pickup zone did not end in 1,082 s on a 10% slice (44c.0.1).
- **Party columns.** A number column named as a party (`user`, `card`, `merchant`) is id-like and never a feature.
- **Own key role.** A table's own key (`pk`) takes the entity role its table name names, so `fin_loan.pk` is the loan and the bank pack's loan default reads as refused with its counts.

## Part 44d: Stage slots

### Is it needed?

Yes, in a narrow form, and not before 44c. Reasons:

- A bank or a taxi firm will want its own features (its fraud rules, its
  zone tables) and sometimes its own model. Without a slot it forks
  CEAP.
- Clean already has replaceable parts: data-fix and catalog-fill are
  programs and apps (14-17). A clean slot would duplicate them.
- Tuning is a setting of train. A tune slot adds a contract with no new
  power.
- Score must match the model format, so it comes with the model slot.

### Designs compared

| | A. Defaults plus two slots, features and model (preferred) | B. Five slots: clean, features, train, tune, score | C. No slots: defaults plus settings (SQL features, a parameter grid) | D. Bring your own scores: import a scores table and judge it |
|---|---|---|---|---|
| Pros | covers the two real asks; one contract each; the same gate judges default and app; small surface to secure | most flexible on paper | least code; no app runtime | cheapest way to compare an outside model |
| Cons | needs a locked-down slot role and a slot input copy; a domain that needs a new clean step uses a program, not a slot | five contracts to keep; tune and score slots add no power; clean duplicates programs; more ways to leak personal data | SQL features cannot express everything; no way to bring a model | scores made outside CEAP cannot be retrained or explained; leakage cannot be checked |
| Effort (days) | 8-11 | 18-24 | 2-3 | 2-3 |
| Cost | the app's own Glue run plus the slot input copy, gated as any job | as A, times stages | none extra | none extra |

Verdict: A. C's SQL features fold into A as the simplest features app.
D is a later, smaller step if a customer asks.

### Manifest and contract

```yaml
provides:
  stages:
    - stage: features
      outcomes: [column, event]
      runtime: glue
      entry: features/job.py
      cost: {rowsPerWorkerSecond: 20000}
      reports: [rows, columns]
    - stage: model
      outcomes: [column]
      runtime: glue
      entry: model/job.py
      output: trees
      reports: [auc, calibration, examples]
```

**Slot input.** Before a slot run, CEAP writes the slot input in a
namespace of its own, `ceap_slot.run_<id>`:

- features slot: the outcome's pinned tables, with every personal
  column (39a) replaced by its `__h` hash and the raw column dropped;
- model slot: the example table of the train and calibration windows
  with labels and weights, and the test window with the label column
  dropped. The test labels stay in the CEAP namespace.

The copy is a gated Glue step sized from rows. It is dropped when the
run ends.

**Features app.** In: the slot input. Out:
`ceap_slot.run_<id>_feat` keyed by entity key and label time, numeric
or category columns only. CEAP copies the output to
`ceap.ds_<id>__feat_<outcome>_<app>` after the checks.

**Leak check of a features app.** A finished table cannot show from
what time its values were read, so CEAP tests the app:

1. it picks 3 cut times inside the test window;
2. for each cut T, it writes a slot input with every row at or after T
   removed, and runs the app on it (on an entity sample of 10,000 keys
   to bound cost);
3. for every row with label time before T, the features must equal the
   full run's; any difference fails the app with the column and an
   example key;
4. it runs the single-feature AUC guard (Requirement 12.9) on the
   output.

**Model app.** In: the model slot input. Out: `trees.json` in its own
models prefix (scored by the default scorer), or a scores table for the
test window and one for all entities.

**Judge.** CEAP joins the app's test scores to the test labels it kept
and computes the gate numbers with `brain/judge.py`. The app is judged
against the rule and against the default stage; it becomes the stage
of that outcome only as champion. Its own reported numbers are shown
beside CEAP's.

### Slot role

The shared Glue role `ceap-<stage>-glue-<region>` cannot run slot apps:
it reads landing `uploads/*` and `imports/*` (`infra/lib/ingest-jobs.ts`
166-168), has `s3tables:*` on the whole table bucket (188-189) and
`s3:PutObject` on `models/*` (184-185), and Glue jobs with no VPC
connection have internet egress.

A new role `ceap-<stage>-slot-<region>` in `infra/lib/slot-role.ts`:

| Right | Scope |
|---|---|
| read tables | `ceap_slot.run_*` slot input tables only, with a session tag per run so a run reads only its own (`s3tables` resource on the run's tables) |
| write | its run's output table, and `s3://<stage bucket>/slot-models/<app>/<run>/` |
| deny | landing `uploads/*`, `imports/*`; the `ceap` namespace; `models/*`; every other unit's namespace |
| network | the Glue job uses a Glue connection on a private subnet with no NAT gateway, and VPC endpoints for S3, Glue, S3 Tables and CloudWatch Logs only |
| other | the 43b reservation of the outcome's unit, the 41c unit rights, logs to its own group |

The app's manifest may not name hosts in 44: a slot app has no
internet access.

`infra/lib/slot-states.ts` holds the slot workflow: slot input copy,
app run under the slot role, checks, copy out, judge, drop.

**Proof of the denials:**

- an infra test (CDK assertions on the synthesized policy) that the
  slot role has no allow on landing, `ceap`, `models/*` or other units,
  and that the slot job has a connection and no public subnet;
- a dev run of a probe slot app that tries each forbidden read and
  write and one outside host, and passes only when each is refused.

## Proof plan

All on dev 945304529654, from AWS. The host makes API calls only.

1. 44a: Fin, card, PaySim, `nyc_yellow`, Olist and Online Retail
   Summaries read with `GET /datasets/{id}/home`; the stored-copy test
   of Requirement 5.2 passes; the Fin page reads "1,079,680 rows in 8
   tables, Jan 1993 to Dec 1998"; opening `fin_loan` shows the same
   family and pack choice. For Requirement 19, How long the load took:
   one new import of the 7-month `tlc_slice` (40 minutes and about 0.47
   USD in 43c) shows its expected time before Start, the running step
   while it loads, then each step's measured time next to the estimate.
   Each Glue step's time matches its `GetJobRun` within 1 s.
2. 44b: after the re-mine, the card family shows the fraud outcome
   proposal, a bank pack suggestion, no "orders", "reviews",
   "champions"; PaySim shows the fraud proposal with `isFlaggedFraud`
   as its rule; Olist and Online Retail still get the shop pack and
   their stored output.
3. 44c: accept "Learn which transactions are fraud" on the card family;
   record the window counts, the baseline run, PR-AUC and recall at
   0.5% on the full test window against the rules, time and cost.
   PaySim fraud the same way, against `isFlaggedFraud`; the Fraud check
   app's holds still work with `fraud-risk`. Fin shows loan default as
   refused with its counts. A second card version is scored with no
   person action and drift shows on model health.
4. 44c billion rows: `nyc_yellow`, outcome "tip at least 20% of the
   fare" on the population `payment_type = 1`, `tip_amount` and
   `total_amount` as leakage, history key none, rule: tip rate by
   pickup zone. Train on at most 5,000,000 sampled trips, judge on the
   full test window, score every card-paid trip. Record each step's
   workers, time and cost in `docs/10-scale-and-availability.md`.
5. 44d: the `features-sql` app and a features app made from the Fraud
   check `features.sql` (copied, the app itself unchanged) on PaySim
   fraud, judged against the default features; the slot role denial
   run.

**Second card version.** 44c.6 makes it on AWS: a new version of
`card_history` from the newest two months of the source, imported as
an append run through the existing import path (S3 to S3, nothing on
the host). Cost under 1 USD (estimate).

Cost of the proof (estimate): learn runs under 20 USD in all; the
billion-row score 5-15 USD; the re-mine under 2 USD; the whole proof
under 50 USD.

## Things to check

| Item | Value used | Status |
|---|---|---|
| `card_history` positives of `is_fraud` | 105,740 of 24,937,300 (0.42%) | read on dev 2026-12-17 (`/profile`); per-window counts from the gated count in 44c.1 |
| Card and PaySim column lists, leakage columns present | the lists above | read on dev 2026-12-17 (44b.0, `/profile`): `card_history` has 19 columns, all six generator columns present (`scenario_id` 15 values, `scenario` 15, `origin` 5, `split` 3, `episode` 15,496, `is_probe` 20,128 true); `card_episodes` has `episode`, `card`, `kind` (6 values), `compromised_at`, `stolen_at` (14,519 empty of 15,500); `paysim_full` has 12 columns, `is_fraud` 8,213 of 6,362,620 and `is_flagged_fraud` 16 |
| Fin loan defaults (`status` B or D) | about 76 of 682 loans in the public data | read on dev 2026-12-17 (44b.0): B 31 and D 45, 76 of 682 (A 203, C 403); refused either way (bank pack) |
| Olist and Online Retail reach the shop margin through `Suggest` | yes | read on dev 2026-12-17 (44b.0): Olist shop 36 of 36 columns (telco 2, bank 0), Online Retail shop 8 of 8 (telco 1); both win by the margin, so no shop evidence work |
| Olist's current pack choice | confirmed or default | read on dev 2026-12-17 (44b.0): not confirmed, so it read the default packs; after 44b it reads shop through the suggestion |
| XGBoost on one G.2X driver at 5,000,000 × 200 with weights | fits (4 GB float32) | passed in 44c.0.2 (2026-12-18, dev): peak memory 7.39 GB of 32 GB, `QuantileDMatrix` 36.7 s, one fit 716 s at depth 8 and 600 trees, 378 s at depth 6 and 400 trees (`hist`, 8 threads); `xgboost.spark` not needed |
| History window pass on 24.9M card rows | one shuffle by card | measured in 44c.0.1 on a 10% slice (2,366,320 rows, 4 G.1X): 28.2-28.9 s for all 1, 7, 30 and 90-day frames, about 20,000 rows per worker second; `nyc_yellow` keyed by pickup zone did not end in 1,082 s on 10 G.1X (265 zones, skewed), so `nyc_yellow` runs with no history key |
| Distinct counts in 30 and 90-day frames | `approx_count_distinct` or daily sets | measured in 44c.0.1: exact `size(array_distinct(collect_list))` took 28.2 s and `approx_count_distinct` 35.7 s on the same slice, so every frame uses the exact count |
| pandas UDF scoring rate on `nyc_yellow` | 1-3 hours on 10 workers | measured in 44c.0.3: 96,264,421 rows scored in 133 s on 10 G.1X with 600 trees of depth 8 and 13 features, about 72,000 rows per worker second; all 962,681,221 rows would take about 22 minutes on 10 workers (estimate); sizing uses 20,000 rows per worker second to leave room for 200 features |
| Bin error of PR-AUC from 10,000 bins | under 0.001 | measured in 44c.0.4 on the card slice test window (473,418 rows, 1,735 frauds): equal-count bins give a PR-AUC error of 0.0026, over the bar; bins with half their edges at the positives' quantiles give 0.0000 and a recall error of 0.0005, so the judge uses those |
| 40c slices and 40d memos on outcome models | may read shop columns | checked in 44c.0.5: 40c slices read the shop feature kinds (`monitor/kinds.py`), and 40d memos read the shop plan's pinned tables (`brainReadsOf`), so outcome models are left out of both in 44 and the model card says so |
| Glue egress on dev, a private subnet with no NAT | none exists | to build in 44d.4 |
| Capped first model fits 0.50 USD on `card_history` | yes, with a 5x negative sample (estimate) | to measure in 44c.11 from the 44c.0 rates |
| `$files` per-partition nulls for `nyc_yellow` | monthly partitions | answered in 44a.4: the profile keeps no per-partition nulls, so every table uses the one gated count by month on its 43c sample at mining (`business/collected.go`); a table under 50,000,000 rows with no sample is counted in full |
| The import list Lambda can read Parquet footers on the source objects | the copier reads them; the lister may only list | not built in 44a.5: `ImportEstimate.expectedMinutes` is left out, and the expected time shows a few seconds after Start, from `RecordSizing` (3 s on 99,435,446 rows) |
| Glue `GetJobRun` `StartedOn` includes the start-up time | yes; `ExecutionTime` is the billed run | answered on the 44a.5 proof (`tlc_slice` v2, 2026-12-17): `CompletedOn - StartedOn` is 379 s for ingest against `ExecutionTime` 369 s, and 273 s against 122 s for checks, so start-up sits inside `StartedOn`; the page counts `ExecutionTime` as the step and the rest as waiting and start-up |
| Overlap probe hash filter | both sides filtered above 10,000,000 rows (Requirement 1.4) | changed in 44a.1 to above 10,000,000 distinct keys, read from the candidate's profile: on `card_history` (24,937,300 rows, 6,143 cards) a 1 in 100 key sample left about 61 cards and moved the overlap under 0.5, so the card family lost its link |
| Card family through `Suggest` before 44b | no winner | read on dev 2026-12-17 (44b.0): bank 5 of 24 columns (0.21), shop 4 of 24 (0.17), so no pack; with the card roles and the label weight bank scores 9 of 24 and `is_fraud` as its label (0.39), shop 0.14 |
| `nyc_yellow` through `Suggest` | no winner | bank 4 of 19 and shop 4 of 19 (0.21 each): general only, with both offered |
| How close the estimate is | Parquet load 26% and profile 18% of the estimate on `nyc_yellow`; a wide CSV load 1.7 times its estimate in 43d | shown as measured; the rates are not tuned in 44a |

## Files

New: `services/internal/understand/home/numbers.go`,
`services/internal/understand/home/timing.go`,
`services/internal/understand/home/roles.go`,
`services/internal/understand/packs/labels.go`,
`services/internal/models/brain/spec.go`,
`jobs/src/ceap_jobs/brain/generic.py`,
`jobs/src/ceap_jobs/score/outcome.py`,
`jobs/src/ceap_jobs/monitor/outcome_drift.py`,
`services/internal/models/brain/first.go`,
`infra/lib/brain-states.ts`, `infra/lib/slot-states.ts`,
`infra/lib/slot-role.ts`, `apps/features-sql/`,
`apps/fraud-check-features/`, tests.

Changed: `home/home.go`, `home/quality.go`, `home/actions.go`,
`home/family.go`, `business/discover.go`, `business/next.go`,
`business/rfm.go`, `business/profile_facts.go`, `brief/goals.go`,
`packs/pack.go`, `packs/suggest.go`, `packs/bank/pack.yaml`,
`packs/shop/pack.yaml`, `brain/plan.go`, `models/brain/state.go`,
`platform/api/datahome.go`, and for 44a.5 `services/cmd/api/limits.go`,
`platform/gate/gate.go`, `platform/store/costs.go`,
`platform/store/datasets.go`, `ingest/dataset/dataset.go`,
`ingest/source/estimate.go`, `infra/lib/ingest-workflow.ts`,
`infra/lib/import-workflow.ts`, `platform/api/packs.go`,
`platform/api/brain.go`, `jobs/src/ceap_jobs/checks/plan.py`,
`jobs/src/ceap_jobs/learn.py`, `jobs/src/ceap_jobs/brain/job.py`,
`jobs/src/ceap_jobs/brain/examples.py`,
`jobs/src/ceap_jobs/brain/judge.py`, `infra/lib/ingest-jobs.ts`,
`infra/lib/brain-schedule.ts`, `platform/app` (manifest), `api/`
(OpenAPI), `web/src/lib/format.ts`, `web/src/pages/data/Summary.tsx`,
`Quality.tsx`, `Brain.tsx`, docs 10, 12, 13.

Not changed: `apps/fraud-check/`, `infra/lib/ml-schedules.ts`,
`services/cmd/scorer/`, `jobs/src/ceap_jobs/score/job.py`.

## Testing

- Go: stored copies of the six families' home inputs; the numbers test
  of Requirement 5.2; the same family and pack choice from every table;
  role and noun tables per family; shop words absent on non-shop
  copies; Olist and Online Retail output equal to their stored copies
  with general as the only default pack.
- Go: the capped first model writes only a `FIRST#` item; before
  Accept no score table, status column, program or `CHAMPION` move;
  one run per outcome and version; the off switch; refusal reasons
  with counts.
- Python: the leak test of Requirement 11.6 (future row, same-time row,
  keys, ids, raw times); the sample weights give the same positive rate
  within 1% of the full fixture; the test window is never sampled; the
  binned PR-AUC within 0.001 of the exact value on a fixture;
  `train_xgboost` with weights and no `scale_pos_weight`; the generic
  features on a small card fixture; population and `match: none`
  labels.
- Infra: the brain learn workflow is gated and sized and the brain job
  has no fixed worker count; the first-model trigger passes a 0.50 USD
  cap to the gate; the slot role denials; the slot job has a
  no-egress connection.
- Web: `percent` floor cases; Contents and issue rows name tables.
- Go and web for Requirement 19: the timing of a done, running,
  failed, skipped, waited and twice-run step; a version with no
  recorded times; wall time against the sum of the steps; the Summary
  at 1280 px stays at most two screens with the fold closed.
- Infra: `RecordSizing` writes `expected` once; `flowStartedAt` is
  written only when absent.
- Each task writes its test first; tests use fixtures of at most a few
  MB.
