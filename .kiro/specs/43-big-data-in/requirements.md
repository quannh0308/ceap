# Requirements Document

## Introduction

A company with tens of GB to a few TB of data, or about 1 billion rows,
cannot bring it into CEAP today. These limits stop it, all read on
`develop` at `871645c` and checked again at `6f68094`:

- An upload is one presigned POST of at most 1 GiB
  (`MaxUploadBytes` in `services/internal/ingest/dataset/dataset.go`,
  line 32). The scale test had to download New York taxi files to the
  host and repack them under 1 GiB
  (the scale test's repack script, not in the repo: 77,072,751 rows in
  978,304,704 bytes).
- The URL connector (milestone 16) downloads the whole file into the
  worker Lambda and posts it again, under the same 1 GiB limit
  (`services/internal/platform/appkit/csvurl/csvurl.go`).
- The ingest and profile Glue jobs run on 2 G.1X workers with a
  30-minute timeout (`infra/lib/ingest-jobs.ts`, `GLUE_WORKERS`,
  `GLUE_TIMEOUT_MINUTES`), and the ingest state machine stops after
  80 minutes (`infra/lib/ingest-workflow.ts`, line 74). 10 million CSV
  rows took 1,016 s to ingest (`docs/10-scale-and-availability.md`,
  section 7).
- The steps after profile (checks, anomaly) run on the same fixed size,
  and a failure there goes to a `Pass` state, so the dataset shows
  READY with no checks and nothing says so
  (`ingest-workflow.ts`, lines 97-98 and 121-133).
- The budget gate of 41d runs only in the API's Glue wrapper
  (`services/cmd/api/limits.go`, lines 70-90). Glue jobs that a state
  machine starts are not gated, and the gate is open on a stage with no
  unit tree (`services/internal/platform/org/limits.go`, lines 301-304).
- Both Athena workgroups stop a query after 1 GiB scanned
  (`SCAN_LIMIT_BYTES` in `infra/lib/data-stack.ts`). The row sampler
  uses `TABLESAMPLE BERNOULLI`, which reads every block
  (`services/internal/ingest/dataset/sample.go`, line 16). On a
  billion-row table, previews and pinned numbers fail.

After this milestone a company can:

- name an S3 bucket and prefix, its own or an AWS Open Data bucket, and
  CEAP copies the files server side into its landing bucket;
- name a public URL, and a job on AWS streams the file into S3 in parts;
- upload a file of any size up to the stage limit from the CLI or the
  GUI in parallel parts straight to S3;
- see a profile and checks of a billion-row table, with the counts that
  a decision depends on computed exactly in the same Glue pass;
- see the cost of every heavy job before it starts, and have the owning
  unit's budget (milestone 41d), or the stage default limit when the
  stage has no units, refuse it before any spend.

No data byte passes through the CEAP API, through one browser request of
the whole file, or through the host that runs CEAP's tools. The GUI and
the API never load rows: they show aggregates, previews of at most 100
rows and pinned SQL.

The milestone has four parts, each shipped alone:

| Order | Part | Name | Effort (days, estimate) | Depends on |
|---|---|---|---|---|
| 1 | 43a | Import from S3 and URLs | 5.5-8 | 41d, 39a |
| 2 | 43b | Cost before spend, the gate on every job, no rows in the API | 4-5.5 | 43a.0, 41d |
| 3 | 43c | Big ingest and profiling | 7.5-9.5 | 43a, 43b |
| 4 | 43d | Multipart upload | 3-5 | 43a.0 |

Total: 20-28 days (estimate). The sizes are estimates, not measured
values. The first draft said 15-22; the review of 2026-12-16 found work
the draft left out (the gate on state machine jobs, sizing of every job
that reads a dataset, schema groups, per-version metadata, the copier's
KMS and account rules, versioned lifecycle, the client part list).

