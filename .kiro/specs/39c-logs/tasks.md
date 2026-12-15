# Implementation Plan: Logs

Effort is in focused days, as in `docs/04-implementation-plan.md`.
Total: 6.5-9 days. Start after milestone 39a is on `develop`. Task 5.3
(telco churn) also needs milestone 39b. One risk could double the
total: Spark matching of 11 million lines against the broadcast state
may need more than one tuning round to fit the 2-hour run timeout.

## Tasks

- [ ] 0. Contract (0.5 day)
  - [ ] 0.1 Reply status `handoff`; app permission `storage`; kinds `duration` and `count`; `make generate`

- [ ] 1. Log connector app (0.5-1 day)
  - [ ] 1.1 `logconn.Pull`: list new files, answer `handoff` with the list
  - [ ] 1.2 `storage` permission: manifest check, install text, read-only grant for the log job role
  - _Requirements: 1.1-1.3_

- [ ] 2. Platform log job (2-2.5 days)
  - [ ] 2.1 `work.go` starts `ceap-<stage>-logs` on `handoff`; staging prefix; ingest from Parquet; 2-hour timeout
  - [ ] 2.2 Format detection and archives; masks file shared with `drain3`
  - [ ] 2.3 Match known templates, mine unmatched lines on a sample, match again, the `other` pass
  - [ ] 2.4 Event rows with the fixed column set and `extra`
  - _Requirements: 2.1-2.5_

- [ ] 3. Stable ids and personal data (1-1.5 days)
  - [ ] 3.1 Miner state saved and loaded per dataset; `LOGTPL#` texts per version and the merge map
  - [ ] 3.2 Same input and state give the same ids and rows
  - [ ] 3.3 Typed parameters; `<IP>` and `<EMAIL>` hashed after the 39a normaliser; template naming through the guard
  - _Requirements: 3.1-3.3, 4.1-4.3_

- [ ] 4. Grouping accuracy (0.5-1 day)
  - [ ] 4.1 Read the published Drain scores from the paper; record them in `docs/12-real-data.md`
  - [ ] 4.2 Repo-owned labelled fixture, 600 or more lines; CI accuracy at 0.95 or more
  - [ ] 4.3 `make log-bench`: download at run time, commit nothing, print scores
  - _Requirements: 5.1-5.3_

- [ ] 5. Telco pack (1-1.5 days)
  - [ ] 5.1 `packs/telco/pack.yaml`; unknown kinds read as `other`
  - [ ] 5.2 Dated telco fixture with syslog network events
  - [ ] 5.3 Churn on subscribers through the 39b entity path; network complaint; IBM churn refused
  - _Requirements: 6.1-6.4_

- [ ] 6. Proof and docs (1 day)
  - [ ] 6.1 HDFS v1 from Zenodo to READY on dev; run time and cost
  - [ ] 6.2 Docs 02, 05, 08, 12, 15, README; sources pinned with attribution; `make check` green
  - _Requirements: 2.6, 7.1-7.3_
