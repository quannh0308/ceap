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
2. **CEAP reads every dataset as a shop.** On the card family
   (`card_history`, 24,937,300 card payments) the headline says
   "24,937,300 orders". `is_fraud` is read right as "suspected
   fraudulent", yet nothing uses it as an outcome. The brain offers only
   shop models, each "needs an orders table with an order time". The
   next step of the top questions is "Ask for reviews after delivery".
   Cards are called "champions" and "loyal". The bank pack is never
   offered.
3. **Learn and score refuse non-shop data.** `POST
   /datasets/{id}/brain/learn` returns 400 on bank, card and taxi data
   (scale report of 2026-12-16, break 3), because the brain learns only
   its three shop outcomes.

Milestone 44, **Data that reads right**, fixes these in four parts:

- **44a, True numbers.** Every number names its table and its
  denominator. Family totals add up the tables. A family holds all its
  linked tables, the same family whichever table is opened.
- **44b, Meaning from the data.** A family's roles, labels, outcomes,
  proposals and next steps follow what the data is. A label column such
  as `is_fraud` becomes a proposed outcome. Shop defaults apply only to
  shop data.
- **44c, Learn any outcome.** A person (or a proposal) names an outcome
  and an entity. CEAP builds features, trains on a sample, calibrates,
  judges against a rule with the existing trust gates, scores every
  entity in Glue, and shows the model card. It works at 1 billion rows
  with the 43c sample and sizing.
- **44d, Stage slots.** Each model stage ships a working default. An app
  may replace the feature stage or the model stage through a fixed
  contract, and the same gates judge it. The design answers "is it
  needed" with a verdict.

The proof runs on dev on four families: Fin (8 tables), card
(`card_history`, `card_episodes`), PaySim (`paysim_full`, 6,362,620
rows) and `nyc_yellow` (962,681,221 taxi trips) for the billion-row
proof. Olist is the regression check: its Summary, actions and brain
stay as they are.

Out of scope: record matching and the data map (39b); online scoring of
the new models (25 covers the path, wiring comes later); deep learning,
text or image models; a model marketplace; app code that trains outside
the stage account.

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
- **Outcome spec:** the outcome to learn: an entity table and key, a
  label (a condition on a label column, or an event in a time window
  after a cutoff), a cutoff, and a horizon.
- **Entity sample:** a sample of entity keys, with all their rows in
  every table, taken by a hash of the key.
- **Default stage:** the stage CEAP runs when no app replaces it:
  clean, features, train (with tuning), calibrate and score.
- **Stage slot:** a stage an app may replace through a fixed contract.
- **Alert budget:** the share of rows a team can review, such as the
  top 0.5% of transactions by score. Recall at the budget is the share
  of positives inside it.
- **Model card:** the page section that says what a model predicts, on
  which data, how well against the rule, how it was made and its limits.

## Requirements

### Part 44a: True numbers

#### Requirement 1: The whole family, the same from every table

1. A family SHALL hold every table linked to its main table, with no
   fixed cap of 6 tables. Above 20 tables, CEAP SHALL keep the 20 with
   the strongest links and SHALL name the left-out tables on the page.
2. Opening any table of a family SHALL show the same family, with the
   same main table, tables and numbers, as the dataset list shows.
3. A table SHALL be in at most one family.

#### Requirement 2: Family totals that add up

1. The first line and the headline SHALL give the family total of rows,
   which SHALL equal the sum of the table rows in "What it contains".
2. When the family has more than one table, the headline SHALL also
   name the largest table and its rows, for example "1,079,680 rows in
   8 tables; most are transactions (1,056,320 in fin_trans)".
3. The date range SHALL run from the earliest to the latest value of
   the time columns of all event tables, and SHALL name the table that
   sets each end when they differ.
4. No fact on the page SHALL cite a date outside the stated range.

#### Requirement 3: Each number names its table and denominator

1. "What it contains" SHALL list one row per table with the table name,
   its row noun and its rows, such as "fin_trans, transactions,
   1,056,320". No two rows SHALL show the same label alone.
2. Each quality issue SHALL name its table and show "N of M <row noun>
   in <table> (P%)".
3. The family completeness SHALL be the row-weighted mean of the
   per-table completeness, and the page SHALL show the per-table values
   on the quality page. The label SHALL say "of filled values", not "of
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
   `nyc_yellow` and Olist families that every shown share's numerator
   is at most its denominator, that the family total equals the sum of
   the tables, and that no fact cites a date outside the range.

### Part 44b: Meaning from the data

#### Requirement 6: Table roles and row nouns from the data

1. CEAP SHALL give each table a table role (`entity`, `event`, `link`,
   `reference`) from its keys, time column and links, before any pack.
