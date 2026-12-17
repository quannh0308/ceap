# Requirements Document

## Introduction

The owner asked two things. "I want the dataset works, understand and
display well." And: "Could CEAP provide default cleaning, training and
fine-tuning, with options for customers to build plug-and-play apps for
each part? Is that needed?"

Today three things go wrong on any data that is not a shop.

1. **The numbers do not add up.** The Fin family (a Czech bank, 8 linked
   tables, about 1.08 million rows) opens with "A dataset: 4,500 rows
   from Jan 1993 to Dec 1997, in 6 linked tables." 4,500 is the
   `fin_account` table alone. `fin_trans` holds 1,056,320 rows and runs
   to Dec 1998. Two of the 8 tables are not in the family at all. "What
   it contains" shows "Events" three times and "Records" twice with no
   table names. The quality card says 782,812 rows (74.1%) under a
   4,500-row headline; the 74.1% is of `fin_trans`, which the card does
   not name. "Write status columns on every record" counts the 4,500
   accounts.
2. **CEAP reads every dataset as a shop.** The shop pack is active on
   every family by default (`packs.Defaults` holds `general` and
   `shop`). On the card family (`card_history`, 24,937,300 card
   payments) the headline says "24,937,300 orders". `is_fraud` is read
   right as "suspected fraudulent", yet nothing uses it as an outcome.
   The brain offers only shop models, each "needs an orders table with
   an order time". The next step of the top questions is "Ask for
   reviews after delivery". Cards are called "champions" and "loyal".
   The bank pack is never offered.
3. **Learn and score refuse non-shop data.** `POST
   /datasets/{id}/brain/learn` returns 400 on bank, card and taxi data
   (scale report of 2026-12-16, break 3), because the brain learns only
   its three shop outcomes. The brain job also runs outside the 43b
   gate with its own 2 USD cap and 2 fixed workers, so it cannot learn
   24.9M rows even when an outcome exists.

Milestone 44, **Data that reads right**, fixes these in four parts:

- **44a, True numbers.** Every number names its table and its
  denominator. Family totals add up the tables. A family holds all its
  linked tables, the same family and the same pack choice whichever
  table is opened. The Summary says how long the first and the latest
  load took, per step, next to the estimate.
- **44b, Meaning from the data.** A family's roles, labels, outcomes,
  proposals and next steps follow what the data is. Shop is no longer a
  default pack. A label column such as `is_fraud` becomes a suggested
  action. Shop words apply only to shop data.
- **44c, Learn any outcome.** A person (or a proposal) names an outcome
  and an entity. When a new version holds a label column with enough
  positives, CEAP trains a capped first model by itself, for at most
  0.50 USD. The proposal then shows measured numbers. CEAP builds features over all rows, trains on a sample, calibrates,
  judges on the full test window against a rule, and shows the model
  card. Nothing scores or acts until a person accepts. After Accept it
  scores every entity in Glue in batch, watches drift and relearns.
  Brain learn moves into a gated, sized workflow. It works at 1 billion
  rows.
- **44d, Stage slots.** Each model stage ships a working default. An app
  may replace the feature stage or the model stage through a fixed
  contract, under a locked-down role, and the same gates judge it. The
  design answers "is it needed" with a verdict.

The proof runs on dev on four families: Fin (8 tables), card
(`card_history`, `card_episodes`), PaySim (`paysim_full`, 6,362,620
rows) and `nyc_yellow` (962,681,221 taxi trips) for the billion-row
proof. Olist and Online Retail are the regression checks: their
Summary, actions and brain stay as they are.

Out of scope:

- record matching and the data map (39b);
- online scoring of the new outcome models: new label outcomes are
  batch only (score in Glue, actions on scored rows);
- any change to the Fraud check app's `fraud-risk` model, its training
  schedule or its online hold path. Folding that model into outcomes is
  a later step, after online generic features exist;
- deep learning, text or image models; a model marketplace; slot apps
  that train outside the stage account.

## Glossary

Use the words of milestones 36, 38, 39a, 43 and the term table in
`docs/13-how-ceap-learns.md` (label, label time, example, test set,
data leakage, rule baseline, holdout, champion model).

