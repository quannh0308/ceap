# Design: Data that reads right

## Overview

Verdict: fix the numbers and the shop defaults first (44a, 44b), then
make the brain learn any named outcome on any family with one default
pipeline (44c). Plug-and-play is needed only in a narrow form: two slots
(features and model) with a fixed contract, judged by the same gates
(44d). Clean already has its apps (data-fix, catalog-fill), and tuning
belongs inside the default train stage. 44d starts only after 44c has a
champion on two non-shop families, so the slots have a default to beat.

| Part | New | Builds on | Main code |
|---|---|---|---|
| 44a | family numbers, whole families, table names and denominators, no false gaps | data home (35), checks (27), profile (43c) | `services/internal/understand/home`, `services/internal/understand/business/discover.go`, `web/src/pages/data/` |
| 44b | table roles from the data, row nouns per table, pack suggestion from evidence, label columns, next steps by pack | packs (39a), proposals (37), mining (33) | `home/family.go`, `understand/packs`, `understand/business/next.go`, `understand/brief` |
| 44c | outcome specs, default features, sampled Glue training, scoring at size, model card | brain (36), recipe and trust (38), one train path (42), sample and sizing (43c) | `models/brain`, `jobs/src/ceap_jobs/brain`, `jobs/src/ceap_jobs/features`, `jobs/src/ceap_jobs/score` |
| 44d | `provides.stages` in the manifest, the slot contract, the judge of a slot app | apps (14-17), gates (36, 38, 43b), units (41c) | `services/internal/platform/app`, `apps/`, `infra/lib/train-workflow.ts` |

## What CEAP has today

Read on dev on 2026-12-17 (`GET /datasets/{id}/home`, `/profile`) and
in `origin/develop` at `60026ed`.

### Fin family, the bugs on the owner's screenshots

| What the page shows | Cause | Code path |
|---|---|---|
| "4,500 rows from Jan 1993 to Dec 1997, in 6 linked tables" | the first line and the headline count the main table only (`fin_account`); the range is the main table's time column only | `home/home.go` `describeFamily` (line 67), `timeSpan` (87), `buildHeadline` (148); `home/actions.go` `mainRows` (252) |
| 6 linked tables, while the data has 8 | discovery stops at a fixed cap; `fin_loan` and `fin_district` fall out | `business/discover.go` `MaxTables = 6` (line 17), loop at 115 |
| Opening `fin_loan` shows a different family: 682 "orders" with `fin_trans`, no `fin_disp` | each table's family is built from that table's own mining result, not from the placement the list uses | `platform/api/datahome.go` `loadFamily` calls `home.LoadFamily(..., id, stored.Result)` (line 62); the list uses `home.PlaceTables` |
| "Events" 3 times, "Records" twice, no table names | the label is the shop role word only; `fin_account`, `fin_trans` and `fin_card` all have a time column, so all are `events` | `home/home.go` `roleLabels` (46), `describeMember`, `Contains` (58); `home/family.go` `classifyByColumns` (107, `case t.Time != ""` at 122) |
| 83% complete | cell-weighted over all tagged columns of all tables, so `fin_trans` (98% of rows) sets it; the label says "of records" | `home/quality.go` `Completeness` (150); `web/src/pages/data/Summary.tsx` and `Quality.tsx` text |
| "782,812 rows (74.1%)" under a 4,500 headline | the count and share are of `fin_trans`, which the card does not name; the unit is the role word "rows" | `home/quality.go` `findEmpty` (103), `unitOf` (45); `Summary.tsx` `Quality` |
| "Ask the source owner to fill 3 row columns" | the noun is `unitOf(role)` minus "s"; for `events` that is "row" | `home/actions.go` `describeRequest` (390, noun at 398) |
| "782,812 rows (74.1%) miss bank, k symbol or operation" | the count is the largest single column, not the rows that miss at least one | `home/actions.go` `requestCount` (381) |
| "6 rows, 0.1%" (and 1,049 rows, 0.1%) | 6 of 6,471 `fin_order` rows is 0.093%, 1,049 of 1,056,320 is 0.099%; `percent` rounds both up to 0.1%, and neither row names its table | `web/src/lib/format.ts` `percent` (25); `home/quality.go` `convertFindings` (123) |
| "to Dec 1997", then a fact on 1998-06-30 | range from `fin_account` only; the fact is from `fin_trans` | as row 1; `business/profile_facts.go` line 130 |
| "9269 rows" | `%d` with no separator | `business/profile_facts.go` line 130 |
| "1,379 transactions have no k symbol" under `fin_order` | the row noun is one word the language model picked per table at confirm; `fin_order` rows are standing payment orders | `check/story.go` `DescribeFinding` (179), `plural` (294); `Schema.RowNoun` from `llm/bedrock.go` line 212 |
| "Write status columns on every record ... 4,500 rows" | the action counts the main table | `home/actions.go` line 120, `mainRows` (252) |
| "17 of 39 columns match the bank pack", not applied | suggestion by column name share only; until a person confirms, no pack is active | `packs/suggest.go` `Suggest` (32), `MinScore 0.3`, `MinMargin 0.15` |