2. Shop roles SHALL apply only when the shop pack is active (confirmed,
   or suggested with no other pack within the margin). A table with no
   shop evidence SHALL never be called orders, products or reviews.
3. Each table SHALL have its own row noun from the active pack's table
   roles, then from the column meanings, then "row". The noun SHALL be
   shown for a person to correct.

#### Requirement 7: Packs offered from evidence

1. Pack suggestion SHALL score column meanings and value evidence, not
   only column names: a label column with a fraud name, a card number,
   a merchant code or a balance counts for the bank pack.
2. When no pack wins by the margin, the page SHALL offer the top two
   packs with their reasons and SHALL use the general pack meanwhile,
   never the shop pack by default.

#### Requirement 8: Label columns become proposed outcomes

1. CEAP SHALL find label columns: a two-value column whose meaning is an
   outcome (fraud, default, churn, cancelled, returned, failed), or a
   status column with a value the pack marks as bad.
2. Each label column SHALL become a suggested action with its entity,
   rate, positives and a plain label, such as "Learn which transactions
   are fraud: `is_fraud` marks 105,740 of 24,937,300 payments (0.42%)".
   It SHALL never run as a hidden default (Requirement 10).
3. Columns that give the label away SHALL be named as leakage and left
   out of features, at least: columns defined from the label
   (`scenario`, `scenario_id`, `episode` in `card_history`), copies of
   the label, columns known only after the label (`compromised_at` and
   `stolen_at` from `card_episodes`), and columns the pack names. Any
   other feature whose AUC alone on the label is above 0.98 SHALL be
   reported as suspected leakage and left out until a person keeps it.
4. A proposal built on a label column SHALL go through milestone 37's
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
   or a card pack suggestion, and no review, repeat-buyer or shop
   segment wording.

### Part 44c: Learn any outcome

#### Requirement 10: A suggested action, accepted by a person

1. A label outcome SHALL appear as a suggested action and a proposal
   (37), such as "Learn which transactions are fraud". Nothing SHALL
   train before a person accepts it.
2. The card SHALL show, before Accept: the positive count and the class
   balance in the training window and in the test window (for example
   "105,740 fraud, 24,831,560 not fraud, 0.42%"), the split dates, the
   leakage columns left out, the gate it must pass, and the cost
   estimate from the 43b check.
3. A person, a proposal or a goal SHALL also be able to name an outcome
   spec directly: entity table and key, label, cutoff rule and horizon.
   Two label kinds: `column` (a condition on a column of the entity
   row, for example `is_fraud = 1`) and `event` (a row of an event
   table that matches a condition in (t, t + horizon] after the cutoff
   t, for example a loan with `status IN ('B','D')`).
4. CEAP SHALL check the spec before any spend: the columns exist, the
   condition passes the 36 condition grammar, the horizon fits the data
   span, the leakage list of Requirement 8.3 is applied, and the
   positive counts of Requirement 12.6 hold. A failed check SHALL name
   the reason and the counts.
5. `POST /datasets/{id}/brain/learn` SHALL accept an outcome spec, and
   SHALL learn the family's accepted outcomes when none is given. It
   SHALL not return 400 on a family with an accepted label outcome.

#### Requirement 11: Default features

1. For a `column` outcome, features SHALL be the entity row's own
   columns that are known at the row's time, with categories encoded by
   frequency, plus the history of the same entity key in the same table
   before the row's time: count, sum and mean of amounts, distinct
   merchants or categories, and days since the last row, over 1, 7, 30
   and 90 days.
2. For an `event` outcome, features SHALL be built per entity at the
   cutoff t from every linked event table: counts, sums, means, last
   value, distinct counts of categories, and days since the last event,
   over the same windows, all from rows before t.
3. No feature SHALL read a row at or after its label time, and no
   feature SHALL come from a column of a linked table whose time is
   after the row's time. A test SHALL fail when one does.
4. CEAP SHALL cap features at 200 and SHALL keep the list in the
   recipe (38).

#### Requirement 12: Baseline first, then train and judge at any size

1. Accept SHALL run a cheap baseline first, in one gated run: a rules
   baseline and a model on a stratified sample. For card payments the
   rules SHALL use the amount against the card's own history, the
   merchant code's fraud rate in the train window, and the number of
   distinct merchants on the card in the last 24 hours. For other
   outcomes the rule SHALL be the label rate by the strongest single
   category, or recency for `event` outcomes.
2. The stratified sample SHALL hold every positive (up to 1,000,000)
   and a negative sample capped at 20 times the positives or 5,000,000
   rows in all, with weights so rates stay right. For `event` outcomes
   it SHALL sample whole entities.
3. The split SHALL be by time, never at random: train and calibrate on
   the older months, test on the later months, with the cut dates shown.
