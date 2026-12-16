# Implementation Plan: Scientist workbench

Effort is in focused days, as in `docs/04-implementation-plan.md`. All
sizes are estimates. Total: 25-29 days in four parts. Each part ships
alone and has its own row in the plan. Every task writes its tests
first: the test is in the same commit, and it failed before the code
was written.

Build order: 40a, then 40d, then 40b, then 40c.

Start rules:

- 40a starts after milestone 37 task 5 and 39a groups 4 to 6 are on
  `develop`, because it edits the shared files in the overlap table
  (design, Files and overlap). Tasks 40a.1 to 40a.3 touch no shared file
  and can start now.
- 40d starts after 40a. Its portfolio ships without health columns.
- 40b starts after 40a (it needs pins). It adds the portfolio health
  columns.
- 40c starts after 40b. It ships slice error analysis (40c.1) first,
  then the ladder.

Risks that could double a part:

- 40b: the monitor may not fit one Glue run per family when a family
  has several large tables, and 500 permutation draws per feature may be
  slow. Task 40b.2.5 measures both on Olist before the job is wired.
- 40a.4: some numbers may have no clear source job. Each one found is
  listed and gets a `derived` pin or is removed from the page.

## Part 40a: Pipeline view, lineage and the new menu (6-7 days)

- [x] 40a.0 Contract (0.5 day; after 39a group 4)
  - [x] 0.1 `{value, pin}` value shape; `Pipeline`, `Step`, `Capability`, `Pin` with kinds `sql`, `job`, `derived`, `Lineage`, `SearchHit`; routes; MCP `get_pipeline`; `make generate`
  - _Requirements: 1.6, 2.1_

- [ ] 40a.1 Pins (1.5 days; starts now)
  - [x] 1.1 Test first: the hash of each kind; a second write of one pin fails; a result over 32 KB goes to S3 with its key, size and row count
  - [x] 1.2 Test first: SQL that selects a 39a personal column outside an aggregate is refused; SQL with `now()`, `current_date`, `current_timestamp`, `rand()` or `random()` is refused
  - [ ] 1.3 `pin.Run`, `pin.Job`, `pin.Derived`, `pin.Read`; `pin.Run` sets the existing `Evidence` and `SQL` fields of home to the pin id (built: the four functions; not done: home keeps `Evidence` and `SQL`, see 4.3)
  - [x] 1.4 Test first: rerun refuses a write statement and reads `FOR VERSION AS OF` each snapshot; `same` when the result matches; no job or table property expires snapshots
  - _Requirements: 2.1-2.6_

- [x] 40a.2 Step table and run states (1 day; starts now)
  - [x] 2.1 Test first: one case per step and per run state on the Olist and PaySim fixtures; PaySim shows `via` and refused outcomes as their own count; a `missing` or `partial` row that names a built milestone fails
  - [x] 2.2 `pipeline/steps.go` with the 13 rows of the design; `pipeline.Read(family)` with counts as pins; `GET /about/capabilities`
  - _Requirements: 1.2-1.7_

- [x] 40a.3 Lineage (0.5 day; starts now)
  - [x] 3.1 Test first: lineage from a stored recipe and the "Used by" actions; a version with no recipe gives a source node "not recorded"
  - _Requirements: 2.7_

- [x] 40a.4 API and pins in the feed (2 days; after 40a.0)
  - [x] 4.1 Handlers, routes, IAM
  - [x] 4.2 Test first: every number on home, products, customers, facts and readouts carries a pin; `job` pins for profile, checks, rollup, brain and train outputs; `derived` pins for Go arithmetic
  - [x] 4.3 Writers in those places; a list of numbers with no source, each given a `derived` pin or removed
  - Done in 40d: Products filter counts and rows, every Customers number (one pin of the customers query), each mined fact (a `job` pin with its SQL) and the readout uplift and arm counts carry pins. A number a query makes is a `sql` pin where the pin rules allow it (table rows, the products count, action counts with read-only evidence SQL); the customers query names a personal column, so it stays a `job` pin that keeps its SQL. Home and Pipeline show the same pin for the same number.
  - Built in 40a: every pipeline count (`job` and `derived` pins), the data home headline numbers and every suggested action count (`job` pins with the evidence SQL in `params`). Not yet pinned: the Products and Customers pages, the mined facts and the readouts. `pin.Run` is built and tested but no page runs SQL through it yet; the home keeps its `Evidence` and `SQL` fields, and the pin id rides in the new `pin` and `evidencePin` fields.
  - _Requirements: 1.6, 2.1_

