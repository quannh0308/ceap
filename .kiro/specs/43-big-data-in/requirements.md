# Requirements Document

## Introduction

A company with tens of GB to a few TB of data, or about 1 billion rows,
cannot bring it into CEAP today. Four limits stop it, all read on
`develop` at `871645c`:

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
  `GLUE_TIMEOUT_MINUTES`). 10 million CSV rows took 1,016 s to ingest
  (`docs/10-scale-and-availability.md`, section 7).
- Both Athena workgroups stop a query after 1 GiB scanned
  (`SCAN_LIMIT_BYTES` in `infra/lib/data-stack.ts`). The row sampler
  uses `TABLESAMPLE BERNOULLI`, which reads every block
  (`services/internal/ingest/dataset/sample.go`). On a billion-row
  table, previews, profiles and pinned numbers fail.

After this milestone a company can:

- name an S3 bucket and prefix, its own or an AWS Open Data bucket, and
  CEAP copies the files server side into its landing bucket;
- name a public URL, and a job on AWS streams the file into S3 in parts;
- upload a file of any size up to the stage limit from the CLI or the
  GUI in parallel parts straight to S3;
- see a profile and checks of a billion-row table that come from table
  metadata and a sample, with the findings that matter confirmed by one
  exact query per table;
- see the cost of every heavy job before it starts, and have the owning
  unit's budget (milestone 41d) refuse it before any spend.

No data byte passes through the CEAP API, through one browser request of
the whole file, or through the host that runs CEAP's tools. The GUI and
the API never load rows: they show aggregates, previews of at most 100
rows and pinned SQL.

The milestone has four parts, each shipped alone:

| Order | Part | Name | Effort (days, estimate) | Depends on |
|---|---|---|---|---|
| 1 | 43a | Import from S3 and URLs | 5-7 | 41d, 39a |
| 2 | 43b | Cost before spend, and no rows in the API | 2.5-4 | 43a.0, 41d |
| 3 | 43c | Big ingest and profiling | 5-7 | 43a, 43b |
| 4 | 43d | Multipart upload | 2.5-4 | 43a.0 |

Total: 15-22 days (estimate). The sizes are estimates, not measured
values.

Out of scope: streaming ingest (Kinesis, Kafka), database connectors
(JDBC, change data capture), reading a source in place on every query,
sources outside AWS that need a sign-in (Google Drive, SFTP), a copy
between AWS Regions that is cheaper than plain S3 copy, and any change
to the 39a personal data model.

## Glossary

Use the words of milestones 02, 39a and 41 and the term table in
`docs/13-how-ceap-learns.md`.

- **Import:** one request to bring a source into a new dataset version.
  Its kinds are `s3`, `url` and `upload`.
- **Source:** a named S3 bucket and prefix, or a URL, owned by one unit.
- **Manifest:** the pinned list of objects of one import: key, size,
  ETag, version id when the bucket keeps versions, and checksum.
- **Landing copy:** the bytes of an import in the landing bucket under
  `imports/<dataset>/<version>/`. Ingest reads only the landing copy.
- **Copier:** the Lambda function and role `ceap-<stage>-copier` that
  copies bytes server side. It never parses them.
- **Sample table:** `ceap.ds_<id>__sample`, a seeded, stratified sample
  of one dataset version, written by the ingest job.
- **Cost estimate:** the expected US dollar cost of one heavy job, from
  bytes and rates, shown before the job starts.
- **Heavy job:** a Glue job, a copy, or an Athena query that is
  estimated to scan more than 1 GiB.

## Requirements

### Part 43a: Import from S3 and URLs

#### Requirement 1: Sources and access

1. A person with `approve` on a unit SHALL register a source on that
   unit: `s3` with a bucket, a prefix, an optional include pattern and
   an access mode, or `url` with an https URL. The source SHALL take
   the unit as its owning unit (41d).
