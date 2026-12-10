# Requirements Document

## Introduction

After this milestone, a user can read a holdout readout for each program:
how many gaps closed in the treated arm, how many closed in the holdout, the
lift with a 95% confidence interval, asks per 1,000, auto-fill accuracy on
masked rows and budget use. CEAP assigns a fixed share of subjects to the
holdout before choosing actions, measures one outcome per gap each day, and
replays answers for review request, where the data has no real holdout.
Catalog fill and review request then pass Gate A. Model lift in the readout
is out of scope and comes in milestone 10; fraud loss comes in milestone 11.

## Glossary

- **Arm:** `treated` or `holdout`. Every eligible gap of a live run is in
  exactly one arm, decided by its subject.
- **Outcome:** one row per run and gap that says whether the program's
  success metric was met, and whether the row is final.
- **Window:** the days after an action, or after a held-out gap was found,
  in which an outcome can still change: 14 for `answered`, 7 for
  `description_present_and_correct`.
- **Lift:** the treated success rate minus the holdout success rate.
- **Replay:** simulated answers drawn from a response model fitted on the
  dataset, used when the data has no real holdout.
- **Readout:** the per-program summary that `GET /programs/{id}/readout`
  returns.

## Requirements

### Requirement 1: Assign the holdout

**User Story:** As a program owner, I want a stable share of subjects left
untouched, so that I can compare against doing nothing.

#### Acceptance Criteria

1. WHEN a live run reaches the choose step, THE System SHALL assign each
   eligible gap to an arm from the first 8 bytes of
   SHA-256 of `holdout|<program>|<subject>`, taken modulo 10,000, in the
   holdout when the value is below `holdout * 10,000`.
2. THE System SHALL give a subject the same arm in every run and every
   program version with the same `holdout` share.
3. WHEN a gap is in the holdout, THE System SHALL write an `actions` row with
   kind `none`, status `held_out` and arm `holdout`, and SHALL NOT choose,
   arbitrate, execute or use any budget for it.
4. THE System SHALL write arm `treated` on every other `actions` row of a
   live run, including rows with status `deferred` or kind `none`.
5. WHEN `ActionsChosen` is emitted for a live run, THE System SHALL include
   the counts `treated` and `holdout`.

### Requirement 2: Measure outcomes per gap

**User Story:** As a program owner, I want each gap's result measured the
same way in both arms, so that the comparison is fair.

#### Acceptance Criteria

1. WHEN the outcomes job runs for a program, THE System SHALL write one row
   per live run and gap to the Iceberg table `outcomes`, replacing the rows
   of the same run and gap from earlier days.
2. WHEN the metric is `answered`, THE System SHALL set success true if an
   `answer` result for the gap's action, or for its subject in the holdout,
   was captured within 14 days.
3. WHEN the metric is `description_present_and_correct`, THE System SHALL set
   success true if an executed fill, an answer or a newer dataset row gives
   the subject a description within 7 days, and record `closed_by` as `fill`,
   `answer` or `organic`.
4. THE System SHALL set `final` true only when the window has ended on or
   before the job's `--as-of` day, which defaults to the current UTC date.
5. THE System SHALL run the outcomes job daily at 02:00 UTC for every program
   with a live run in the last 30 days.
6. IF the success metric has no implementation yet, THEN THE System SHALL
   skip the program and log `metric_not_supported` with the metric name.

### Requirement 3: Replay answers when there is no real holdout

**User Story:** As a maintainer, I want answers simulated from the data for
review request, so that the readout can show a lift on Olist.

#### Acceptance Criteria

1. WHEN the Ask executor config has `replay.enabled` true, THE System SHALL
   record each allowed ask as `executed` with channel `replay` and send no
   message.
2. THE System SHALL fit the replay model as a logistic regression on the
   delivery delay, with the label "the order has a review", on the earliest 80%
   of orders by purchase date, and SHALL report its AUC on the latest 20%.