- **Family:** the main table and every table linked to it by a key.
- **Table role:** what a table holds in plain words, from a fixed set:
  `entity` (one row per thing, such as an account or a card), `event`
  (one row per thing that happened at a time), `link` (a row joins two
  entities) and `reference` (a small lookup, such as districts). Shop
  roles (orders, order lines, products, customers, reviews) are entity
  and event roles with shop names, used only under the shop pack.
- **Row noun:** the word for one row of one table, such as "account",
  "transaction" or "trip". Each table has its own.
- **Denominator:** the row count a share or a count is "of", always one
  named table or the family total.
- **Label column:** a column whose values mark an outcome, such as
  `is_fraud`, `isFraud`, a loan `status` with a bad value, or a churn
  flag.
- **Source rule flag:** a two-value column that the source system set
  at the event time by its own rule, such as PaySim `isFlaggedFraud`.
  It is not a label and not leakage. It is a rule baseline.
- **Outcome spec:** the outcome to learn: an entity table and key, a
  population (the rows the outcome is about), a label (a condition on a
  label column, or an event that does or does not happen in a time
  window after a cutoff), a cutoff and a horizon.
- **Train, calibration and test windows:** three time ranges of one
  outcome, oldest first. Only the train and calibration windows are
  ever sampled. The test window is always used in full.
- **Default stage:** the stage CEAP runs when no app replaces it:
  clean, features, train (with tuning), calibrate and score.
- **Stage slot:** a stage an app may replace through a fixed contract.
- **Slot role:** the IAM role a slot app runs under. It is not the
  shared Glue role.
- **Alert budget:** the share of rows a team can review, such as the
  top 0.5% of transactions by score. Recall at the budget is the share
  of positives inside it.
- **Settled version:** a data version whose ingest, checks and mining
  have finished, so its label columns and counts are known.
- **Capped first model:** the baseline run (Requirement 12.1) that CEAP
  starts by itself on a settled version, under a hard cost cap. It is
  measured, never used: it scores nothing and starts nothing.
- **Model card:** the page section that says what a model predicts, on
  which data, how well against the rule, how it was made and its limits.

## Requirements

### Part 44a: True numbers

#### Requirement 1: The whole family, the same from every table

1. A family SHALL hold every table linked to its main table, with a cap
   of 20 tables. Above 20, CEAP SHALL keep the 20 with the strongest
   links and SHALL name the left-out tables on the page.
2. Opening any table of a family SHALL show the same family, with the
   same main table, tables, numbers and pack choice, as the dataset
   list shows. The pack choice, the stored mining result and the
   confirmed schema SHALL be read from the family's main table.
3. A table SHALL be in at most one family.
4. Key overlap probes in discovery SHALL read only the two key columns,
   SHALL filter both sides by the same key hash when a side has more
   than 10,000,000 rows, and SHALL go through the 43b gate with an
   estimate from the profile's column sizes.

#### Requirement 2: Family totals that add up

1. The first line and the headline SHALL give the family total of rows,
   which SHALL equal the sum of the table rows in "What it contains".
2. When the family has more than one table, the headline SHALL also
   name the largest table and its rows, for example "1,079,680 rows in
   8 tables; most are transactions (1,056,320 in fin_trans)".
3. The date range SHALL run from the earliest to the latest value of
   the time columns of all event tables, and SHALL name the table that
   sets each end when they differ. When 43c trimmed the edges of a time
   column (such as `nyc_yellow` rows dated 2001 or 2088), the range
   SHALL use the trimmed edges and SHALL say how many rows fall
   outside.
4. No fact on the page SHALL cite a date outside the stated range.

#### Requirement 3: Each number names its table and denominator

1. "What it contains" SHALL list one row per table with the table name,
   its row noun and its rows, such as "fin_trans, transactions,
   1,056,320". No two rows SHALL show the same label alone.
2. Each quality issue SHALL name its table and show "N of M <row noun>
   in <table> (P%)".
3. The quality page SHALL show each table's completeness beside the
   family value. The label SHALL say "of values filled", not "of
   records", unless it counts whole records.
4. A share under 0.1% SHALL show as "under 0.1%" and SHALL never round
   up to 0.1%. Shares SHALL show at most one decimal unless that hides a
   difference between two shown values, for example "0.0% against
   0.0%".
