# Implementation Plan: Data home, products and actions

## Tasks

- [x] 0. Contract
  - [x] 0.1 OpenAPI operations and schemas, generated code, MCP read tools, pending handlers
  - _Requirements: all_

- [ ] 1. Backend: family, home and customers
  - [ ] 1.1 `home/family.go`: table roles and family name
  - [ ] 1.2 `home/home.go` and `GET /datasets/{id}/home`
  - [ ] 1.3 `home/customers.go` and `GET /datasets/{id}/customers`
  - _Requirements: 2.1-2.5, 4.1-4.3_

- [ ] 2. Backend: product rollup
  - [ ] 2.1 `jobs/glue/rollup.py` with pinned versions and flags
  - [ ] 2.2 Rollup state item, run after mining, `GET /datasets/{id}/products`
  - _Requirements: 3.1-3.4_

- [ ] 3. Backend: actions
  - [ ] 3.1 `home/actions.go` rules, ranking, state and blocked reason
  - [ ] 3.2 `POST /datasets/{id}/actions/{actionId}/start`: campaign program with schedule, holdout and cooldown; data request; idempotent
  - [ ] 3.3 `GET /datasets/{id}/actions`
  - _Requirements: 5.1-5.5_

- [ ] 4. Backend: status columns
  - [ ] 4.1 `jobs/glue/status.py` and the setting item
  - [ ] 4.2 Runs on turn-on, after ingest and after each program run
  - [ ] 4.3 `GET` and `PUT /datasets/{id}/status`
  - _Requirements: 6.1-6.3_

- [ ] 5. Infra
  - [ ] 5.1 API routes, Glue jobs, state machine steps, IAM
  - _Requirements: 3.1, 6.2_

- [ ] 6. Web
  - [ ] 6.1 Nested menu, routes, old tab redirects, family-grouped data list
  - [ ] 6.2 Summary (option A)
  - [ ] 6.3 Products workbench (option C) with bulk start
  - [ ] 6.4 Customers, Quality
  - [ ] 6.5 Actions inbox (option B) with Why panel
  - [ ] 6.6 Details: tables and links, columns and checks, status columns
  - _Requirements: 1.1-1.4, 2.1-2.5, 3.2-3.4, 4.1-4.3, 5.5, 6.3_

- [ ] 7. Proof
  - [ ] 7.1 Deploy to both dev accounts; Olist numbers match Athena
  - [ ] 7.2 Online retail and PaySim pages
  - [ ] 7.3 No-context usability review on the Summary
  - [ ] 7.4 Docs 02, 04, 06, README; `make check` green
  - _Requirements: 7.1-7.3_
