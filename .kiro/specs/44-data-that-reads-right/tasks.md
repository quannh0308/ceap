# Implementation Plan: Data that reads right

Effort is in focused days, as in `docs/04-implementation-plan.md`. All
sizes are estimates. Total: 25.5-34.5 days in four parts. Each part
ships alone and has its own row in the plan. Every task writes its
tests first: the test is in the same commit, and it failed before the
code was written.

Build order: 44a and 44b side by side (44b.1 roles before 44a.3 nouns);
then 44c, which needs 44b's label columns and the 43c sizing of score;
then 44d, which needs a champion from 44c on two non-shop families.
The build starts after 39c1, which owns the heavy steps now.

Heavy work runs on AWS only. No task downloads data to the host or runs
a large local Spark job. Local tests use fixtures of at most a few MB.

Risks that could double a part:

- 44c: history window features over 962,681,221 trips or 24.9M card
  payments may need a shuffle that does not fit 10 workers in the 43c
  timeout. Task 44c.0 measures it on a 10% slice first.
- 44c: the card data is synthetic and its fraud follows scripted
  scenarios; a model may look perfect through a column the leakage list
  misses. The suspected-leakage report (AUC alone above 0.98) is the
  guard, and the proof records it.
- 44a: whole families of up to 20 tables change every page's inputs;
  stored copies of five families keep the change honest, but the Olist
  regression may need more fixes than planned.

## Part 44a: True numbers (4.5-6.5 days)

- [ ] 44a.0 Stored copies (0.5 day)
  - [ ] 0.1 Save the home inputs of Fin, card, PaySim, `nyc_yellow` and Olist from dev as test copies (profiles and mining results only, no rows)
  - [ ] 0.2 The numbers test of Requirement 5.2, failing on today's code
  - _Requirements: 5.2_
- [ ] 44a.1 Whole families (1-1.5 days)
  - [ ] 1.1 `MaxTables` to 20, strongest links kept, left-out tables named
  - [ ] 1.2 `loadFamily` resolves any table to its placement's main table; `fin_loan` opens Fin
  - _Requirements: 1.1-1.3_
- [ ] 44a.2 Family numbers (1.5-2 days)
  - [ ] 2.1 `home.Numbers`: totals, per-table rows and completeness, family date range with the table that sets each end
  - [ ] 2.2 First line, headline, Contains, issues and actions read from it; `dataset` and `of` in the API; `make generate`
  - [ ] 2.3 Union count for multi-column requests, labelled exact or "at least"
  - _Requirements: 2.1-2.4, 3.1-3.3, 3.6, 3.7, 5.1_
- [ ] 44a.3 Words and formats (0.5-1 day)
  - [ ] 3.1 `percent` floor mode and compared-share decimals; thousands separators in mined facts (`profile_facts.go` line 130)
  - [ ] 3.2 "More fixes" uses its table's noun and "of <table>"
  - _Requirements: 3.4, 3.5, 3.8_
- [ ] 44a.4 No false gaps (1-1.5 days)
  - [ ] 4.1 "Not collected before D" from per-partition nulls, and the 1 in 100,000 rule; `nyc_yellow` copy test
  - [ ] 4.2 "Empty means none" proposal and confirm; `''` handling in the not-empty check
  - [ ] 4.3 Pattern check: collapsed letter runs, natural-word columns skipped; `merchant_city` copy test
  - _Requirements: 4.1-4.3_

## Part 44b: Meaning from the data (5-7 days)

- [ ] 44b.0 Read the card, PaySim and Fin label counts per month from the profiles on dev and record them in the design (0.5 day)
- [ ] 44b.1 Table roles (1.5-2 days)
  - [ ] 1.1 Role finder (`entity`, `event`, `link`, `reference`); the `state` match dropped from the status rule
  - [ ] 1.2 Shop roles only when the shop pack is active; `shopActive` false with no pack
  - [ ] 1.3 Row nouns per table, with edit in the table panel
  - _Requirements: 6.1-6.3_
- [ ] 44b.2 Packs from evidence (1-1.5 days)
  - [ ] 2.1 Value evidence in `packs.Suggest`; top two packs offered with reasons when no winner
  - [ ] 2.2 Card roles and a card payment table role in the bank pack
  - _Requirements: 7.1, 7.2_
- [ ] 44b.3 Label columns (1-1.5 days)
  - [ ] 3.1 Label finder at mining time; suggested action and proposal input with counts
  - [ ] 3.2 Leakage list (refused) and suspected leakage (AUC alone above 0.98, on the sample)
  - _Requirements: 8.1-8.4_
