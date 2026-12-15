# Implementation Plan: A brain for the data home

## Tasks

- [x] 0. Contract: `DataBrain`, `LearnedModel`, `Driver`, brain operations, optional action and product fields, pending handlers

- [x] 1. Labels and features
  - [x] 1.1 `brain.PlanOutcomes` from roles, missing-role reasons
  - [x] 1.2 `jobs/glue/brain.py`: examples per outcome, pinned, time split
  - [x] 1.3 Leak test
  - _Requirements: 1.1-1.3_

- [x] 2. Train and judge
  - [x] 2.1 Rule baseline per outcome on the test rows
  - [x] 2.2 Bootstrap AUC gap and lift at top 10% judge
  - [x] 2.3 Drivers with direction; registry fields; cost estimate
  - _Requirements: 2.1-2.4_

- [x] 3. Decide
  - [x] 3.1 Score tables per outcome
  - [x] 3.2 Expected-value ranking, chance and drivers on actions
  - [x] 3.3 `watch-late-orders`, risk in status columns and products
  - _Requirements: 3.1-3.3_

- [x] 4. Learn again
  - [x] 4.1 Learn after ingest and weekly; brain API and loop state
  - [x] 4.2 Campaign outcome records with holdout
  - _Requirements: 4.1, 4.2_

- [x] 5. Infra: brain Glue job, schedule, routes, IAM

- [x] 6. Web: "What CEAP learned" page, Why panel, Summary values, product risk
  - _Requirements: 5.1, 5.2_

- [ ] 7. Proof
  - [x] 7.1 Olist learn run on dev; numbers in docs 12
  - [x] 7.2 No-context review of the brain page; fixes: learning linked to actions, plain verdicts, honest Why panels, strict risk cut, grouped actions, learned line on the summary
  - [x] 7.3 Docs 02, 04, 06, README; `make check` green
  - _Requirements: 6.1, 6.2_