- [x] 40a.5 Web (1-1.5 days; after 40a.4)
  - [x] 5.1 Test first: six rail places with badges, bottom bar with More at 390 px, `/models` opens the portfolio and `/settings/models` redirects to it, Go to search with `/` and Ctrl+K
  - [x] 5.2 Test first: Pipeline cards with the run state edge and its text label, counts, links; no capability chip or milestone on a card; the What CEAP can do fold and Settings > About; one column at 390 px
  - [x] 5.3 Test first: Leader Home leads with the meaning line and 4 pinned headline numbers; Scientist Home shows run states only
  - [x] 5.4 Source panel per pin kind, Lineage strip, View as switch
  - _Requirements: 1.1-1.8, 2.5, 2.7, 2.8, 3.1-3.6_

- [ ] 40a.6 Proof and docs (0.5 day)
  - [ ] 6.1 Olist and PaySim pipelines on dev; numbers in `docs/12-real-data.md`; no-context review (done: both pipelines on dev and the numbers in doc 12; left: the no-context review)
  - [x] 6.2 Doc 13 (after the milestone 37 lines): loop 1, loop 2, EDA, run state, capability state, pin, pin placeholder, lineage; docs 02, 04, 06, README; `make check` green
  - _Requirements: 13.1, 13.3, 13.4_

## Part 40d: Memos, reports, portfolio and audit trail (6-7 days)

- [x] 40d.0 Contract (0.5 day)
  - [x] 0.1 `Memo`, `Report`, `Block`, `PortfolioRow` (no health yet), `AuditEntry`; routes; MCP `get_memo`, `list_audit`, `list_models`; `make generate`
  - _Requirements: 9.1, 10.2, 11.1, 12.2_

- [x] 40d.1 Audit trail (1.5 days; first, so later tasks write to it)
  - [x] 1.1 Test first: write-once key; no update or delete route; infra test that the API role has no `UpdateItem` or `DeleteItem` on `AUDIT#`
  - [x] 1.2 Test first: `audit-archive.ts` stream to an S3 bucket with Object Lock (governance, 400 days); an entry lands in S3
  - [x] 1.3 Writers in proposal decisions, action start, run approval, champion changes, memo share, export and decision, report export (no action stop route exists yet; a stop writes its entry when one is added)
  - [x] 1.4 `auditcopy` one-time copy, marked "from before the audit trail"; What happened after at read time, worded "before and after, not a test", outcomes only for an action with no holdout
  - _Requirements: 12.1-12.5_

- [x] 40d.2 Memo (2 days)
  - [x] 2.1 Test first: six parts in order from a fixture proposal; the readout replaces the range when one exists
  - [x] 2.2 Test first: model text with `{pin:<id>}` is filled; text with any digit falls back; an unknown pin id falls back; swapped AUC digits fall back; the call goes through the guarded client
  - [x] 2.3 Test first: the predictive interval for 52 records at 5,570 of 9,315 gives about 24 to 38 (seed 7); "likely too high" with the reason when the band is in Known limits
  - [x] 2.4 Frozen pins, Refresh with the changed numbers; print CSS fits one page
  - _Requirements: 9.1-9.7_

- [x] 40d.3 Reports (1 day)
  - [x] 3.1 Test first: block order, edit and remove; typed numbers marked; worded text follows the memo placeholder rule; layout hints kept
  - [x] 3.2 Pin to report on charts and number chips; Export PDF with the pin footer
  - _Requirements: 10.1-10.5_

- [x] 40d.4 Portfolio without health (1 day)
  - [x] 4.1 Test first: one row per model of both paths; the verdict sentence per case; trust flags for failed checks and simulated labels; at stake as expected outcomes per week (a `derived` pin), 0 with the reason for a blocked action, "None: no action uses it"
  - [x] 4.2 Models page; Settings > Models moves here
  - _Requirements: 11.1-11.4_

