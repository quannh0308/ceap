# Design: Big data in

## Overview

Verdict: copy every source server side into the landing bucket, then run
one ingest path that reads a pinned manifest. Bytes move S3 to S3, or
URL to S3, inside AWS. The CEAP API signs and starts work; it never
carries data. The GUI and the API read metadata, a sample table and
pinned SQL, never full rows.

Build order: 43a.0 (contract) first, then 43a, 43b and 43d side by side,
then 43c. The build starts after 41d and 39a are on `develop` (both are).

| Part | New | Builds on | Main code |
|---|---|---|---|
| 43a | sources, the copier, the import workflow, URL import | ingest workflow (02), units and owners (41a, 41d), personal bucket (39a) | `services/internal/ingest/source`, `services/cmd/copier`, `infra/lib/import-workflow.ts` |
| 43b | cost estimate, budget gate for copies and Athena, heavy workgroup, row cap in the runner | `org.CheckStart` (41d), `readout.AthenaRunner` | `services/internal/ingest/estimate`, `services/internal/prove/readout` |
| 43c | ingest sizing, schema union, partitioning, sample table, profile from metadata, confirm query | ingest and profile jobs (02), checks (27) | `jobs/src/ceap_jobs/ingest`, `jobs/src/ceap_jobs/profile` |
| 43d | multipart upload in the API, CLI and GUI | presigned POST (02) | `services/internal/ingest/dataset`, `services/internal/platform/client`, `web/src/pages/data/` |

## What CEAP has today

Read on 2026-12-16 on `develop` at `871645c`.

- **Upload.** `RegisterDataset` signs one presigned POST with a
  `content-length-range` of 1 byte to `MaxUploadBytes = 1 << 30`
  (`services/internal/ingest/dataset/dataset.go`, line 32;
  `presign.go`, line 31). Spec 02 says the same. S3 itself takes up to
  5 GB in one PUT or POST.
- **Trigger.** An EventBridge rule on `Object Created` under `uploads/`
  starts `ceap-<stage>-ingest` (`infra/lib/ingest-workflow.ts`,
  line 89). The state machine times out after 80 minutes (line 74).
- **Glue.** Ingest and profile run on `GLUE_WORKERS = 2` G.1X workers
  with `GLUE_TIMEOUT_MINUTES = 30` (`infra/lib/ingest-jobs.ts`,
  lines 14-15). Run jobs (gaps, features) already size workers from
  rows (`run-workflow.ts`, line 62; stage config `glue.maxWorkers`,
  `glue.rowsPerWorker`).
- **URL connector.** `csvurl.PullCSV` downloads into the worker Lambda,
  then posts the file to the presigned POST
  (`services/internal/platform/appkit/csvurl/csvurl.go`, lines 42-102).
- **Athena.** Both workgroups have `bytesScannedCutoffPerQuery` of
  1 GiB (`infra/lib/data-stack.ts`, `SCAN_LIMIT_BYTES`, line 17). The
  row sampler runs `TABLESAMPLE BERNOULLI` (`dataset/sample.go`,
  line 16); Athena documents that BERNOULLI scans every block.
- **Profile.** `profile_columns` computes exact counts and one grouped
  pass for top values over the whole table (spec 02 design).
- **Partitioning.** Every dataset table is partitioned by
  `_ingest_day` only (spec 02, "Iceberg `ceap.ds_<id>`").
- **Budgets.** 41d reserves Glue cost per unit path with
  `org.CheckStart`; largest cost = DPU times timeout hours times $0.44.
  Athena queries are not counted.
- **Scale test workaround.** The scale test's repack script (outside
  the repo) downloads
  monthly TLC Parquet files from the TLC CloudFront site to the host,
  casts them to one schema and writes one file under 1 GiB.

## Intake design: how bytes reach the lake

