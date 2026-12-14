# Requirements Document

## Introduction

After this milestone, models, prompt versions and fill methods are all
"candidates" that compete the same way: first on a frozen evaluation set,
then live against the holdout, and only then become a program's
champion. Today only XGBoost models have a promotion gate. Out of scope:
online serving (milestone 25).

## Glossary

- **Candidate:** a versioned thing a program can use to decide or act: a
  ranking model, a prompt version, or a fill method.
- **Evaluation set:** a frozen, versioned sample of past gaps with known
  right answers (masked values or labelled outcomes).
- **Scorecard:** a candidate's results on an evaluation set: quality,
  cost per action and latency, each with its interval.

## Requirements

### Requirement 1: Evaluation sets

**User Story:** As a data owner, I want a fixed test for my program, so
that two candidates are compared on the same data.

#### Acceptance Criteria

1. THE System SHALL build an evaluation set per program from masked
   values (fills) or labelled outcomes (ranking), with a stated size and
   time range, and SHALL never change a set after it is frozen.
2. THE set SHALL exclude records used to train the candidate.

### Requirement 2: Offline scorecards

#### Acceptance Criteria

1. THE System SHALL score every candidate on the set: accuracy or exact
   match for fills, lift at the daily budget and AUC for ranking, plus
   cost per action and p95 latency.
2. THE scorecard SHALL include a 95% interval from a bootstrap.
3. A candidate SHALL pass offline only when its lower interval bound is
   above the champion's upper interval bound, and its cost per correct
   fill times the expected daily fills fits within the program's daily
   spend cap (`api_spend_usd_per_day`).

### Requirement 3: Live check against the holdout

#### Acceptance Criteria

1. A candidate that passes offline SHALL run on a share of the program's
   treated gaps (default 20%) as a challenger arm, with the holdout
   unchanged.
2. THE readout SHALL show champion, challenger and holdout arms.
3. THE challenger SHALL be promoted only when its lift interval is above
   the champion's after the minimum outcomes.

### Requirement 4: One place to see it

#### Acceptance Criteria

1. THE program page Model tab SHALL become "Candidates": each candidate's
   scorecard, live arm and status in plain words.
2. THE MCP server SHALL add read tools `list_candidates` and
   `explain_candidate`.
3. THE existing XGBoost training SHALL write its result as a candidate,
   so the promotion rule from milestone 10 becomes one case of this one.