### The same class of bug on other families

| Family | What the page shows | Cause |
|---|---|---|
| card (`card_episodes` main) | "15,500 rows" while `card_history` has 24,937,300 | main table only, as Fin |
| card | `card_history` role "orders", "24,937,300 orders" | a single key (`row_id`), a time column and `merchant_state`, which matches the status name rule `status|state` (`home/family.go` line 120) |
| card | brain: low-score-risk, review-writer, repurchase, all "needs an orders table with an order time" | `brain/plan.go` `shopActive` (161) is true when no pack is active, so shop outcomes are listed on any data; `missing` (223) |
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
- The brain job builds examples from a fixed shop feature list
  (`jobs/src/ceap_jobs/brain/examples.py` `FEATURES`, line 23), collects
  them to the driver (`brain/job.py` `to_matrix`, 115) and trains there.
  That works for Olist (about 100,000 orders), not for 24.9M payments.
- The 42 train job (`jobs/src/ceap_jobs/train/job.py`) trains XGBoost in
  Glue and writes `trees.json`; the score job reads it. The judge
  (`brain/judge.py`) holds the gates: AUC gap lower bound above 0,
  `MIN_GAIN_AT_TOP = 0.10`, `MAX_CALIBRATION = 0.05`.
- 43c gives a sample table per version and sizes ingest, profile and
  checks; "sizing of score, outcomes and replay" is left (plan row 43c).
