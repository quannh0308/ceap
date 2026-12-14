# Implementation Plan: Combine datasets

## Tasks

- [x] 1. Spec and validation
  - [x] 1.1 `joins` in the spec; names, limits and placeholders `{{dataset:<name>}}` checked
  - [x] 1.2 Joined datasets must exist, be READY and confirmed at create
  - _Requirements: 1.1-1.4_

- [x] 2. Runs record every dataset they read
  - [x] 2.1 Pick a version per join; store it on the run; return it from `GET /runs/{id}`
  - [x] 2.2 The run workflow passes `--joins` to the gaps job
  - _Requirements: 2.1, 2.2_

- [x] 3. Glue jobs resolve the joined tables
  - [x] 3.1 Gaps job: snapshot each join at its version and run day
  - [x] 3.2 Features job: the same placeholders (the job takes `--joins`; the train workflow does not pass it yet, see design.md)
  - [x] 3.3 Relation check written as a `relation` finding
  - _Requirements: 2.3, 4.1, 4.3_

- [ ] 4. API and GUI
  - [ ] 4.1 Program and run responses carry the joins and the datasets read
  - [ ] 4.2 Program page "Combines" and dataset page "Used by programs"
  - [ ] 4.3 Relation finding in plain words
  - _Requirements: 3.1, 3.2, 4.2_

- [ ] 5. Proof on dev
  - [ ] 5.1 Fixture `fixtures/m31/` with orders, customers and reviews
  - [ ] 5.2 Deploy; a combined dry run finds the known gap count
  - _Requirements: 5.1, 5.2_

- [ ] 6. Final checkpoint
  - [ ] 6.1 `make check` green
  - [ ] 6.2 Docs 02, 04, 05, 06 and the README status
