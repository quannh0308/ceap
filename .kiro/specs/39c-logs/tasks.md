# Implementation Plan: Logs

Effort is in focused days, as in `docs/04-implementation-plan.md`.
Total: 11.5-16 days in two parts (6.5-9 before the changes for scale;
9-12.5 in the first scale draft; the review of 2026-12-16 added the
`append` dataset, the ledger write, the first listing, the stored
second-pass input and the unpack step). Start 39c1 after milestones
39a and 43a-43c are on `develop`. Task 39c2.3 (telco churn) also needs
milestone 39b.

Heavy work runs on AWS only. No task downloads HDFS v1 or any other log
file to the host; the opt-in benchmark (task 39c2.1) downloads only the
2,000-line Loghub samples.

Risks that could double a part:

- 39c1: `drain3` matching in Python may run far below the 10,000 lines
  per core-second guess. Task 2.6 measures it on HDFS v1 before the
  billion-line proof. If it is 10 times slower, the fix is a pre-pass
  that groups lines by their masked token count and first token before
  `match`, or more workers within the budget.
- 39c1: the per-run profile (sketches, sample thinning) is new code on
  the 43 profile, and 43c may land with a shape it does not fit.
- 39c2: the billion-line runs cost more than the dev unit's Data jobs
  budget allows. The 43 estimate shows the cost before each run, and
  the owner sets the proof budget (recommendation: $50 for 43c and
  39c2.2 together).

## Part 39c1: Logs at scale (7.5-9.5 days)

- [x] 0. Contract (0.5 day)
  - [x] 0.1 Reply status `handoff` with a source id; kinds `duration` and `count`; `make generate`

- [x] 1. Log connector app (0.5 day)
  - [x] 1.1 `logconn.Pull` answers `handoff` with the source; install checks the source's unit, access check and `logs` target
  - _Requirements: 1.1-1.3_

- [ ] 2. New files and the platform log job (4-4.5 days)
  - [x] 2.1 `logrun`: bookmark and ledger; the 43 import with the `LastModified` filter, the overlap setting and the ledger check; file items by `BatchWriteItem`, then the conditional watermark; a crash between the two; tests with more than 100 files and a late file; no Glue on zero files
  - [ ] 2.2 First listing: S3 Inventory report input and the `logs` object cap (built: the cap `imports.maxObjectsLogs`, 5,000,000, and the refusal with the count; left: reading an S3 Inventory report)
  - [x] 2.3 `ceap-<stage>-logrun` state machine with gate states; the unpack Lambda under the ingest role (archive cap, `.gz` parts of about 128 MB uncompressed); the log job under the ingest role; staging prefix under `logwork/`
  - [x] 2.4 Format detection; masks file shared with `drain3`; masking on executors
  - [x] 2.5 Match on executors, stratified sample, mine on the driver, match again, `other` stored masked under `logwork/<dataset>/<run>/other/`; the second pass as its own step on the stored lines, with estimate and gate; event rows with the fixed column set and `extra`
  - [x] 2.6 Measure lines per executor-second and driver mining time on HDFS v1 on dev; set the stage rate in lines
  - _Requirements: 2.1-2.6, 3.1-3.6, 4.1-4.5_

- [x] 3. One dataset, many runs (1-1.5 days)
  - [x] 3.1 Test first: append ingest deletes only `_run = r`; a rerun leaves the row count the same; per-run HLL sketches give the same distinct count as one pass; confirm counts add across runs; the sample thin step keeps shares by run rows and stays the same for the same runs
  - [x] 3.2 The dataset page shows version 1 with its runs and rows
  - _Requirements: 2.8_

- [ ] 4. Stable ids and personal data (1-1.5 days)
  - [x] 4.1 Miner state saved and loaded per dataset; `LOGTPL#` texts per version and the merge map; attention item above 20,000 templates
  - [x] 4.2 Same input and state give the same ids and rows
  - [ ] 4.3 Typed parameters; `<IP>` and `<EMAIL>` hashed after the 39a normaliser; ingest `--skip_detect` on the parameter columns; template naming through the guard, the only model input (built: all but the naming; an event type is the template text cut to 80 characters, and no model is called)
  - _Requirements: 5.1-5.2, 6.1-6.3_

- [ ] 5. HDFS v1 proof (0.5-1 day)
  - [ ] 5.1 HDFS v1 by 43 URL import from Zenodo to READY on dev; run time and cost in `docs/12-real-data.md`; `make check` green
  - _Requirements: 2.7, 10.1_

## Part 39c2: Accuracy, telco pack and the billion-line proof (4-6.5 days)

- [ ] 1. Grouping accuracy (0.5-1 day)
  - [ ] 1.1 Read the published Drain scores from the paper; record them in `docs/12-real-data.md`
  - [ ] 1.2 Repo-owned labelled fixture, 600 or more lines; CI accuracy at 0.95 or more
  - [ ] 1.3 `make log-bench`: download at run time, commit nothing, print scores
  - _Requirements: 7.1-7.3_

- [ ] 2. Billion-line proof (2-3 days)
  - [ ] 2.1 `logs_repeat.py` on dev: 90 shifted copies in 9 batches into the proof bucket, parts of about 128 MB uncompressed
  - [ ] 2.2 9 runs, one batch each; stable ids; all runs in version 1, about 1 billion rows; a rerun of one run; per-run numbers; delete the proof data after
  - _Requirements: 9.1-9.5_

- [ ] 3. Telco pack (1-1.5 days)
  - [ ] 3.1 `packs/telco/pack.yaml`; unknown kinds read as `other`
  - [ ] 3.2 Dated telco fixture with syslog network events
  - [ ] 3.3 Churn on subscribers through the 39b entity path; network complaint; IBM churn refused
  - _Requirements: 8.1-8.4_

- [ ] 4. Docs (0.5-1 day)
  - [ ] 4.1 Docs 02, 05, 08, 12, 15, README; sources pinned with attribution; `make check` green
  - _Requirements: 10.2, 10.3_