- 39b Requirement 4 (account outcomes for dormant and cross-sell) is
  specified, not built. 44c builds the general mechanism; 39b's account
  outcomes become two outcome specs on it, and 39b keeps record matching
  and the data map.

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
}
```

Every count on the Summary, Quality, Actions, Products and Customers
pages names a `Dataset` and reads its denominator from `Numbers`. The
API adds `numbers` to the home response; `headline`, `contains`,
`quality.issues[*]` and `actions[*]` gain `dataset` and `of` (the
denominator rows) where they lack them. `make generate` updates the
clients.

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

### Whole families

`MaxTables` goes from 6 to 20. Above 20, discovery keeps the tables with
the highest key overlap and lists the rest by name. `loadFamily` reads
the family from `PlaceTables`: it resolves the opened id to its
placement's main table and builds the family from the main table's
result, so `fin_loan` opens the Fin family. A family view of a non-main
table keeps the table selected in the header.

Cost: mining reads profiles, not rows, so 20 tables add only profile
reads (43c: profile results are stored).

### Completeness

Per table: filled over cells of the tagged columns. Family: the
row-weighted mean of the tables, so every table counts by its rows and
not by its column count. The label is "83% of values filled". The
quality page lists each table's value.

### No false gaps

The profile (43c) already reads per-partition rows and nulls from
`$files`. A column is **not collected before D** when all versions'
partitions before D have it empty and later ones do not, or when it is
filled in at most 1 in 100,000 rows. Such a column leaves the issue
list and completeness and shows as a note: "congestion surcharge: not
collected in this data (30 of 962,681,221 rows have a value)". For
`nyc_yellow` (2011-2016) both `congestion_surcharge` and `airport_fee`
take this path.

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

## Part 44b: Meaning from the data

### Table roles

`classifyByColumns` is replaced by a role finder that does not use shop
names:

| Role | Rule |
|---|---|
| `entity` | one key column, at most one row per key, and other tables link to the key |
| `event` | a time column and either no key or a key that repeats per linked entity |
| `link` | two or more foreign keys and few other columns |
| `reference` | at most 1,000 rows and only linked from others |

Shop roles are set by `findShop` only when the shop pack is active (see
below). The status rule drops `state` (it matched `merchant_state`).

### Row nouns

Per table: the active pack's table role noun; else a noun from the key
column name (`account_id` gives "account", `trans_id` "transaction",
`disp_id` the pack's word "account link"); else the language model's
`RowNoun` from confirm; else "row". The table panel shows the noun with
an edit button.

### Packs from evidence

`packs.Suggest` adds value evidence to the name score: a label column
whose name matches a pack's label role counts 3, a column whose
meaning tag matches a pack role counts 1 (as today). The shop pack is
active only when it is confirmed, or suggested with every other pack at
least the margin below it. With no winner, the general pack is active
and the page offers the top two packs with their reasons. `shopActive`
in `brain/plan.go` then is false on card, PaySim and taxi data.

The bank pack gains card roles (`card`, `card_index`, `merchant_id`,
`mcc`, `use_chip`, `merchant_city`) and a card payment table role.
A separate card pack is not needed: card payments are bank events.

### Label columns

A label finder runs at mining time on profiles:

- two values (0/1, true/false, Y/N), or a status column with 2-10
  values, and
- a name or meaning that reads as an outcome (fraud, default, churn,
  cancel, return, fail, chargeback), or a pack label role.

Each label becomes a suggested action and `Proposal` input for 37:
"Learn which transactions are fraud: `is_fraud` marks 105,740 of
24,937,300 payments (0.42%)", with the outcome spec of 44c ready.
Nothing trains until a person accepts it (44c). A label with too few
positives says why it cannot be learned yet.

**Leakage list:** per label, CEAP marks as leakage the columns that
the label is defined from or that define it: copies of the label,
columns named in the pack (`scenario`, `scenario_id`, `episode`,
`is_probe` for the card data, `is_flagged_fraud` for PaySim), and
columns of linked tables whose time is after the row's time
(`compromised_at`, `stolen_at` in `card_episodes`). These are refused.
Same-row columns whose AUC alone on the label (on the sample) is above
0.98 are **suspected leakage**: left out and listed, and a person may
keep one with a reason. The model card lists both kinds.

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

## Part 44c: Learn any outcome

### Choice of learning path

| | A. One default pipeline in the brain, any outcome spec (preferred) | B. Send every non-shop outcome through apps (fraud-check style) | C. A managed AutoML service per outcome |
|---|---|---|---|
| Pros | one path for all data; reuses the 36/38 judge, the 42 Glue train and `trees.json`, the 43c sample and gate; any label column works | no brain change; apps own their domain | strong models with no feature code |
| Cons | a generic feature builder is weaker than a hand-built one for some domains | a new app per outcome; `POST /programs` does not take `features.sql` (scale report break 3); learn stays 400 | 42 just removed the managed training path; cost per run is high; no `trees.json`, so a second scorer; features still needed for event outcomes |
| Effort (days) | 11-14 | 4-6 per domain, and the 400 stays | 9-12, plus undoing 42 |
| Cost per run (estimate) | Glue: about 1-3 USD at 5M examples; score at 1B rows about 5-15 USD | as A per app | 10-50 USD per training job (to check) |

Verdict: A.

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
  "name": "loan-default",
  "label": {"kind": "event", "table": "fin_loan", "condition": "status IN ('B','D')", "at": "date"},
  "entity": {"table": "fin_account", "key": "account_id"},
  "cutoff": "label.at",
  "horizonDays": 0
}
```

