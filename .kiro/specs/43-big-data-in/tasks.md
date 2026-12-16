# Implementation Plan: Big data in

Effort is in focused days, as in `docs/04-implementation-plan.md`. All
sizes are estimates. Total: 15-22 days in four parts, none above 7
days. Each part ships alone and has its own row in the plan. Every task
writes its tests first: the test is in the same commit, and it failed
before the code was written.

Build order: 43a.0 first; then 43a, 43b and 43d side by side; then 43c,
which needs the import path and the estimate. The build starts after
41d and 39a, which are on `develop`.

Heavy work runs on AWS only. No task downloads data to the host, packs
files there, or runs a large local Spark job. Local tests use fixtures
of at most a few MB.

Risks that could double a part:

- 43c: the measured ingest rate on 1 billion rows may be far below the
  5 GB per worker-hour default. The 10 million row CSV ingest ran at
  about 4,900 rows per worker-second (doc 10); at that rate 1 billion
  rows need about 57 worker-hours. Task 43c.0 measures the rate on a
  10% slice first.
- 43a: Step Functions and Lambda quotas on dev (Lambda concurrency 10)
  slow the copy, and `UploadPartCopy` conditions or full-object
  checksums may not work as the design assumes. Task 43a.0 checks them
  first.
- 43c: Athena may not expose `column_sizes` or bounds of S3 Tables
  through `$files`. Then the estimate and the profile read Iceberg
  manifests in a small Glue job instead (about 1 more day).

## Part 43a: Import from S3 and URLs (5-7 days)

- [ ] 43a.0 Contract and gate (1 day)
  - [ ] 0.1 Routes, `Source`, `Import`, statuses `ESTIMATED` and `COPYING`, the 41b1 declarations (`approve` for sources, `build` for imports); `make generate`
  - [ ] 0.2 Gate on dev with one 6 GiB generated object: `UploadPartCopy` with `x-amz-copy-source-if-match`, `CompleteMultipartUpload` with `FULL_OBJECT` CRC64NVME, the distributed map S3 item reader with batches; record the answers in the design's "Things to check" table
  - [ ] 0.3 Read the NYC TLC bucket name, Region and yellow prefix from AWS (one `ListObjectsV2` from a Lambda on dev); record them
  - _Requirements: 1.1, 2.2, 2.3_

- [ ] 43a.1 Sources and access (1-1.5 days)
  - [ ] 1.1 Test first: register `s3` (`bucket-policy`, `open`) and `url` sources; open bucket not in the stage list is refused; the policy text to paste names the copier ARN and the prefix only
  - [ ] 1.2 Access check (`ListObjectsV2` of 1 key, `HeadObject`) with plain-word answers per missing right
  - [ ] 1.3 Copier role in CDK; `infra/test/copier-iam.test.ts`: no read on stage buckets, no `s3tables`, personal bucket, state table or secrets; write only on `imports/*`
  - _Requirements: 1.1-1.6_

- [ ] 43a.2 S3 import (1.5-2 days)
  - [ ] 2.1 Test first: manifest paging and the include pattern; the 100,000 object cap; plan split at 512 MiB; property: every byte once, at most 10,000 parts
  - [ ] 2.2 `ceap-<stage>-import` state machine and the copier Lambda: copy with ETag conditions, retries, complete, abort on failure, rerun skips copied objects
  - [ ] 2.3 Hand off to ingest with `--manifest_uri`; the ingest role reads `imports/*`; lifecycle rules on `imports/` (7 days) and incomplete uploads (2 days)
  - _Requirements: 2.1-2.6, 4.1-4.3_

- [ ] 43a.3 URL import (1-1.5 days)
  - [ ] 3.1 Test first: https only; private, loopback, link-local and unique-local addresses refused before and after redirects; the checked address is the one used
  - [ ] 3.2 Ranged path with `If-Match`, part retries and the 10,000 part bound; stream path with the 20 GiB cap; SHA-256 verify
  - [ ] 3.3 `csvurl.PullCSV` starts a URL import for files over 1 GiB
  - _Requirements: 3.1-3.6_

- [ ] 43a.4 GUI and docs (0.5-1 day)
  - [ ] 4.1 Data > Add data: tabs Upload, From S3, From a URL; source page with the policy to paste and the check result; import page with estimate, start and progress
  - [ ] 4.2 Docs 02, 05, 06, 07 (bucket policy steps); dev smoke: an `open` import of 3 TLC months to READY
  - _Requirements: 1.2, 1.4_