Out of scope: streaming ingest (Kinesis, Kafka), database connectors
(JDBC, change data capture), reading a source in place on every query,
JSON lines for the `ingest` target (milestone 39c reads JSON lines for
the `logs` target only), sources outside AWS that need a sign-in
(Google Drive, SFTP), a copy between AWS Regions that is cheaper than
plain S3 copy, and any change to the 39a personal data model.

## Glossary

Use the words of milestones 02, 39a and 41 and the term table in
`docs/13-how-ceap-learns.md`.

- **Import:** one request to bring a source into a dataset. For a
  `snapshot` dataset it makes a new version. For an `append` dataset it
  adds one run to version 1. Its kinds are `s3`, `url` and `upload`.
- **Dataset kind:** `snapshot` (today's model: each version is a full
  copy) or `append` (one version; each run adds rows keyed by `_run`).
  Milestone 39c is the first user of `append`.
- **Target:** what an import hands its files to: `ingest` (the dataset
  ingest job) or `logs` (the 39c log job). Each target has its own
  format allowlist.
- **Source:** a named S3 bucket and prefix, or a URL, owned by one unit.
- **Manifest:** the pinned list of objects of one import: key, size,
  ETag, version id when the bucket keeps versions, and checksum.
- **Landing copy:** the bytes of an import in the landing bucket under
  `imports/<dataset>/<version or run>/`. Ingest reads only the landing
  copy.
- **Copier:** the Lambda function and role `ceap-<stage>-copier` that
  copies bytes server side. It never reads them.
- **Sample table:** `ceap.ds_<id>__sample`, a seeded, stratified sample
  of one dataset version, written by the ingest job.
- **Cost estimate:** the expected US dollar cost of one heavy job, from
  rows or bytes and rates, shown before the job starts.
- **Heavy job:** a Glue job, a copy, or an Athena query that is
  estimated to scan more than 1 GiB.
- **Gate:** the budget check before a heavy job starts:
  `org.CheckStart` on the unit path, or the stage default limit when
  the stage has no unit tree.

## Requirements

### Part 43a: Import from S3 and URLs

#### Requirement 1: Sources and access

1. A person with `approve` on a unit SHALL register a source on that
   unit: `s3` with a bucket, a prefix, an optional include pattern, an
   access mode and a target, or `url` with an https URL and a target.
   The source SHALL take the unit as its owning unit (41d).
2. The `bucket-policy` access mode SHALL read a bucket in the company's
   account through a statement the company adds to its bucket policy.
   The source SHALL store the bucket's owner account. CEAP SHALL show
   the statement to paste: principal CEAP's copier role ARN,
   `s3:GetObject` and `s3:GetObjectVersion` on the prefix, and
   `s3:ListBucket` with an `s3:prefix` condition on the prefix only.
   For an SSE-KMS bucket, CEAP SHALL also show the key policy statement
   that allows `kms:Decrypt` through S3 only.
3. The copier SHALL read only buckets whose owner account is in the
   stage config list `sourceAccounts`, or buckets named in the stage
   config list `openBuckets`. Every read and copy SHALL send the
   expected source bucket owner when the source has one.
4. The `open` access mode SHALL read a public AWS Open Data bucket that
   the stage config lists with its Region. CEAP SHALL refuse an open
   bucket that is not listed.
5. Before the first import, CEAP SHALL check access with one
   `ListObjectsV2` of at most 1 key and one `HeadObject`, and SHALL name
   the missing right in plain words when a check fails.
6. The copier role SHALL have no read on any object of the landing
   bucket, and no rights on the table buckets, the personal bucket, the
   state table or the personal key. Its landing rights SHALL be write,
   multipart and `ListBucket` on `imports/` only. CDK tests SHALL prove
   this.
7. No CEAP code SHALL change an IAM policy or a bucket policy at run
   time. Every right the copier has is set at deploy time.

#### Requirement 2: Import from S3