All four options are judged on the same rows. Sizes assume the proof
input: about 1 billion rows, about 13-15 GB of Parquet (estimate from
the scale test's repack log: 77,072,751 rows in 978,304,704 bytes), and a 1 TB upper case.

| Row | A. Server-side copy to landing, one ingest path (preferred) | B. Read in place | C. Managed copy services | D. A Glue job copies the bytes |
|---|---|---|---|---|
| How | Step Functions distributed map; Lambda children call `CopyObject` or `UploadPartCopy` (S3 sources), or ranged `GET` plus `UploadPart` (URLs); ingest reads `imports/` | the ingest Glue job reads the company prefix directly | S3 Batch Operations Copy for S3; AWS DataSync for large objects; something else for URLs | a Glue Python shell or Spark job downloads and uploads |
| Bytes through the host or API | none | none | none | none (through Glue workers) |
| Who reads raw values | the ingest role only, as today; the copier never parses | the ingest role, which must gain read on outside buckets | the ingest role; the service role sees opaque bytes | the copy job role and the ingest role |
| Rights added to the most trusted role (ingest) | none | cross-account read on every source | none | none |
| Object size | any (5 GB per `CopyObject`, parts above) | any | Batch Operations Copy: 5 GB per object; DataSync: to check | any |
| A source that changes during the import | each copy is conditional on the manifest ETag | a rerun reads the source again; a deleted source breaks a rerun | Batch Operations does not take ETag conditions on copy | depends on the code |
| URLs | same machine, ranged parts | not possible | not covered: a second mechanism | yes |
| Extra cost for 15 GB in the same Region | requests and Lambda seconds, under $0.10 (estimate); landing copy for 7 days | none | per job and per object fees (to check) | DPU time of the copy |
| Extra cost for 1 TB | landing storage for 7 days, about $5.40 at $0.023 per GB-month (to check) | none | per object or per GB fees (to check) | about 1-3 DPU-hours per TB (estimate) |
| New services in the stack | none (Step Functions, Lambda, S3 exist) | none | Batch Operations jobs and a job role; DataSync tasks and locations | none |
| Effort (days, estimate) | 4-5 for S3 and URL | 2-3, plus a gate on Glue reading cross-account buckets with the ingest role | 4-6, two mechanisms | 3-4; AWS steers Python shell users to other services |
| Testing | Go tests on fake S3; one dev import | Spark tests; dev needs a second account | needs the services on dev | Python tests; dev run |

**Verdict:** A, because it keeps the ingest role exactly as narrow as
today, handles any object size and URLs with one machine, and pins each
object by ETag, for a small storage cost that a 7-day lifecycle rule
bounds.

B is the fallback when a company refuses any copy of its data. It is
not built in 43.

## Part 43a: Import from S3 and URLs

### Records

| Item | Key | Fields |
|---|---|---|
| Source | `SOURCE#<id>` / `META` | `kind` (`s3`, `url`), `unit`, `bucket`, `prefix`, `include`, `access` (`bucket-policy`, `open`), `url`, `region`, `checkedAt`, `checkResult` |
| Import | `DATASET#<id>` / `IMPORT#<version>` | `source`, `kind`, `manifestKey`, `objects`, `bytes`, `estimate`, `actual`, `failedKeys`, `startedBy` |

The dataset version item (spec 02) gains the status `COPYING` before
`INGESTING`, and `ESTIMATED` before `COPYING`. The owning unit and the
steward are set as in 41d when version 1 is written.

### Routes

```text
POST /sources                     register (approve on the unit)
POST /sources/{id}/check          ListObjectsV2 (1 key) and HeadObject
POST /datasets/{id}/imports       list, write the manifest, estimate; status ESTIMATED
POST /datasets/{id}/imports/{version}/start   budget gate, then COPYING
GET  /datasets/{id}/imports/{version}
```

`POST /datasets/{id}/imports` returns the estimate and the estimate id.
`start` must carry the same estimate id, so a person always starts the
job they saw the price of. Listing a prefix of many keys runs in the
import workflow, not in the API: the API answers `202` with the version,
and the GUI polls the status.

### Access model

The copier role `ceap-<stage>-copier` is fixed at deploy time.

| Statement | Effect | Why |
|---|---|---|
| `s3:GetObject`, `s3:GetObjectVersion`, `s3:ListBucket` on `*` | allow | cross-account reads need a grant on both sides; the company's bucket policy decides what is readable |
| the same actions where `aws:ResourceAccount` is the stage account, except the buckets in `proofBuckets` | deny | the copier cannot read CEAP's own buckets; `proofBuckets` is empty except on dev, where it holds the bucket of generated proof data (39c) |
| `s3:PutObject`, `s3:AbortMultipartUpload`, `s3:ListMultipartUploadParts` on `landing/imports/*` | allow | the only write |
| `kms:Decrypt` with `kms:ViaService = s3.<region>.amazonaws.com`, resource in other accounts | allow | SSE-KMS sources; the company's key policy decides |
| `kms:GenerateDataKey`, `kms:Encrypt` on the stage key | allow | landing objects are encrypted with the stage key |
| anything on `s3tables`, the personal bucket, the state table, secrets | none | CDK test |

The company adds one statement to its bucket policy, which CEAP shows on
the source page:

```json
{
  "Sid": "CeapReadPrefix",
  "Effect": "Allow",
  "Principal": { "AWS": "arn:aws:iam::<ceap-account>:role/ceap-<stage>-copier" },
  "Action": ["s3:GetObject", "s3:GetObjectVersion"],
  "Resource": "arn:aws:s3:::<bucket>/<prefix>*"
}
```

plus `s3:ListBucket` on `arn:aws:s3:::<bucket>` with
`"Condition": {"StringLike": {"s3:prefix": "<prefix>*"}}`.

Why not a role in the company's account that CEAP assumes: a
`CopyObject` signs with one set of credentials, which must both read the
source and write the landing bucket. An assumed company role would need
write on CEAP's landing bucket, which means a bucket policy change per
source at run time. Requirement 1.6 forbids that.

Confused deputy: any CEAP person who can register a source could name a
bucket that grants the copier. Registration therefore needs `approve` on
the unit, and the audit trail (40d) records it. A deployment serves one
organization (41), so the grant is inside one company.

Open Data buckets: `open` sources read with the copier's own rights. The
stage config lists them, for example:

```json
"openBuckets": [ { "bucket": "nyc-tlc", "region": "us-east-1" } ]
```

The bucket name and Region of NYC TLC are to check (the registry page
says direct S3 access needs an AWS account).

### The import workflow

State machine `ceap-<stage>-import` (JSONata, as the ingest workflow):

1. **List.** A Lambda pages `ListObjectsV2` (1,000 keys a page), keeps
   keys that match `include` and the formats, and writes
   `_manifest.json` (key, size, ETag, version id) to
   `imports/<dataset>/<version>/`. More than 100,000 objects is refused
   with the count (stage config).
2. **Plan.** Objects up to 512 MiB become one `copy` item. A larger
   object becomes one `CreateMultipartUpload`, then `part` items of
   512 MiB (`UploadPartCopy` with a byte range), then a `complete` item.
   512 MiB parts keep a 5 TB object under 10,000 parts.
3. **Copy.** A distributed map reads the plan from S3, in batches of 20
   items per child, with `MaxConcurrency` from the stage config
   (default 8, below the dev Lambda quota of 10). Each request carries
   `x-amz-copy-source-if-match` with the manifest ETag. Retries: 3, with
   backoff, on throttles and 5xx.
4. **Complete.** One child per large object calls
   `CompleteMultipartUpload` with `ChecksumType=FULL_OBJECT` and
   `CRC64NVME` (to check for copy parts), then compares size with the
   manifest.
5. **Hand off.** Writes the landing manifest and starts
   `ceap-<stage>-ingest` with `--manifest_uri`, the dataset and the
   version.

A failed object marks the import `FAILED` with `failedKeys` and aborts
its multipart uploads. A rerun of the same version starts from the
manifest and skips objects already in `imports/` with the same size.

### URL import

Same state machine, with a `url` branch:

1. **Head.** One `HEAD`. The URL must be https and every resolved
   address must be public: no private, loopback, link-local or
   unique-local range, before and after each redirect (at most 3). The
   fetcher connects to the address it checked, so a second DNS answer
   cannot redirect it.
2. **Ranged path.** With `Accept-Ranges: bytes` and a `Content-Length`,
   parts are `max(128 MiB, ceil(length / 10,000))`. Each child fetches
   one part with `Range` and `If-Match` (ETag) or
   `If-Unmodified-Since`, and writes it with `UploadPart` and a part
   checksum. A `412` or a changed ETag fails the import.
3. **Stream path.** With no ranges, one Lambda streams the body into a
   multipart upload of 128 MiB parts in order, with at most 2 parts in
   memory. The stream cap is `url.streamMaxBytes` (default 20 GiB). The
   Lambda timeout is 900 s by default; at 625 Mbps (Lambda's documented
   network bandwidth per execution environment) 900 s moves at most
   about 70 GB, so 20 GiB leaves room for slow servers. Lambda's
   documented maximum timeout is now 1,800 s (to check before relying on
   it).
4. **Checksum.** S3 keeps a full-object CRC64NVME. When the person gives
   a SHA-256 and the file is at most 20 GiB, the stream path hashes as
   it goes; the ranged path runs one verify Lambda that reads the
   object once.

The milestone 16 URL connector keeps working for small files. Its
`PullCSV` is changed to start a URL import for files over 1 GiB instead
of failing with `ErrTooLarge`.

### Ownership and personal data

- The source and every dataset version from it carry the source's unit.
  41b1's guard checks `build` on that unit for imports and `approve` for
  sources. 41d's grants apply to the dataset as to any other.
- The copier never reads values. The ingest role stays the only reader
  of raw values (39a). Its rights on S3 change from `uploads/*` to
  `uploads/*` and `imports/*` of the landing bucket.
- An import of a personal family behaves as an upload today: the ingest
  job writes raw personal values to `ceap-<stage>-personal` and hashes
  to the lake.

### Lifecycle

The landing bucket gets two rules: expire `imports/` objects 7 days
after creation, and abort incomplete multipart uploads on `uploads/`
and `imports/` 2 days after initiation (S3 lifecycle
`AbortIncompleteMultipartUpload`). A rerun inside 7 days reuses the
landing copy; after 7 days it copies again.

## Part 43b: Cost before spend, and no rows in the API

### The estimate

`estimate.Estimate` returns `{kind, bytes, workers, hours, usd, inputs}`.
Rates live in the stage config and are labelled estimates until 43c
measures them.

| Job | Bytes | Time and cost |
|---|---|---|
| Athena query | from the Iceberg `$files` metadata table: the sum of `column_sizes` of the read columns over files the partition filter keeps, at least 10 MB | $5 per TB scanned (Athena pricing, engine version 3) |
| Glue ingest or profile | manifest bytes | workers = `clamp(ceil(bytes / glue.bytesPerWorkerHour), 2, glue.maxWorkers)`; hours = bytes / (workers × rate) + 0.1 start; usd = workers × hours × $0.44 (G.1X = 1 DPU) |
| Copy | manifest bytes and object count | requests at S3 rates, Lambda GB-seconds, 7 days of landing storage, Region transfer when the source Region differs (prices to check) |

The default `glue.bytesPerWorkerHour` is 5 GB (estimate). The 10 million
row ingest took 1,016 s on 2 workers; 43c measures bytes per worker-hour
on Parquet and CSV and updates the default.

After the job, the import or job item stores `actual` (bytes from the
Athena statistics or the Glue `DPUSeconds`) next to `estimate`. The page
shows both.

### The gate

- Every heavy job calls `org.CheckStart(ctx, unit, "glue", usd)` before
  it starts. 41d already reserves `DPU × timeout hours × $0.44`. 43
  sets the Glue timeout to twice the estimated hours, so the
  reservation is twice the estimate.
- Copies and heavy Athena queries call the same hook with kind `glue`.
  Settings > Limits names the Glue budget "Data jobs (Glue, copies,
  large queries)". 41d's record shape does not change.