## Part 43b: Cost before spend, and no rows in the API (2.5-4 days)

- [ ] 43b.1 Estimate (1-1.5 days)
  - [ ] 1.1 Test first: Athena bytes from `$files` column sizes with the 10 MB minimum; Glue workers, hours and cost; copy cost with and without a Region change
  - [ ] 1.2 Store `estimate` and `actual` on the import and job items; show both on the page
  - _Requirements: 5.1-5.5_

- [ ] 43b.2 Budget gate (0.5-1 day)
  - [ ] 2.1 Test first: a copy, an ingest and a heavy query over the unit limit start nothing and answer `409` with unit, limit, used and estimate; the Glue timeout is twice the estimated hours
  - [ ] 2.2 `ceap-<stage>-heavy` workgroup with the stage cutoff; Settings > Limits label "Data jobs"
  - _Requirements: 6.1-6.3_

- [ ] 43b.3 No rows in the API (1-1.5 days)
  - [ ] 3.1 Test first: `RunRows` refuses SQL with no `LIMIT` or a `LIMIT` over 100; every row route uses it (grep test over `services/internal/platform/api`)
  - [ ] 3.2 OpenAPI test: every list of data rows has `maxItems: 100`; the sampler reads the sample table, with the under-1 GiB fallback; a pin over 1 GiB becomes a heavy job
  - _Requirements: 7.1-7.4_

## Part 43c: Big ingest and profiling (5-7 days)

- [ ] 43c.0 Measure first (0.5-1 day)
  - [ ] 0.1 On dev, import about 100 million TLC rows (a 10% slice) and ingest on 10 workers; record bytes per worker-hour; set the stage default
  - _Requirements: 5.3, 8.2_

- [ ] 43c.1 Ingest from a manifest (1.5-2 days)
  - [ ] 1.1 Test first: schema union by name with type widening and nulls for missing columns, on small Parquet fixtures with renamed and retyped columns; per-object schemas file
  - [ ] 1.2 Workers and timeouts from the estimate; 512 MB target files; hash distribution on partition columns
  - [ ] 1.3 Partition choice from the time detector and sizes, at most 10,000 partitions
  - _Requirements: 8.1-8.4_

- [ ] 43c.2 Sample table (1 day)
  - [ ] 2.1 Test first: size rule at 0, 5 million, 100 million and 1 billion rows; the 10,000 row floor per partition; the same version gives the same sample; `_sample_weight`
  - [ ] 2.2 Written in the ingest run; hashes in place of personal values
  - _Requirements: 8.5, 9.1-9.3_

- [ ] 43c.3 Profile and confirm (1-1.5 days)
  - [ ] 3.1 Test first: metadata profile equals an exact profile on a small table; truncated bounds marked; estimates carry their error
  - [ ] 3.2 Confirm query per table for the three finding kinds; the separate duplicate query for keys over 100 million values; gate and heavy workgroup; the query is the finding's pin
  - _Requirements: 10.1-10.5_

- [ ] 43c.4 Billion-row proof (1-1.5 days)
  - [ ] 4.1 On dev: the TLC months to about 1 billion rows, import, ingest, profile, confirm, GUI walk; no data file on the host
  - [ ] 4.2 Numbers in doc 10 section 7 and doc 12; the docs say no local repack step is needed
  - _Requirements: 11.1-11.4_

## Part 43d: Multipart upload (2.5-4 days)

- [ ] 43d.1 API (1-1.5 days)
  - [ ] 1.1 Test first: part size rule and the 10,000 part bound for sizes up to the cap; at most 100 URLs per call; `complete` from `ListParts` refuses a missing or short part; abort
  - [ ] 1.2 IAM for `AbortMultipartUpload` and `ListMultipartUploadParts` on `uploads/*`; CORS exposes `ETag`
  - _Requirements: 12.1-12.3, 12.5, 12.6_

- [ ] 43d.2 CLI and GUI (1-1.5 days)
  - [ ] 2.1 Test first: CLI uploads 4 parts at a time, retries, renews expired URLs and resumes from `ListParts`; memory bound
  - [ ] 2.2 GUI upload with `File.slice`, progress and cancel
  - _Requirements: 12.4, 12.7_

- [ ] 43d.3 Proof (0.5-1 day)
  - [ ] 3.1 A test Lambda on dev uploads a generated 6 GiB CSV in parts to READY; one aborted upload leaves no parts
  - _Requirements: 13.1, 13.2_