2. The `bucket-policy` access mode SHALL read a bucket in the company's
   account through a statement the company adds to its bucket policy.
   CEAP SHALL show the statement to paste: principal CEAP's copier role
   ARN, `s3:GetObject` and `s3:GetObjectVersion` on the prefix, and
   `s3:ListBucket` with an `s3:prefix` condition on the prefix only.
   For an SSE-KMS bucket, CEAP SHALL also show the key policy statement
   that allows `kms:Decrypt` through S3 only.
3. The `open` access mode SHALL read a public AWS Open Data bucket. The
   stage config SHALL list each allowed open bucket and its Region;
   CEAP SHALL refuse an open bucket that is not listed.
4. Before the first import, CEAP SHALL check access with one
   `ListObjectsV2` of at most 1 key and one `HeadObject`, and SHALL name
   the missing right in plain words when a check fails.
5. The copier role SHALL have no rights on the table buckets, the
   personal bucket, the state table, the personal key or any landing
   prefix other than `imports/`. CDK tests SHALL prove this.
6. No CEAP code SHALL change an IAM policy or a bucket policy at run
   time. Every right the copier has is set at deploy time.

#### Requirement 2: Import from S3

1. An import SHALL list the source prefix, keep the keys that match the
   include pattern and the accepted formats (CSV, Parquet, JSON lines, optionally `.gz`), and write the
   manifest to `imports/<dataset>/<version>/_manifest.json`.
2. The copy SHALL run on AWS: a Step Functions distributed map over the
   manifest. An object up to 512 MiB SHALL be copied with `CopyObject`;
   a larger object with `UploadPartCopy` in parts of 512 MiB.
3. Each copy SHALL be conditional on the manifest ETag (`x-amz-copy-source-if-match`).
   A source object that changed during the import SHALL fail the
   import with the key named.
4. A failed object SHALL be retried 3 times with backoff. The import
   SHALL fail when any object still fails, and SHALL record which ones.
5. After the copy, the import SHALL start the ingest workflow with the
   manifest. Ingest SHALL read only the landing copy.
6. The landing copy SHALL expire 7 days after the version is READY or
   FAILED (lifecycle rule on `imports/`). The Iceberg table keeps the
   data.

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

1. The dataset version of an import SHALL take the source's owning unit;
   its steward SHALL be the person who started the first import, until
   an admin changes it (41d).
2. The ingest job SHALL stay the only reader of raw values. It SHALL
   write personal columns to the 39a personal bucket and hashes to the
   lake, as today.
3. The copier SHALL treat the bytes as opaque: it SHALL not parse,
   log or sample them.

### Part 43b: Cost before spend, and no rows in the API

#### Requirement 5: Cost estimate

1. Before each heavy job, CEAP SHALL compute a cost estimate and show it
   with its inputs: bytes to read, workers, hours and price.
2. For an Athena query, bytes to read SHALL come from Iceberg metadata:
   the column sizes of the columns the query reads, over the files that
   its partition filter keeps, at least 10 MB.
3. For a Glue job, workers SHALL come from input bytes and a measured
   rate per worker in the stage config; hours from bytes, rate and
   workers plus start time; cost from DPU, hours and $0.44 per DPU-hour.
4. For a copy, the cost SHALL count requests, Lambda time and the
   storage of the landing copy for 7 days, and transfer between Regions
   when the source Region differs.
5. After the job, CEAP SHALL record the actual bytes, time and cost next
   to the estimate.

#### Requirement 6: Budget gate

1. Every heavy job SHALL pass `org.CheckStart` (41d) with its estimate
   before it starts. A refused job SHALL start nothing and SHALL show
   the unit, the limit, the spend and the estimate.
2. Copies and heavy Athena queries SHALL count toward the unit's Glue
   budget, shown as "Data jobs" in Settings > Limits.
3. A heavy Athena query SHALL run in a new workgroup
   `ceap-<stage>-heavy` with a per-query scan cutoff from the stage
   config. The interactive workgroup SHALL keep its 1 GiB cutoff.