- [x] 40d.5 Proof and docs (0.5 day)
  - [x] 5.1 On dev: a memo for the Olist bad-review goal with its predictive interval, a report with 4 pinned blocks exported to PDF, the portfolio with all Olist models and `response-propensity`, the audit trail after one accept and its S3 copy
  - [x] 5.2 Doc 13: decision memo, predictive interval, report, model portfolio, at stake, audit trail; docs 02, 04, 06, README; a short note on how slide export would read the report format; `make check` green
  - _Requirements: 13.1, 13.3, 13.4_

## Part 40b: Model health and shadow inference (7-8 days)

- [x] 40b.0 Contract and event (1 day)
  - [x] 0.1 `ModelRef`, `Health`, `FeatureDrift` with KS, null quantiles and missing share, `Skew`, `ShadowPoint`, `LabelDelay`; health fields on `PortfolioRow`; routes; MCP `get_model_health`; `make generate`
  - [x] 0.2 Infra test first: the ingest workflow sends `DatasetReady` after `MarkReady`, with its IAM
  - _Requirements: 4.4, 6.2_

- [x] 40b.1 Reference, skew and `PREV#` (1.5 days)
  - [x] 1.1 Test first: the feature kinds table; bins of a known sample with duplicate edges removed; count bins 0 to 5 and "6 or more"; top 20 raw values plus other
  - [x] 1.2 Test first: the reference is built from `build_scoring` on the training version, not from the train split; skew is stored once; the KS sample goes to S3
  - [x] 1.3 Test first: `settle_champion` writes `PREV#` on each pointer move
  - [x] 1.4 `monitor.build_reference` called from `brain/job.py` and `train/job.py`; `REF#` record
  - _Requirements: 4.1-4.3, 5.1_

- [x] 40b.2 Monitor job (2-2.5 days)
  - [x] 2.1 Test first: PSI of equal samples is 0; PSI of a known shift; empty bin floor; KS of a known shift; KS skipped on count and categorical features; a new category does not move other values
  - [x] 2.2 Test first: n = 52 with no shift gives "too few records"; n = 5,000 with no shift flags nothing; a point-mass count feature is not flagged; a missing share move of 11 points flags `drifted`
  - [x] 2.3 Test first: concept drift by the bootstrapped difference; "not measured yet" after a relearn; 2 versions in a row before `attention`; one `ModelDrifted` per state change
  - [x] 2.4 `jobs/glue/monitor.py`, `HEALTH#` and `HEALTHSTATE#` records; the response model path writes the same record from `score/online.py`
  - [x] 2.5 Measure the run time and cost on Olist, with the 500 permutation draws, before wiring the gate
  - _Requirements: 4.4-4.11_

- [x] 40b.3 Gate and shadow inference (1 day)
  - [x] 3.1 Infra test first: `monitor-job.ts` with the `DatasetReady` rule, the gate Lambda, the 15-minute quiet time and the caps (2 runs a day, $5.00 a month); a capped run starts no Glue job; no action role and no program SQL reads `shadow_*`
  - [x] 3.2 Test first: challenger choice (`PREV#`, else newest passed non-champion, else none); band rate in the champion column when the rule decides
  - [x] 3.3 Shadow table per family and outcome; champion vs challenger points on new labels, compared only with each other
  - _Requirements: 5.2-5.6_

- [x] 40b.4 API and web (1-1.5 days)
  - [x] 4.1 `GET /models` health fields, `/models/{ref}/health`, `/models/{ref}/drift`
  - [x] 4.2 Test first: verdict first; five loop 2 cards; drift bars sorted with the 0.1 and 0.2 lines and the null quantile tick; prediction drift bins; skew panel; labels panel; champion vs challenger chart; "Too few records" and "Not monitored yet" states; links to and from What CEAP learned
  - [x] 4.3 Portfolio health column
  - _Requirements: 6.1-6.6, 11.3_

- [x] 40b.5 Proof and docs (0.5-1 day)
  - [x] 5.1 Olist March to August 2018 as 6 versions plus one planted-shift version on dev: drift per version (no feature flagged on the real months is the expected result), the planted feature flagged, shadow points, label delay for repurchase; measured cost per run
  - [x] 5.2 Doc 13: covariate shift (PSI and KS show only the change of the features), KS, null quantile, reference distribution, training-serving skew as measured, prediction drift, concept drift, label delay, shadow inference, challenger; move the PSI pointer to `score/online.py`; remove "No drift check on the brain path" from Known limits; docs 02, 04, 06, 12; `make check` green
  - _Requirements: 13.1-13.4_

