# Implementation Plan: Lists for your campaigns

## Tasks

- [x] 1. Programs on a schedule
  - [x] 1.1 `schedule` and `approve` in the spec schema and validation
  - [x] 1.2 One Scheduler schedule per program, created and removed with it (a new version set to `manual` removes it; there is no program delete route, and `approve: every_run` is not enforced yet)
  - [x] 1.3 Schedule card on the Setup tab with the next run time
  - _Requirements: 1.1-1.4, 6.2_

- [x] 2. Hand-off action
  - [x] 2.1 `hand_off` kind, executor, S3 and webhook destinations
  - [x] 2.2 Control group never handed off; idempotent per run (properties)
  - [x] 2.3 Hand off card with a test batch; run page file link (the card sits on the Setup tab, next to Connect actions; it names the file, its fields and both receipt paths, and the test batch is a download of three made-up rows built in the browser, so no test file lands in S3 and its receipt tokens are not valid; the run page names the file and its receipts; the per-program receipt secret shown once is not built, because receipts are signed per row)
  - _Requirements: 2.1-2.4, 6.1_

- [x] 3. Checkpoint: make check green (Go internal 95.0%, Python 95.49%, infra 268 tests, web 205 tests; the demo e2e walk at 390 px times out, also open in milestone 25)

- [x] 4. Delivery receipts and the readout
  - [x] 4.1 Statuses on `POST /results`, receipts file, `unknown` after the window (the readout counts a hand-off with no receipt after the window as `unknown` and warns `receipts_unknown`; a receipts file is replayed with `ceap receipts send`, or dropped as `handoff/<program>/<runId>.receipts.jsonl`, where an EventBridge rule on the artifacts bucket passes its key to the API function, which captures each line through the same token check; bad lines are counted as rejected and skipped)
  - [x] 4.2 Runs tab counts; readout on sent actions (the readout and the Overview show handed off, sent, skipped, failed, unknown and pending; `GET /runs/{id}` counts gain `receipts`, and the Runs tab shows sent, skipped, failed and the rest as pending or unknown per run)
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

- [x] 8. Final checkpoint
  - [x] 8.1 `make check` green, coverage at or above 80% (Go internal 95.0%, Python 95.52% on 228 tests, infra 271 tests, web 214 tests, e2e 20 passed and 1 skipped; the demo walk at 390 px timed out because the fixed Retail bank tour card covered the "Open the run" link on a phone, so the click waited 30 s; milestone 28 put the tour in the page flow below 840 px, and the walk now passes)
  - [x] 8.2 Deploy; PaySim weekly win-back run on dev with an S3 hand-off,
    a replayed receipt file and an outcome readout (on dev 2026-12-13 the
    weekly program smoke-winback-202612132209, run
    01M9RQ8WQMXGV2EHAEG605QZJQ, handed 51 customers off in one JSONL file;
    a receipts file dropped next to it in S3 was read by the API function:
    38 sent, 5 skipped, 1 failed, 7 with no receipt; the readout's delivery
    block matched (7 pending inside the 3-day window); simulated outcome
    value 74,079.49 acted-on against 66,617.11 control, difference
    7,462.38, interval -116,510.28 to 131,435.05, on 38 and 6 customers.
    The test removed its program, schedule, app install and files. A
    separate smoke proved the weekly schedule and its scheduled run, which
    waited for approval)
  - [x] 8.3 Update docs 02, 05, 06, 08, 11 and the README
  - _Requirements: 7.1, 7.2_