`column` outcomes label each row; the history key gives per-key windows
(the same card before this payment). `event` outcomes label an entity at
a cutoff t: positive when a matching event falls in (t, t + horizon].
When `cutoff` is `label.at`, t is each event's own time (the loan date)
and features come from before it. The condition uses the 36 grammar
(`brain/goal.py`). The spec lives in the plan as `Outcome.Spec`;
`Supported()` counts specs that pass their checks.

Checks before spend: columns exist in the pinned version; at least 500
positives and 500 negatives in the training window (from the profile
or one count on the sample); horizon at most a third of the span;
leakage list applied. Each refusal names its reason.

### Features

A new Spark module `jobs/src/ceap_jobs/brain/generic.py`:

- row columns: numbers as is; categories with at most 1,000 values by
  frequency code; time parts (hour, weekday);
- history per key before the row's time: count, sum, mean and max of
  each amount column, distinct count of each category, days since the
  previous row, over 1, 7, 30 and 90 days (window functions ordered by
  time, partitioned by key, with the frame ending one row before);
- for `event` outcomes: the same aggregates per entity from every linked
  event table, filtered to rows before t;
- at most 200 features, ranked by sample variance, the list stored in
  the recipe (38).

The leak test (Requirement 11.3) builds a fixture where a future row
holds the label and fails when any feature changes.

### Sample and training at size

| Examples | Path |
|---|---|
| at most 5,000,000 | all examples |
| more | entity sample: keys with `xxhash64(key) mod 2^31` under a threshold, all their rows, so history features stay whole; every positive kept up to 1,000,000; negatives weighted by the inverse sampling rate |

For `column` outcomes on a single table with no history key, the 43c
sample table serves directly (its `_sample_weight` is the weight). Train
reads the example table in Glue, splits by time 80/20, calibrates on the
last part of the train set and tunes over at most 8 settings (depth 4-8,
learning rate 0.05-0.2, trees 200-600) picked on the calibration part.
The search is part of the estimate.

The judge is `brain/judge.py` with the rare-outcome gate added (next
section). The rule baseline per outcome: a pack rule when the pack has
one (the card rules below); else for `column` outcomes the label rate by
the category column with the highest single-column AUC (not on the
leakage list), and for `event` outcomes recency of the last event. The
model card shows which rule was used. The split is always by time.

### Scoring at size

The score job reads `trees.json` and predicts in Spark with a pandas
UDF over the full pinned version, sized from rows with the 43c
expression and gated by 43b. Output:
`ceap.ds_<id>__score_<outcome>` (key, chance, band, model version),
partitioned by model version. At 962,681,221 rows and 200 trees the
estimate is 1-3 hours on 10 workers (to measure in 44c.0).

### From suggested action to a running pipeline

The card fraud case, step by step:

1. Mining finds `is_fraud` (2 values, 105,740 of 24,937,300 are 1, a
   fraud name). The Summary shows the suggested action "Learn which
   transactions are fraud" with a proposal (37).
2. The proposal card reads counts from the profile and one count on the
   43c sample: positives and negatives in the train window (older
   months) and the test window (the newest months, cut so the test has
   at least 100 positives and about 20% of rows), the leakage list, the
   gate, and the 43b estimate of the baseline run. Accept is disabled
   with the reason when train has under 500 positives or test under 100.
3. Accept starts the baseline run, one Glue job through the 43b gate:
   - rules baseline: a score from the amount over the card's own 90-day
     mean, the merchant code's fraud rate in the train window, and the
     distinct merchants on the card in the last 24 hours, combined as
     the rank average of the three;
   - a model on the stratified sample: all positives (105,740) and
     negatives capped at 20 times that (2,114,800), weights 1 for
     positives and the inverse sampling rate for negatives;
   - the same time split for both.