- A refusal answers `409` with `{unit, limit, used, estimate}` and
  starts nothing.

### Athena workgroups

| Workgroup | Cutoff | Used by |
|---|---|---|
| `ceap-<stage>` | 1 GiB, as today | API reads, previews, pins under 1 GiB |
| `ceap-<stage>-heavy` (new) | `athena.heavyCutoffBytes`, default 200 GiB ($1 at $5 per TB) | confirm queries and pinned numbers that passed the gate |
| `ceap-<stage>-personal` | 1 GiB, as today | personal reads (41c) |

The heavy workgroup's cutoff is a backstop. The gate is the brake.

### No rows in the API

- `readout.AthenaRunner` gains `RunRows(ctx, sql, params, max)`: it
  refuses SQL with no `LIMIT`, and refuses a `LIMIT` over 100. Route
  code uses it for every row result; aggregates use `RunQuery` as
  today.
- `AthenaRowSampler` reads `ds_<id>__sample` with `LIMIT n` and no
  `TABLESAMPLE`. On a table with no sample table (older versions) it
  falls back to today's query only when the table is under 1 GiB.
- A test scans the generated API (`api/openapi.yaml`) for list
  responses of data rows and fails when one has no `maxItems: 100`.

## Part 43c: Big ingest and profiling

### Ingest

