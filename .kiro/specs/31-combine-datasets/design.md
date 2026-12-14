# Design Document: Combine datasets

## Overview

A program keeps one base dataset and may name up to 4 more under
`joins:`. Each join is a name and a dataset id. The gap SQL reads the
base as `{{dataset}}` and a join as `{{dataset:<name>}}`. The run picks a
version for every dataset, records it, and the gaps job reads each one at
that version, so a replay reads the same rows.

```yaml
program: m31-reviews-reach
dataset: m31_orders
joins:
  customers: m31_customers
  reviews: m31_reviews
subject: order_id
```

```sql
SELECT o.order_id AS subject, 'review' AS field
FROM {{dataset}} o
JOIN {{dataset:customers}} c ON c.customer_id = o.customer_id
LEFT JOIN {{dataset:reviews}} r ON r.order_id = o.order_id
WHERE o.status = 'delivered' AND r.order_id IS NULL AND c.email IS NOT NULL
```

## Architecture

```mermaid
flowchart LR
  SPEC[program.yaml<br/>dataset + joins] --> VAL[validate names,<br/>placeholders, READY]
  VAL --> RUN[run: one version<br/>per dataset, recorded]
  RUN -->|--joins JSON| GAPS[gaps job: one snapshot<br/>view per dataset]
  GAPS --> G[(gaps)]
  GAPS --> REL[relation check per<br/>join key]
  REL --> F[(finding kind relation<br/>on the base version)]
```

## Components and Interfaces

- `program.Spec.Joins map[string]string`. `checkGapsSQL` accepts
  `{{dataset:<name>}}` only for declared names and rejects unused joins.
  `checkDataset` reads every joined dataset's latest version and rejects
  missing, not READY or unconfirmed ones (field `joins.<name>`).
- `store.Run.Reads []DatasetRead{Name, DatasetID, Version}`: one entry per
  dataset the run read, the base first with name `dataset`. Stored on the
  run item as `reads`, returned by `GET /runs/{id}` as `datasetsRead`.
- `gap.RunInput.Joins` (JSON `joins`) goes to the Step Functions input; the
  run workflow passes it to the gaps job as `--joins`, a JSON list.
- The gaps job renders `{{dataset:<name>}}` to a snapshot view
  `snapshot_join_<name>` read at the join's version and run day. The
  features job renders the same placeholders at each join's newest
  version.
- Relation check: for each join, the job reads both datasets' confirmed
  entity keys from their dataset items. The join key is the joined key
  when the base has those columns, else the base key when the joined
  dataset has them. It counts base rows with no match and writes
  `FINDING#<base>#<version>` / `relation:<name>` with `kind = relation`,
  `source = relation`, `column` = the join key and `joined` = the dataset
  id. The checks job leaves `source = relation` findings alone.
- API: `Program.joins` (map) on program responses; `Finding.joined`.
  The GUI shows "Combines" on the program page and "Used by programs" on
  the dataset page, built from the program list.

## Correctness Properties

- A placeholder renders only to a view the run snapshotted; an unknown
  name never reaches Spark (validation rejects it, the job raises
  `unknown_join`).
- A run's `datasetsRead` names every dataset its SQL read.

## Testing Strategy

- Go table tests: spec parsing, placeholders, unused and self joins,
  create-time dataset checks, run recording.
- Python: render and snapshot of joins, relation counts on a local Spark
  session, finding items.
- CDK assertion: the gaps task passes `--joins`; the gaps job role may
  write findings.
- Web: program and dataset page tests; finding text.
- Dev: the `m31` fixture, a combined dry run with a known gap count.