1. An import SHALL list the source prefix, keep the keys that match the
   include pattern and the target's format allowlist, and write the
   manifest to `imports/<dataset>/<version>/_manifest.json`. The
   `ingest` target SHALL accept CSV (also `.csv.gz`) and Parquet, and
   SHALL refuse a manifest that mixes the two. The `logs` target's
   allowlist is set by milestone 39c.
2. The stage config SHALL cap the object count per import
   (`import.maxObjects`, default 100,000; `import.maxObjectsLogs`,
   default 5,000,000 for the `logs` target). A source MAY name an S3
   Inventory report in place of a listing.
3. The copy SHALL run on AWS: a Step Functions distributed map over the
   manifest. An object up to 512 MiB SHALL be copied with `CopyObject`;
   a larger object with `UploadPartCopy` in parts of 512 MiB. All parts
   of an object SHALL be copied before its upload is completed.
4. Each copy SHALL be conditional on the manifest ETag
   (`x-amz-copy-source-if-match`). A source object that changed during
   the import SHALL fail the import with the key named.
5. A failed object SHALL be retried 3 times with backoff. The import
   SHALL fail when any object still fails, and SHALL record which ones.
6. A rerun of the same import SHALL skip objects already in the landing
   copy with the manifest's size, read from a listing of the landing
   prefix.
7. After the copy, the import SHALL start its target's workflow with the
   manifest. Ingest SHALL read only the landing copy.
8. The landing copy SHALL be gone, with no version left, 7 days after
   the import ends (lifecycle rules on `imports/`). The Iceberg table
   keeps the data.

#### Requirement 3: Import from a URL

1. A URL import SHALL run on AWS. It SHALL send one `HEAD` to read
   `Content-Length`, `Accept-Ranges`, `ETag` and `Last-Modified`.
2. When the server takes ranges and gives a length, the import SHALL
   split the file into parts of 128 MiB or more (at most 10,000 parts),
   fetch each part with a ranged `GET` and `If-Match` on the ETag (or
   `If-Unmodified-Since`), and write it with `UploadPart`, many parts in
   parallel.
3. When the server takes no ranges, one function SHALL stream the file
   into a multipart upload in order. The stage config SHALL cap such a
   file (default 20 GiB). A larger file SHALL be refused with the
   reason and the cap.
4. A part SHALL be retried 5 times with backoff on a network error or a
   5xx answer. A changed ETag SHALL fail the import.
5. The import SHALL refuse a file over the stage size limit (default
   1 TiB) and a URL that is not https, that resolves to a private or
   link-local address, or that redirects to one.
6. When the person gives a SHA-256 for a file up to 20 GiB, the import
   SHALL compute it while streaming or in one verify pass and SHALL fail
   on a mismatch. Every object SHALL carry an S3 full-object checksum.

#### Requirement 4: Ownership and personal data

1. The dataset of an import SHALL take the source's owning unit; its
   steward SHALL be the person who started the first import, until an
   admin changes it (41d).
2. The ingest role SHALL stay the only reader of raw values. It SHALL
   write personal columns to the 39a personal bucket and hashes to the
   lake, as today. Any job that reads raw values (including the 39c log
   job) SHALL run under the ingest role.
3. The copier SHALL not parse, log or sample the bytes, and SHALL have
   no right to read them back from the landing bucket.

### Part 43b: Cost before spend, the gate on every job, no rows in the API

#### Requirement 5: Cost estimate

1. Before each heavy job, CEAP SHALL compute a cost estimate and show it
   with its inputs: rows or bytes to read, workers, hours and price.
2. For an Athena query, bytes to read SHALL come from Iceberg metadata
   of the query's dataset version: the column sizes of the columns the
   query reads, over the files that its partition filter keeps, at
   least 10 MB.
3. For a Glue job, workers SHALL come from input rows (Parquet footers;
   for CSV, bytes over the average row size of a sample) and a measured
   rate per worker in the stage config; hours from rows, rate and
   workers plus start time; cost from DPU, hours and $0.44 per
   DPU-hour.