- [ ] 44b.4 Next steps and words (1-1.5 days)
  - [ ] 4.1 `next.go` review step only with reviews and delivery; RFM words by pack and entity; shop goals only under the shop pack
  - [ ] 4.2 Brain lists only supported outcomes; card copy test shows no shop word
  - _Requirements: 9.1-9.4_

## Part 44c: Learn any outcome (11-14 days)

- [ ] 44c.0 Gates on dev (1-1.5 days)
  - [ ] 0.1 Window features on a 10% slice of `card_history` and of `nyc_yellow`: time, workers, cost
  - [ ] 0.2 XGBoost on 5,000,000 examples by 200 features in Glue (`learn.py`): memory and time
  - [ ] 0.3 Score rate of the `trees.json` pandas UDF on a 10% slice of `nyc_yellow`
  - [ ] 0.4 Record the answers in the design's "Things to check" table
- [ ] 44c.1 Outcome spec and checks (1.5-2 days)
  - [ ] 1.1 `Outcome.Spec` (`column`, `event`), `Supported()` counts accepted specs; the learn route takes a spec
  - [ ] 1.2 Checks before spend with reasons: columns, grammar, horizon, leakage, 500 train and 100 test positives
  - [ ] 1.3 Proposal card: class balance and positives per window, split dates, leakage, gate, 43b estimate; Accept disabled with a reason
  - _Requirements: 10.1-10.5, 12.6_
- [ ] 44c.2 Default features (2-2.5 days)
  - [ ] 2.1 `brain/generic.py`: row columns, history windows per key, event aggregates at a cutoff; at most 200, list in the recipe
  - [ ] 2.2 Leak test with a future row; linked-table time test
  - _Requirements: 11.1-11.4_
- [ ] 44c.3 Baseline run and gate (2-2.5 days)
  - [ ] 3.1 Rules baseline (card pack rules; strongest category; recency)
  - [ ] 3.2 Stratified sample (all positives up to 1,000,000, negatives capped at 20 times, weights); entity sample for `event`
  - [ ] 3.3 Time split; Glue training on `learn.py` writing `trees.json`; tuning of at most 8 settings
  - [ ] 3.4 `pr_auc` and `recall_at_budget` in `brain/judge.py` with bootstrap bounds; the rare-outcome rule; accuracy never a gate
  - _Requirements: 12.1-12.8_
- [ ] 44c.4 Continuous pipeline and model card (2-2.5 days)
  - [ ] 4.1 Score job on every new version or append run, sized and gated; alert flag at the budget
  - [ ] 4.2 40b drift on each scored version; weekly and drift-triggered challenger by the same gate
  - [ ] 4.3 Model card on the brain page
  - _Requirements: 13.1-13.4_
- [ ] 44c.5 Fraud check app (1-1.5 days)
  - [ ] 5.1 `rank.model: outcome:<name>`; `fraud-risk` as an alias of the PaySim outcome
  - [ ] 5.2 `features.sql` moved to a features slot folder; "Hold risky payments" next action after a pass
  - _Requirements: 14.1-14.3_
- [ ] 44c.6 Proof and docs (1-1.5 days)
  - [ ] 6.1 Card fraud from the suggested action; Fin loan default; PaySim fraud with Fraud check ranking; second card version scored with no person action
  - [ ] 6.2 `nyc_yellow` tip outcome: sample train, score all 962,681,221 trips; time and cost in doc 10
  - [ ] 6.3 Docs 12, 13; `make check` green
  - _Requirements: 15.1-15.5, 18.1_

## Part 44d: Stage slots (5-7 days; after 44c has two champions)

- [ ] 44d.1 Manifest `provides.stages`, validation and the catalog (1-1.5 days)
  - _Requirements: 16.1-16.3_
- [ ] 44d.2 The features slot: run the app job, leak check on its output, judge against the default (1.5-2 days)
  - _Requirements: 17.1, 17.3_
- [ ] 44d.3 The model slot: `trees.json` or scores tables; CEAP computes the gate numbers itself (1.5-2 days)
  - _Requirements: 17.2, 17.3_
- [ ] 44d.4 Roles and rights: job role, unit rights, gate, hashes only (0.5 day)
  - _Requirements: 17.4_
- [ ] 44d.5 Proof: `features-sql` app and the Fraud check features on card fraud, judged against the default; docs 13 (0.5-1 day)
  - _Requirements: 18.1-18.4_