4. Training SHALL run in Glue on the existing path
   (`jobs/src/ceap_jobs/learn.py`, XGBoost) and SHALL write the same
   `trees.json` the scorer reads. No managed training service: milestone
   42 removed it.
5. Tuning SHALL be a small search inside the train stage (at most 8
   settings, picked on the calibration part), not a separate stage, and
   its cost SHALL be in the estimate.
6. CEAP SHALL refuse to train when the train window has fewer than 500
   positives or the test window fewer than 100, and SHALL show both
   counts. (The fraud-risk parity run of milestone 42 had 6.)
7. For a rare outcome (positive rate under 5%) the gate SHALL be
   PR-AUC and recall at a fixed alert budget (default: the top 0.5% of
   rows by score), never accuracy. The model SHALL beat the rules
   baseline: the lower 95% bootstrap bound of the PR-AUC gap and of the
   recall gap at the budget above 0. Calibration error SHALL be at most
   0.05. Other outcomes keep the 36 and 38 gates (AUC gap, top-10%
   gain, calibration).
8. When the baseline run passes the gate, the full run MAY train on a
   larger sample; it goes through the 43b check again with its own
   estimate.

#### Requirement 13: A continuous pipeline, with a model card

1. After a pass, the champion SHALL score every new data version in
   Glue (each append run for `append` datasets), sized from rows as 43c
   sizes every job, and write `ceap.ds_<id>__score_<outcome>` with the
   key, chance, band, the alert flag at the budget and the model
   version.
2. Model health (40b) SHALL watch drift on every scored version, and
   slices (40c) and memos (40d) SHALL cover the model with no change to
   their pages.
3. The model SHALL relearn on the weekly schedule (36) and when 40b
   flags drift; a challenger replaces the champion only by the same
   gate on the newest test window.
4. The brain page SHALL show a model card per outcome: what it
   predicts, entity and rows, the class balance, PR-AUC and recall at
   the budget (or AUC) against the rule with intervals, calibration, the
   top 8 drivers, the leakage columns left out and the suspected ones,
   examples and the sample share, cost and time, and the limits.

#### Requirement 14: One fraud path with the Fraud check app

1. The Fraud check app SHALL keep its actions (hold, ask the account
   holder), arbitration, budget and holdout. Its `rank.model` SHALL
   read the champion of the accepted label outcome, so the app has no
   training path of its own.
2. Its `features.sql` SHALL become an optional features app for the
   features slot (44d), judged against the default features.
3. When a label outcome passes, the suggested next action SHALL be
   "Hold risky payments with the Fraud check app", with the alert budget
   as its hold limit.

#### Requirement 15: Proof at 1 billion rows

1. On `nyc_yellow` (962,681,221 trips) CEAP SHALL learn "the trip paid
   by card gets a tip of 20% or more of the fare" with a `column`
   outcome, train on at most 5,000,000 sampled trips, score every trip
   in Glue, and record time and cost per step.
2. On the card family CEAP SHALL learn `is_fraud` from the suggested
   action: card numbers shown before Accept, the baseline run, the gate
   result on PR-AUC and recall at 0.5%, with `scenario`, `scenario_id`,
   `episode`, `is_probe`, `compromised_at` and `stolen_at` left out.
3. On Fin CEAP SHALL show the loan default outcome (`fin_loan.status`
   in B or D) on accounts with features from `fin_trans` before the
   loan date, trained or refused with its counts.
4. On PaySim CEAP SHALL learn `is_fraud`, and the Fraud check app SHALL
   rank with that champion.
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

1. A features app SHALL read the pinned tables of the outcome spec and
   write one table keyed by the entity key and label time, with numeric
   or category columns only and no column from at or after the label
   time. CEAP SHALL run the leak check on its output.
2. A model app SHALL read the example table and write `trees.json`, or
   a scores table for the test set and for all entities. It SHALL
   report AUC, calibration and the examples it used.
3. CEAP SHALL compute the gate numbers itself from the app's test
   scores, never trust the app's own numbers, and judge the app against
   both the rule baseline and the default stage. An app becomes the
   stage for that outcome only as a champion.
4. A slot app SHALL run under the job's own role with the 41c unit
   rights and the 43b gate, and SHALL not reach personal columns other
   than their `__h` hashes.

#### Requirement 18: Proof and docs (each part)

1. Each part SHALL ship with its proof on dev written into
   `docs/12-real-data.md` (44a, 44b), `docs/13-how-ceap-learns.md`
   (44c, 44d) and `docs/10-scale-and-availability.md` (the billion-row
   run).
2. A no-context review of the Fin and card Summaries SHALL find no
   number without a table or denominator, and no shop word.
3. Olist SHALL keep its Summary, actions and brain models.
4. `make check` SHALL pass.