4. For a copy, the cost SHALL count requests, Lambda time, the storage
   of the landing copy for 8 days, and transfer between Regions when
   the source Region differs.
5. The estimate SHALL also show the ongoing monthly cost of the table:
   S3 Tables storage of all kept versions and compaction.
6. After the job, CEAP SHALL record the actual bytes, time and cost next
   to the estimate.

#### Requirement 6: Budget gate

1. Every Glue state, copy and heavy Athena query that any CEAP state
   machine or route starts SHALL pass the gate with its estimate before
   it starts. A refused job SHALL start nothing and SHALL show the unit
   (or the stage), the limit, the spend and the estimate.
2. The reservation SHALL come from the run's own workers and timeout,
   not from the job's defaults. The actual cost SHALL be settled from
   the run's `DPUSeconds` when the run ends.
3. On a stage with no unit tree, the gate SHALL check the stage default
   limit `limits.dataJobsUsd` in the stage config (default: the stage's
   `monthlyBudgetUsd`). It SHALL never let a heavy job start with no
   limit.
4. Copies and heavy Athena queries SHALL count toward the unit's Glue
   budget, shown as "Data jobs" in Settings > Limits.
5. A heavy Athena query SHALL run in a new workgroup
   `ceap-<stage>-heavy` with a per-query scan cutoff from the stage
   config. Only the gated runner's role SHALL be allowed to start
   queries there; the API role SHALL not. The interactive workgroup
   SHALL keep its 1 GiB cutoff.

#### Requirement 7: No rows in the API

1. API and MCP responses SHALL hold aggregates, previews of at most 100
   rows, or pinned SQL. No route SHALL return more than 100 data rows.
2. Every SQL statement that CEAP's Go code runs SHALL go through one
   runner that adds or checks `LIMIT 100` on row results. Today there
   are six call sites in four packages; all SHALL move to it.
3. A preview SHALL read the sample table, never the full table, and
   SHALL show hashes in place of personal values.
4. A pinned number that would scan more than 1 GiB SHALL become a heavy
   job with an estimate and a confirm, never a silent failure.

### Part 43c: Big ingest and profiling

#### Requirement 8: Ingest of any size

1. The ingest job SHALL read every object of the manifest. It SHALL
   group objects by schema (Parquet footer, CSV header line), read and
   normalise names per group, merge columns whose normalised names are
   equal, cast to the widest common type, fill a missing column with
   null, and union the groups by name. It SHALL record the schema of
   each group and its objects.
2. Timestamps without a zone SHALL stay without a zone.
3. The ingest workflow SHALL pick workers from the estimate (cap in the
   stage config), pass `NumberOfWorkers` and `Timeout` on the Glue
   start, and set each Glue state's timeout to twice the estimated
   hours, at least today's 30 minutes. The state machine SHALL have a
   fixed ceiling from the stage config (default 12 hours).
4. The ingest job SHALL write data files of 256-512 MB and SHALL leave
   S3 Tables compaction on with its 512 MB target.
5. Every new dataset table SHALL be partitioned first by
   `_dataset_version` (identity). An `append` table SHALL then be
   partitioned by `_run` (identity). When a time column is found on
   the sample with 99% or more parsed values, the table SHALL also be
   partitioned by the finest of day, month or year whose average
   occupied partition is at least 256 MB, with at most 10,000
   partitions, judged on the 0.1 and 99.9 percentiles of that column.
   Otherwise it SHALL keep `_ingest_day`.
6. The ingest job SHALL write the sample table in the same run, and
   SHALL find personal columns on that stratified sample.
7. Tables created before 43 SHALL keep their partitioning and today's
   exact profile path.

#### Requirement 9: Sample table

1. The sample size SHALL be `n = min(N, max(1,000,000, min(N / 100, 20,000,000)))`
   rows for a version of N rows.
