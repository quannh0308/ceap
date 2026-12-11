# Requirements Document

## Introduction

After this milestone, CEAP's scale and availability targets in
`docs/10-scale-and-availability.md` are measured, not assumed. A run of
10 million rows and 1 million gaps finishes, the API holds its latency
target under load, SLO alarms watch both, and each failure mode in doc 10
has been rehearsed once. Out of scope: a second Region.

## Glossary

- **Action batch:** up to 500 actions of one kind, executed by one
  executor call.
- **Game day:** a planned test where one dependency is broken on the dev
  stage and the observed behaviour is compared with doc 10.
- **SLO:** availability 99.9% and read p95 under 300 ms per month.

## Requirements

### Requirement 1: Runs of any size

**User Story:** As a data owner with a large table, I want a run to
finish however many gaps it finds, so that budgets, not timeouts, decide
what happens.

#### Acceptance Criteria

1. THE run workflow SHALL execute actions as a Step Functions distributed
   map over action batches, with a max concurrency per stage.
2. EACH batch SHALL be retried on its own and SHALL be idempotent.
3. THE Glue gap and feature jobs SHALL pick their worker count from the
   dataset size, up to a cap in the stage config.
4. THE arbiter SHALL cap one program's share of a shared channel per hour.

### Requirement 2: Load tests

#### Acceptance Criteria

1. THE repo SHALL have a generator that writes a synthetic dataset of a
   chosen size (default 10 million rows, 10% with a gap) to the landing
   bucket.
2. A load test SHALL run one full dry run and one live run with Auto-fill
   on that dataset and SHALL record duration, cost and errors.
3. A k6 script SHALL hold 50 requests per second on the read routes for
   10 minutes and SHALL record p50, p95, p99 and errors.
4. THE results SHALL be written into doc 10 section 1 "Today" with dates.

### Requirement 3: SLO alarms

#### Acceptance Criteria

1. THE stage SHALL have CloudWatch alarms for API availability below
   99.9% and read p95 above 300 ms over 1 hour, for queue age above 15
   minutes, and for any dead-letter message.
2. THE alarms SHALL send to one SNS topic per stage and SHALL show on the
   Home page as attention items.

### Requirement 4: Game days

#### Acceptance Criteria

1. THE repo SHALL have a script per game day: deny Bedrock to the
   proposer and the Enrich app, make one app return 500, slow Athena
   readouts, and restore the state table to a point in time into a new
   table.
2. EACH game day SHALL record what happened next to the expected
   behaviour in doc 10 section 4, and SHALL undo its change.
3. ANY difference SHALL be fixed or written into doc 10 as a known gap.
