# Implementation Plan: Answer business questions across combined data

## Tasks

- [x] 1. Roles and dataset group
  - [ ] 1.1 `AssignRoles` from meaning words then column names, no dataset ids
  - [x] 1.2 `LoadGroup`: current READY confirmed version per table, joins from programs
  - [x] 1.3 Version-pin test: no compiled query reads a `ds_` table outside a pinned CTE
  - [x] 1.4 Features job pins each join to its recorded version
  - _Requirements: 1.1-1.4_

- [ ] 2. Pattern library and applicability
  - [ ] 2.1 Patterns top_items, people, trust, review_targets with needed roles
  - [ ] 2.2 `Apply` returns applicable questions and missing roles, deterministic
  - _Requirements: 2.1-2.3_

- [ ] 3. SQL compile and answers
  - [ ] 3.1 Compile each pattern to pinned SQL; parse rows to facts
  - [x] 3.2 `GET /datasets/{id}/questions` and MCP `list_questions`
  - [ ] 3.3 Store question, SQL, rows and versions read
  - [ ] 3.4 LLM wording under the story guard
  - _Requirements: 3.1-3.3, 4.3_

- [ ] 4. Overview cards
  - [x] 4.1 "Questions CEAP asked about this data" with chart, SQL and action
  - [ ] 4.2 Rank by goal fed, then effect size
  - _Requirements: 4.1, 4.2_

- [ ] 5. Proposed questions and actions
  - [ ] 5.1 LLM proposes up to 5 questions; read-only validator; human accept
  - [ ] 5.2 "Ask these N people" opens a review-request program with the ranking
  - _Requirements: 3.3, 5.1-5.3_

- [ ] 7. Techniques
  - [ ] 7.1 RFM segments pattern (person, time, amount)
  - [ ] 7.2 Role classifier: rules plus cached Titan embeddings, LLM for low confidence
  - [ ] 7.3 Join discovery by key value overlap and name similarity, one-click confirm
  - [ ] 7.4 RAG-grounded question proposals over the milestone 22 retrieval path
  - _Requirements: 6.1-6.6_

- [ ] 6. Proof on dev
  - [ ] 6.1 Olist group answers match the coordinator's Athena check
  - [ ] 6.2 Sensible questions on online_retail_full and a PaySim dataset
  - [ ] 6.3 Docs 02, 06, 12, README; `make check` green
  - _Requirements: 7.1, 7.2_
