# Requirements Document

## Introduction

After this milestone, a program can declare a model in its spec, and CEAP
trains, evaluates and promotes that model on a weekly schedule or on demand.
A model becomes the program's champion only when it beats the current
champion, or the program's rule, at the same action budget. Batch scores
then feed the chooser, so the best gaps get the limited asks first. The
first model is the response model for the review request program on Olist,
which is the subject of Gate B. Online scoring, the fraud model and the
notebook toolkit for tuning are out of scope; milestone 11 adds online
scoring.

## Glossary

- **Champion:** the model version a program uses for scoring today. Before
  any promotion, the champion is the program's rule.
- **Candidate:** a newly trained model version that is not yet promoted.
- **Action budget:** the number of actions a program may take in one day,
  for example 20 asks per owner per day.
- **Value at budget:** the program's success metric counted over the top K
  subjects by score, where K is the action budget.
- **Lift:** candidate value at budget minus champion value at budget,
  divided by champion value at budget.
- **Point in time:** a feature row for a subject uses only data with an
  event time strictly before the action time of that row.
- **Replay model:** the response model that simulates answers for held-out
  Olist buyers, because every real Olist buyer was surveyed.

## Requirements

### Requirement 1: Declare a model in a program

**User Story:** As a program author, I want to declare a model in the
program spec, so that I can rank gaps by a learned score with no new code.

#### Acceptance Criteria

1. THE System SHALL accept an optional `rank` block in `program.yaml` with
   the fields `model`, `label`, `features`, `min_lift` and `budget_per_day`.
2. WHEN `rank.features` names a file, THE System SHALL require that file to
   exist in `programs/<name>/` and to be a single SELECT statement.
3. IF `rank.min_lift` is missing, THEN THE System SHALL use 0.02.
4. IF `rank.model` names a model that another program already owns, THEN
   THE System SHALL reject the spec with status 422 and the error code
   `model_owned_by_other_program`.
5. WHEN a spec without a `rank` block is loaded, THE System SHALL keep the
   behaviour of milestone 8 unchanged.

### Requirement 2: Build point-in-time features

**User Story:** As a data scientist, I want features built as of each action
time, so that the model never learns from the future.

#### Acceptance Criteria

1. WHEN the training workflow starts, THE System SHALL run the
   `ceap_jobs.features` Glue job and write `features_<program>`, partitioned
   by `day`.
2. THE System SHALL join source rows to each action with an as-of join on
   `event_time < action_time`.
3. THE System SHALL write the label from `outcomes` for treated actions
   only, never for held-out subjects.
4. THE System SHALL record the feature cutoff time and the dataset versions
   used in the job output.
5. IF a feature column is marked PII in the dataset schema, THEN THE System
   SHALL drop it from `features_<program>`.

### Requirement 3: Train a candidate model

**User Story:** As a program owner, I want a model trained each week, so
that ranking keeps up with new results.

#### Acceptance Criteria

1. THE System SHALL run the training workflow every Monday at 03:00 UTC for
   every program that declares `rank.model`.
2. WHEN a user calls `POST /models/{name}/train`, THE System SHALL start
   the same workflow and return status 202 with the execution id.
3. THE System SHALL train with the SageMaker built-in XGBoost container on
   one `ml.m5.large` instance, with a maximum run time of 3,600 seconds.
4. THE System SHALL split train and validation by time: the last 28 days of
   actions are validation, everything earlier is training.
5. IF fewer than 500 labelled rows exist, THEN THE System SHALL stop the
   workflow with the reason `not_enough_labels` and register no candidate.

### Requirement 4: Evaluate against the champion at the same budget

**User Story:** As a program owner, I want a new model compared with the
current one at the same number of actions, so that I only adopt real gains.

#### Acceptance Criteria

1. THE System SHALL compute value at budget for the candidate and for the
   champion on the same validation rows and the same K.
2. WHEN no model champion exists, THE System SHALL use the program's rule
   order as the champion.
3. THE System SHALL report precision at K, value at budget, lift and AUC in
   the evaluation output `metrics.json`.
4. WHEN the program uses replayed answers, THE System SHALL report the
   replay model's AUC next to the lift.

### Requirement 5: Register and promote models

**User Story:** As a program owner, I want every model version recorded and
only better ones promoted, so that I can see and trust what scores my gaps.

#### Acceptance Criteria

1. THE System SHALL store each candidate as a Model item with key
   `MODEL#<name>` and `VERSION#<n>`, where n increases by 1 per training run.
2. WHEN lift is greater than or equal to `rank.min_lift`, THE System SHALL
   set the candidate status to `champion`, set the previous champion to
   `retired`, update the `CHAMPION` pointer item and emit `ModelPromoted`.
3. IF lift is below `rank.min_lift`, THEN THE System SHALL set the
   candidate status to `rejected` and leave the champion unchanged.
4. WHEN a user calls `GET /models/{name}`, THE System SHALL return the
   champion version, its metrics and the last 10 versions, with status 200.
5. IF the model name is unknown, THEN THE System SHALL return status 404.

### Requirement 6: Score gaps in batch

**User Story:** As a program owner, I want the champion to score today's
gaps, so that the arbiter spends the budget on the gaps most likely to close.

#### Acceptance Criteria

1. THE System SHALL run the `ceap_jobs.score` Glue job daily at 02:00 UTC
   for every program with a model champion, and write `scores_<program>`.
2. WHEN a program run finds gaps, THE System SHALL attach the latest score
   and `model_version` from `scores_<program>` to each gap row.
3. WHEN a gap has a score, THE System SHALL order it in the chooser by
   score times value minus cost.
4. IF the program has no model champion, THEN THE System SHALL order gaps
   by the rule, as in milestone 7.

### Requirement 7: Show model lift in the readout

**User Story:** As a program owner, I want the readout to show the model's
effect, so that I can see whether the model beats the rule on the holdout.

#### Acceptance Criteria

1. WHEN a program has a model champion, THE System SHALL add a `model`
   section to `GET /programs/{id}/readout` with the champion version,
   the offline lift and the holdout lift against the rule.
2. THE System SHALL compute the holdout lift at the same ask budget for the
   model order and the rule order.
3. WHEN the readout uses replayed answers, THE System SHALL include the
   field `replayed: true` and the replay model AUC.

### Requirement 8: Tests and quality gates

**User Story:** As a maintainer, I want every part of model training tested,
so that the milestone keeps the quality bar.

#### Acceptance Criteria

1. THE System SHALL have unit tests for `internal/act/program` (rank block),
   `internal/models/model`, `internal/act/chooser`, `internal/prove/readout`,
   `ceap_jobs.features`, `ceap_jobs.train` and `ceap_jobs.score`.
2. THE System SHALL have a `hypothesis` property test that no feature row
   uses data with an event time at or after its action time.
3. THE System SHALL have a `rapid` property test that a candidate with lift
   below `min_lift` is never promoted.
4. THE System SHALL keep line coverage at or above 80% for
   `services/internal` and `jobs/src`.
5. THE System SHALL pass the lint rules in `code-standards.md`, including
   at most 4 levels of nesting.
6. THE System SHALL have CDK assertion tests for the `ceap-<stage>-ml` stack
   and pass `cdk-nag` with no unexplained suppression.
7. WHEN `make smoke STAGE=dev` runs, THE System SHALL train one model on the
   Olist fixture and return it from `GET /models/response-propensity`.
