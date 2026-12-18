# Implementation Plan: Data that reads right

Effort is in focused agent days, as in `docs/04-implementation-plan.md`.
All sizes are estimates. Owner review and calendar waits are not
counted. Total: 42.5-55.5 days in four parts (44a 6.5-10, 44b 6.5-9,
44c 21.5-25.5, 44d 8-11). The amendment of 2026-12-17, How long the
load took (44a.5), adds 1.5-2.5 days to 44a. Each part ships alone
and has its own row in the plan. Every task writes its tests first: the test is in the same
commit, and it failed before the code was written.

Build order:

1. 44a and 44b in one worktree, one task after the other, because they
   edit the same files (`home/home.go`, `home/actions.go`,
   `home/quality.go`, `home/family.go`, `brain/plan.go`,
   `platform/api/datahome.go`, `packs/suggest.go`, the OpenAPI file and
   `make generate`). Order: 44a.0, 44a.1, 44b.0, 44b.1, 44a.2, 44a.3,
   44a.4, 44a.5, 44b.2, 44b.3, 44b.4. 44a.2 needs the roles and nouns of
   44b.1. 44a.5 edits `infra/lib/ingest-workflow.ts` before 44c does.
2. 44c after 44b, in its own worktree. 44c.0 measures with a throwaway
   script; 44c.3 then writes `generic.py` from the measured method.
   44c sizes its own outcome score job and does not wait for the 43c
   score sizing item.
3. 44d after 44c has two non-shop champions: card fraud and PaySim
   fraud, or PaySim fraud and the taxi tip outcome when card fraud does
   not pass. When one of those also fails, 44d does not start and the
   report names the gate numbers.

The build starts after 39c1, which owns the heavy steps now. Heavy work
runs on AWS only. No task downloads data to the host or runs a large
local Spark job. Local tests use fixtures of at most a few MB.

Not in 44: any change to the Fraud check app, its `fraud-risk` model,
`infra/lib/ml-schedules.ts` or the online hold path. **Later step:**
fold the app's model into outcomes once online generic features exist
(registry bridge, a champion on the online feature set, a rule for
holds on a feature mismatch).

Risks that could double a part:

- 44c: XGBoost on one G.2X driver at 5,000,000 × 200 (44c.0.2). When it
  fails, training moves to `xgboost.spark` and 44c grows by about half.
- 44c: the history window pass over 24.9M card payments, or the score
  pass over 962,681,221 trips, may need a shuffle that does not fit the
  sized workers. 44c.0 measures both on 10% slices first.
- 44c: the card data is synthetic and its fraud follows scripted
  scenarios; a model may look perfect through a column the leakage list
  misses. The suspected-leakage report is the guard, and the proof
  records it.
- 44b: the re-mine after the change of default packs touches every
  dataset; Olist or Online Retail may not reach the shop margin and need
  shop evidence work.

## Part 44a: True numbers (6.5-10 days)

- [x] 44a.0 Stored copies (0.5 day)
  - [x] 0.1 Save the home inputs of Fin, card, PaySim, `nyc_yellow`, Olist and Online Retail from dev as test copies (profiles, mining results and pack choices only, no rows)
  - [x] 0.2 The numbers test of Requirement 5.2, failing on today's code
  - _Requirements: 5.2_
- [x] 44a.1 Whole families (1.5-2 days)
  - [x] 1.1 `MaxTables` to a cap of 20, strongest links kept, left-out tables named
  - [x] 1.2 `loadFamily` resolves any table to its placement's main table; `activePacks`, `readPackChoice`, `readStored` and `readConfirmed` read the main id; a pack confirmed on a non-main table is stored on the main table; `fin_loan` opens Fin with Fin's pack choice
  - [x] 1.3 Overlap probes read only the key columns, hash-filter both sides above 10,000,000 rows, and reserve through the 43b gate with an estimate from column bytes. The hash filter applies above 10,000,000 distinct keys, read from the candidate's profile (design, Things to check). Links named `fk_<table>_<column>` are probed too.
  - _Requirements: 1.1-1.4_
- [x] 44a.2 Family numbers, after 44b.1 (1.5-2 days)
  - [x] 2.1 `home.Numbers`: totals, per-table rows, nouns, roles and completeness, family date range with the table that sets each end, trimmed edges and the rows outside them. Built 2026-12-17; the trimmed edges come from the time column's rows per day in the profile.
  - [x] 2.2 First line, headline, Contains, issues and actions read from it; `dataset` and `of` in the API; `make generate`
  - [x] 2.3 Union count for multi-column requests, labelled exact or "at least"
  - [x] 2.4 Completeness label "of values filled" and the per-table list; the formula does not change
  - _Requirements: 2.1-2.4, 3.1-3.3, 3.6, 3.7, 5.1_
