# Requirements Document

## Introduction

The dataset page lists column gaps ("2,965 orders have no delivered
date"). It does not answer what an owner asks first: which products sell
most, who the active customers are, where trust is at risk, and which
customers to ask for a review of a product that has none. After this
milestone CEAP asks these questions itself, from what it knows about the
data, and answers them.

The questions come from meaning, not from table names. A deterministic
library of question patterns says which roles each pattern needs. A
pattern applies only when the dataset group has those roles, so the same
engine works on Olist, Online Retail, PaySim or taxi data with no code
per dataset. A language model may propose up to 5 extra questions; a
person accepts each one before it runs.

Out of scope: questions over datasets in another account, streaming,
and charts the person draws by hand.

## Glossary

- **Role:** what a column means for the business: `person`, `item`,
  `category`, `amount`, `time`, `status`, `score`, `text`, `order`
  (the subject key of an event table), `delivered` (a second time).
  Roles come from the confirmed schema: the entity key, the time column
  and the column meanings, with the column name as the last fallback.
- **Dataset group:** a main dataset plus the datasets that programs on
  it join (milestone 31 `joins:`), plus READY datasets that share a key
  column with it.
- **Question pattern:** a question, the roles it needs, the SQL it
  compiles to, the chart it shows and the goal it can feed.
- **Question:** one pattern (or one accepted proposal) applied to one
  dataset group, with its answer.

## Requirements

### Requirement 1: Roles and the dataset group

**User Story:** As a data owner, I want CEAP to know what each column
means across my related tables, so that it can ask questions that span
them.

1. WHEN CEAP builds the group of a READY, confirmed dataset THEN it
   SHALL add every dataset that a program on it joins and every READY
   dataset whose entity key is a column of a group table.
2. CEAP SHALL give each column at most one role, from its confirmed
   meaning first and its name second, with no rule tied to a dataset id.
3. Every query SHALL read only the current READY, confirmed version of
   each table (`_dataset_version = n`); a test SHALL show that a table
   holding two versions is not counted twice.
4. The milestone 31 gaps and features jobs SHALL read each joined table
   at the version the run records.

### Requirement 2: Question patterns

1. CEAP SHALL hold a library of patterns, each keyed by the roles it
   needs: top items and categories (item, with amount when present);
   people, repeat and active people (person, time); trust signals
   (score with status and a second time, or free text); review coverage
   and who to ask (item, person, score, status).
2. A pattern SHALL apply only when the group has all its roles; the
   engine SHALL report the patterns that did not apply and the roles
   they missed.
3. Applying the library SHALL be deterministic: the same group gives the
   same questions and the same SQL.

### Requirement 3: Answers

1. CEAP SHALL answer every applicable question with SQL compiled from
   its pattern and SHALL keep the question, the SQL, the result rows and
   the versions read.
2. The answer SHALL be worded by the language model under the guard of
   the dataset story: every number and quoted value in the text must be
   in the result, else CEAP shows a plain deterministic sentence.
3. The who-to-ask answer SHALL rank people by product need (no reviews,
   more sales), delivery recency, past review history, then the
   response-propensity champion score when one exists; the program it
   feeds keeps a 30-day cooldown.

### Requirement 4: Ranking and showing

1. CEAP SHALL rank questions by why they matter: a goal or template it
   can feed, then the size of the effect.
2. The dataset Overview SHALL show "Questions CEAP asked about this
   data": each with the answer, a chart, the SQL behind it and the
   action it suggests (for example "Ask these 135 people" opening a
   review-request program prefilled with the ranking).
3. `GET /datasets/{id}/questions` and the MCP read tool
   `list_questions` SHALL return the same questions.

### Requirement 5: Proposed questions

1. The language model MAY propose up to 5 extra questions from the
   schema and roles, each with SQL.
2. Proposed SQL SHALL pass the milestone 27 read-only validator: one
   SELECT, only the group's tables, row and cost caps.
3. A proposed question SHALL run only after a person accepts it.

### Requirement 6: Techniques

1. Role tagging SHALL use a cheap classifier first: rules over column
   names, types and value profiles, plus Bedrock Titan embeddings of the
   column name and meaning, cached per column. Only low-confidence
   columns go to the language model.
2. Join discovery SHALL propose links between READY datasets by value
   overlap of candidate keys and embedding similarity of column names,
   shown for one-click confirm, stored as milestone 31 joins.
3. Question generation SHALL use the pattern library as the floor, plus
   a retrieval-grounded language model that reads the profile, roles, a
   small glossary and similar past questions (the milestone 22 S3
   Vectors path) before it proposes questions (Requirement 5).
4. Segmentation: an RFM pattern SHALL apply to any group with person,
   time and amount, with quantile segments champions, at risk, dormant
   and new, and their counts.
5. Questions SHALL be ranked by effect size. Learned ranking and
   propensity-ranked ask lists with a holdout are milestone 34.
6. Bedrock spend for the dev checks SHALL stay under $0.25.

### Requirement 7: Proof on dev

1. On the Olist group the answers SHALL match the coordinator's Athena
   check (top category cama_mesa_banho 11,115 items in 9,417 orders;
   96,096 people, 2,997 repeat; 2,857 reviews on undelivered orders;
   144 products with no review; 135 people to ask) or each difference
   SHALL be explained.
2. The same engine SHALL produce sensible questions on online_retail_full
   and on a PaySim dataset, with no dataset-specific code.