- **Input.** The job takes `--manifest_uri` in place of `--source_uri`.
  It reads all objects of one format in one Spark read.
- **Schema union.** Column names are normalised first
  (`normalize_column_names`), so `Airport_fee` and `airport_fee` meet.
  Per column the widest type wins in the order int, bigint, double,
  string; timestamps with and without zone become UTC timestamps. A
  missing column is null. The job writes each object's schema to
  `ingest/<id>/<version>/schemas.json`. This replaces the repack script's fixed
  casts.
- **Workers and timeout.** From the 43b estimate: Glue `--workers`
  argument per run (`NumberOfWorkers` on `StartJobRun`), Glue timeout
  and the ingest state machine timeout at twice the estimated hours,
  at least today's values.
- **Files.** `write.target-file-size-bytes` is 512 MB; Spark's
  `write.distribution-mode` is `hash` on the partition columns so one
  task writes each partition. S3 Tables compaction stays on with its
  default 512 MB target (S3 Tables maintenance docs; range 64-512 MB).
- **Partitions.** Before the write, the job reads one sample of rows
  from the manifest (the first 1,000,000 rows spread over objects). The
  time detector of milestone 3 runs on it. When a column parses for 99%
  or more of rows, the job reads its min and max from Parquet footers
  (or a cheap pass on CSV) and picks the finest of day, month or year
  where `bytes / partitions` is at least 256 MB, with at most 10,000
  partitions. For the TLC proof (about 15 GB over about 66 months, an
  estimate) a month holds about 230 MB, so the rule picks year, about
  2.5 GB a partition. The partition is `_ingest_day` plus the chosen
  transform.
  Partition evolution later is a rewrite and is out of scope.