- [x] 44a.3 Words and formats (0.5-1 day)
  - [x] 3.1 `percent` floor mode and compared-share decimals; thousands separators in mined facts (`profile_facts.go` line 130) and a read-time rewrite until the re-mine of 44b.1.3
  - [x] 3.2 "More fixes" uses its table's noun and "of <table>"
  - _Requirements: 3.4, 3.5, 3.8_
- [x] 44a.4 No false gaps (1-2 days)
  - [x] 4.1 "Not collected before D" from per-partition nulls, and the 1 in 100,000 rule; for tables not partitioned by month, one gated count by month on the 43c sample; `nyc_yellow` and Fin copy tests
  - [x] 4.2 "Empty means none" proposal and confirm; `''` handling in the not-empty check. A reading from another column's counts stays a gap until confirmed; a problem-list name (`errors`) is none until rejected. The not-empty check still counts `''`; the API drops those findings at read time.
  - [x] 4.3 Pattern check: collapsed letter runs, natural-word columns skipped; `merchant_city` copy test
  - _Requirements: 4.1-4.3_
- [x] 44a.5 How long the load took (1.5-2.5 days, amendment of 2026-12-17)
  - [x] 5.1 Keep the times: `Settle` (`services/cmd/api/limits.go:106-128`) writes `StartedOn`, `CompletedOn`, `ExecutionTime` and `Attempt` from its `GetJobRun`; `RecordEstimate` writes `reservedAt` and counts `runs`; the state settle writes its start and end; the store reads them back, `dpuSeconds` too (`platform/store/datasets.go:194-218`)
  - [x] 5.2 `RecordSizing` after `SizeInput` writes `expected` (ingest, profile, checks and anomaly minutes, and rows); `flowStartedAt` on the import `COPYING` update and on `MarkIngesting`, only when absent; `mineStartedAt` in the mining handler
  - [x] 5.3 `home.Timing` from version 1 and the latest version of each family table; `timing` in the home response with a source per step; `ImportEstimate.expectedMinutes` for Parquet imports; `make generate`. `ImportEstimate.expectedMinutes` is not built (the lister reads no footers); the expected time shows after Start.
  - [x] 5.4 Summary: one line and the fold "How long each step took"; running, failed, skipped, waited and twice-run words; "Times are not recorded" for older versions; two screens at most at 1280 px
  - [x] 5.5 On dev: one `tlc_slice` import (about 0.47 USD, 40 minutes in 43c) read before Start, while running and after; each Glue step within 1 s of its `GetJobRun`
  - _Requirements: 19.1-19.8_

## Part 44b: Meaning from the data (6.5-9 days)

- [x] 44b.0 Read on dev and record in the design's "Things to check": card, PaySim and Fin column lists and label counts from the profiles; Fin loans with status B or D; whether Olist's pack choice is confirmed; the `Suggest` scores of Olist and Online Retail (0.5 day)
- [x] 44b.1 Table roles and no default shop pack (3-4 days)
  - [x] 1.1 Role finder (`entity`, `event`, `link`, `reference`); the `state` match dropped from the status rule. Built with 44a (ruling of 2026-12-17): table kinds and the `state` match dropped.
  - [x] 1.2 `packs.Defaults` to general only; shop roles and `shopActive` only when shop is confirmed or suggested by the margin; shop evidence for Olist or Online Retail if 44b.0 shows they miss the margin
  - [x] 1.3 Re-mine of every stored result: a one-time admin call per stage with the summed estimate shown first, through the gated mining path; Olist and Online Retail regression against their stored copies. Built 2026-12-18 as `POST /families/remine` with `dryRun`
  - [x] 1.4 Row nouns per table, with edit in the table panel. Built with 44a (ruling of 2026-12-17); the edit in the table panel built 2026-12-18 (`PUT /families/{id}/nouns`, the "What one row is" card).
  - _Requirements: 6.1-6.4_
- [x] 44b.2 Packs from evidence (1-1.5 days)
  - [x] 2.1 Value evidence in `packs.Suggest`; top two packs offered with reasons when no winner
  - [x] 2.2 Card roles and a card payment table role in the bank pack; "fraud marker" out of the shop pack's `flag` role
  - _Requirements: 7.1, 7.2_
- [x] 44b.3 Label columns (1-1.5 days)
  - [x] 3.1 Label finder at mining time; one label per table by the pick rule; source rule flags (`isFlaggedFraud`) marked as rules; suggested action and proposal input with counts
  - [x] 3.2 Leakage list (refused): condition columns and their sums, label copies, generator columns (`scenario`, `scenario_id`, `episode`, `is_probe`, `split`, `origin`), every episode column of `card_episodes`, later columns, pack columns. Built 2026-12-18 for generator columns, copies and the episode table; sums of the label amount and later columns need row reads and come with the 44c baseline job (design, As built)
  - _Requirements: 8.1-8.5, 8.7_
