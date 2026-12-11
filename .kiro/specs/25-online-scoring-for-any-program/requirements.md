# Requirements Document

## Introduction

After this milestone, a program can score a record when it arrives,
instead of once a day, with the same champion model. Online scoring runs
in shadow next to the batch score until the two agree, and a weekly job
checks the model's inputs for drift. Out of scope: GPU models.

## Glossary

- **Shadow:** the online score is computed and stored but not used.
- **Drift:** the population stability index (PSI) of a feature between
  the training window and the last 7 days.

## Requirements

### Requirement 1: Serve the champion online

**User Story:** As a data owner, I want a new record scored in seconds,
so that a gap is acted on the same day.

#### Acceptance Criteria

1. A program MAY declare `rank.serving: online`.
2. FOR tree models, THE scorer Lambda SHALL load the champion's
   `trees.json` and score in process; FOR other model types, THE System
   SHALL use SageMaker Serverless Inference.
3. THE scorer SHALL reload within 5 minutes of a promotion.
4. THE online features SHALL be computed with the same code as the batch
   features, from the record and a feature lookup table.

### Requirement 2: Shadow first

#### Acceptance Criteria

1. A new online program SHALL start in shadow.
2. THE System SHALL compare online and batch scores daily, and SHALL
   allow leaving shadow only when 99% of scores agree within 0.01.

### Requirement 3: Drift watch

#### Acceptance Criteria

1. A weekly job SHALL compute PSI per feature and SHALL raise an
   attention item when any PSI is above 0.2.
2. THE Candidates tab SHALL show drift per feature.

### Requirement 4: Latency and cost

#### Acceptance Criteria

1. THE in-process scorer SHALL answer p95 under 50 ms after warm start.
2. THE preview SHALL show the estimated monthly cost of online scoring.