### Sample table

`ceap.ds_<id>__sample` has the same columns plus `_sample_weight`
(partition rows over sampled rows). Size rule (Requirement 9.1): at
least 1,000,000 rows, 1% of the version, at most 20,000,000 rows. At
1 billion rows that is 10,000,000 rows. Each partition gives at least
10,000 rows or all of its rows, so a rare month is not lost. Rows are
chosen by `xxhash64(dataset, version, row identity) mod 2^31` against a
per-partition threshold, so the same version gives the same sample.

Error of an estimate on 10,000,000 rows: a share near 50% has a
standard error under 0.02 points (0.5 / sqrt(10,000,000)). A share of 1
in 10,000 has about 1,000 rows in the sample, so its error is about 3%
of its value. Shares rarer than that are confirmed exactly.

The sample table lives in the shared lake for non-personal columns and
holds `__h` hashes for personal ones, as the main table does.

### Profile

| Number | Source | Label |
|---|---|---|
| rows, nulls per column | Iceberg `$files`: `record_count`, `null_value_counts` | exact |
| min, max | `$files` `lower_bounds`, `upper_bounds`; strings may be truncated (Iceberg metrics mode `truncate(16)` by default, to check for S3 Tables) | exact, or "at least" when truncated |
| distinct count | `approx_distinct(x, 0.01)` on the sample, scaled with the sample's distinct ratio only for keys | estimate, 1% standard error |
| top values, percentiles | `approx_most_frequent`, `approx_percentile` on the sample, weighted | estimate |

Tables of at most 20,000,000 rows or at most 1 GiB keep today's exact
profile.

### Confirm query

The checks of milestone 27 run on the sample. A finding is confirmed
only when it is one of three kinds a decision depends on: a key column
that has duplicates, a null rate within 2 points of a check threshold,
or a value class under 1 in 10,000 sample rows that a check names. The
job writes one query per table that computes all of them at once, for
example:

```sql
SELECT
  count(*) - count(DISTINCT trip_id)                AS dup_trip_id,
  count_if(fare_amount IS NULL)                     AS null_fare_amount,
  count_if(payment_type = 6)                        AS rare_payment_type_6
FROM "s3tablescatalog/ceap-dev-tables"."ceap"."ds_taxi_trips"
WHERE _dataset_version = 1
```

`count(DISTINCT)` on 1 billion keys needs memory in Athena; when the
estimate says the key has more than 100,000,000 values, the duplicate
check is `SELECT trip_id FROM ... GROUP BY 1 HAVING count(*) > 1 LIMIT 1`
in its own query. Each query passes the gate and runs in the heavy
workgroup. Its id and SQL become the finding's pin (40a).

## Part 43d: Multipart upload

```text
POST /datasets                         {id, format, fileName, size}
  size <= 1 GiB: presigned POST as today
  size >  1 GiB: {upload: {kind: "multipart", uploadId, partSize, partCount, key}}
POST /datasets/{id}/upload/parts       {version, partNumbers: [1..100]} -> {urls, expiresAt}
POST /datasets/{id}/upload/complete    {version}
DELETE /datasets/{id}/upload           {version}
```

- The API calls `CreateMultipartUpload` with `ChecksumType=FULL_OBJECT`
  and `ChecksumAlgorithm=CRC64NVME` (to check), and presigns
  `UploadPart` with a 1-hour expiry and the part's checksum header.
- Part size: `max(64 MiB, ceil(size / 10,000))` rounded up to 1 MiB; S3
  allows 5 MiB to 5 GiB per part and 10,000 parts (S3 multipart
  limits). The stage cap `upload.maxBytes` defaults to 1 TiB.
- `complete` calls `ListParts` (pages of 1,000), checks that parts 1 to
  n are there with the planned sizes (the last may be smaller), then
  `CompleteMultipartUpload`. The S3 event starts ingest as today.
- The CLI (`services/internal/platform/client`) reads the file in parts
  with 4 workers, retries each part 5 times with jitter, and resumes from
  `ListParts` after a restart. The GUI uses the same flow with
  `File.slice` and 4 parallel `fetch` calls; the page shows parts done
  and a cancel button that calls `DELETE`.
- The API Lambda gains `s3:AbortMultipartUpload` and
  `s3:ListMultipartUploadParts` on `uploads/*`. CORS on the landing
  bucket exposes `ETag` to the web origin.

## How 43 ties into 39a and 41

- **Units (41a, 41b1).** A source belongs to one unit. Registering needs
  `approve` on it; an import needs `build` on the dataset's unit. Both
  routes get declarations in the 41b1 table.
- **Ownership (41d).** Version 1 of an imported dataset writes the
  owner item with the source's unit and the starting person as
  steward.
- **Budgets (41d).** Copies, ingest, profile, confirm queries and heavy
  pins reserve on the unit path through `org.CheckStart`.
- **Personal data (39a, 41c).** Unchanged: the copier is opaque, the
  ingest role alone writes `ceap-<stage>-personal`, the sample table
  holds hashes.

## Proof plan

Proof data:

