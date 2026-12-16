# Implementation Plan: Logs

Effort is in focused days, as in `docs/04-implementation-plan.md`.
Total: 9-12.5 days in two parts (was 6.5-9 before the changes for
scale). Start 39c1 after milestones 39a and 43a-43c are on `develop`.
Task 39c2.3 (telco churn) also needs milestone 39b.

Heavy work runs on AWS only. No task downloads HDFS v1 or any other log
file to the host; the opt-in benchmark (task 39c2.1) downloads only the
2,000-line Loghub samples.

Risks that could double a part:

- 39c1: `drain3` matching in Python may run far below the 10,000 lines
  per core-second guess. Task 2.5 measures it on HDFS v1 before the
  billion-line proof. If it is 10 times slower, the fix is a pre-pass
  that groups lines by their masked token count and first token before
  `match`, or more workers within the budget.
- 39c2: the billion-line runs cost more than the dev unit's Data jobs
  budget allows. The 43 estimate shows the cost before each run.

## Part 39c1: Logs at scale (5.5-7 days)

- [ ] 0. Contract (0.5 day)
  - [ ] 0.1 Reply status `handoff` with a source id; kinds `duration` and `count`; `make generate`

- [ ] 1. Log connector app (0.5 day)
  - [ ] 1.1 `logconn.Pull` answers `handoff` with the source; install checks the source's unit and access check
  - _Requirements: 1.1-1.3_

- [ ] 2. New files and the platform log job (3-3.5 days)
  - [ ] 2.1 `logrun`: bookmark and ledger; the 43 import with the `LastModified` filter and the ledger check; watermark and ledger written only on READY; no Glue on zero files
  - [ ] 2.2 `work.go` starts the import, then `ceap-<stage>-logs` with workers and timeout from the 43 estimate and the gate; staging prefix; 43 ingest from Parquet
  - [ ] 2.3 Format detection and archives; masks file shared with `drain3`; masking on executors
  - [ ] 2.4 Match on executors, stratified sample, mine on the driver, match again, `other`; the second pass as its own step with estimate and gate; event rows with the fixed column set and `extra`
  - [ ] 2.5 Measure lines per executor-second and driver mining time on HDFS v1 on dev; set the stage rate
  - _Requirements: 2.1-2.6, 3.1-3.5, 4.1-4.5_

- [ ] 3. Stable ids and personal data (1-1.5 days)
  - [ ] 3.1 Miner state saved and loaded per dataset; `LOGTPL#` texts per version and the merge map; attention item above 20,000 templates
  - [ ] 3.2 Same input and state give the same ids and rows
  - [ ] 3.3 Typed parameters; `<IP>` and `<EMAIL>` hashed after the 39a normaliser; template naming through the guard, the only model input
  - _Requirements: 5.1-5.2, 6.1-6.3_

- [ ] 4. HDFS v1 proof (0.5-1 day)
  - [ ] 4.1 HDFS v1 by 43 URL import from Zenodo to READY on dev; run time and cost in `docs/12-real-data.md`
  - _Requirements: 2.7, 10.1_

## Part 39c2: Accuracy, telco pack and the billion-line proof (3.5-5.5 days)

- [ ] 1. Grouping accuracy (0.5-1 day)
  - [ ] 1.1 Read the published Drain scores from the paper; record them in `docs/12-real-data.md`
  - [ ] 1.2 Repo-owned labelled fixture, 600 or more lines; CI accuracy at 0.95 or more
  - [ ] 1.3 `make log-bench`: download at run time, commit nothing, print scores
  - _Requirements: 7.1-7.3_

- [ ] 2. Billion-line proof (1.5-2 days)
  - [ ] 2.1 `logs_repeat.py` on dev: 90 shifted copies in 9 batches into the proof bucket
  - [ ] 2.2 9 runs, one batch each; stable ids; per-run numbers; delete the proof data after
  - _Requirements: 9.1-9.5_

- [ ] 3. Telco pack (1-1.5 days)
  - [ ] 3.1 `packs/telco/pack.yaml`; unknown kinds read as `other`
  - [ ] 3.2 Dated telco fixture with syslog network events
  - [ ] 3.3 Churn on subscribers through the 39b entity path; network complaint; IBM churn refused
  - _Requirements: 8.1-8.4_

- [ ] 4. Docs (0.5-1 day)
  - [ ] 4.1 Docs 02, 05, 08, 12, 15, README; sources pinned with attribution; `make check` green
  - _Requirements: 10.2, 10.3_
