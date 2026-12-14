# Design: Answer business questions across combined data

## Overview

`services/internal/business` mines facts and turns them into questions.
Every step is deterministic; the language model only words and proposes.

1. **Group** (`group.go`, `discover.go`): `LoadGroup` reads the current
   READY, confirmed version and the column profile of the main dataset
   and of every dataset its programs join. `Discover` adds READY
   datasets whose single-column key is a column of a group table (or
   that hold a group table's key) when at least 50% of the distinct key
   values match (one overlap query each). Links are shared key columns.
2. **Profile facts** (`profile_facts.go`): concentration, repeated long
   text, outliers and day spikes, read from the stored column profile of
   the pinned version, so they cost no query.
3. **Query facts** (`sql_facts.go`, `relation_facts.go`): date-order
   contradictions in a table and across each link, repeats and skew of
   id columns, days-between-dates by score across a link, and score or
   flag rate by category. Columns qualify by type and value profile
   (dates by their minimum value, scores by 2-10 distinct small numbers),
   never by dataset name.
4. **Questions** (`mine.go`): all probes run in parallel on Athena
   through `readout.QueryRunner`; facts sort by score, then support; at
   most 2 per kind come first, 8 in total.

## Version pin

Every table is read as
`(SELECT * FROM "ds_<id>" WHERE _dataset_version = <n>)`. Dataset tables
hold the rows of every loaded version, so an unpinned join counts each
row once per version (measured on dev: 44,460 instead of 11,115 items
for the top Olist category). `TestEveryProbeReadsOnlyThePinnedVersion`
fails on any unpinned read. The features job now reads the base table
at `--dataset_version` and each join at its recorded version
(`--joins` accepts `{name: {dataset, version}}`; the old string form
still works). The gaps job already pinned joins.

## Scores

| Kind | Score | Support floor |
|---|---|---|
| concentration | share x lift | 100 rows |
| skew | 10 x top-1% share | share 10% |
| repeat | 1 + log10(repeating values) | 10 values |
| contradiction | 1 + rows / 1,000 | 100 rows, at most 15% |
| relation (days by score) | 1 + gap in days / 2 | 100 rows per score |
| relation (rate by category) | lift | 10 hits |
| outlier | 1 + ratio / 1,000 | 100 rows |
| spike | ratio / 5 | 100 rows |

Learned ranking is milestone 34.

## Techniques, where each fits

| Step | Technique | Status |
|---|---|---|
| Group | program joins plus key value overlap | built |
| Facts | deterministic profile and pinned SQL miners | built |
| Role tagging | rules over names, types, profiles; Titan embeddings cached per column; LLM for low confidence | type and value rules built; embeddings open |
| Join confirm | overlap plus name similarity, one-click confirm into milestone 31 joins | overlap built; confirm open |
| Question wording | RAG-grounded LLM over profile, roles, glossary and facts (milestone 22 S3 Vectors path), under the story guard | open; deterministic wording now |
| Next SQL | LLM proposes, the milestone 27 read-only validator checks, a person accepts | open |
| Segmentation | RFM quantile segments | open |
| Pattern floor | role-based questions when mining finds too little | open |

## API, MCP and GUI

`GET /datasets/{id}/questions` loads the group, discovers links, mines
and returns the questions with the versions read and the number of
queries. MCP `list_questions` maps to it. The Overview card "Questions
CEAP asked about this data" shows each question, finding, kind, action,
an ECharts bar chart when the fact has one, and the SQL in a folded
block. Results are not stored yet; each call runs the probes (about
10-20 s on the Olist group).

## Results on dev

See `docs/12-real-data.md`, section "Questions CEAP asked".