## Part 40c: Slice error analysis, then the remedy ladder (6-7 days)

- [x] 40c.0 Contract (0.5 day)
  - [x] 0.1 `Slice`, `Gaps`, `Remedy` (rung, path, reason, gate, cost, mode), roll back; routes; `make generate` (as built: `ModelGaps`, `GapSlice`, `DriftImpact`, `ModelRemedy`, `RemedyRung`, `RemedyEvent`, MCP `get_model_gaps`)
  - _Requirements: 7.7, 8.2_

- [x] 40c.1 Slice error analysis (1.5 days; ships first)
  - [x] 1.1 Test first: excess log loss against the slice constant; a slice at base rate 0.5 with a perfect model is not ranked high; error shares sum to 1 within a feature with "other"
  - [x] 1.2 Test first: rank on half A, confirm the top 10 on half B at 99.5% with 2,000 draws; a planted bad slice is confirmed; 100 null slices confirm none; slices under 200 examples or 20 positives are counted as too small; test set used and named when no new labels exist
  - [x] 1.3 Drift impact per feature above the null quantile; `GAPS#` record; run from the monitor on drift; the Where the error comes from page (RFM segments are not sliced yet; see design, as built)
  - _Requirements: 7.1-7.7_

- [x] 40c.2 Ladder decision (1 day)
  - [x] 2.1 Test first: a decision table with one case per trigger and per path; the lowest rung wins; rung 1 never on the response model path or when the rule decides; rung 0 runs in `propose`; `off` runs nothing; caps and one retrain a week turn a run into a proposal
  - [x] 2.2 `remedy.Decide` in `services/internal/models/remedy/ladder.go`
  - _Requirements: 8.2, 8.3, 8.5, 8.6_

- [ ] 40c.3 Gates and the weekly relearn as rung 3 (1.5-2 days)
  - [x] 3.1 Test first: rung 1 fits on the oldest 70% and must beat the current map on the newest 30%; rung 2 picks on the oldest 70% and judges on the newest 30% with lower bound at least 0
  - [x] 3.2 Test first: the retrain test split shares no example with the train window or the replay sample; the replay sample comes only from before the window
  - [x] 3.3 Test first: the weekly job asks `Decide` for outcomes with a champion; `propose` makes a proposal and keeps the champion; `auto` moves the pointer and writes `PREV#`; an outcome with no champion promotes by the bar as today
  - [ ] 3.4 Rungs 0, 1 and 2 in the brain job; rung 3 as a train with `window` and `replayShare` in the recipe on both paths (as built: the gates of rungs 0 to 2 run in the monitor job and the learn run applies their override; rung 3 is built on the brain path only, the response model path is not yet)
  - _Requirements: 8.1, 8.4, 8.7_

- [x] 40c.4 Roll back and proposals (0.5-1 day)
  - [x] 4.1 Test first: roll back moves the pointer, writes `PREV#` and an audit entry; the automatic roll back by the rung's own metric after 500 labelled shadow records within 3 versions; "Not judged yet" below that; no automatic roll back for repurchase
  - [x] 4.2 Rungs 4 and 5 make a proposal with the slice evidence
  - _Requirements: 8.8-8.10_

- [x] 40c.5 Web (0.5-1 day)
  - [x] 5.1 Remedies: the ladder with the rungs that apply on this path, the current rung, each gate result, costs against caps, mode switch, Roll back
  - _Requirements: 8.5, 8.7_

- [x] 40c.6 Proof and docs (0.5 day)
  - [x] 6.1 Olist replayed versions on dev: slice error analysis on the planted version names the planted state; one rung 3 proposal from the weekly relearn with its gate result; one automatic rung in `auto` within its cap
  - [x] 6.2 Doc 13: slice, excess log loss, slice error analysis, remedy ladder, rung gate, replay (training); docs 02, 04, 06, 12; `make check` green
  - _Requirements: 13.1-13.4_