5. Every count of 1,000 or more SHALL have thousands separators, also
   inside mined facts.
6. An action count SHALL name its table: "Write status columns on every
   transaction (1,056,320 in fin_trans)" or the table the action writes.
7. A request to fill several empty columns SHALL say how many rows miss
   at least one of them (the union), labelled exact or "at least" when
   only the per-column counts are known.
8. Each "More fixes" finding SHALL use the row noun of its own table
   and say "of <table>" instead of "of all rows".

#### Requirement 4: No false gaps

1. A column that is empty for every row before a date and filled after
   it SHALL be shown as "not collected before <date>", not as a gap,
   and SHALL not lower completeness for that period. The rule SHALL
   also cover a column that is empty in all but a tiny share of rows
   (at most 1 in 100,000), as `congestion_surcharge` in `nyc_yellow`.
   When a table is not partitioned by month, CEAP SHALL find the date
   with one gated count by month on the 43c sample.
2. A column whose emptiness means "none" SHALL not be a gap. CEAP SHALL
   propose this reading when the column is empty in step with a label
   or a flag (for example `stolen_at` is empty where the card was not
   stolen), or holds a list of problems (`errors`), and the person SHALL
   confirm or reject it.
3. The pattern check SHALL not run on columns of natural words (city,
   street, name), so that normal city names are not "shaped unlike the
   others".

#### Requirement 5: One code path for every page

1. The Summary, Quality, Actions, Products and Customers pages SHALL
   read their counts from one family number set built once per read.
2. A test SHALL check on stored copies of the Fin, card, PaySim,
   `nyc_yellow`, Olist and Online Retail families that every shown
   share's numerator is at most its denominator, that the family total
   equals the sum of the tables, and that no fact cites a date outside
   the range.

#### Requirement 19: How long the load took

Added on 2026-12-17 at the owner's request ("it should also mention how
long does it take to run the initial job?"). The number 19 keeps the
numbers of Requirements 6 to 18 as they are.

**User story:** As a data owner, I want to see how long CEAP took to
load my data, and how long the next load will take, so that I can plan
around it.

1. The Summary SHALL show how long the first version of the main table
   took, end to end, from the start of the import or upload to the end
   of the last step. It SHALL show the time per step: import or upload,
   load, profile, checks, anomaly scan and mining. Each step SHALL show
   its rows and its cost beside the time.
2. The Summary SHALL also show the time of the latest version, when it
   is not the first.
3. For a family with more than one table, a fold SHALL list each
   table's first and latest load time.
4. A step that runs SHALL show "running for N minutes". A step that
   failed SHALL say so and name the reason. A step that was skipped
   SHALL say why, as Data health does today. A step that waited for a
   free Glue slot or ran more than once SHALL say so.
5. Before a load starts, CEAP SHALL show the expected time from the 43c
   sizing estimate. After each step ends, CEAP SHALL show the measured
   time next to the estimate.
6. End to end SHALL be wall time. The steps SHALL not be expected to
   add up to it. The rest SHALL show as "waiting and start-up".
7. Each duration SHALL come from a named record: the Glue job run
   (`StartedOn`, `CompletedOn`, `ExecutionTime`), the Step Functions
   state entry time, or the mining record. The API SHALL name the
   source of each step.
8. The Summary SHALL stay one or two screens tall at 1280 px (milestone
   42, Requirement 5.1 of `42-clear-and-easy-to-use`, a short dataset
   page).
   The times SHALL take one line, with the per-step list in a fold.

### Part 44b: Meaning from the data

#### Requirement 6: Table roles, row nouns and no default shop pack

1. CEAP SHALL give each table a table role (`entity`, `event`, `link`,
   `reference`) from its keys, time column and links, before any pack.
2. The default active packs SHALL be the general pack only. The shop
   pack SHALL be active only when a person confirms it, or when
   `packs.Suggest` suggests it with no other pack within the margin.
   A table with no shop evidence SHALL never be called orders,
   products or reviews.
3. The change of default packs SHALL re-mine every stored mining
   result once, through the gated mining path, with its cost estimated
   before it starts. Olist and Online Retail SHALL still get the shop
   pack through the suggestion, and their Summary, actions and brain
   models SHALL stay as their stored copies.