4. The judge computes on the test window: PR-AUC, recall at the alert
   budget (top 0.5% of rows, about 124,700 at this size), calibration,
   and 1,000 bootstrap draws for the lower bounds of the PR-AUC gap and
   the recall gap against the rules. Pass needs both lower bounds above
   0 and calibration at most 0.05. Accuracy is never shown as a gate.
   `brain/judge.py` gains `pr_auc` and `recall_at_budget` beside its AUC
   gates; the rare-outcome rule picks the gate.
5. A pass makes the model the champion and offers "Hold risky payments
   with the Fraud check app". A fail shows the numbers and the rules
   stay the decision.
6. After the pass, each new version (or append run) of `card_history`
   starts the score job in the run workflow, sized from rows and gated.
   40b computes drift on each scored version. The weekly learn (36) and
   a 40b drift flag start a challenger; it replaces the champion only
   by the same gate on the newest test window.

### Fraud check app: fold the model in, keep the actions

| | A. The app ranks with the learned outcome's champion (preferred) | B. Keep the app's own `fraud-risk` training | C. Remove the app; the brain also runs holds |
|---|---|---|---|
| Pros | one model path and one gate; the app keeps what it is good at (hold, ask, arbitration, holdout, loss against holdout); works on any fraud label, not only PaySim | no change | fewest parts |
| Cons | the app's `features.sql` (PaySim columns only) is no longer the default | two training paths again; `POST /programs` cannot carry `features.sql` (scale report break 3); `fraud-risk` had 6 positives in the 42 parity run | the brain would own actions, which 6 and 15 give to programs |
| Effort (days) | 1-1.5 | 0 now, more each new domain | 3-4 |
| Cost | none extra | a second Glue training per run | none extra |

Verdict: A. `rank.model` in `apps/fraud-check/template/program.yaml`
takes `outcome:<name>` and resolves to that outcome's champion;
`features.sql` moves to `apps/fraud-check/features/` as a features slot
app (44d). The `fraud-risk` model name is kept as an alias of the PaySim
fraud outcome so existing programs keep working.

### Model card

On the brain page, one card per outcome:

- "Predicts: the card payment is fraud. On 24,937,300 payments in
  card_history (version 2). 105,740 positives (0.42%)."
- PR-AUC and recall at the alert budget (rare outcomes) or AUC and gain
  in the top 10% (others), each with its 95% interval against the
  rule's; calibration before and after.
- Top 8 drivers, leakage columns left out, examples used and the sample
  share, cost and time of the run.
- Limits: the training window, entities with no history, and "a
  synthetic dataset" when the data is labelled synthetic in its source.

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
| Cons | a domain that needs a new clean step uses a program, not a slot | five contracts to keep; tune and score slots add no power; clean duplicates programs; more ways to leak personal data | SQL features cannot express everything; no way to bring a model | scores made outside CEAP cannot be retrained or explained; leakage cannot be checked |
| Effort (days) | 5-7 | 12-16 | 2-3 | 2-3 |
| Cost | the app's own Glue run, gated as any job | as A, times stages | none extra | none extra |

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

- Features app in: the outcome spec and pinned tables. Out:
  `ceap.ds_<id>__feat_<outcome>_<app>` keyed by entity key and label
  time. CEAP runs the leak check on it.
- Model app in: the example table. Out: `trees.json` (scored by the
  default scorer), or test and full scores tables.
- CEAP computes AUC, gap, top-10% gain and calibration from the app's
  test scores with `brain/judge.py`. The app is judged against the rule
  and against the default stage; it becomes the stage of that outcome
  only as champion. Its own reported numbers are shown beside CEAP's.
- The app job runs under the stage's job role with its unit's rights
  (41c), through the 43b gate, sees `__h` hashes only for personal
  columns (39a), and has no network rights unless its manifest names
  hosts (14).

## Proof plan

