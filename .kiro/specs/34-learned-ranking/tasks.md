# Implementation Plan: Learn what matters

## Tasks

- [ ] 1. Question events
  - [ ] 1.1 Add the arm and settings keys to the structure steering file
  - [ ] 1.2 `POST /datasets/{id}/questions/events`, validation, Firehose record, `question_events` table
  - [ ] 1.3 GUI card and MCP `list_questions` send a session id and events; dismiss button
  - [ ] 1.4 Property test: no event carries question text or a row value
  - _Requirements: 1.1-1.3_

- [ ] 2. Bandit ranker
  - [ ] 2.1 Prior from the milestone 33 score, weighted rewards, daily decay
  - [ ] 2.2 Thompson ordering with the 8-question cap and 2-per-kind rule
  - [ ] 2.3 Exploration guard: new arms 1 in 5 sessions, every arm once in 20
  - [ ] 2.4 Hourly `rank_update` fold with a condition write
  - [ ] 2.5 Property tests: every arm with a fact is shown within 20 sessions; a fold applied twice changes nothing
  - _Requirements: 2.1-2.7_

- [ ] 3. Checkpoint: `make check` green

- [ ] 4. Offline replay
  - [ ] 4.1 Seeded click model and simulated sessions
  - [ ] 4.2 Inverse-propensity replay with clipped weights and bootstrap interval
  - [ ] 4.3 Ranking policy as a milestone 23 candidate with a replay scorecard
  - [ ] 4.4 Test: learned policy within 10% of the best arm after 2,000 simulated sessions
  - _Requirements: 3.1-3.3_

- [ ] 5. Propensity-ranked ask lists
  - [ ] 5.1 Ask-list action turns a question's people into a draft program
  - [ ] 5.2 Holdout before ranking; ranked and random arms inside treated
  - [ ] 5.3 Champion scoring with the milestone 25 feature code; rule fallback line
  - [ ] 5.4 Readout with ranked, random and holdout arms and lift intervals
  - [ ] 5.5 Property tests: a person's arm does not depend on the score; random arm share within 1 point of 20%
  - _Requirements: 4.1-4.5_

- [ ] 6. Metrics, A/B and the GUI
  - [ ] 6.1 Session split by hash; daily metrics per policy
  - [ ] 6.2 `GET` and `PUT /ranking`, MCP `explain_ranking`, "why this order" line
  - _Requirements: 2.7, 5.1, 5.2_

- [ ] 7. Final checkpoint and Gate D
  - [ ] 7.1 `make check` green, coverage at or above 80%
  - [ ] 7.2 Deploy; replay scorecard on the simulated click model; Olist ask list on replay, ranked vs random vs holdout, with the replay limit stated
  - [ ] 7.3 Record Gate D in doc 04 only on real sessions and real asks; until then record the replay numbers as "not met, needs real users"
  - [ ] 7.4 Update docs 02, 06, 09 and README
  - _Requirements: 5.3-5.5, 6.1, 6.2_