2. The sample SHALL be stratified by partition, with at least 10,000
   rows from each partition (or all of its rows), and the rest
   proportional to partition size.
3. The sample SHALL be seeded by dataset and version, and each row's
   identity SHALL be defined: file path plus row index for Parquet, a
   hash of all column values for CSV. The same version SHALL give the
   same sample.

#### Requirement 10: Profile, checks and every job at scale

1. Row count and null count per column SHALL be exact for every table.
   For a new table they SHALL come from Iceberg metadata of the
   version; when metadata lacks a column, from the Spark profile pass.
2. Distinct counts SHALL come from one Spark pass over the full table
   with `approx_count_distinct` (1% relative error), sized from the
   estimate. Top values and histograms SHALL come from the sample
   table and SHALL be marked as estimates with their error.
3. The counts that a decision depends on SHALL be exact and SHALL be
   computed in the same Spark pass: duplicate keys, nulls of a checked
   column, and the rows of each value class that a check names. Their
   SQL SHALL be stored as the finding's pin.
4. Every Glue job that reads a dataset table SHALL have a stated rule
   at scale: sized from the estimate and gated, or run on the sample
   table. A step that is skipped, fails or times out SHALL be shown on
   the dataset page with its reason, and the dataset SHALL not claim
   that checks passed.
5. When N is at most 20,000,000 or the table is at most 1 GiB, the
   profile SHALL stay exact as today.

#### Requirement 11: Proof of a billion rows

1. About 1 billion rows of NYC TLC yellow taxi trips SHALL be imported
   from the AWS Open Data bucket to READY on dev as dataset
   `nyc_yellow`, with no local download.
2. The proof SHALL include: checks and anomaly on the table, a rerun of
   the same import (it copies nothing again), a source object changed
   during an import (refused, key named), a gate refusal of a
   state-machine-started ingest, and the landing copy gone 8 days
   later.
3. The run SHALL record in `docs/10-scale-and-availability.md`: rows
   from the manifest and from the table, bytes, copy time, ingest time,
   workers, profile time, checks and anomaly time, and each estimate
   against its actual cost.
4. The host's role SHALL be limited to API and CLI calls. No data file
   SHALL be written on the host.
5. No local repack step SHALL be needed, and the docs SHALL say so.
6. `make check` SHALL pass.

### Part 43d: Multipart upload

#### Requirement 12: Upload in parts

1. For a file over 1 GiB, `POST /datasets` SHALL start an S3 multipart
   upload and return the upload id, the part size and the part count.
   Files up to 1 GiB SHALL keep today's presigned POST.
2. The part size SHALL be `max(64 MiB, ceil(size / 10,000))`, rounded up
   to a whole MiB. The stage config SHALL cap the file size (default
   1 TiB).
3. `POST /datasets/{id}/upload/parts` SHALL return presigned `UploadPart`
   URLs for at most 100 part numbers per call, valid for 1 hour.
4. The CLI and the GUI SHALL upload 4 parts in parallel by default,
   retry a part 5 times, and ask for new URLs when they expire. Memory
   SHALL stay at most part size times parallel parts plus one part.
5. `POST /datasets/{id}/upload/complete` SHALL take the client's list of
   part number, ETag and checksum for parts 1 to n, check it against
   `ListParts` (every part present, each size as planned, ETags equal),
   and complete the upload with the checked list.
6. `DELETE /datasets/{id}/upload` SHALL abort the upload. A lifecycle
   rule SHALL abort incomplete uploads on `uploads/` and `imports/`
   after 2 days.
7. The upload SHALL resume after a client restart from `ListParts`.

#### Requirement 13: Proof of a large upload

1. A file of 6 GiB SHALL be uploaded in parts to READY on dev by a
   client that runs on AWS (a test Lambda with a generated stream), not
   on the host.
2. A test SHALL abort one upload and show the parts are gone.