| Source | Pin | License | Use |
|---|---|---|---|
| NYC TLC yellow taxi trips, monthly Parquet | AWS Open Data registry [nyc-tlc-trip-records-pds](https://registry.opendata.aws/nyc-tlc-trip-records-pds/); months chosen so that the footer row counts add to 1,000,000,000 or more (2011-01 onward, list to check); keys and ETags in the manifest | NYC terms of use ([link](http://www1.nyc.gov/home/terms-of-use.page)), free; cite as the registry asks | 43c proof |
| Generated 6 GiB CSV | a test Lambda writes rows from a seed straight into parts | repo-owned, generated | 43d proof |

Steps on dev, all from AWS:

1. Register an `open` source `nyc-tlc` with the yellow prefix and the
   month include list. Check access.
2. Create the import, read the estimate, start it. Record copy time and
   cost. The host makes 4 API calls and polls.
3. Ingest runs from the manifest. Record workers, time, cost, rows from
   footers against rows in the table, schema union per month, partition
   choice and file sizes.
4. Profile from metadata and the sample; run the confirm query; record
   bytes scanned and cost against the estimate.
5. Open the dataset in the GUI: Summary, Columns and checks, a preview
   of 100 rows. No route answers more than 100 rows; the browser loads
   only aggregates.
6. Write the numbers into `docs/10-scale-and-availability.md` section 7
   and `docs/12-real-data.md`.

Cost of the proof (estimate, before 43c's measurement): copy under $1
in the same Region; ingest of about 15 GB at the default 5 GB per
worker-hour on 10 workers takes about 0.4 h, but at the 10 million row
CSV rate (about 4,900 rows per worker-second, from section 7 of doc 10)
1 billion rows on 10 workers take about 5.7 h, which is about $25; the
plan budgets $15-40 for ingest and profile and under $1 for Athena.
The dev unit's Glue limit and `glue.maxWorkers` must allow it.

## Things to check

Each item names the doc used. "To check" means the number was not
confirmed from an AWS page in this spec.

| Item | Value used | Status | Doc |
|---|---|---|---|
| Multipart: 10,000 parts, 5 MiB to 5 GiB a part, max object 48.8 TiB | as stated | confirmed | [S3 multipart limits](https://docs.aws.amazon.com/AmazonS3/latest/userguide/qfacts.html) |
| Single PUT up to 5 GB | as stated | confirmed | [Uploading objects](https://docs.aws.amazon.com/AmazonS3/latest/userguide/upload-objects.html) |
| `CopyObject` up to 5 GB, larger needs multipart copy | as stated | confirmed | [Copying objects](https://docs.aws.amazon.com/AmazonS3/latest/userguide/copy-object.html) |
| Copied objects gain CRC-64NVME | as stated | confirmed | same page |
| `FULL_OBJECT` CRC64NVME on multipart uploads and copy parts | used | to check | [Checking object integrity](https://docs.aws.amazon.com/AmazonS3/latest/userguide/checking-object-integrity.html) |
| `x-amz-copy-source-if-match` on `UploadPartCopy` | used | to check | [UploadPartCopy](https://docs.aws.amazon.com/AmazonS3/latest/API/API_UploadPartCopy.html) |
| Batch Operations Copy: 5 GB per object, created in the destination Region, no ETag conditions | as stated | confirmed | [Batch Operations Copy](https://docs.aws.amazon.com/AmazonS3/latest/userguide/batch-ops-copy-object.html) |
| Batch Operations and DataSync prices | not used | to check | [S3 pricing](https://aws.amazon.com/s3/pricing/), [DataSync pricing](https://aws.amazon.com/datasync/pricing/) |
| S3 Standard storage $0.023 per GB-month, transfer between Regions | used in estimates | to check | [S3 pricing](https://aws.amazon.com/s3/pricing/) |
| Lifecycle `AbortIncompleteMultipartUpload` | as stated | confirmed | [Lifecycle for incomplete uploads](https://docs.aws.amazon.com/AmazonS3/latest/userguide/mpu-abort-incomplete-mpu-lifecycle-config.html) |
| Lambda: timeout max 1,800 s, 625 Mbps per environment, 10,240 MB memory, default concurrency 1,000 | as stated; the dev account is at 10 (doc 10) | the page says 1,800 s; older docs said 900 s, so to check in the account | [Lambda quotas](https://docs.aws.amazon.com/lambda/latest/dg/gettingstarted-limits.html) |
| Step Functions distributed map: max concurrency, S3 item reader, batches | used | to check | [Distributed map](https://docs.aws.amazon.com/step-functions/latest/dg/state-map-distributed.html) |
| Glue $0.44 per DPU-hour, G.1X = 1 DPU, 1-minute minimum | as stated | confirmed | [Glue pricing](https://aws.amazon.com/glue/pricing/) |
| Glue Python shell: AWS asks users to move to other services | used against option D | confirmed | [Migrate from Python shell](https://docs.aws.amazon.com/glue/latest/dg/pyshell-migration.html) |
| Athena $5 per TB scanned, 10 MB minimum, engine version 3 | as stated | confirmed | [Athena pricing](https://aws.amazon.com/athena/pricing/) |
| `TABLESAMPLE BERNOULLI` scans all blocks; `SYSTEM` depends on the connector | as stated | confirmed | [Athena SELECT](https://docs.aws.amazon.com/athena/latest/ug/select.html) |
| `approx_distinct` standard error 2.3%, `e` in [0.0040625, 0.26] | as stated | confirmed (Trino) | [Trino aggregate functions](https://trino.io/docs/current/functions/aggregate.html) |
| Athena `$files` metadata table on S3 Tables with `column_sizes` and bounds, and its billing | used | to check | [Athena Iceberg metadata tables](https://docs.aws.amazon.com/athena/latest/ug/querying-iceberg-table-metadata.html) |
| Iceberg metrics mode for strings on S3 Tables | `truncate(16)` assumed | to check | [Iceberg table properties](https://iceberg.apache.org/docs/latest/configuration/) |
| S3 Tables compaction default 512 MB, range 64-512 MB | as stated | confirmed | [S3 Tables maintenance](https://docs.aws.amazon.com/AmazonS3/latest/userguide/s3-tables-maintenance.html) |
| NYC TLC bucket name, Region, prefix and monthly row counts | `nyc-tlc`, us-east-1 | to check | [Registry page](https://registry.opendata.aws/nyc-tlc-trip-records-pds/) |
| Dev stage Region | not in the repo (`infra/stages/example.json` is eu-west-1) | to check; a different Region adds transfer cost | |
| Athena workgroup per-query cutoff range | 200 GiB default | to check | [Workgroup data usage controls](https://docs.aws.amazon.com/athena/latest/ug/workgroups-setting-control-limits-cloudwatch.html) |

## Files

New: `services/internal/ingest/source/` (`source.go`, `check.go`,
`manifest.go`, tests), `services/internal/ingest/estimate/` (tests),
`services/cmd/copier/main.go`, `infra/lib/import-workflow.ts`,
`infra/test/import-workflow.test.ts`, `infra/test/copier-iam.test.ts`,
`jobs/src/ceap_jobs/ingest/manifest.py`, `jobs/src/ceap_jobs/ingest/union.py`,
`jobs/src/ceap_jobs/ingest/sample.py`, `jobs/src/ceap_jobs/profile/metadata.py`,
`web/src/pages/data/AddFromS3.tsx`, `web/src/pages/data/AddFromUrl.tsx`,
`web/src/lib/multipart.ts`.

Edited: `api/openapi.yaml` and generated code;
`services/internal/ingest/dataset/` (`dataset.go`, `presign.go`,
`sample.go`); `services/internal/prove/readout/athena.go`
(`RunRows`); `services/internal/platform/appkit/csvurl/csvurl.go`;
`services/internal/platform/client/`; `infra/lib/ingest-jobs.ts`,
`ingest-workflow.ts`, `data-stack.ts` (heavy workgroup),
`foundation-stack.ts` (lifecycle, CORS), `api-access.ts`,
`stage-config.ts`; `jobs/src/ceap_jobs/ingest/job.py`,
`jobs/src/ceap_jobs/profile/`; docs 02, 05, 06, 07, 10, 12, README.

## Testing

- Go: source validation and the access check text; manifest paging and
  the include pattern; plan split at 512 MiB and the 10,000 part bound;
  copy conditions; URL guard (private ranges, redirects, DNS answer
  pinned); estimate formulas; `RunRows` refusals; part size rule;
  `complete` from `ListParts` with a missing or short part.
- Python: schema union on objects with renamed and retyped columns;
  partition choice from sizes; sample size rule, strata floor and the
  same sample twice; profile from metadata against an exact profile on a
  small table; confirm query text.
- Property: for any object size up to 5 TB, the plan covers every byte
  once with at most 10,000 parts; for any file size up to the cap, the
  upload part plan does the same.
- Infra: the copier cannot read stage buckets or touch tables, the
  personal bucket or the state table; only the ingest role and the
  39c log job role read `imports/`; both lifecycle rules; the heavy workgroup cutoff.
- Dev: the TLC billion-row proof and the 6 GiB upload proof, with
  numbers in doc 10.
