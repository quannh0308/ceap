# Requirements Document

## Introduction

The dataset page listed column gaps ("2,965 orders have no delivered
date") and nothing about the business. After this milestone CEAP mines
the data of a dataset and the datasets linked to it for notable facts,
and asks questions about the strongest ones, with the real names and
numbers of this data. On Olist it asks why 1-star reviews come with
deliveries 21.3 days after purchase against 10.7 days for 5-star ones;
on PaySim why fraud is 2.5x higher for CASH_OUT. A fixed list of generic
questions ("which items sell most") is not the goal; it is only a floor
for later, when mining finds too little.

Out of scope here (milestone 34): learned question ranking from opens
and actions, and propensity-ranked ask lists with a holdout.

## Glossary

- **Dataset group:** the main dataset, the datasets its programs join
  (milestone 31), and READY datasets linked by a key whose values
  overlap (at least 50% of the distinct values match).
- **Fact:** a deterministic result of a profile or a version-pinned
  query that passes a minimum support and an interestingness score.
- **Question:** a fact phrased as a question about this data, with its
  finding, chart, SQL and the action it leads to.

## Requirements

### Requirement 1: Group and version pin

1. CEAP SHALL build the group from the program joins and from key links
   whose values overlap, with at most 6 tables and no test datasets.
2. Every query SHALL read only the current READY, confirmed version of
   each table (`_dataset_version = n`). A test SHALL fail on any read of
   a dataset table outside a pinned subquery.
3. The milestone 31 features job SHALL read each joined table at the
   version the run records (the gaps job already did).

### Requirement 2: Mine facts from what the data contains

1. Concentration: one value of a column holds a large share (at least
   20% and 3x an even spread).
2. Skew: the top 1% of an id's values hold at least 10% of rows.
3. Repeats: id values that appear in more than one row where most do not.
4. Contradictions: two dates, in one table or across a link, in the
   unusual order by over a day in at least 100 rows and at most 15%.
5. Relations: days between two dates that move with a score across a
   link (at least 1 day apart), and a score or flag rate that is at
   least 2x higher in one category, with at least 10 hits.
6. Outliers and spikes: a maximum 50x the average; a day with 5x the
   median rows; a long text repeated at least 5 times.
7. Each fact SHALL carry a score, its support and the SQL behind it.

### Requirement 3: Questions

1. CEAP SHALL turn the top facts into questions with the column names
   and numbers of this data, at most 8, at most 2 per kind before the rest.
2. Each question SHALL say what it leads to: an explanation, a check, a
   segment or a program.
3. A language model MAY word the question and propose the next SQL to
   explain it, grounded by retrieval over the profile, roles, glossary
   and mined facts. Every number SHALL come from validated pinned SQL.

### Requirement 4: Show and expose

1. The dataset Overview SHALL show "Questions CEAP asked about this
   data" with each finding, a chart, the SQL and the action.
2. `GET /datasets/{id}/questions` and the MCP read tool `list_questions`
   SHALL return the same questions and the versions read.

### Requirement 5: Techniques and budget

1. Role tagging by rules plus cached Titan embeddings, the LLM only for
   low-confidence columns; join discovery by value overlap plus name
   similarity, confirmed by a person into milestone 31 joins.
2. An RFM segment fact for groups with person, time and amount.
3. Bedrock spend for the dev checks SHALL stay under $0.25.

### Requirement 6: Proof on dev

1. Olist, online_retail_full and a PaySim dataset SHALL each get
   different, data-specific top questions, with no dataset-specific code.
2. Where an Olist fact matches the coordinator's Athena check (for
   example 2,997 repeat people of 96,096, 5,127 reviews written over a
   day before delivery) the numbers SHALL agree, or the difference SHALL
   be explained.
