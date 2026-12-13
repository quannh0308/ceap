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

- [x] 3. Checkpoint: make check green (Go internal 95.0%, Python 95.49%, infra 268 tests, web 205 tests; the demo e2e walk at 390 px times out, also open in milestone 25)

- [ ] 4. Delivery receipts and the readout
  - [ ] 4.1 Statuses on `POST /results`, receipts file, `unknown` after the window (statuses built; the readout counts a hand-off with no receipt after the window as `unknown` and warns `receipts_unknown`; a receipts file is replayed with `ceap receipts send`; a file dropped in S3 is not read)
  - [ ] 4.2 Runs tab counts; readout on sent actions (the readout and the Overview show handed off, sent, skipped, failed, unknown and pending; per-run counts on the Runs tab are not built yet)
  - _Requirements: 3.1-3.3, 6.3_

- [x] 5. Success from later behaviour
  - [x] 5.1 Outcome query in the outcomes job with a window and value
  - [x] 5.2 Overview result sentence with value and interval
  - _Requirements: 4.1-4.3, 6.4_

- [x] 6. Checkpoint: make check green (as task 3)

- [x] 7. customer-value app and pack
  - [x] 7.1 Tier checks and three templates (three templates built and run on dev 2026-12-13 on 5,000 PaySim rows: reward top found 251, wake dormant 3,863, win back 57; the checks job stores one `value_tier:<amount>` item on a dataset with a person key, a time column and an amount; on dev the 5,000-row PaySim set has 255 top, 3,558 dormant, 1,187 new, 0 at risk and 0 growing, because each PaySim customer pays once)
  - [x] 7.2 Tier chart and "needs" lines; new program flow templates (the needs say "255 top customers by amount: reward them with ...", not "had no offer in 90 days", because CEAP does not yet join past hand-offs into the tiers; the new program flow shows the three templates only on a dataset with tiers, first, with their counts; the Hand off card in Connect actions is task 2.3)
  - _Requirements: 5.1-5.3, 6.5_

- [ ] 8. Final checkpoint
  - [ ] 8.1 `make check` green, coverage at or above 80% (coverage met; one demo e2e test, the walk at 390 px, times out)
  - [ ] 8.2 Deploy; PaySim weekly win-back run on dev with an S3 hand-off,
    a replayed receipt file and an outcome readout (on dev 2026-12-13 run
    01M9RNQPYPNZDH7VGNA3GV890Q handed 49 customers off in one JSONL file;
    receipts 37 sent, 4 skipped, 1 failed, 7 pending; the readout's
    delivery block matched exactly; simulated outcome value 55,098.42
    acted-on against 145,546.47 control, difference -90,448.05, interval
    -242,437.21 to 61,541.11, on 37 and 8 customers. Receipts were posted
    to `POST /results` one by one, not replayed from a file with
    `ceap receipts send`; a separate smoke proved the weekly schedule and
    its scheduled run, which waited for approval)
  - [ ] 8.3 Update docs 02, 05, 06, 08, 11 and the README
  - _Requirements: 7.1, 7.2_