4. Each table SHALL have its own row noun from the active pack's table
   roles, then from the column meanings, then "row". The noun SHALL be
   shown for a person to correct.

#### Requirement 7: Packs offered from evidence

1. Pack suggestion SHALL score column meanings and value evidence, not
   only column names: a label column with a fraud name, a card number,
   a merchant code or a balance counts for the bank pack. The shop pack
   SHALL not claim fraud markers.
2. When no pack wins by the margin, the page SHALL offer the top two
   packs with their reasons and SHALL use the general pack meanwhile,
   never the shop pack by default.

#### Requirement 8: Label columns become suggested outcomes

1. CEAP SHALL find label columns: a two-value column whose meaning is an
   outcome (fraud, default, churn, cancelled, returned, failed), or a
   status column with a value the pack marks as bad.
2. When a table has more than one candidate, CEAP SHALL pick one label
   per table: a column that matches a pack label role exactly first,
   then the one whose positive rate is between 0.01% and 50%. A column
   whose name says it was flagged by a rule (`isFlaggedFraud`) SHALL be
   a source rule flag, not a label. The other candidates SHALL be
   listed for a person to choose.
3. Each label column SHALL become a suggested action with its entity,
   rate, positives and a plain label, such as "Learn which transactions
   are fraud: `is_fraud` marks 105,740 of 24,937,300 payments (0.42%)".
   It SHALL never run as a hidden default (Requirement 10).
4. Columns that give the label away SHALL be named as leakage and left
   out of features, at least:
   - columns the label condition reads, and any column that sums or
     contains them (for the taxi tip outcome: `tip_amount` and
     `total_amount`);
   - copies of the label;
   - columns that a data generator set from the label or its scenario
     (`scenario`, `scenario_id`, `episode`, `is_probe`, `split`,
     `origin` in `card_history`), and every column of `card_episodes`
     that describes the episode (such as `kind`, `compromised_at`,
     `stolen_at`);
   - columns known only after the label time, and columns the pack
     names.
5. A source rule flag SHALL not be leakage. It SHALL be offered as the
   rule baseline of its outcome.
6. Single-column checks for suspected leakage (Requirement 12.9) SHALL
   run in the 44c baseline job, not at mining time.
7. A proposal built on a label column SHALL go through milestone 37's
   proposal flow with its outcome, entity and the facts behind it.

#### Requirement 9: Next steps and words that fit the data

1. A fact's next step SHALL come from the active pack and the installed
   apps. "Ask for reviews after delivery" SHALL appear only when a
   review table and a delivery time exist.
2. Segments by recency, frequency and value SHALL use the entity's row
   noun ("active cards", "lapsed accounts") and SHALL be offered only
   for an entity that a person can act on (a customer, account or card
   holder). The words "champions" and "loyal" SHALL be shop pack words.
3. Brain outcomes SHALL list only outcomes the family supports (shop
   outcomes on shop data, pack outcomes, label-column outcomes and named
   outcomes), never a shop outcome with "needs an orders table" on data
   that has no shop role.
4. On the card family the page SHALL show the fraud outcome, the bank
   pack suggestion, and no review, repeat-buyer or shop segment
   wording.

### Part 44c: Learn any outcome

#### Requirement 10: A suggested action, accepted by a person

1. A label outcome SHALL appear as a suggested action and a proposal
   (37), such as "Learn which transactions are fraud". The only
   training before a person accepts it SHALL be the capped first model
   of Requirement 10.7.
2. The card SHALL show, before Accept: the positive count and the class
   balance in the train, calibration and test windows (for example
   "105,740 fraud, 24,831,560 not fraud, 0.42%"), the split dates, the
   leakage columns left out, the gate it must pass, and the cost
   estimate from the 43b check. The per-window counts SHALL come from
   one gated count query.
3. A person, a proposal or a goal SHALL also be able to name an outcome
   spec directly: entity table and key, population, label, cutoff rule
   and horizon. The population is an optional condition in the 36
   grammar that limits the rows the outcome is about (for example
   `payment_type = 1` for card-paid trips). Two label kinds:
   - `column`: a condition on a column of the entity row, for example
     `is_fraud = 1`;
   - `event`: an event table, a condition and a match mode. With
     `match: any`, the label is positive when a matching row falls in
     (t, t + horizon] after the cutoff t. With `match: none`, it is
     positive when no matching row falls in that window (for example no
     transaction in the 180 days after the cutoff). The horizon SHALL
     be above 0 days.
