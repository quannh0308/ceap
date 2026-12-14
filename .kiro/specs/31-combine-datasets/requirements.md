# Requirements Document

## Introduction

Until now a program reads one dataset. Many gaps only show when two
tables are read together: an order whose customer has no city, a
delivered order with no review, a payment whose account is missing.
After this milestone a program may name extra datasets and its gap and
feature SQL may join them.

Example on three small related tables (`m31_orders`, `m31_customers`,
`m31_reviews`): "Every delivered order should have a review from a
customer we can reach" needs all three.

Out of scope: streaming, datasets in another account, joins in the
outcome SQL, and joins chosen by the language model.

## Glossary

- **Join:** a name and a dataset id in a program spec, for example
  `customers: m31_customers`.
- **Base dataset:** the program's `dataset:`; its entity key is the
  program's subject.
- **Join key:** the columns that link a joined dataset to the base
  dataset: the joined dataset's entity key when the base has those
  columns, else the base key when the joined dataset has those columns.
- **Relation check:** a data health finding on the base dataset that
  counts base rows with no matching row in a joined dataset.

## Requirements

### Requirement 1: Name the datasets a program combines

**User Story:** As a data owner, I want a program to read more than one
table, so that gaps that need a join can be found.

#### Acceptance Criteria

1. WHEN a spec has `joins:` THE validator SHALL accept a map of at most
   4 names to dataset ids; a name matches `^[a-z][a-z0-9_]{0,30}$`.
2. THE gap SQL and the features SQL SHALL read a joined dataset as
   `{{dataset:<name>}}`; `{{dataset}}` stays the base dataset.
3. THE validator SHALL reject a placeholder whose name is not in
   `joins`, a join that the gap SQL does not use, a join to the base
   dataset itself, and SQL that writes (as today).
4. WHEN a program is created THE service SHALL reject a joined dataset
   that does not exist, is not READY or has no confirmed schema.

### Requirement 2: Reproducible runs

#### Acceptance Criteria

1. WHEN a run starts THE service SHALL pick, for every joined dataset,
   the newest READY and confirmed version ingested on or before the run
   day, the same rule as the base dataset.
2. THE run SHALL record the dataset id and version of every dataset it
   read, and `GET /runs/{id}` SHALL return them.
3. THE gaps job SHALL read each joined dataset at the recorded version
   and run day, so a replay of the run reads the same rows.

### Requirement 3: Show what a program combines

#### Acceptance Criteria

1. THE program page SHALL list the datasets the program combines, with
   their join names.
2. THE dataset page SHALL list the programs that read the dataset, as
   base or as a join.

### Requirement 4: One relation check per join key

#### Acceptance Criteria

1. WHEN a combined program's gaps job runs THE job SHALL count, for every
   join with a join key, the base rows that have no row in the joined
   dataset, and write one finding of kind `relation` on the base dataset
   version.
2. THE data health page SHALL say it in plain words, for example "12
   orders have no customer row (matched on customer id)".
3. WHEN no join key can be found THE job SHALL write no relation finding.

### Requirement 5: Proof

#### Acceptance Criteria

1. A fixture of three related made-up tables SHALL live in `fixtures/`.
2. On dev, a combined program's dry run SHALL find a known gap count that
   needs the join.