- [x] 44b.4 Next steps and words (1-1.5 days)
  - [x] 4.1 `next.go` review step only with reviews and delivery; RFM words by pack and entity; shop goals only under the shop pack
  - [x] 4.2 Brain lists only supported outcomes; card copy test shows no shop word
  - _Requirements: 9.1-9.4_

## Part 44c: Learn any outcome (21.5-25.5 days)

- [x] 44c.0 Gates on dev, with a throwaway script (1.5-2 days)
  - [x] 0.1 History window pass on a 10% slice of `card_history` and of `nyc_yellow`: time, workers, cost; distinct counts in 30 and 90-day frames (`approx_count_distinct` or daily sets), with the choice recorded
  - [x] 0.2 Hard gate: XGBoost in Glue on one G.2X driver at 5,000,000 × 200 float32 with weights: memory and single-fit time; on failure, record the `xgboost.spark` fallback and its effort
  - [x] 0.3 Score rate of the `trees.json` pandas UDF on a 10% slice of `nyc_yellow`
  - [x] 0.4 Bin error of PR-AUC and recall from 10,000 bins against the exact values on the card slice
  - [x] 0.5 Whether 40c slices and 40d memos read shop columns
  - [x] 0.6 Record the answers in the design's "Things to check" table
- [x] 44c.1 Outcome spec and checks (2-2.5 days)
  - [x] 1.1 `Outcome.Spec` (`column`, `event` with `match: any|none`, `population`), `Supported()` counts accepted specs; the learn route takes a spec
  - [x] 1.2 Checks before spend with reasons: columns, grammar, horizon above 0 and within a third of the span, leakage, 500 train positives and negatives, 100 test positives; refused pack outcomes shown with reason and counts (Fin loan default)
  - [x] 1.3 Proposal card: one gated count by window (train, calibration, test), split dates, leakage, gate, 43b estimate; Accept disabled with a reason
  - _Requirements: 10.1-10.6, 12.6_
- [x] 44c.2 Brain learn in a gated workflow (1.5-2 days)
  - [x] 2.1 `ceap-<stage>-brainlearn` in `infra/lib/brain-states.ts`: plan, 43b gate, `gatedGlue` steps sized from rows, record
  - [x] 2.2 `StartLearning` and the weekly rule start it; `MaxLearnUSD`, the fixed 2 workers and the 40-minute brain timeout removed; shop outcomes through it with Olist and Online Retail results unchanged
  - _Requirements: 13.1_
- [x] 44c.3 Default features and the recipe list (3.5-4 days)
  - [x] 3.1 `brain/generic.py`: row columns without keys, ids, `__h` columns or raw times; time parts; history windows per key as time ranges ending strictly before the row; distinct counts by the 44c.0.1 method; event aggregates at a cutoff; one pass over all rows before sampling; at most 200, list in the recipe
  - [x] 3.2 The brain job, recipe, drivers and checks read the feature list from the recipe; the shop list becomes the shop outcomes' stored list
  - [x] 3.3 Leak test with a future row and a same-time row; key, id and raw time test; linked-table time test
  - _Requirements: 11.1-11.7_
- [x] 44c.4 Sample and training (2-2.5 days)
  - [x] 4.1 Train, calibration and test windows by time; stratified sample of the train and calibration windows only, weights by inverse rate; entity sample for `event`; the test window never sampled
  - [x] 4.2 `train_xgboost` takes numpy arrays and a weight vector, no `scale_pos_weight` with weights; G.2X train step; search of at most 8 settings with its time in the estimate and timeout; isotonic calibration on the weighted calibration window
  - _Requirements: 12.2-12.5, 12.7, 12.10_
- [x] 44c.5 Judge and baseline (2-2.5 days)
  - [x] 5.1 Rules baseline (source rule flag; card rules; strongest category; recency)
  - [x] 5.2 Full test window scored for model and rule; `pr_auc` and `recall_at_budget` from 10,000 bins; multinomial bootstrap on bins; calibration error against a fifth of the base rate and Brier skill score; the rare-outcome rule; accuracy never a gate
  - [x] 5.3 Suspected leakage: single-feature AUC above 0.98 on the train window, left out and listed
  - _Requirements: 12.1, 12.8, 12.9_
- [x] 44c.11 Capped first model on settle (2-2.5 days; after 44c.5, before 44c.6)
  - [x] 11.1 Test first: on a settled version with the positive bar met and auto-train on, one `brainlearn` run in `mode: first` per outcome and version (conditional put on `FIRST#`); none with the bar unmet or the switch off
  - [x] 11.2 Plan sizing under a 0.50 USD cap through the 43b check (sample down to 5x negatives, 1 search setting, never the test window); a refusal records the reason, estimate and cap
  - [x] 11.3 Record: `trees.json` under `models/<outcome>/first-<version>/`, judge numbers and settled cost as a `FIRST#` item; no `CHAMPION` move, score table, status columns or program before Accept (test)
  - [x] 11.4 Proposal card shows measured PR-AUC, recall at budget, model vs rules with bounds, class balance and cost, or the refusal with counts; Accept on a pass promotes without retraining
  - [x] 11.5 Team setting `auto_train_first_model` (default on) in Settings > Limits
  - _Requirements: 10.7-10.12, 12.1_
