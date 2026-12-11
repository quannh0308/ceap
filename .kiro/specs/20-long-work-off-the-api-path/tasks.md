# Implementation Plan: Long work off the API path

## Tasks

- [ ] 1. Queue, dead-letter queue and worker
  - [ ] 1.1 CDK: queue, DLQ, worker Lambda, DLQ handler, alarm
  - [ ] 1.2 Worker reuses the connector trigger without the API budget
  - [ ] 1.3 CDK assertions and Go unit tests
  - _Requirements: 2.1, 2.3, 3.1_

- [ ] 2. Accept now, work later
  - [ ] 2.1 202 on the run route, `GET /connector-runs/{id}`, run items
  - [ ] 2.2 Scheduler targets the queue
  - [ ] 2.3 Duplicate-delivery property test
  - _Requirements: 1.1-1.3, 2.2, 4.2_

- [ ] 3. Checkpoint: make check green

- [ ] 4. GUI shows queued and running connector runs
  - _Requirements: 3.2_

- [ ] 5. Final checkpoint
  - [ ] 5.1 `make check` green, coverage at or above 80%
  - [ ] 5.2 Deploy, then the full UCI file through the connector on dev
  - [ ] 5.3 Update `docs/08-app-store.md` connector section and doc 07
  - _Requirements: 4.1_
