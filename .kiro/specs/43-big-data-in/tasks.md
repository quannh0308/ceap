# Implementation Plan: Big data in

Effort is in focused days, as in `docs/04-implementation-plan.md`. All
sizes are estimates. Total: 20-28 days in four parts (the first draft
said 15-22; the review of 2026-12-16 added the gate on every state
machine job, sizing of every job that reads a dataset, schema groups,
per-version partitions, the copier's KMS and account rules, versioned
lifecycle and the client part list). Each part ships alone and has its
own row in the plan. Every task writes its tests first: the test is in
the same commit, and it failed before the code was written.

Build order: 43a.0 first; then 43a, 43b and 43d side by side; then 43c,
which needs the import path, the estimate and the gate. The build
starts after 41d and 39a, which are on `develop`.

Heavy work runs on AWS only. No task downloads data to the host, packs
files there, or runs a large local Spark job. Local tests use fixtures
of at most a few MB.

Risks that could double a part:

- 43c: the measured ingest rate on 1 billion rows may be below the
  4,900 rows per worker-second of the 10 million row CSV run (doc 10);
  at that rate 1 billion rows already need about 57 worker-hours.
  Task 43c.0 measures the rate on a 10% slice first.
- 43b: moving the gate into every state machine touches five workflows
  and the API wrapper. A workflow that starts Glue in a way the CDK
  walk does not see would stay ungated.
- 43a: `UploadPartCopy` full-object checksums may not work as the
  design assumes, and dev Lambda concurrency (10) slows the copy. Task
  43a.0 checks them first and asks for the quota raise.

## Part 43a: Import from S3 and URLs (5.5-8 days)

