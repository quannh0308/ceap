# Requirements Document

## Introduction

After this milestone, a user can fill gaps from data CEAP already has. For
the `lookup_same_key` method, CEAP fills a missing value from other rows
with the same subject, gives each fill a confidence and writes only fills at
or above the program's `min_confidence`. Gaps below the threshold fall
through to the next action in the spec. Every run measures fill accuracy on
masked known values, and the first live run of a program version waits for
a person to approve it. Asking people, budgets across programs and the
holdout readout are out of scope; they come in milestones 7 and 8.

## Glossary

- **Fill:** a value CEAP derives for one gap, with a confidence and a source.
- **Candidate rows:** rows of the dataset snapshot with the same subject and
  a present value in the gap's field.
- **Confidence:** for a fill, the count of the most common normalized
  candidate value divided by the count of candidate rows plus 1.
- **Normalized value:** a value trimmed, lower-cased, with runs of white
  space replaced by one space.
- **Masked check:** a test that hides known values, fills them and compares
  the fills with the hidden values.
- **Live run:** a run with mode `live` that executes actions.

## Requirements

### Requirement 1: Estimate fills by lookup

**User Story:** As a data owner, I want CEAP to find a missing value in my
other rows, so that easy gaps close without asking anyone.

#### Acceptance Criteria

1. WHEN the chooser asks the `auto_fill` estimator with method
   `lookup_same_key`, THE System SHALL run one Athena query per distinct
   field over the dataset snapshot for the run day.
2. THE System SHALL count candidate values after normalization and return
   the most common raw form of the top normalized value as the fill value.
3. THE System SHALL compute confidence as top count divided by candidate
   count plus 1, rounded to 4 decimals and capped at 0.9999, so it stays
   below 1.
4. WHEN two normalized values tie for the top count, THE System SHALL pick
   the one that sorts first, so the result is the same on every run.
5. IF a field name is not a column of the confirmed schema, THEN THE System
   SHALL fail the run with code `unknown_field` and run no query.

### Requirement 2: Apply the threshold and fall through

**User Story:** As a data owner, I want weak fills kept out of my data, so
that a wrong value never looks like a fact.

#### Acceptance Criteria

1. WHEN a fill has confidence at or above `min_confidence`, THE System SHALL
   mark the `auto_fill` estimate as applies.
2. IF a gap has no candidate rows or a confidence below `min_confidence`,
   THEN THE System SHALL mark the estimate as not applies, so the chooser
   tries the next action in spec order.
3. WHEN the executor writes a fill, THE System SHALL check the confidence
   against `min_confidence` again and skip the fill with status
   `below_threshold` if it fails.
4. THE System SHALL never write a fill below `min_confidence` to the Action
   items or the `results` table.

### Requirement 3: Measure accuracy on masked rows

**User Story:** As a data owner, I want to know how often fills are right,
so that I can trust the threshold I set.

#### Acceptance Criteria

1. WHEN a run with an `auto_fill` action reaches the chooser, THE System
   SHALL pick up to 1,000 rows per field whose value is present and whose
   subject has at least 2 candidate rows, with a seed from program, field and
   run day.
2. THE System SHALL hide each picked row's value, fill it from the remaining
   rows of its subject and count it correct when the normalized fill equals
   the normalized hidden value.
3. THE System SHALL report per field the masked count, the fills at or above
   `min_confidence`, the correct fills, accuracy (correct divided by fills)
   and coverage (fills divided by masked count).
4. IF the masked count is at least 50 and accuracy is below
   `min_confidence`, THEN THE System SHALL write no fills for that field,
   set the note `blocked_low_accuracy` and let its gaps fall through.
5. WHEN a field has fewer than 50 masked rows, THE System SHALL report the
   accuracy with the flag `small_sample`.

### Requirement 4: Start a live run and approve it

**User Story:** As a data owner, I want to approve the first real run, so
that nothing changes before a person agrees.

#### Acceptance Criteria

1. WHEN `POST /programs/{id}/runs` is called and the program version has no
   approved live run, THE System SHALL create a Run item with mode `live`
   and status `awaiting_approval`, and return status 201.
2. WHEN the program version already has an approved live run, THE System
   SHALL start the run at once with status `running` and return status 201.
3. WHEN `POST /runs/{id}/approve` is called by a person signed in through
   the Cognito user pool, THE System SHALL record `approvedBy` and
   `approvedAt`, set status `running` and start the workflow.
4. IF the caller of `POST /runs/{id}/approve` is not a person from the user
   pool, THEN THE System SHALL return status 403 with code
   `approval_requires_person`.
5. IF the run is not in status `awaiting_approval`, THEN THE System SHALL
   return status 409 with code `not_awaiting_approval`.

### Requirement 5: Write fills

**User Story:** As a data owner, I want every fill logged with its source,
so that I can audit and undo it.

#### Acceptance Criteria

1. WHEN the executor runs for kind `auto_fill`, THE System SHALL write one
   Action item per fill with status `executed`, the value, the confidence,
   the source and the approver.
2. THE System SHALL write each fill to the Iceberg table `results` and emit
   `ActionExecuted` and `ResultCaptured` in batches of at most 100 actions.
3. THE System SHALL derive the action id from run id, gap id and kind, and
   write Action items with a condition, so a retried step writes nothing
   twice.
4. WHEN a proposed kind has no executor, THE System SHALL record the gap in
   `actions` with status `skipped_no_executor` and write no Action item.
5. THE System SHALL NOT change rows of the customer's dataset table.

### Requirement 6: Show fill results

**User Story:** As a data owner, I want fill counts and accuracy next to the
preview, so that I see what auto-fill did or would do.

#### Acceptance Criteria

1. WHEN `GET /runs/{id}` is called, THE System SHALL return an `autofill`
   section with fills per field, mean confidence, fell-through count and the
   masked check per field.
2. WHEN a dry run includes `auto_fill`, THE System SHALL show the same
   section with the fills it would write, and write none.
3. WHEN `ceap preview` or `ceap run` prints a run, THE System SHALL print
   the line `auto_fill (>= <min_confidence>)` with the fill count and the
   masked accuracy.

### Requirement 7: Tests and quality gates

**User Story:** As the maintainer, I want this milestone covered by tests and
lint, so that auto-fill is safe to turn on.

#### Acceptance Criteria

1. THE System SHALL have unit tests for the lookup, confidence, ties,
   fall-through, the masked check, approval, the executor and the routes.
2. THE System SHALL have the property test "a fill below the threshold is
   never written": for any candidate counts and threshold, no write happens
   below the threshold.
3. THE System SHALL keep line coverage at 80% or more for `services/internal`
   and `jobs/src`.
4. THE System SHALL pass `golangci-lint` with nesting of 4 or less.
5. THE System SHALL have CDK assertion tests for the executor grants, the
   `results` stream and the new workflow step, and pass `cdk-nag`.
6. WHEN `make smoke STAGE=dev` runs, THE System SHALL run catalog-fill live
   on the catalog fixture after a test approval, and check that masked
   accuracy is at least 0.9 and that no written fill is below 0.9.
