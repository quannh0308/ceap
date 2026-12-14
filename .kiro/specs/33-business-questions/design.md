# Design: Answer business questions across combined data

## Overview

A new domain package `services/internal/business` holds the question
engine. It has four parts, each a small pure step so it is tested
without AWS:

1. **Roles** (`roles.go`): `AssignRoles(table)` maps columns to roles
   from the confirmed meaning words, then the column name. No rule
   names a dataset.
2. **Group** (`group.go`): `LoadGroup` reads the main dataset's
   current READY, confirmed version, the datasets its programs join,
   and the profile columns of each. Tables are linked by shared key
   columns.
3. **Patterns** (`patterns.go`): each pattern has an id, a question,
   the roles it needs, a goal it can feed and a SQL builder.
   `Apply(group)` returns the applicable questions and, for the others,
   the missing roles.
4. **Answers** (`answer.go`, `parse.go`): every question's SQL runs on
   Athena in parallel through `readout.QueryRunner`; rows are parsed
   into typed facts.

## Version pin

Every compiled query starts with one CTE per table:
`t AS (SELECT * FROM "ds_<id>" WHERE _dataset_version = <n>)`. Dataset
tables hold the rows of every loaded version, so a join without the pin
counts each row once per version (measured on dev: 44,460 instead of
11,115 items for the top Olist category). A unit test fails when any
compiled query reads a `ds_` table outside a pinned CTE.

The features job read each joined table without a version filter; it
now pins each join to its recorded version (`--joins` carries
`{name: {dataset, version}}`; the old string form still reads the
latest version for old workflows). The gaps job already pinned joins.

## Patterns in this milestone

| Pattern | Needs | Feeds |
|---|---|---|
| `top_items` | order table + item table with `item` (amount optional), category when a table has it | catalog-fill |
| `people` | `person`, `time` | customer-value |
| `trust` | `score` table + `status` + `delivered` (or `text`) | fraud-check style review |
| `review_targets` | `item`, `person`, `score`, `status` | review-request |

The who-to-ask ranking: products with zero reviewed orders, more
delivered orders first, then most recent delivery, then most past
reviews by the person. The champion score is not read yet (no
response-propensity champion exists on dev); the review-request
program keeps `cooldown_days: 30`.

## API and GUI

`GET /datasets/{id}/questions` returns the applicable questions with
answers, the versions read and the patterns that did not apply. The
Overview card "Questions CEAP asked about this data" shows each answer,
an ECharts bar chart, the SQL in a folded block and the suggested action.

## Proposed questions

Deferred to a later task in this milestone: the LLM proposes up to 5
questions with SQL; the milestone 27 validator checks them; a person
accepts each before it runs.

## Techniques, where each fits

Deterministic SQL wherever a wrong number would mislead; models only
where they choose or word, never where they count.

| Step | Technique | Status |
|---|---|---|
| Role tagging | rules over names, types, profiles; Titan embeddings cached per column; LLM for low confidence | rules built; embeddings and LLM open |
| Join discovery | key value overlap plus name embedding similarity, one-click confirm into milestone 31 joins | open |
| Question generation | pattern library floor; RAG-grounded LLM proposals through the read-only validator | patterns built; proposals open |
| Answers | version-pinned SQL; LLM words results under the story guard | SQL built; wording open |
| Segmentation | RFM quantile segments (champions, at risk, dormant, new) | built |
| Ranking | effect size now; learned ranking in milestone 34 | effect size |

Bedrock budget for the dev checks: under $0.25.

## Results on dev

See tasks.md task 6.