4. CEAP SHALL check the spec before any spend: the columns exist, the
   population and label conditions pass the 36 condition grammar, the
   horizon is above 0 and fits the data span, the leakage list of
   Requirement 8.4 is applied, and the positive counts of
   Requirement 12.6 hold. A failed check SHALL name the reason and the
   counts.
5. `POST /datasets/{id}/brain/learn` SHALL accept an outcome spec, and
   SHALL learn the family's accepted outcomes when none is given. It
   SHALL not return 400 on a family with an accepted label outcome.
6. A pack outcome that the pack marks `learn: {via: refused}` SHALL be
   shown with its refusal reason and its counts, and SHALL not train.
7. When a version settles with a label column that meets Requirement
   12.6, CEAP SHALL start a capped first model by itself. It is the
   baseline run of Requirement 12.1. It SHALL use the same windows,
   rules baseline, leakage list (Requirement 8.4) and gate (Requirement
   12.8). The 43b cost check SHALL refuse it above 0.50 USD. It SHALL
   run once per outcome and version.
8. The proposal card SHALL then show measured numbers: PR-AUC and recall
   at the alert budget for model and rules, the gap with its 95% bounds,
   the gate result, the class balance per window, the cost and the time.
9. Before Accept, the first model SHALL not score, write a score table
   or status columns, start a program or an action, or become a
   champion. After Accept, the pipeline of Requirement 13 SHALL run.
10. When the cap or the positive bar refuses the run, the card SHALL say
    why, with the estimate and the cap, or the counts per window. When
    only the cap refused it, Accept SHALL start the gated run of 12.1.
11. A team SHALL be able to turn auto-train off in Settings. It SHALL be
    on by default.
12. The model SHALL be a `trees.json` file in S3. Glue SHALL train it
    and score it in batch. The Go scorer SHALL read the same file. No
    managed training or hosting service SHALL be used.

#### Requirement 11: Default features

1. For a `column` outcome, features SHALL be the entity row's own
   columns that are known at the row's time, with categories encoded by
   frequency, plus the history of the same history key in the same
   table before the row's time: count, sum and mean of amounts, distinct
   merchants or categories, and days since the last row, over 1, 7, 30
   and 90 days.
2. Row features SHALL leave out: the row key, every key and foreign
   key, every id-like column (a name ending in `id`, `_index` or
   `_key`, or a number column with one value per row), every `__h` hash
   column, and every raw time column. Time SHALL enter only as time
   parts (hour, weekday).
3. For an `event` outcome, features SHALL be built per entity at the
   cutoff t from every linked event table: counts, sums, means, last
   value, distinct counts of categories, and days since the last event,
   over the same windows, all from rows before t.
4. History windows SHALL be time ranges that end strictly before the
   row's time, so rows with the same time on the same key never see
   each other.
5. History features SHALL be built in one pass over all rows of the
   pinned version, before any sampling.
6. No feature SHALL read a row at or after its label time, and no
   feature SHALL come from a column of a linked table whose time is
   after the row's time. A test SHALL fail when one does, and when a
   feature is a key, an id or a raw time.
7. CEAP SHALL cap features at 200 and SHALL keep the list in the
   recipe (38). The brain job, the recipe, the drivers and the checks
   SHALL read the feature list from the recipe, not from a fixed list.

#### Requirement 12: Baseline first, then train and judge at any size

1. The first run of an outcome SHALL be a cheap baseline, in one gated
   run: a rules baseline and a model on a stratified sample. It runs
   by itself on a settled version as the capped first model
   (Requirement 10.7), or on Accept when auto-train is off or the cap
   refused it. For card payments the
   rules SHALL use the amount against the card's own history, the
   merchant code's fraud rate in the train window, and the number of
   distinct merchants on the card in the last 24 hours. When the family
   has a source rule flag, the rule SHALL be that flag. For other
   outcomes the rule SHALL be the label rate by the strongest single
   category, or recency for `event` outcomes.