#### Requirement 7: No rows in the API

1. API and MCP responses SHALL hold aggregates, previews of at most 100
   rows, or pinned SQL. No route SHALL return more than 100 data rows.
2. Every SQL statement the API runs SHALL go through one runner that
   adds or checks `LIMIT 100` on row results.
3. A preview SHALL read the sample table, never the full table, and
   SHALL show hashes in place of personal values.
4. A pinned number that would scan more than 1 GiB SHALL become a heavy
   job with an estimate and a confirm, never a silent failure.

### Part 43c: Big ingest and profiling

#### Requirement 8: Ingest of any size

1. The ingest job SHALL read every object of the manifest. When objects
   differ in columns or types, it SHALL union columns by name, cast to
   the widest common type, fill a missing column with null, and record
   the schema of each object.
2. The ingest workflow SHALL pick workers from input bytes (cap in the
   stage config) and set the Glue timeout and the state machine timeout
   from the estimate, at twice the estimated hours.
3. The ingest job SHALL write data files of 256-512 MB and SHALL leave
   S3 Tables compaction on with its 512 MB target.
4. When a time column is found on the sample with 99% or more parsed
   values, the table SHALL be partitioned by the finest of day, month
   or year whose average partition is at least 256 MB, with at most
   10,000 partitions. Otherwise it SHALL keep `_ingest_day` only.
5. The ingest job SHALL write the sample table in the same run.

#### Requirement 9: Sample table

1. The sample size SHALL be `n = min(N, max(1,000,000, min(N / 100, 20,000,000)))`
   rows for a version of N rows.
2. The sample SHALL be stratified by partition, with at least 10,000
   rows from each partition (or all of its rows), and the rest
   proportional to partition size.
3. The sample SHALL be seeded by dataset and version, so the same
   version gives the same sample.

#### Requirement 10: Profile and checks at scale

1. Row count, null count, min and max per column SHALL come from Iceberg
   metadata, with no data scan. String bounds that metadata truncates
   SHALL be marked as truncated.
2. Distinct count, top values and percentiles SHALL come from the sample
   table with `approx_distinct` and `approx_percentile`, and SHALL be
   marked as estimates with their error.
3. When N is at most 20,000,000 or the table is at most 1 GiB, the
   profile SHALL stay exact as today.
4. A finding that a decision depends on SHALL be confirmed on the full
   table with one exact query per table that computes all such findings
   together. The confirmed findings are: a key that is not unique, a
   null rate across a check threshold, and a value class that is rarer
   than 1 in 10,000 rows in the sample.
5. The confirm query SHALL pass the budget gate of Requirement 6.

#### Requirement 11: Proof of a billion rows

1. About 1 billion rows of NYC TLC yellow taxi trips SHALL be imported
   from the AWS Open Data bucket to READY on dev with no local
   download.
2. The run SHALL record in `docs/10-scale-and-availability.md`: rows
   from the manifest and from the table, bytes, copy time, ingest time,
   workers, profile time, confirm query bytes, and each estimate against
   its actual cost.
3. The host's role SHALL be limited to API and CLI calls. No data file
   SHALL be written on the host.
4. No local repack step SHALL be needed, and the docs SHALL say so.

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
5. `POST /datasets/{id}/upload/complete` SHALL complete the upload from
   `ListParts`, not from part lists the client sends, and SHALL check
   each part's size.
6. `DELETE /datasets/{id}/upload` SHALL abort the upload. A lifecycle
   rule SHALL abort incomplete uploads on `uploads/` and `imports/`
   after 2 days.
7. The upload SHALL resume after a client restart from `ListParts`.

#### Requirement 13: Proof of a large upload

1. A file of 6 GiB SHALL be uploaded in parts to READY on dev by a
   client that runs on AWS (a test Lambda with a generated stream), not
   on the host.
2. A test SHALL abort one upload and show the parts are gone.