- [x] 43a.0 Contract and gates (2026-12-16; answers in the design's "Things to check" table) (1-1.5 days)
  - [x] 0.1 Routes, `Source` (with `target`, `ownerAccount`, `inventory`), `Import`, dataset `kind` (`snapshot`, `append`), statuses `ESTIMATED` and `COPYING`, the 41b1 declarations (`approve` for sources, `build` for imports); `make generate` (dataset `kind` and the source `inventory` field wait for 39c, their only users)
  - [x] 0.2 Gate on dev with one 6 GiB generated object: `UploadPartCopy` with `x-amz-copy-source-if-match` and the expected owner, `CompleteMultipartUpload` with `FULL_OBJECT` CRC64NVME, the distributed map S3 item reader with batches; record the answers in the design's "Things to check" table
  - [x] 0.3 Read the NYC TLC bucket name, Region, owner account (if readable) and yellow prefix from AWS (one `ListObjectsV2` from a Lambda on dev); record them
  - [x] 0.4 Create a 150-column Iceberg table on dev with the metrics property; read `$files` from Athena: `record_count`, `null_value_counts`, `column_sizes`, bounds, past column 100; record whether S3 Tables keeps them and the string truncation
  - [x] 0.5 Ask for the dev Lambda concurrency raise to 1,000 before the proof; read the Glue account quotas
  - _Requirements: 1.1, 2.2, 2.3, 5.2, 10.1_

- [x] 43a.1 Sources and access (1.5-2 days)
  - [x] 1.1 Test first: register `s3` (`bucket-policy`, `open`) and `url` sources with a target; open bucket not in the stage list is refused; a `bucket-policy` source without an owner account is refused; the policy text to paste names the copier ARN and the prefix only
  - [x] 1.2 Access check (`ListObjectsV2` of 1 key, `HeadObject` with the expected owner) with plain-word answers per missing right
  - [x] 1.3 Copier role in CDK; `infra/test/copier-iam.test.ts`: reads only where `aws:ResourceAccount` is in `sourceAccounts` or on listed open and proof buckets; no `GetObject` on landing; `ListBucket` on landing `imports/*`; KMS `Decrypt` and `GenerateDataKey` on the stage key only with the landing-bucket encryption context; no `s3tables`, personal bucket, state table or secrets; write only on `imports/*`
  - _Requirements: 1.1-1.7, 4.3_

- [x] 43a.2 S3 import (the S3 Inventory input and the `logwork/` grants wait for 39c) (1.5-2 days)
  - [x] 2.1 Test first: list loop with continuation tokens, the include pattern and the target allowlist; mixed CSV and Parquet refused for `ingest`; the object caps; inventory report as input; plan split at 512 MiB into a parts file and a completes file; property: every byte once, at most 10,000 parts
  - [x] 2.2 `ceap-<stage>-import` state machine and the copier Lambda: copy with ETag conditions and the owner header, retries, the second map for completes after the first ends, abort on failure, rerun skips objects from a landing listing; `MaxConcurrency` 2 on dev
  - [x] 2.3 Hand off to the target's workflow with `--manifest_uri`; the ingest role reads `imports/*` and `logwork/*`; lifecycle rules on `imports/`, `uploads/` and `logwork/` with noncurrent expiry, delete markers and incomplete uploads; CDK test for each rule
  - _Requirements: 2.1-2.8, 4.1-4.3_

- [ ] 43a.3 URL import (3.1 and 3.2 built, the SHA-256 verify Lambda with 43b; 3.3 left) (1-1.5 days)
  - [x] 3.1 Test first: https only; private, loopback, link-local and unique-local addresses refused before and after redirects; the checked address is the one used
  - [x] 3.2 Ranged path with `If-Match`, part retries and the 10,000 part bound; stream path with the 20 GiB cap and a 900 s timeout; SHA-256 verify Lambda under the ingest role (built with 43b; it reads the landed file once for both paths)
  - [ ] 3.3 `csvurl.PullCSV` starts a URL import for files over 1 GiB
  - _Requirements: 3.1-3.6_

- [x] 43a.4 GUI and docs (the dev smoke used NOAA GHCN by open S3 and one TLC month by URL, because `nyc-tlc` refuses S3 reads) (0.5-1 day)
  - [x] 4.1 Data > Add data: tabs Upload, From S3, From a URL; source page with the policy to paste, the account note and the check result; import page with estimate, start and progress
  - [x] 4.2 Docs 02, 05, 06, 07 (bucket policy steps, `sourceAccounts`); the docs say `bucket-policy` is not proven on a second account yet; dev smoke: an `open` import of 3 TLC months to READY; `make check` green
  - _Requirements: 1.2, 1.5_

- [ ] 43a.5 Later proof, not counted in the effort: `bucket-policy` mode from a second AWS account to READY on dev, when the owner has one (0.5 day)
  - _Requirements: 1.2, 1.3_

## Part 43b: Cost before spend, the gate on every job, no rows in the API (4-5.5 days)

- [x] 43b.1 Estimate (1-1.5 days)
  - [x] 1.1 Test first: Athena bytes from `$files` column sizes of the version partition with the 10 MB minimum; Glue workers, hours and cost from rows at 4,900 rows per worker-second; CSV rows from bytes and a sampled row size; copy cost with and without a Region change; ongoing monthly cost of all kept versions
  - [x] 1.2 Store `estimate` and `actual` on the import and job items; show both on the page (on the version item as `costs.<step>`; the import page keeps its copy estimate)
  - _Requirements: 5.1-5.6_

- [x] 43b.2 Gate on every job (2-2.5 days)
  - [x] 2.1 Test first: the gate state reserves from the run's workers and timeout; a copy, an ingest started by the state machine and a heavy query over the unit limit start nothing and record unit, limit, used and estimate; with no unit tree the stage default limit refuses; settle from `DPUSeconds` on the Glue state-change event
  - [x] 2.2 Gate and settle Lambdas (settle reuses the API's Glue state change target); `CheckStart` stage default path; the API wrapper without the `costOf` cache; gate states in the ingest, import, run and train workflows (the logs workflow adds its own in 39c); CDK walk test that every Glue, copy-map and heavy Athena state has a gate before it
  - [x] 2.3 `ceap-<stage>-heavy` workgroup with the stage cutoff and the heavy runner Lambda as its only caller; Settings > Limits label "Data jobs"
  - _Requirements: 6.1-6.5_

- [ ] 43b.3 No rows in the API (1-1.5 days; a pin over 1 GiB as a heavy job is left)
  - [x] 3.1 Test first: `RunRows` refuses SQL with no `LIMIT` or a `LIMIT` over 100; the six call sites move to the runner; a grep test over all of `services/` fails on `StartQueryExecution` outside the runner
  - [ ] 3.2 OpenAPI test: every list of data rows has `maxItems: 100`; the sampler reads the sample table, with the under-1 GiB fallback (built); a pin over 1 GiB becomes a heavy job (left: the runner and workgroup exist, the API hand-off and confirm do not); `make check` green
  - _Requirements: 7.1-7.4_

## Part 43c: Big ingest and profiling (7.5-9.5 days)

- [x] 43c.0 Measure first (2026-12-17; numbers in doc 10 section 7, "Big ingest") (0.5-1 day)
  - [x] 0.1 On dev, import about 100 million TLC rows (a 10% slice) and ingest on 10 workers with `persist`; record rows per worker-second for Parquet and a CSV slice; compare distribution mode `none` and `hash`; set the stage defaults
  - _Requirements: 5.3, 8.3, 8.4_

- [ ] 43c.1 Ingest from a manifest (1.3 append mode left: it waits for the dataset `kind` of 39c) (2-2.5 days)
  - [x] 1.1 Test first: schema groups on fixtures that copy the 2011-01 and 2023-01 TLC schemas (column order, `Airport_fee` against `airport_fee`, int against double, `timestamp_ntz` kept); missing columns as null; per-group schemas file
  - [x] 1.2 Workers and `Timeout` on `StartJobRun`; JSONata `TimeoutSeconds` at twice the estimate; the state machine ceiling and the refusal above it; 512 MB target files; `persist` after the read
  - [ ] 1.3 (built except append mode) Partition spec: `_dataset_version` first, `_run` for `append`, the time rule from sample percentiles with occupied partitions; the metrics property; append mode deletes only its run; old tables keep their path
  - _Requirements: 8.1-8.5, 8.7_

- [x] 43c.2 Sample table (1 day)
  - [x] 2.1 Test first: size rule at 0, 5 million, 100 million and 1 billion rows; the 10,000 row floor per partition; row identity for Parquet and CSV, equal CSV rows together; the same version gives the same sample; `_sample_weight`
  - [x] 2.2 Written in the ingest run; personal detection on the sample; hashes in place of personal values
  - _Requirements: 8.6, 9.1-9.3_

- [x] 43c.3 Profile, confirm counts and checks (the confirm counts run in the checks job, which knows the confirmed key) (1.5-2 days)
  - [x] 3.1 Test first: metadata profile equals an exact profile on a small table; truncated bounds marked; distinct counts from the Spark pass; top values from the sample with their error; confirm counts exact; each finding's pin SQL
  - [x] 3.2 Checks on the sample plus the confirm counts; anomaly on the sample thinned to `anomalyRowCap`
  - _Requirements: 10.1-10.3, 10.5_

- [ ] 43c.4 Every job at scale (score, outcomes and replay start outside the state machines and keep their job size) (1-1.5 days)
  - [ ] 4.1 (gaps, features and train done) Test first: outcomes, features, replay, train and score states size from rows like gaps and take the estimate's timeout; a timed-out checks step writes `skipped` and the dataset page shows it; the verdict does not say checks passed
  - [x] 4.2 The `skipped` field in the version item, the API and the dataset page
  - _Requirements: 10.4_

- [ ] 43c.5 Billion-row proof (5.1 and 5.3 done 2026-12-17 with 962,681,221 rows; in 5.2 the gate refusal is done, the rerun, the 412 and day 9 are left) (1.5 days)
  - [x] 5.1 On dev: the TLC months to about 1 billion rows as `nyc_yellow`; import, ingest, profile, checks, anomaly, GUI walk; no data file on the host
  - [ ] 5.2 Rerun the import (nothing copied); an object changed during an import (`412`, key named); a gate refusal of a state-machine-started ingest; on day 9, no landing versions left
  - [x] 5.3 Numbers in doc 10 section 7 and doc 12; the docs say no local repack step is needed; `make check` green
  - _Requirements: 11.1-11.6_

## Part 43d: Multipart upload (3-5 days)

- [x] 43d.1 API (built 2026-12-17; `GET /datasets/{id}/upload` added for resume; `DELETE` takes `version` as a query parameter) (1.5-2 days)
  - [x] 1.1 Test first: part size rule and the 10,000 part bound for sizes up to the cap; at most 100 URLs per call; `complete` with the client part list, checked against `ListParts`, refuses a missing part, a short part and a wrong ETag; abort
  - [x] 1.2 IAM for `AbortMultipartUpload`, `ListMultipartUploadParts` on `uploads/*`, and KMS `Decrypt` and `GenerateDataKey` with the landing-bucket context (the API role already holds the stage key without a context condition, for its other reads; not narrowed); CORS exposes `ETag`
  - _Requirements: 12.1-12.3, 12.5, 12.6_

- [x] 43d.2 CLI and GUI (1-2 days)
  - [x] 2.1 Test first: CLI uploads 4 parts at a time, retries, renews expired URLs, keeps its part list and resumes from `ListParts` (`--version n`); memory bound (parts stream from the file, at most 4 in flight)
  - [x] 2.2 GUI upload with `File.slice`, progress and cancel (the page does not resume after a reload; the CLI does)
  - _Requirements: 12.4, 12.7_

- [x] 43d.3 Proof (2026-12-17; numbers in doc 10 section 7, "Upload in parts") (0.5-1 day)
  - [x] 3.1 A test Lambda on dev (`ceap-dev-upload-proof`) uploads a generated 6 GiB CSV in parts to READY; one aborted upload leaves no parts; `make check` green
  - _Requirements: 13.1, 13.2_
