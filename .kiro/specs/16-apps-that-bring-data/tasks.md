# Implementation Plan: Apps that bring data

## Overview

Add the connector contract and trigger, the schedule and lock, then ship
`csv-url-connector`. Each task is one commit with its tests.

## Tasks

- [x] 1. Add the connector contract and trigger
  - [x] 1.1 Add `TriggerConnector` with the lock and the presigned upload
  - [x] 1.2 Tests with fakes and the `rapid` lock test
  - _Requirements: 1.1, 1.2, 1.3, 2.2, 4.1_

- [x] 2. Add connector schedules
  - [x] 2.1 Create and delete `ceap-<stage>-app-<id>-<dataset>` schedules
  - [x] 2.2 Show the last connector failure on the dataset
  - [x] 2.3 Tests and CDK assertions
  - _Requirements: 2.1, 2.3_

- [ ] 3. Checkpoint: make check green

- [ ] 4. Ship `csv-url-connector`
  - [ ] 4.1 Add the app with its manifest, handler and tests
  - _Requirements: 3.1, 3.2_

- [ ] 5. Final checkpoint
  - [ ] 5.1 `make check` green with coverage at or above 80%
  - [ ] 5.2 Smoke test on dev
  - [ ] 5.3 Self-review against `code-standards.md`
  - _Requirements: 4.2, 4.3_

## Notes

- Depends on milestone 15 for the app stack and the signed transport.