- [x] 44c.6 Outcome score job (1.5-2 days)
  - [x] 6.1 `score/outcome.py`: broadcast `trees.json`, pandas UDF over the feature table, population filter, alert flag at the budget
  - [x] 6.2 Sizing from rows with the 44c.0.3 rate; `ceap-<stage>-outcomescore` as a `gatedGlue` step, started on each new version or append run
  - _Requirements: 13.2_
- [x] 44c.7 Drift for outcome models (2 days)
  - [x] 7.1 `monitor/outcome_drift.py`: PSI of the score and the top 20 recipe features in Spark, no driver collect; the 40b health record
  - [x] 7.2 Weekly and drift-triggered challenger by the same gate on the newest test window
  - _Requirements: 13.3, 13.4_
- [x] 44c.8 Model card on the brain page (1 day)
  - _Requirements: 13.5_
- [x] 44c.9 Next action after a pass (0.5 day)
  - [x] 9.1 "Hold risky payments with the Fraud check app" only when the payment table fits the app's PaySim schema; else a program on the rows with the alert flag; no change to the app
  - _Requirements: 14.1-14.3_
- [x] 44c.10 Proof and docs (2-2.5 days)
  - [x] 10.1 Card fraud from the capped first model, its numbers and cost on the card before Accept, then Accept; PaySim fraud against `isFlaggedFraud`, with Fraud check holds unchanged; Fin loan default refused with counts
  - [x] 10.2 Second card version: the newest two months as an append run on AWS (S3 to S3, under 1 USD estimate), scored with no person action, drift shown (as built: card version 6 imported, 276,742 rows; Card has no champion, it failed calibration, so the no-person score and drift ran on PaySim version 3, 606,500 rows)
  - [x] 10.3 `nyc_yellow` tip outcome on `payment_type = 1` with `tip_amount` and `total_amount` as leakage: sample train, full test judge, score all card-paid trips; time and cost in doc 10
  - [x] 10.4 Docs 12, 13; `make check` green
  - _Requirements: 15.1-15.5, 18.1_

## Part 44d: Stage slots (8-11 days; after 44c has two non-shop champions)

- [x] 44d.1 Manifest `provides.stages`, validation and the catalog (1-1.5 days) (as built: `app.Stage`, runtime `glue`, `Catalog.StageApps`, `POST /datasets/{id}/brain/slots`, `SLOT#` cards on the Brain page)
  - _Requirements: 16.1-16.3_
- [x] 44d.2 Slot role and slot input (3-3.5 days)
  - [x] 2.1 `infra/lib/slot-role.ts`: reads only its run's slot input, writes only its output and `slot-models/<app>/<run>/`, denies landing, `ceap`, `models/*` and other units; 43b and 41c rights
  - [x] 2.2 Glue connection on a private subnet with no NAT, VPC endpoints for S3, Glue, S3 Tables and Logs (as built: also Lake Formation and STS)
  - [x] 2.3 Slot input copy in `ceap_slot.run_<id>`: personal columns as `__h` only; for the model slot, test labels dropped; dropped at run end; `infra/lib/slot-states.ts` (as built: in its own table bucket `ceap-<stage>-slot`, one slot run at a time by a stage lock)
  - [x] 2.4 Denial tests: CDK assertions on the policy and the connection; a dev probe app refused on landing, another unit, another model and an outside host
  - _Requirements: 17.5, 17.6_
- [x] 44d.3 The features slot (2-2.5 days)
  - [x] 3.1 Run the app, copy out after checks, judge against the default
  - [x] 3.2 Leak check: 3 cut times in the test window on a 10,000-key entity sample, features before each cut equal to the full run; single-feature AUC guard (as built: the cut runs read every row before the cut; only the comparison is sampled)
  - _Requirements: 17.1, 17.2, 17.4_
- [x] 44d.4 The model slot (1.5-2 days)
  - [x] 4.1 Train and calibration windows with labels, test window without; `trees.json` or scores tables; CEAP joins its kept test labels and computes the gate numbers itself
  - _Requirements: 17.3, 17.4_
- [x] 44d.5 Proof on PaySim: `features-sql` app and `fraud-check-features` (a copy of the Fraud check `features.sql`, the app unchanged) on PaySim fraud, judged against the default; docs 13 (0.5-1.5 days)
  - _Requirements: 18.1-18.5_
