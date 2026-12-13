# Implementation Plan: Long work off the API path

## Tasks

- [x] 1. Queue, dead-letter queue and worker
  - [x] 1.1 CDK: queue, DLQ, worker Lambda, DLQ handler, alarm
  - [x] 1.2 Worker reuses the connector trigger without the API budget
  - [x] 1.3 CDK assertions and Go unit tests
  - _Requirements: 2.1, 2.3, 3.1_

- [x] 2. Accept now, work later
  - [x] 2.1 202 on the run route, `GET /connector-runs/{id}`, run items
  - [x] 2.2 Scheduler targets the queue
  - [x] 2.3 Duplicate-delivery property test
  - _Requirements: 1.1-1.3, 2.2, 4.2_

- [x] 3. Checkpoint: make check green

- [x] 4. GUI shows queued and running connector runs
  - _Requirements: 3.2_

- [x] 5. Final checkpoint
  - [x] 5.1 `make check` green, coverage at or above 80%
  - [x] 5.2 Deploy, then the full UCI file through the connector on dev
  - [x] 5.3 Update `docs/08-app-store.md` connector section and doc 07
  - _Requirements: 4.1_
