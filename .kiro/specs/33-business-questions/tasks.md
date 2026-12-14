# Implementation Plan: Answer business questions across combined data

## Tasks

- [x] 1. Group and version pin
  - [x] 1.1 `LoadGroup`: current READY confirmed version and profile per table, joins from programs
  - [x] 1.2 `Discover`: key links with at least 50% value overlap, test datasets skipped
  - [x] 1.3 Version-pin test: no query reads a `ds_` table outside a pinned subquery
  - [x] 1.4 Features job pins the base table and each join to its recorded version
  - _Requirements: 1.1-1.3_

- [x] 2. Fact miners
  - [x] 2.1 Profile facts: concentration, repeated text, outliers, spikes
  - [x] 2.2 Query facts: date-order contradictions, repeats, skew, days by score, rate by category
  - [x] 2.3 Scores, support floors and variety (2 per kind first, 8 in total)
  - _Requirements: 2.1-2.7, 3.1, 3.2_

- [x] 3. API, MCP and Overview
  - [x] 3.1 `GET /datasets/{id}/questions` and MCP `list_questions`
  - [x] 3.2 Overview card with finding, chart, SQL and action
  - [x] 3.3 Store question, SQL, rows and versions read, instead of mining on every call (item `QUESTIONS#<id>`/`LATEST`; mined after the anomaly step of each ingest and again when a read version is no longer current)
  - _Requirements: 4.1, 4.2_

- [x] 4. Language model steps
  - [x] 4.1 RAG-grounded wording of each question under the story guard (`wording.go`: at mining time, Titan embeddings rank profile, role, schema-summary and glossary passages per fact in memory; the stage model words the question; kept only when every number and quoted value is in the fact, a number of the mined question stays (numbers inside identifiers do not count), and every column word it uses belongs to the fact's columns, their roles or a small synonym list (`meaning.go`); otherwise the mined sentence stays)
  - [x] 4.2 Proposed next SQL through the read-only validator, accepted by a person (`drill.go`: the model proposes a condition and a group column; the milestone 27 rule validator checks the condition, personal columns cannot be grouped, code builds the pinned SQL; `POST /datasets/{id}/questions/{n}/drill` runs it and stores the rows)
  - [x] 4.3 Role tagging with cached Titan embeddings, LLM for low confidence (`roles.go`: rules over names, types and value profiles; columns under 0.8 confidence are compared with role descriptions by Titan embeddings cached as `EMBED#<hash>`/`TITAN`; columns still under 0.6 go to the stage model in one call per group; tagged at mining time and shown with confidence on the Columns tab, while the meanings form stays the person's correction)
  - [x] 4.4 Join links shown for one-click confirm into milestone 31 joins (Discover keeps each found link with its value overlap and name match; the Overview card 'Tables linked to this data' has 'Use this link', which calls `POST /datasets/{id}/links`, stores `GROUP#<id>`/`JOINS` and mines again; `LoadGroup` joins confirmed tables like program joins, so questions and prefilled programs read them)
  - _Requirements: 3.3, 5.1, 5.3_

- [x] 5. More facts and actions
  - [x] 5.1 RFM segments for person, time and amount (fifths of recency, frequency and spend per person: champions, loyal, new, at risk, dormant)
  - [x] 5.2 Review targeting and the pattern floor (`targeting.go`: for a group with an order key, a status, a person, a scored review table and a line table with an item, the items with no review and the people who own them in done orders with no review, ranked by item sales, then the champion response model's score when a program of the group has one (`model.go`; the prefilled spec then carries a `rank:` block), then delivery recency, then past reviews; without a champion the fact says the order is by rule; its next step opens a prefilled review program with a 30-day cooldown. `floor.go`: common item and person values only when mining yields fewer than 3 facts)
  - [x] 5.3 Actions open a prefilled program, check or data request (`next` on each question: contradictions propose a check rule, repeats and segments start `customer-value`, days by score starts `review-request`, repeated placeholder text opens the data request card)
  - _Requirements: 5.2_

- [x] 6. Proof on dev
  - [x] 6.1 Olist, online_retail_full and PaySim get different top questions on dev (smoke `TestQuestionsAreMinedFromEachDataset`, 2026-12-14)
  - [x] 6.2 Olist numbers match the coordinator's Athena check or are explained (docs/12-real-data.md)
  - [x] 6.3 Docs 02, 06, 12, README; `make check` green (Go internal 94.6%, Python 95.5%, infra 273, web 220, e2e 20 passed)
  - _Requirements: 6.1, 6.2_
