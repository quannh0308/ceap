# Requirements Document

## Introduction

After this milestone, a user can run the fraud check program on PaySim data.
CEAP scores each payment, holds the risky ones, and asks the account holder
to confirm. A held payment stays held until a result comes back: a
confirmation, a denial or a timeout. Scoring runs online in the Go scorer
Lambda for single payments and in batch for daily files. The readout
compares fraud loss and the hold rate on good payments against the holdout.
Out of scope: Fix, Route and Enrich, payment history features, and a Rust
scorer.

## Glossary

- **Hold:** an action that marks a payment as stopped while its gap is open.
  The customer's system reads the decision and stops the payment.
- **Release:** the end of a hold, after a result allows the payment.
- **Account holder:** the person who owns the paying account and can
  confirm or deny a held payment.
- **Online check:** one synchronous scoring call for one payment.
- **Friction rate:** held payments that turn out to be good, per 1,000
  payments.
- **Loss:** the sum of fraud amounts that were not held, per 1,000
  payments.

## Requirements

### Requirement 1: Define the fraud check program

**User Story:** As a risk owner, I want a fraud program in plain YAML, so
that I can tune thresholds and budgets without code.

#### Acceptance Criteria

1. THE System SHALL ship `programs/fraud-check/program.yaml` and
   `gaps.sql` with subject `transaction_id` on dataset `paysim` (Iceberg
   table `ds_paysim`).
2. THE System SHALL accept a `hold` action with the fields `min_score`,
   `max_hold_hours`, `on_timeout` (`keep_held` or `release`) and
   `on_error` (`allow` or `hold`).
3. IF `min_score` is outside 0 to 1 or `max_hold_hours` is outside 1 to
   168, THEN THE System SHALL reject the spec with status 400 and code
   `invalid_program`, like every other rule problem.
4. THE System SHALL declare `rank.model: fraud-risk` with label `is_fraud`,
   trained by the milestone 10 workflow.

### Requirement 2: Score payments online

**User Story:** As a payment system owner, I want a fast decision for each
payment, so that I can stop fraud before money moves.

#### Acceptance Criteria

1. WHEN a client calls `POST /programs/{id}/check` with one payment, THE
   System SHALL return status 200 with `decision` (`hold` or `allow`),
   `score`, `modelVersion` and, for a hold, `actionId`.
2. THE System SHALL score with the `fraud-risk` champion loaded from the
   artifacts bucket in the `cmd/scorer` Lambda.
3. THE System SHALL return the decision within 300 ms at p95 for a warm
   Lambda on the dev stage.
4. THE System SHALL give the same score as the Python XGBoost model, within
   0.000001, for every row of the PaySim fixture.
5. IF the program has no approved first run, THEN THE System SHALL return
   `decision: allow` with `reason: program_not_approved`.
6. IF scoring fails, THEN THE System SHALL apply the program's `on_error`
   setting and log the failure with the transaction id.

### Requirement 3: Hold risky payments

**User Story:** As a risk owner, I want risky payments held with a clear
record, so that no risky payment moves without a check.

#### Acceptance Criteria

1. WHEN the score is at or above `min_score` and the payment is not in the
   holdout, THE System SHALL write an Action item with kind `hold` and
   status `held`, and emit `ActionExecuted`.
2. WHEN the payment is in the holdout, THE System SHALL return
   `decision: allow` and record the payment as held out.
3. THE System SHALL never set a hold to `released` unless a Result item for
   that action exists.
4. WHEN a hold is released, THE System SHALL call the program's release
   webhook with an HMAC-SHA256 signature in the header
   `X-Ceap-Signature`.

### Requirement 4: Ask the account holder

**User Story:** As an account holder, I want to confirm or deny a held
payment, so that my good payments go through fast.

#### Acceptance Criteria

1. WHEN a hold is written, THE System SHALL send one Ask to the account
   holder through the Ask executor from milestone 7.
2. WHEN `POST /results` carries a valid answer token and `answer: confirm`
   for a held action, THE System SHALL release the hold and emit
   `ResultCaptured`.
3. WHEN `POST /results` carries a valid answer token and `answer: deny`,
   THE System SHALL keep the hold, set the outcome to fraud confirmed and
   emit `ResultCaptured`.
4. WHEN `max_hold_hours` pass with no answer, THE System SHALL write a
   Result with `kind: timeout` and apply `on_timeout`.
5. IF a second result arrives for the same action, THEN THE System SHALL
   return status 409 and change nothing.

### Requirement 5: Apply priority rules across programs

**User Story:** As an operator, I want fraud asks to win over less urgent
asks, so that a person is never asked about a review before a payment.

#### Acceptance Criteria

1. THE System SHALL order asks for the same person by program `priority`,
   highest first, inside the shared people budget.
2. WHEN a higher-priority ask arrives and the person's daily budget is
   full, THE System SHALL drop the lowest-priority unsent ask for that
   person and that day.
3. THE System SHALL count holds against `holds_per_day` and never against
   the people budget.
4. IF `holds_per_day` is reached, THEN THE System SHALL return
   `decision: allow` with `reason: hold_budget_exhausted`.

### Requirement 6: Check payments in batch

**User Story:** As a risk owner, I want daily files checked too, so that
payments that skipped the online check still get a decision.

#### Acceptance Criteria

1. WHEN a fraud-check run starts, THE System SHALL score the day's
   unchecked payments with the `ceap_jobs.score` job and find gaps where
   `score >= min_score`.
2. THE System SHALL send the run's holds to arbitration and execution in
   the same flow as other programs.
3. THE System SHALL skip payments that already have an online decision.

### Requirement 7: Measure loss against the holdout

**User Story:** As a risk owner, I want loss and friction compared with the
holdout, so that I can see whether holds pay off.

#### Acceptance Criteria

1. THE System SHALL report loss and friction rate per 1,000 payments for
   treated and held-out payments in `GET /programs/{id}/readout`.
2. THE System SHALL report the count of holds released, kept and timed out.
3. THE System SHALL hold out 5% of payments by default, within 1 point.

### Requirement 8: Tests and quality gates

**User Story:** As a maintainer, I want the fraud path fully tested, so that
the milestone keeps the quality bar.

#### Acceptance Criteria

1. THE System SHALL have unit tests for `internal/act/executor/hold`,
   `internal/models/model` (tree scorer), `internal/act/arbiter`, `internal/act/result`,
   `internal/platform/api` and `cmd/scorer`.
2. THE System SHALL have a `rapid` property test that a held item is never
   released without a result.
3. THE System SHALL have a parity test against a golden file of Python
   XGBoost scores on the PaySim fixture.
4. THE System SHALL keep line coverage at or above 80% for
   `services/internal` and `jobs/src`.
5. THE System SHALL pass the lint rules in `code-standards.md`, including
   at most 4 levels of nesting.
6. THE System SHALL have CDK assertion tests for the scorer Lambda and its
   route, and pass `cdk-nag`.
7. WHEN `make smoke STAGE=dev` runs, THE System SHALL run the fraud program
   on the PaySim fixture, hold at least one payment and release it with a
   confirm answer.