2. The split SHALL be by time, never at random: train on the oldest
   months, calibrate on the next months, test on the newest months,
   with the cut dates shown.
3. Only the train and calibration windows SHALL be sampled. The
   stratified sample SHALL hold every positive of those windows (up to
   1,000,000) and a negative sample capped at 20 times the positives or
   5,000,000 rows in all, with weights equal to the inverse sampling
   rate. For `event` outcomes it SHALL sample whole entities. The 43c
   sample table SHALL not be used for learning.
4. The test window SHALL never be downsampled. The judge SHALL score
   every row of the test window and compute the gate numbers on all of
   them.
5. Training SHALL run in Glue on the existing XGBoost path
   (`jobs/src/ceap_jobs/learn.py`) and SHALL write the same `trees.json`
   the scorer reads. `train_xgboost` SHALL take numpy or Arrow arrays
   and a weight vector. When weights are given, it SHALL not also set
   `scale_pos_weight`. No managed training service: milestone 42
   removed it.
6. CEAP SHALL refuse to train when the train window has fewer than 500
   positives or 500 negatives, or the test window fewer than 100
   positives, and SHALL show the counts. (The fraud-risk parity run of
   milestone 42 had 6.)
7. Tuning SHALL be a small search inside the train stage (at most 8
   settings, picked on the calibration window), not a separate stage.
   Its time and cost SHALL be in the run's estimate and its timeout.
8. For a rare outcome (positive rate under 5%) the gate SHALL be
   PR-AUC and recall at a fixed alert budget (default: the top 0.5% of
   test rows by score), never accuracy. The model SHALL beat the rules
   baseline: the lower 95% bootstrap bound of the PR-AUC gap and of the
   recall gap at the budget above 0. Calibration SHALL be fit on the
   weighted calibration window. The calibration error SHALL be at most
   a fifth of the test base rate, and the lower bound of the Brier skill
   score against the base rate SHALL be above 0. Other outcomes keep
   the 36 and 38 gates (AUC gap, top-10% gain, calibration at most
   0.05).
9. The baseline job SHALL report each feature whose AUC alone on the
   label is above 0.98 on the train window as suspected leakage, and
   SHALL leave it out until a person keeps it with a reason.
10. When the baseline run passes the gate, the full run MAY train on a
    larger sample; it goes through the 43b check again with its own
    estimate.

#### Requirement 13: A gated pipeline, batch scoring, with a model card

1. Brain learn, from the API and from the weekly schedule, SHALL run in
   a Step Functions workflow that sizes workers and the timeout from the
   rows and goes through the 43b gate. `MaxLearnUSD`, the fixed 2
   workers and the fixed 40-minute timeout SHALL be removed. Shop
   outcomes SHALL keep their results on Olist and Online Retail.
2. After a pass and a person's Accept, the champion SHALL score every new data version in
   Glue (each append run for `append` datasets), in a new outcome score
   job sized from rows and gated by 43b, and write
   `ceap.ds_<id>__score_<outcome>` with the key, chance, band, the alert
   flag at the budget and the model version. Scoring is batch only.
3. Model health (40b) SHALL compute drift on every scored version of an
   outcome model from the score table and the recipe's feature list, in
   Spark, with no collect of rows to the driver.
4. The model SHALL relearn on the weekly schedule (36) and when 40b
   flags drift; a challenger replaces the champion only by the same
   gate on the newest test window.
5. The brain page SHALL show a model card per outcome: what it
   predicts, the population, entity and rows, the class balance, PR-AUC
   and recall at the budget (or AUC) against the rule with intervals,
   calibration, the top 8 drivers, the leakage columns left out and the
   suspected ones, examples and the sample share, cost and time, and the
   limits.

#### Requirement 14: The Fraud check app stays as it is

1. The Fraud check app SHALL keep its `fraud-risk` model, its training
   schedule, its online hold path, its actions (hold, ask the account
   holder), arbitration, budget and holdout, with no change in 44.
2. New label outcomes SHALL not feed the app's online check.
3. After a fraud label outcome passes, CEAP SHALL offer "Hold risky
   payments with the Fraud check app" only on families whose payment
   table fits the app's payment schema (the PaySim columns the online
   check reads). On other families the next action SHALL work on the
   scored rows in batch, such as starting a program on the payments
   with the alert flag.

