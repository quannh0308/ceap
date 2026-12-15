# Implementation Plan: Data home, products and actions

## Tasks

- [x] 0. Contract
  - [x] 0.1 OpenAPI operations and schemas, generated code, MCP read tools, pending handlers
  - _Requirements: all_

- [x] 1. Backend: family, home and customers
  - [x] 1.1 `home/family.go`: table roles and family name
  - [x] 1.2 `home/home.go` and `GET /datasets/{id}/home`
  - [x] 1.3 `home/customers.go` and `GET /datasets/{id}/customers`
  - _Requirements: 2.1-2.5, 4.1-4.3_

- [x] 2. Backend: product rollup
  - [x] 2.1 `jobs/glue/rollup.py` with pinned versions and flags
  - [x] 2.2 Rollup state item, run after mining, `GET /datasets/{id}/products`
  - _Requirements: 3.1-3.4_

- [x] 3. Backend: actions
  - [x] 3.1 `home/actions.go` rules, ranking, state and blocked reason
  - [x] 3.2 `POST /datasets/{id}/actions/{actionId}/start`: campaign program with schedule, holdout and cooldown; data request; idempotent
  - [x] 3.3 `GET /datasets/{id}/actions`
  - _Requirements: 5.1-5.5_

- [x] 4. Backend: status columns
  - [x] 4.1 `jobs/glue/status.py` and the setting item
  - [x] 4.2 Runs on turn-on, after ingest and after each program run
  - [x] 4.3 `GET` and `PUT /datasets/{id}/status`
  - _Requirements: 6.1-6.3_

- [x] 5. Infra
  - [x] 5.1 API routes, Glue jobs, state machine steps, IAM
  - _Requirements: 3.1, 6.2_

- [x] 6. Web
  - [x] 6.1 Nested menu, routes, old tab redirects, family-grouped data list
  - [x] 6.2 Summary (option A)
  - [x] 6.3 Products workbench (option C) with bulk start
  - [x] 6.4 Customers, Quality
  - [x] 6.5 Actions inbox (option B) with Why panel
  - [x] 6.6 Details: tables and links, columns and checks, status columns
  - _Requirements: 1.1-1.4, 2.1-2.5, 3.2-3.4, 4.1-4.3, 5.5, 6.3_

- [ ] 7. Proof
  - [x] 7.1 Deploy to dev (945304529654; the other dev account is closed); Olist numbers match Athena (430 people for the top product: 431 customer ids, 430 people)
  - [x] 7.2 Online retail and PaySim pages (both say why there is no product summary; online retail lists items on order lines in one table, so a single-table rollup is a follow-up)
  - [x] 7.3 No-context usability review on the Summary (top 10 problems fixed at 21e896f)
  - [x] 7.4 Docs 02, 04, 06, 12, README; `make check` green
  - _Requirements: 7.1-7.3_