All on dev 945304529654, from AWS. The host makes API calls only.

1. 44a: Fin, card, PaySim, `nyc_yellow` and Olist Summaries read with
   `GET /datasets/{id}/home`; the stored-copy test of Requirement 5.2
   passes; the Fin page reads "1,079,680 rows in 8 tables, Jan 1993 to
   Dec 1998"; opening `fin_loan` shows the same family.
2. 44b: card family shows the fraud outcome proposal, a bank pack
   suggestion, no "orders", "reviews", "champions"; PaySim shows the
   fraud proposal; Olist unchanged.
3. 44c: accept "Learn which transactions are fraud" on the card family;
   record the card numbers, the baseline run, PR-AUC and recall at 0.5%
   against the rules, time and cost. Fin loan default and PaySim fraud
   the same way; Fraud check ranks with the PaySim champion. A second
   card version is scored with no person action and 40b shows drift.
4. 44c billion rows: `nyc_yellow`, outcome "tip at least 20% of fare on
   card-paid trips" (`payment_type = 1`), history key none, rule:
   tip rate by pickup zone. Train on at most 5,000,000 sampled trips,
   score all 962,681,221. Record each step's workers, time and cost in
   `docs/10-scale-and-availability.md`.
5. 44d: one repo-owned features app (`features-sql`: the person's SQL
   features) on card fraud, judged against the default.

Cost of the proof (estimate): learn runs under 10 USD in all; the
billion-row score 5-15 USD; the whole proof under 40 USD.

## Things to check

| Item | Value used | Status |
|---|---|---|
| `card_history` positives of `is_fraud` | 105,740 of 24,937,300 (0.42%) | read on dev 2026-12-17 (`/profile`); per-month split to read in 44c.0 |
| Fin loan defaults (`status` B or D) | 76 of 682 loans in the public data | to check; under 500, so the run shows the refusal reason unless the bar is lowered for this proof (open question) |
| XGBoost in Glue at 5,000,000 rows by 200 features on 10 G.1X workers | fits in memory | to measure in 44c.0 |
| pandas UDF scoring rate on `nyc_yellow` | 1-3 hours on 10 workers | to measure in 44c.0 on a 10% slice |
| Window history features on 24.9M rows | one shuffle by card | to measure |
| `$files` partition nulls give the "not collected before D" date | 43c reads them per version | to check per month partition |

## Files

New: `services/internal/understand/home/numbers.go`,
`services/internal/understand/home/roles.go`,
`services/internal/understand/packs/labels.go`,
`services/internal/models/brain/spec.go`,
`jobs/src/ceap_jobs/brain/generic.py`, `apps/features-sql/`, tests.

Changed: `home/home.go`, `home/quality.go`, `home/actions.go`,
`home/family.go`, `business/discover.go`, `business/next.go`,
`business/rfm.go`, `business/profile_facts.go`, `brief/goals.go`,
`packs/suggest.go`, `packs/bank/pack.yaml`, `brain/plan.go`,
`platform/api/datahome.go`, `platform/api/brain.go`,
`jobs/src/ceap_jobs/checks/plan.py`, `jobs/src/ceap_jobs/train/job.py`,
`jobs/src/ceap_jobs/score/job.py`, `infra/lib/train-workflow.ts`,
`platform/app` (manifest), `api/` (OpenAPI), `web/src/lib/format.ts`,
`web/src/pages/data/Summary.tsx`, `Quality.tsx`, `Brain.tsx`, docs 10,
12, 13.

## Testing

- Go: stored copies of the five families' home inputs; the numbers test
  of Requirement 5.2; role and noun tables per family; shop words absent
  on non-shop copies; Olist output equal to its stored copy.
- Python: the leak test of Requirement 11.3; the sample weights give the
  same positive rate within 1% of the full fixture; the generic features
  on a small card fixture.
- Web: `percent` floor cases; Contents and issue rows name tables.
- Each task writes its test first; tests use fixtures of at most a few
  MB.