#### Requirement 15: Proof, including 1 billion rows

1. On `nyc_yellow` (962,681,221 trips) CEAP SHALL learn "the trip gets
   a tip of 20% or more of the fare" with a `column` outcome on the
   population `payment_type = 1`, with `tip_amount` and `total_amount`
   as leakage, train on at most 5,000,000 sampled trips, score every
   card-paid trip in Glue, and record time and cost per step.
2. On the card family CEAP SHALL learn `is_fraud` from the suggested
   action: the capped first model run by itself on the settled
   version, its measured numbers and cost (at most 0.50 USD) shown
   before Accept, no score table before Accept, the gate
   result on PR-AUC and recall at 0.5% on the full test window, with
   the leakage list of Requirement 8.4 left out.
3. On Fin CEAP SHALL show the loan default outcome with the bank pack's
   refusal reason and its counts (loans, loans with status B or D), and
   SHALL not train it.
4. On PaySim CEAP SHALL learn `is_fraud` in batch with `isFlaggedFraud`
   as the rule baseline. The Fraud check app's `fraud-risk` model and
   holds SHALL work as before.
5. A second data version of the card family SHALL be scored by the
   pipeline with no person action, and 40b SHALL show its drift.

### Part 44d: Stage slots

#### Requirement 16: Defaults first, two slots

1. Every stage SHALL have a default that runs with no app: clean (the
   existing checks, data-fix and fill programs), features
   (Requirement 11), train with tuning (Requirement 12), calibrate and
   score (Requirement 13).
2. An app SHALL be able to replace the features stage or the model
   stage (train plus its scorer) of one outcome. Clean and tune SHALL
   not be slots in this milestone.
3. A slot app SHALL declare in its manifest, under `provides.stages`:
   the stage, the outcome kinds it serves, its runtime (`glue`, a Python
   job in the stage account), its cost formula from rows, and the
   metrics it reports.

#### Requirement 17: The contract

1. A features app SHALL read the slot input of the outcome and write
   one table keyed by the entity key and label time, with numeric or
   category columns only.
2. CEAP SHALL check a features app for leaks in two ways: it SHALL run
   the app again on the slot input cut at 3 times inside the test
   window, and SHALL fail the app when a feature of a row before the
   cut differs from the full run; and it SHALL run the single-feature
   AUC guard of Requirement 12.9.
3. A model app SHALL get the train and calibration windows with labels
   and the test window without labels. It SHALL write `trees.json`, or a
   scores table for the test window and for all entities. The test
   labels SHALL stay in CEAP.
4. CEAP SHALL compute the gate numbers itself from the app's test
   scores, never trust the app's own numbers, and judge the app against
   both the rule baseline and the default stage. An app becomes the
   stage for that outcome only as a champion.
5. A slot app SHALL run under a dedicated slot role, never the shared
   Glue role. The slot role SHALL:
   - read only the slot input of its run, in which every personal
     column is replaced by its `__h` hash;
   - write only its own output table or its own models prefix;
   - have no access to the landing bucket (`uploads/`, `imports/`),
     other units' tables or other models;
   - run in a Glue connection on a subnet with no internet egress;
   - go through the 43b gate and the 41c unit rights of its outcome.
6. A test SHALL prove each denial of Requirement 17.5: an infra test on
   the role's policy, and a dev run in which the slot role is refused
   on landing, on another unit's table, on another model and on an
   outside host.

#### Requirement 18: Proof and docs (each part)

1. Each part SHALL ship with its proof on dev written into
   `docs/12-real-data.md` (44a, 44b), `docs/13-how-ceap-learns.md`
   (44c, 44d) and `docs/10-scale-and-availability.md` (the billion-row
   run).
2. A no-context review of the Fin and card Summaries SHALL find no
   number without a table or denominator, and no shop word.
3. Olist and Online Retail SHALL keep their Summary, actions and brain
   models.
4. The 44d proof SHALL run on two non-shop champions from 44c: card
   fraud and PaySim fraud. When card fraud does not pass, the pair
   SHALL be PaySim fraud and the taxi tip outcome. When one of those two
   also fails, 44d SHALL not start. The features-slot proof SHALL run on
   PaySim.
5. `make check` SHALL pass.
