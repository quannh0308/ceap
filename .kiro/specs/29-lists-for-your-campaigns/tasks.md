# Implementation Plan: Lists for your campaigns

## Tasks

- [x] 1. Programs on a schedule
  - [x] 1.1 `schedule` and `approve` in the spec schema and validation
  - [x] 1.2 One Scheduler schedule per program, created and removed with it (a new version set to `manual` removes it; there is no program delete route, and `approve: every_run` is not enforced yet)
  - [x] 1.3 Schedule card on the Setup tab with the next run time
  - _Requirements: 1.1-1.4, 6.2_

- [ ] 2. Hand-off action
  - [x] 2.1 `hand_off` kind, executor, S3 and webhook destinations
  - [x] 2.2 Control group never handed off; idempotent per run (properties)
  - [ ] 2.3 Hand off card with a test batch; run page file link (the Runs tab names each real run's file and how many it holds; the Hand off card and the test batch are not built yet)
  - _Requirements: 2.1-2.4, 6.1_

- [ ] 3. Checkpoint: make check green

- [ ] 4. Delivery receipts and the readout
  - [ ] 4.1 Statuses on `POST /results`, receipts file, `unknown` after the window (statuses built; the readout counts a hand-off with no receipt after the window as `unknown` and warns `receipts_unknown`; a receipts file is replayed with `ceap receipts send`; a file dropped in S3 is not read)
  - [ ] 4.2 Runs tab counts; readout on sent actions (the readout and the Overview show handed off, sent, skipped, failed, unknown and pending; per-run counts on the Runs tab are not built yet)
  - _Requirements: 3.1-3.3, 6.3_

- [x] 5. Success from later behaviour
  - [x] 5.1 Outcome query in the outcomes job with a window and value
  - [x] 5.2 Overview result sentence with value and interval
  - _Requirements: 4.1-4.3, 6.4_

- [ ] 6. Checkpoint: make check green

- [ ] 7. customer-value app and pack
  - [ ] 7.1 Tier checks and three templates (three templates built: win back, reward top, wake dormant; the value-tier dataset checks are not built yet)
  - [ ] 7.2 Tier chart and "needs" lines; new program flow templates
  - _Requirements: 5.1-5.3, 6.5_

- [ ] 8. Final checkpoint
  - [ ] 8.1 `make check` green, coverage at or above 80%
  - [ ] 8.2 Deploy; PaySim weekly win-back run on dev with an S3 hand-off,
    a replayed receipt file and an outcome readout
  - [ ] 8.3 Update docs 02, 05, 06, 08, 11 and the README
  - _Requirements: 7.1, 7.2_