3. WHEN the replay job runs, THE System SHALL draw each answer from the model
   with a seed derived from the gap id, for treated asks at probability p and
   for held-out gaps at p times `replay.organicFactor` (default 0.1).
4. THE System SHALL write replayed answers to `results` with source `replay`
   and mark the outcomes `replayed` true.
5. THE System SHALL give the same replayed answers for the same inputs on
   every rerun.

### Requirement 4: Read the program readout

**User Story:** As a program owner, I want one readout per program, so that
I can see whether the program closes more gaps than doing nothing.

#### Acceptance Criteria

1. WHEN `GET /programs/{id}/readout` is called, THE System SHALL return per
   arm the final outcome count, the successes and the success rate, over
   runs whose run day is in `from` to `to` (default the last 28 days).
2. THE System SHALL return the lift and its 95% confidence interval from the
   normal approximation for a difference of two proportions.
3. IF either arm has fewer than 30 final outcomes, THEN THE System SHALL
   return status 200 with `status: insufficient_data` and no lift.
4. WHEN any outcome in the window is replayed, THE System SHALL return
   `replayed: true`, the replay AUC and the organic factor.
5. IF the program does not exist, THEN THE System SHALL return status 404
   with code `program_not_found`; IF Athena does not answer within 25 s,
   THEN status 503 with code `readout_pending` and `Retry-After: 10`.
6. THE System SHALL compare arms by intention to treat: deferred and
   kind-`none` gaps stay in the treated arm.

### Requirement 5: Show what the actions did

**User Story:** As a program owner, I want the readout to show cost and
quality next to the lift, so that I can judge the price of the gain.

#### Acceptance Criteria

1. THE System SHALL return per action kind the executed count, the success
   rate and, for `ask`, answers per 1,000 executed asks.
2. WHEN the program has `auto_fill`, THE System SHALL return the masked
   accuracy from milestone 6 and an expected correct rate that counts each
   fill closure at that accuracy.
3. THE System SHALL return the asks used and deferred per budget key, and the
   target and actual holdout share.
4. IF the actual holdout share differs from the target by more than 1 point
   with at least 100,000 subjects, THEN THE System SHALL add the warning
   `holdout_drift`.

### Requirement 6: Read the readout from the CLI

**User Story:** As a developer, I want the readout in my terminal and in CI,
so that I can check a program without the GUI.

#### Acceptance Criteria

1. WHEN `ceap readout <program> [--from d] [--to d]` runs, THE System SHALL
   print the arms, the lift with its interval, the per-kind lines and any
   warnings as text lines.
2. WHEN `--json` is set, THE System SHALL print the API response unchanged.
3. WHEN the status is `insufficient_data`, THE System SHALL exit with code 2.

### Requirement 7: Tests and quality gates

**User Story:** As the maintainer, I want this milestone covered by tests and
lint, so that every lift CEAP shows can be trusted.

#### Acceptance Criteria

1. THE System SHALL have unit tests for holdout assignment, the outcome join
   per metric, the replay model and draws, the readout queries and maths,
   the handler, the CLI and the CDK resources added here.
2. THE System SHALL have the property test "holdout share stays within 1
   point of target": for any program id, any share from 0.01 to 0.5 and any
   100,000 or more distinct subjects, the holdout share is within 0.01.
3. THE System SHALL have property tests for one outcome row per run and gap,
   for no budget use on held-out gaps, and for replay determinism.
4. THE System SHALL keep line coverage at 80% or more for `services/internal`
   and `jobs/src`, and pass `golangci-lint` and `ruff` with nesting of 4 or
   less.
5. WHEN `make smoke STAGE=dev SCENARIO=readout` runs, THE System SHALL run
   catalog fill and review request on the fixtures, run the outcomes job with
   `--as-of` 15 days after the run day, and get a readout for both, with
   `status: ok` for review request.
