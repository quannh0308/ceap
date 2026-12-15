# Implementation Plan: Scientist workbench

Effort is in focused days, as in `docs/04-implementation-plan.md`.
Total: 19-23 days in four parts. Each part ships alone and has its own
row in the plan. Every task writes its tests first: the test is in the
same commit, and it failed before the code was written.

Start rules:

- 40a starts after milestone 37 task 5 and 39a groups 4 to 6 are on
  `develop`, because it edits the shared files in the overlap table
  (design, Files and overlap). Tasks 40a.1 to 40a.3 touch no shared file
  and can start now.
- 40b starts after 40a. 40c starts after 40b. 40d starts after 40a; its
  model health parts wait for 40b.

One risk could double 40b: the monitor may not fit one Glue run per
family when a family has several large tables. Task 40b.2 measures the
run time on Olist first.

## Part 40a: Pipeline view, lineage and the new menu (4-5 days)

- [ ] 40a.0 Contract (0.5 day; after 39a group 4)
  - [ ] 0.1 `{value, pin}` value shape; `Pipeline`, `Step`, `Pin`, `Lineage`, `SearchHit`; routes; MCP `get_pipeline`; `make generate`
  - _Requirements: 1.5, 2.1_

- [ ] 40a.1 Pins (1 day; starts now)
  - [ ] 1.1 Test first: the hash covers SQL, versions and snapshots; a second write of one pin fails; the result keeps 100 rows and the row count
  - [ ] 1.2 `pin.Run` and `pin.Read`; the `job` pin kind with run id and recipe id
  - [ ] 1.3 Test first: rerun refuses a write statement and reads `FOR VERSION AS OF` each snapshot; `same` when the result matches
  - _Requirements: 2.1-2.3_

- [ ] 40a.2 Step table and run states (1 day; starts now)
  - [ ] 2.1 Test first: one case per step and per run state on the Olist and PaySim fixtures; a `missing` row that names a built milestone fails
  - [ ] 2.2 `pipeline/steps.go` with the 13 rows of the design; `pipeline.Read(family)` with counts as pins
  - _Requirements: 1.2-1.5_

- [ ] 40a.3 Lineage (0.5 day; starts now)
  - [ ] 3.1 Test first: lineage from a stored recipe and the "Used by" actions; a version with no recipe gives a source node "not recorded"
  - _Requirements: 2.4_

- [ ] 40a.4 API and pins in the feed (0.5-1 day; after 40a.0)
  - [ ] 4.1 Handlers, routes, IAM; home, products, customers, facts and readouts write pins
  - _Requirements: 1.5, 2.1_

- [ ] 40a.5 Web (1-1.5 days; after 40a.4)
  - [ ] 5.1 Test first: six rail places with badges, bottom bar with More at 390 px, `/settings/models` redirect, Go to search with `/` and Ctrl+K
  - [ ] 5.2 Test first: Pipeline cards with edge colour and its text label, counts, links, the missing milestone line; one column at 390 px
  - [ ] 5.3 Source panel, Lineage strip, View as switch on Home
  - _Requirements: 1.1-1.6, 2.3-2.5, 3.1-3.6_

- [ ] 40a.6 Proof and docs (0.5 day)
  - [ ] 6.1 Olist and PaySim pipelines on dev; numbers in `docs/12-real-data.md`; no-context review
  - [ ] 6.2 Doc 13: loop 1, loop 2, EDA, capability state, run state, pin, lineage; docs 02, 04, 06, README; `make check` green
  - _Requirements: 13.1-13.3_

## Part 40b: Model health and shadow inference (5-6 days)

- [ ] 40b.0 Contract (0.5 day)
  - [ ] 0.1 `ModelRef`, `Health`, `FeatureDrift` with KS and missing share, `ShadowPoint`, `LabelDelay`; routes; MCP `get_model_health`, `list_models`; `make generate`
  - _Requirements: 4.2, 6.2_

- [ ] 40b.1 Reference distributions (1 day)
  - [ ] 1.1 Test first: bins of a known sample; top 20 plus other; a saved train sample of at most 20,000 rows
  - [ ] 1.2 `monitor.build_reference` called from `brain/job.py` and `train/job.py`; `REF#` record
  - _Requirements: 4.1_

- [ ] 40b.2 Monitor job (1.5-2 days)
  - [ ] 2.1 Test first: PSI of equal samples is 0; PSI of a known shift; empty bin floor; KS of a known shift; missing share move flags `drifted`
  - [ ] 2.2 Test first: new labels after the test set end; concept drift when the AUC interval is below the test-set interval; label delay counts
  - [ ] 2.3 `jobs/glue/monitor.py`, `HEALTH#` record, `ModelDrifted` on the bus; the response model path writes the same record
  - [ ] 2.4 Measure the run time and cost on Olist before 2.5
  - _Requirements: 4.2-4.7_

- [ ] 40b.3 Shadow inference (1 day)
  - [ ] 3.1 Test first: challenger choice (newest passed, not champion); band rate in the champion column when the rule decides; the cap skips shadow scoring
  - [ ] 3.2 Shadow table per family and outcome; champion vs challenger points on new labels
  - [ ] 3.3 Infra test first: no action role and no program SQL reads `shadow_*`; `monitor-job.ts` with the `DatasetReady` rule and the 15-minute quiet time
  - _Requirements: 5.1-5.5_

