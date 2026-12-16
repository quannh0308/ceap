# Requirements Document

## Introduction

CEAP is a product for real customer needs. A new reader, a new user and a
new builder must see how it works in a minute. Today the README opens with
a 45-line paragraph of milestone numbers, the Go code sits in 39 flat
packages, models train on two paths, the word `lift` has three meanings in
code, and the dataset page is about 5,091 px tall at 1280 px wide.

Milestone 42, **Clear and easy to use**, fixes these five points. It adds
no new feature, and no result a user sees changes.

## Requirements

### Requirement 1: a one-screen map of the flow

**User story:** As a new reader, I want one screen that shows the CEAP flow
and where each stage lives in the code, so that I know where to start.

1. The README SHALL show the flow (data in, understand, act, prove) and the
   model loop as one short block, one line per stage, each naming its
   folders.
2. The README SHALL NOT hold a milestone status paragraph. Milestone status
   SHALL live in `docs/04-implementation-plan.md`.

### Requirement 2: code grouped by flow stage

**User story:** As a builder, I want the Go packages grouped by flow stage,
so that the folder list shows the flow.

1. The packages under `services/internal` SHALL sit under one folder per
   stage: ingest, understand, act, prove, models and platform.
2. A small helper with one caller SHALL be folded into that caller.
3. The change SHALL be pure moves and folds: all tests pass and Go coverage
   is not lower.

### Requirement 3: one training path

**User story:** As an operator, I want one way that models learn, so that
there is one codebase to keep alive and no SageMaker to pay for.

1. Program models (`fraud-risk`, `response-propensity`) SHALL train inside
   the Glue train job with the same XGBoost code as the brain, and SHALL
   write the `trees.json` format the scorer serves today.
2. Before SageMaker is removed, both models SHALL be trained on dev on the
   data of the last SageMaker runs, with AUC (and PR-AUC for `fraud-risk`)
   within 0.01 of the SageMaker models, and the scorer SHALL serve the new
   `trees.json` in a smoke test.
3. After parity, the train workflow SHALL have no SageMaker state, role or
   permission.
4. The docs SHALL show one lifecycle diagram: data version, learn, gate, in
   use, monitor, fix ladder, retrain. The README map SHALL link it.

### Requirement 4: one meaning per lift term

**User story:** As a reader of code and GUI, I want one word per idea.

1. Code SHALL use `uplift` (treated minus holdout), `gainAtBudget` (gain at
   the action budget over the champion) and `gainAtTop` (top-10% gain over
   the rule), in types, fields, JSON keys and docs.
2. Stored records with the old keys SHALL still read; new records SHALL be
   written with the new keys.
3. A test SHALL fail when code uses a bare `lift` name.

### Requirement 5: a short dataset page

**User story:** As a user, I want the dataset page to show the verdict, the
top issues and the next action without scrolling far.

1. At 1280 px wide the main view SHALL be one or two screens tall.
2. Column detail SHALL move to the Columns tab.