- [ ] 40b.4 API and web (1 day)
  - [ ] 4.1 `GET /models`, `/models/{ref}/health`, `/models/{ref}/drift`
  - [ ] 4.2 Test first: five loop 2 cards; drift bars sorted with the 0.1 and 0.2 lines; prediction drift bins; labels panel; champion vs challenger chart; "Not monitored yet" state; links to and from What CEAP learned
  - _Requirements: 6.1-6.5_

- [ ] 40b.5 Proof and docs (0.5-1 day)
  - [ ] 5.1 Olist with 6 replayed monthly versions on dev: drift per version, shadow points, label delay for repurchase; measured cost per run
  - [ ] 5.2 Doc 13: covariate shift, KS, prediction drift, concept drift, label delay, reference distribution, shadow inference; remove "No drift check on the brain path" from Known limits; docs 02, 04, 06, 12; `make check` green
  - _Requirements: 13.1-13.3_

## Part 40c: Slice error analysis and the remedy ladder (5-6 days)

- [ ] 40c.0 Contract (0.5 day)
  - [ ] 0.1 `Slice`, `Gaps`, `Remedy` (rung, reason, gate, cost, mode), roll back; routes; `make generate`
  - _Requirements: 7.6, 8.1_

- [ ] 40c.1 Slice error analysis (1.5 days)
  - [ ] 1.1 Test first: error shares sum to 1; a planted bad slice ranks first; slices under 200 examples or 20 positives are counted as too small; test set used and named when no new labels exist
  - [ ] 1.2 Drift impact per feature; `GAPS#` record; run from the monitor on drift
  - _Requirements: 7.1-7.5_

- [ ] 40c.2 Ladder decision and gates (1.5 days)
  - [ ] 2.1 Test first: a decision table with one case per trigger, the lowest rung wins, mode `off` and `propose` never run, caps and one retrain a week turn a run into a proposal
  - [ ] 2.2 Test first: each rung gate on fixtures; recalibrate fits on the oldest 70% and judges on the newest 30%
  - [ ] 2.3 `remedy.Decide`; rungs 1 and 2 in the brain job; rung 3 as a train with `window` and `replayShare` in the recipe
  - _Requirements: 8.1-8.4_

- [ ] 40c.3 Roll back and proposals (0.5-1 day)
  - [ ] 3.1 Test first: roll back moves the pointer and writes an audit entry; the 14-day automatic roll back on the shadow comparison
  - [ ] 3.2 Rungs 4 and 5 make a proposal with the slice evidence
  - _Requirements: 8.5-8.7_

- [ ] 40c.4 Web (1 day)
  - [ ] 4.1 Where the error comes from: top 5 slices and features with intervals and pins
  - [ ] 4.2 Remedies: the ladder with the current rung, each gate result, costs against caps, mode switch, Roll back
  - _Requirements: 7.6, 8.3, 8.5_

- [ ] 40c.5 Proof and docs (0.5 day)
  - [ ] 5.1 Olist replayed versions on dev: one recalibrate and one retrain proposal with gate results; one automatic rung in `auto` within its cap
  - [ ] 5.2 Doc 13: slice, slice error analysis, remedy ladder, rung gate, replay (training); docs 02, 04, 06, 12; `make check` green
  - _Requirements: 13.1-13.3_

## Part 40d: Memos, reports, portfolio and audit trail (5-6 days)

- [ ] 40d.0 Contract (0.5 day)
  - [ ] 0.1 `Memo`, `Report`, `Block`, `PortfolioRow`, `AuditEntry`; routes; MCP `get_memo`, `list_audit`; `make generate`
  - _Requirements: 9.1, 10.2, 11.1, 12.2_

- [ ] 40d.1 Audit trail (1 day; first, so later tasks write to it)
  - [ ] 1.1 Test first: write-once key, no update or delete route, infra test that the API role cannot delete `AUDIT#` items
  - [ ] 1.2 Writers in proposal decisions, action start and stop, run approval, registry changes, remedy rungs, memo share and export
  - [ ] 1.3 `auditcopy` one-time copy, marked "from before the audit trail"; What happened after at read time
  - _Requirements: 12.1-12.5_

- [ ] 40d.2 Memo (1.5 days)
  - [ ] 2.1 Test first: six parts in order from a fixture proposal; text with a number not in the pins falls back to CEAP's text; the Wilson range from the reliability bins; the readout replaces the range when one exists
  - [ ] 2.2 Frozen pins, Refresh with the changed numbers; print CSS fits one page
  - _Requirements: 9.1-9.6_

- [ ] 40d.3 Reports (1 day)
  - [ ] 3.1 Test first: block order, edit and remove; typed numbers marked; the number guard on worded text; layout hints kept
  - [ ] 3.2 Pin to report on charts and number chips; Export PDF with the pin footer
  - _Requirements: 10.1-10.5_

- [ ] 40d.4 Portfolio (1 day; health columns after 40b)
  - [ ] 4.1 Test first: one row per model of both paths; health rules; trust flags for failed checks and simulated labels; at stake from expected outcomes per week
  - [ ] 4.2 Models page; Settings > Models moves here
  - _Requirements: 11.1-11.4_

- [ ] 40d.5 Proof and docs (0.5-1 day)
  - [ ] 5.1 On dev: a memo for the Olist bad-review goal, a report with 4 pinned blocks exported to PDF, the portfolio with all Olist models and `response-propensity`, the audit trail after one accept
  - [ ] 5.2 Doc 13: decision memo, report, model portfolio, at stake, audit trail; docs 02, 04, 06, README; a short note on how slide export would read the report format; `make check` green
  - _Requirements: 13.1-13.3_
