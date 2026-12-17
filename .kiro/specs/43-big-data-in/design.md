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
| 43b | cost estimate, a gate state in front of every Glue, copy and heavy Athena state, the stage default limit, heavy workgroup, one row runner | `org.CheckStart` (41d), `readout.AthenaRunner` | `services/internal/ingest/estimate`, `services/cmd/gate`, `services/internal/prove/readout` |
| 43c | ingest sizing, schema groups and union, partitioning by version, sample table, profile with exact confirm counts, a rule at scale for every job that reads a dataset | ingest and profile jobs (02), checks (27), anomaly, run workflow | `jobs/src/ceap_jobs/ingest`, `jobs/src/ceap_jobs/profile`, `infra/lib/ingest-workflow.ts`, `run-workflow.ts` |
| 43d | multipart upload in the API, CLI and GUI | presigned POST (02) | `services/internal/ingest/dataset`, `services/internal/platform/client`, `web/src/pages/data/` |

## What CEAP has today

Read on 2026-12-16 on `develop` at `871645c`, and checked again at
`6f68094` for the review.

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
- **Profile.** `profile_columns` is a Spark job in Glue, not Athena
  (`jobs/src/ceap_jobs/profile/job.py`, lines 74-104). It already
  uses `approx_count_distinct(rsd=0.01)` on the full table (line 81).
  `find_top_values` stacks every column into one long frame and
  groups it, a shuffle of rows times columns (lines 107-121).
- **Steps after profile.** Checks and anomaly run on 2 workers with a
  30-minute task timeout, and a failure goes to a `Pass` state and the
  run goes on (`ingest-workflow.ts`, lines 97-98 and 121-133). Checks
  counts the full table (`checks/job.py`, line 182). Anomaly skips a
  version above `anomalyRowCap` (10,000,000) with a note
  (`anomaly/job.py`, lines 114-120). In the run workflow, gaps sizes
  its workers from rows (`run-workflow.ts`, line 62); outcomes,
  features, train and score keep the job default
  (`ingest-jobs.ts`, lines 83-96; `train-states.ts`, line 109).
- **Versions.** All versions of a dataset share one table, partitioned
  by `_ingest_day` only; ingest deletes the version's rows and appends
  (`ingest/job.py`, lines 145-158). Readers filter on
  `_dataset_version` (`dataset/count.go`, line 14). Snapshot expiry is
  off for every dataset table (`ingest-workflow.ts`, lines 136-152),
  so old files stay.
- **Partitioning.** Every dataset table is partitioned by
  `_ingest_day` only (spec 02, "Iceberg `ceap.ds_<id>`").
- **Budgets.** 41d reserves Glue cost per unit path with
  `org.CheckStart`, but only in the API's Glue wrapper
  (`services/cmd/api/limits.go`, lines 70-90). `costOf` caches the
  job's default `MaxCapacity` times `Timeout` per job name (lines
  51-67), so a per-run size is not seen. State machines start Glue
  directly (`ingest-workflow.ts`, lines 121-133 and 276-292;
  `run-workflow.ts`, line 143; `train-states.ts`, line 109), so ingest,
  profile, checks, anomaly and the run jobs are not gated. `CheckStart`
  returns no error when no unit tree exists
  (`services/internal/platform/org/limits.go`, lines 301-304). Athena
  queries are not counted.
- **Landing bucket.** It keeps versions and has no lifecycle rules,
  and it is encrypted with the stage key with bucket keys on
  (`foundation-stack.ts`, lines 93-104). The personal table bucket
  uses the same stage key (`data-stack.ts`, line 67;
  `personal-grants.ts`, line 47).
- **Ingest reads.** `read_header` takes the header of the first line
  of the whole URI and applies it to every file (`ingest/job.py`,
  lines 36-53). `normalize_column_names` renames a collision to
  `<name>_2` (lines 65-76). Personal detection reads the first rows of
  the input (`personal/split.py`, line 38). The input is read 5-6 times
  with no cache (`ingest/job.py`, lines 196-213).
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
| Extra cost for 1 TB | landing storage for 8 days, about $6 at $0.023 per GB-month (to check) | none | per object or per GB fees (to check) | about 1-3 DPU-hours per TB (estimate) |
| New services in the stack | none (Step Functions, Lambda, S3 exist) | none | Batch Operations jobs and a job role; DataSync tasks and locations | none |
| Effort (days, estimate) | 4-5 for S3 and URL | 2-3, plus a gate on Glue reading cross-account buckets with the ingest role | 4-6, two mechanisms | 3-4; AWS steers Python shell users to other services |
| Testing | Go tests on fake S3; one dev import | Spark tests; dev needs a second account | needs the services on dev | Python tests; dev run |

**Verdict:** A, because it keeps the ingest role exactly as narrow as
today, handles any object size and URLs with one machine, and pins each
object by ETag, for a small storage cost that lifecycle rules on the
versioned landing bucket bound to about 8 days.

B is the fallback when a company refuses any copy of its data. It is
not built in 43.

## Part 43a: Import from S3 and URLs

### Records

| Item | Key | Fields |
|---|---|---|
| Source | `SOURCE#<id>` / `META` | `kind` (`s3`, `url`), `target` (`ingest`, `logs`), `unit`, `bucket`, `prefix`, `include`, `access` (`bucket-policy`, `open`), `ownerAccount`, `inventory` (optional manifest key of an S3 Inventory report), `url`, `region`, `checkedAt`, `checkResult` |
| Import | `DATASET#<id>` / `IMPORT#<version or run>` | `source`, `kind`, `target`, `manifestKey`, `objects`, `bytes`, `estimate`, `actual`, `failedKeys`, `startedBy` |

The dataset item (spec 02) gains `kind`: `snapshot` (default, today's
model) or `append` (39c). A `snapshot` import makes a new version, as
an upload does. An `append` import adds run `r` to version 1.

The dataset version item gains the status `COPYING` before
`INGESTING`, and `ESTIMATED` before `COPYING`. The owning unit and the
steward are set as in 41d when version 1 is written.

### Targets and formats

| Target | Accepted | Refused | Hands off to |
|---|---|---|---|
| `ingest` | `.csv`, `.csv.gz`, `.parquet`; one format per manifest | JSON lines, archives, a manifest that mixes CSV and Parquet | `ceap-<stage>-ingest` with the manifest and the format |
| `logs` | set by 39c (plain, syslog and JSON lines, also in `.gz`, `.zip`, `.tar.gz`) | set by 39c | `ceap-<stage>-logrun` (39c) |

JSON lines for `ingest` are out of scope. A reader is a few lines of
Spark, but nested objects, arrays, type union across files and personal
detection inside nested values are more than 1 day of work. 39c reads
JSON lines with its own parser.

### Routes

```text
POST /sources                     register (approve on the unit)
POST /sources/{id}/check          ListObjectsV2 (1 key) and HeadObject
POST /datasets/{id}/imports       list, write the manifest, estimate; status ESTIMATED
POST /datasets/{id}/imports/{version}/start   gate, then COPYING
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
| `s3:GetObject`, `s3:GetObjectVersion`, `s3:ListBucket` on `*` where `aws:ResourceAccount` is in `sourceAccounts` | allow | cross-account reads need a grant on both sides; the company's bucket policy decides which prefix is readable; the account list stops the copier from reading any other public or shared bucket |
| the same actions on each bucket in `openBuckets` and each bucket in `proofBuckets` (dev only), by bucket ARN | allow | Open Data buckets and the 39c proof bucket; nothing else in the stage account |
| `s3:PutObject`, `s3:AbortMultipartUpload`, `s3:ListMultipartUploadParts` on landing `imports/*` | allow | the only write |
| `s3:ListBucket` on the landing bucket with `s3:prefix` like `imports/*` | allow | a rerun and the complete step read key, size and ETag from a listing |
| `kms:Decrypt` with `kms:ViaService = s3.<region>.amazonaws.com`, resource in the accounts of `sourceAccounts` | allow | SSE-KMS sources; the company's key policy decides |
| `kms:GenerateDataKey`, `kms:Decrypt` on the stage key with `kms:EncryptionContext:aws:s3:arn` equal to the landing bucket ARN | allow | AWS needs `kms:Decrypt` for `UploadPart` and `UploadPartCopy` into an SSE-KMS bucket; bucket keys are on, so the context is the bucket ARN |
| `s3:GetObject` on the landing bucket, anything on `s3tables`, the personal bucket, the state table, secrets | none | CDK test |

Every `CopyObject`, `UploadPartCopy` and `HeadObject` on a source sends
`x-amz-source-expected-bucket-owner` (copy) or
`x-amz-expected-bucket-owner` (head) with the source's
`ownerAccount`. A `bucket-policy` source must have one. For an `open`
source the owner is recorded when 43a.0.3 finds it; until then the
bucket ARN allow is the only bound.

The copier gets `ListBucket`, not `GetObject`, on landing. The review
asked for `GetObject` on `imports/*` so the copier could call
`HeadObject`. A listing gives key, size and ETag, which is all the
rerun skip and the size check need, and it keeps the copier unable to
read the bytes it copied (Requirement 4.3).

The stage key also encrypts the personal table bucket
(`data-stack.ts`, line 67). So the encryption-context condition on the
copier's key grant is required: without it the copier could decrypt
data keys of the personal bucket.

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
`"Condition": {"StringLike": {"s3:prefix": "<prefix>*"}}`. The owner
must add the company account to `sourceAccounts` and deploy, once.

Why not a role in the company's account that CEAP assumes: a
`CopyObject` signs with one set of credentials, which must both read the
source and write the landing bucket. An assumed company role would need
write on CEAP's landing bucket, which means a bucket policy change per
source at run time. Requirement 1.7 forbids that.

Confused deputy: registration needs `approve` on the unit, the audit
trail (40d) records it, and the copier reads only accounts the owner
listed at deploy time. A deployment serves one organization (41).

Open Data buckets: the stage config lists them, for example:

```json
"openBuckets": [ { "bucket": "nyc-tlc", "region": "us-east-1" } ]
```

The bucket name and Region of NYC TLC are to check (the registry page
says only that direct S3 access needs an AWS account).

The `bucket-policy` mode is not proven in this milestone: the repo names
one dev account and no second account to act as the company. It ships
with CDK and Go tests only. A later proof step (43a.5) runs it from a
second account when one exists.

### The import workflow

State machine `ceap-<stage>-import` (JSONata, as the ingest workflow):

1. **List.** A Lambda pages `ListObjectsV2` (1,000 keys a page) for up
   to 10 minutes, writes one manifest part, and returns its
   continuation token; the state machine loops until the listing ends.
   It keeps keys that match `include` and the target's allowlist. The
   manifest holds key, size, ETag and version id. More objects than the
   cap (`import.maxObjects` or `import.maxObjectsLogs`) is refused with
   the count. When the source names an S3 Inventory report, the list
   step reads that report in place of `ListObjectsV2` (the distributed
   map reads inventory manifests natively).
2. **Plan.** Objects up to 512 MiB become `copy` items. A larger
   object becomes one `CreateMultipartUpload`, then `part` items of
   512 MiB (`UploadPartCopy` with a byte range). 512 MiB parts keep a
   5 TB object under 10,000 parts. The plan is two files: parts (copy
   and part items) and completes (one item per large object).
3. **Copy.** A distributed map reads the parts file, in batches of 20
   items per child, with `MaxConcurrency` from the stage config
   (default 2 on dev, where the account's Lambda concurrency is 10 and
   the API, worker and executor share it; 8 elsewhere). Each request
   carries `x-amz-copy-source-if-match` with the manifest ETag and the
   expected source owner. Retries: 3, with backoff, on throttles and
   5xx. A `412` fails the import with the key named.
4. **Complete.** A second distributed map, started only after the first
   has ended, reads the completes file. Each child calls
   `CompleteMultipartUpload` with the part list it got from the copy
   results, `ChecksumType=FULL_OBJECT` and `CRC64NVME` (to check for
   copy parts, gate 43a.0.2), then lists the key and compares its size
   with the manifest.
5. **Hand off.** Writes the landing manifest and starts the target's
   workflow with `--manifest_uri`, the dataset and the version or run.

A failed object marks the import `FAILED` with `failedKeys` and aborts
its multipart uploads. A rerun of the same import starts from the
manifest, lists the landing prefix, and skips objects already there
with the manifest's size.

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
   checksum. A `412` or a changed ETag fails the import. The complete
   step uses the part list from the children's results.
3. **Stream path.** With no ranges, one Lambda streams the body into a
   multipart upload of 128 MiB parts in order, with at most 2 parts in
   memory. The Lambda timeout is 900 s, Lambda's maximum (gate 43a.0;
   the first draft said 1,800 s). At 625 Mbps (Lambda's documented network
   bandwidth) 900 s moves about 70 GB, so the 20 GiB cap
   (`url.streamMaxBytes`) holds for servers down to about 190 Mbps.
4. **Checksum.** S3 keeps a full-object CRC64NVME. When the person gives
   a SHA-256 and the file is at most 20 GiB, the stream path hashes as
   it goes; the ranged path runs one verify Lambda that reads the
   object once. That verify Lambda runs under the ingest role, because
   it reads the bytes.

The milestone 16 URL connector keeps working for small files. Its
`PullCSV` is changed to start a URL import for files over 1 GiB instead
of failing with `ErrTooLarge`.

### Ownership and personal data

- The source and every dataset version from it carry the source's unit.
  41b1's guard checks `build` on that unit for imports and `approve` for
  sources. 41d's grants apply to the dataset as to any other.
- The copier cannot read values. The ingest role stays the only reader
  of raw values (39a). Its rights on S3 change from `uploads/*` to
  `uploads/*` and `imports/*` (read) and `logwork/*` (read and write,
  for 39c) of the landing bucket. The
  39c log job and the URL verify Lambda run under the ingest role, so
  there is still one raw reader.
- An import of a personal family behaves as an upload today: the ingest
  job writes raw personal values to `ceap-<stage>-personal` and hashes
  to the lake.

### Lifecycle

The landing bucket keeps versions (`foundation-stack.ts`, line 101). On
a versioned bucket an `Expiration` rule only adds a delete marker, so
the bytes stay billed. The rules are:

| Prefix | Rules |
|---|---|
| `imports/` | `Expiration` 7 days after creation; `NoncurrentVersionExpiration` 1 day; `ExpiredObjectDeleteMarker`; `AbortIncompleteMultipartUpload` 2 days |
| `uploads/` | `NoncurrentVersionExpiration` 1 day; `ExpiredObjectDeleteMarker`; `AbortIncompleteMultipartUpload` 2 days |
| `logwork/` (39c) | `Expiration` 2 days; `NoncurrentVersionExpiration` 1 day; `ExpiredObjectDeleteMarker` |

So a landing copy is gone about 8 days after creation. A CDK test checks
all rules. The proof (43c.4) checks that the bytes are gone on day 9.
A rerun inside 7 days reuses the landing copy; after that it copies
again.

## Part 43b: Cost before spend, the gate on every job, no rows in the API

### The estimate

`estimate.Estimate` returns `{kind, rows, bytes, workers, hours, usd,
monthlyUsd, inputs}`. Rates live in the stage config and are labelled
estimates until 43c measures them.

| Job | Input | Time and cost |
|---|---|---|
| Athena query | from the Iceberg `$files` metadata table, filtered on the version's `_dataset_version` partition: the sum of `column_sizes` of the read columns over files the partition filter keeps, at least 10 MB | $5 per TB scanned (Athena pricing, engine version 3) |
| Glue ingest, profile or any job that reads a dataset | rows: Parquet footer counts from the manifest, or for CSV bytes over the average row size of the first 1 MB of 10 objects; for a job after ingest, rows from the version item | workers = `clamp(ceil(rows / (glue.rowsPerWorkerSecond × glue.targetHours × 3,600)), 2, glue.maxWorkers)`, with `glue.targetHours` default 2; hours = rows / (workers × rate × 3,600) + 0.1 start; usd = workers × hours × $0.44 (G.1X = 1 DPU) |
| Copy | manifest bytes and object count | requests at S3 rates, Lambda GB-seconds, 8 days of landing storage, Region transfer when the source Region differs (prices to check) |
| Ongoing (shown, not gated) | table bytes of all kept versions | S3 Tables storage $0.0265 per GB-month and compaction $0.005 per GB processed (S3 pricing page, us-west-2 example) |

The default `glue.rowsPerWorkerSecond` is 4,900, the rate measured on
the 10 million row CSV ingest (doc 10, section 7: 10,000,000 rows in
1,016 s on 2 workers). 43c.0 measures Parquet and CSV on dev and
replaces it. The first draft's 5 GB per worker-hour default was about
15 times faster than that measurement, so it is dropped.

The ongoing cost matters because snapshot expiry is off for every
dataset table: 5 versions of 1 TB stay as 5 TB, about $133 a month.

After the job, the import or job item stores `actual` (bytes from the
Athena statistics, or `DPUSeconds` of the Glue run) next to `estimate`.
The page shows both.

### The gate

The gate moves out of the API's Glue wrapper into one place that every
caller uses.

- **A gate state.** `ceap-<stage>-gate` is a Lambda. Every state machine
  that starts a Glue job (ingest, import, logs, run, train), a copy map
  or a heavy Athena query has a `Gate<Step>` state just before that
  state. It takes the unit, the job, the run's workers and timeout, and
  the estimate, calls `org.CheckStart`, and returns the reservation id.
  The Glue state passes `--reservation` with that id. A refusal ends the
  execution with `BudgetRefused`, writes `{unit, limit, used, estimate}`
  on the version or run item, and starts nothing.
- **The reservation** is `workers × timeout hours × $0.44` from the
  run's own values, never from `GetJob`. The API's `costOf` cache is
  removed, and the API wrapper calls the same code with the run's
  `NumberOfWorkers` and `Timeout`.
- **Settle.** An EventBridge rule on `Glue Job State Change` (ended
  states) runs a settle Lambda: it reads the run's `DPUSeconds` and the
  `--reservation` argument and calls `org.Settle`. Copies and Athena
  queries settle from their own results at the end of their state.
- **No unit tree.** `CheckStart` today returns no error on
  `ErrNotSetUp`. It changes: for kind `glue`, it checks the reservation
  against `limits.dataJobsUsd` from the stage config (default
  `monthlyBudgetUsd`) on one stage record `BUDGET#stage`, with the same
  reserve and settle. A heavy job is never left open.
- **Settings.** Copies and heavy Athena queries reserve with kind
  `glue`. Settings > Limits names it "Data jobs (Glue, copies, large
  queries)". 41d's record shape does not change.
- **Refusal** answers `409` on routes with `{unit, limit, used,
  estimate}`.

A CDK test walks every state machine definition and fails when a Glue,
copy-map or heavy Athena state has no gate state just before it. A Go
test refuses an ingest that a state machine started.

Proof spend on dev is higher than the dev budget: the billion-row
ingest reserves about $50 (twice the $25 estimate) against
`monthlyBudgetUsd` 20 (`stage-config.ts`, line 6). The owner decides
the proof budget at build time; the recommendation is $50 for 43c.4 and
39c2.2 together.

### Athena workgroups

| Workgroup | Cutoff | Who may start queries |
|---|---|---|
| `ceap-<stage>` | 1 GiB, as today | the API role and today's readers |
| `ceap-<stage>-heavy` (new) | `athena.heavyCutoffBytes`, default 200 GiB ($1 at $5 per TB) | only the gated runner Lambda `ceap-<stage>-heavy-query`, after the gate; never the API role (`api-access.ts`, line 30 grants the API one workgroup) |
| `ceap-<stage>-personal` | 1 GiB, as today | personal reads (41c) |

The heavy workgroup's cutoff is a backstop. The gate is the brake. A
CDK test checks that no role other than the runner has
`athena:StartQueryExecution` on the heavy workgroup.

### No rows in the API

Athena SQL starts from six places in four packages today:

| Call site | Use |
|---|---|
| `services/internal/act/chooser/athena.go`, line 147 | chooser rows |
| `services/internal/ingest/dataset/athena.go`, line 94 | dataset reads |
| `services/internal/ingest/dataset/count.go`, line 54 | rule counts |
| `services/internal/ingest/dataset/personal.go`, line 30 | personal reads |
| `services/internal/ingest/dataset/sample.go`, line 41 | row sample |
| `services/internal/prove/readout/athena.go`, line 52 | readouts and pins |

- One runner, `readout.AthenaRunner`, gains `RunRows(ctx, sql, params,
  max)`: it refuses SQL with no `LIMIT`, and refuses a `LIMIT` over 100.
  All six call sites move to it (`RunRows` for rows, `RunQuery` for
  aggregates).
- A test greps all of `services/` and fails on any
  `StartQueryExecution` call outside the runner.
- `AthenaRowSampler` reads `ds_<id>__sample` with `LIMIT n` and no
  `TABLESAMPLE`. On a table with no sample table (older versions) it
  falls back to today's query only when the table is under 1 GiB.
- A test scans the generated API (`api/openapi.yaml`) for list
  responses of data rows and fails when one has no `maxItems: 100`.

## Part 43c: Big ingest and profiling

### Ingest

- **Input.** The job takes `--manifest_uri` in place of
  `--source_uri`, and one format per manifest. After the read it calls
  `persist(MEMORY_AND_DISK)` once, so the 5-6 passes of today
  (`check_encoding`, `infer_column_types`, `find_personal`,
  `collect_values`, the write, the count) read the input once.
- **Schema groups.** The job reads each object's schema first: the
  Parquet footer, or the CSV header line. Objects with equal schemas
  form one group. Each group is read alone, with its own header for
  CSV, and its names are normalised alone. Columns whose normalised
  names are equal across groups are one column, so `Airport_fee` (one
  TLC year) and `airport_fee` (another) meet; inside one group a
  collision still gets `_2`, as today. Per column the widest type wins
  in the order int, bigint, double, string. Timestamps with a zone
  stay `timestamp`; timestamps without a zone stay `timestamp_ntz`
  (TLC times are New York local times, so a UTC label would be wrong).
  The groups are joined with `unionByName(allowMissingColumns=True)`.
  The job writes each group's schema and its keys to
  `ingest/<id>/<version>/schemas.json`.
- **Workers and timeout.** The gate state passes `NumberOfWorkers`
  and `Timeout` (minutes) on `StartJobRun`, from the 43b estimate. Each
  Glue state's `TimeoutSeconds` is a JSONata expression of twice the
  estimated hours, at least 1,800 s. The state machine has a fixed
  ceiling `ingest.maxHours` from the stage config (default 12 hours),
  because a state machine timeout is set in the definition and cannot
  change per execution. An estimate above the ceiling is refused before
  the gate, with both numbers.
- **Files.** `write.target-file-size-bytes` is 512 MB. Distribution mode
  is `none` when the time transform is month or year (hash would put a
  whole year on one task); `hash` only for day partitions, with AQE on.
  43c.0 measures both. S3 Tables compaction stays on with its default
  512 MB target (S3 Tables maintenance docs; range 64-512 MB).
- **Metrics.** The table is created with
  `write.metadata.metrics.max-inferred-column-defaults` set to 1,000,
  because Iceberg collects column metrics for the first 100 columns
  only by default.
- **Partitions.** Every new table is partitioned first by
  `identity(_dataset_version)`, so metadata reads, deletes and
  compaction never mix versions. An `append` table adds
  `identity(_run)`. Then the time rule: the job takes the 0.1 and 99.9
  percentiles of a time column on the sample (a column that parses for
  99% or more of sample rows), counts the occupied day, month and year
  partitions on the sample, and picks the finest where `bytes /
  occupied partitions` is at least 256 MB, with at most 10,000
  partitions. Percentiles stop one bad timestamp years out from moving
  the choice. For the TLC proof (about 15 GB over about 66 months, an
  estimate) a month holds about 230 MB, so the rule picks year, about
  2.5 GB a partition. Without a time column the table keeps
  `_ingest_day` after the version. Partition evolution later is a
  rewrite and is out of scope.
- **Old tables.** Tables created before 43 keep `_ingest_day` only and
  today's exact profile path. A rewrite of old tables is out of scope.
- **Append mode.** For an `append` dataset, ingest deletes the rows of
  `_dataset_version = 1 AND _run = r` (so a rerun is safe) and appends.
  It never deletes other runs.

### Sample table

`ceap.ds_<id>__sample` has the same columns plus `_sample_weight`
(partition rows over sampled rows) and, for `append` tables, `_run`.
Size rule (Requirement 9.1): at least 1,000,000 rows, 1% of the version,
at most 20,000,000 rows. At 1 billion rows that is 10,000,000 rows.
Each partition gives at least 10,000 rows or all of its rows, so a rare
month is not lost.

Row identity: for Parquet, `_metadata.file_path` plus the row's index in
the file; for CSV, `xxhash64` of all column values. Two equal CSV rows
share an identity, so both are in or both are out; the sample weight
stays right because both count. A row is in when
`xxhash64(dataset, version, identity) mod 2^31` is under its
partition's threshold, so the same version gives the same sample.

Personal detection (`find_personal`) runs on this sample, not on
`limit(SAMPLE)` of the input, so a column that is empty in the first
objects is still found. Shares are weighted by `_sample_weight`.

Error of an estimate on 10,000,000 rows: a share near 50% has a
standard error under 0.02 points (0.5 / sqrt(10,000,000)). A share of 1
in 10,000 has about 1,000 rows in the sample, so its error is about 3%
of its value.

The sample table lives in the shared lake for non-personal columns and
holds `__h` hashes for personal ones, as the main table does.

### Profile

The profile stays a Spark job in Glue, sized and gated like ingest.

| Number | Source | Label |
|---|---|---|
| rows, nulls per column | Iceberg `$files` of the version partition: `record_count`, `null_value_counts`; columns with no metrics, from the Spark pass | exact |
| min, max | `$files` `lower_bounds`, `upper_bounds`; strings may be truncated (Iceberg default `truncate(16)`, to check for S3 Tables) | exact, or "at least" when truncated |
| distinct count | `approx_count_distinct(rsd=0.01)` in one Spark pass over the version, as today | estimate, 1% relative error |
| confirm counts | the same Spark pass (next section) | exact |
| top values, histograms | the sample table, weighted | estimate |

The expensive part of today's profile, `find_top_values` (a shuffle of
rows times columns), moves to the sample table. Tables of at most
20,000,000 rows or at most 1 GiB keep today's exact profile.

When `$files` does not expose these columns on S3 Tables (gate 43a.0.4),
the Spark pass computes rows, nulls, min and max too; it is one more
aggregate per column in a pass that runs anyway.

### Confirm counts

The checks of milestone 27 plan on the sample. The counts that a
decision depends on are computed exactly in the profile's Spark pass,
not in Athena, because a `GROUP BY` over 1 billion keys in Athena risks
"exhausted resources":

- duplicates of each key column: `count - countDistinct(key)`, a
  shuffle sized from the estimate;
- nulls of each checked column: `count_if(col IS NULL)`;
- rows of each value class that a check names: `count_if(col = v)`.

The job writes the numbers to the summary and stores one SQL per
finding as its pin (40a), for example:

```sql
SELECT count(*) - count(DISTINCT trip_id) AS dup_trip_id
FROM "s3tablescatalog/ceap-dev-tables"."ceap"."ds_nyc_yellow"
WHERE _dataset_version = 1
```

A person who runs a pin again on a big table goes through the estimate,
the gate and the heavy workgroup.

### Every job that reads a dataset

| Job (where) | Rule at scale |
|---|---|
| ingest (ingest workflow) | sized from the estimate, gated |
| profile (ingest workflow) | sized from the estimate, gated; top values on the sample |
| checks (ingest workflow) | plans and judges on the sample table plus the exact confirm counts; 2 workers stay enough because the sample is at most 20,000,000 rows |
| anomaly (ingest workflow) | reads the sample table, thinned by hash to `anomalyRowCap` when the sample is larger |
| gaps (run workflow) | already sized from rows (`run-workflow.ts`, line 62); gains the estimate's timeout and the gate |
| outcomes, features, replay, train, score (run and train workflows) | sized from rows with the same expression as gaps, timeout from the estimate, gated |
| brain, monitor, rollup, status | read model outputs and state, not dataset tables; unchanged, but their Glue states get the gate |

A step that fails or times out still goes to its `Pass` state, but the
`Pass` state now writes `skipped: [{step, reason}]` on the version item.
The dataset page shows "Checks did not run: timed out after 30
minutes", and the verdict line does not say that checks passed.

## Part 43d: Multipart upload

```text
POST /datasets                         {id, format, fileName, size}
  size <= 1 GiB: presigned POST as today
  size >  1 GiB: {upload: {kind: "multipart", uploadId, partSize, partCount, key}}
POST /datasets/{id}/upload/parts       {version, partNumbers: [1..100]} -> {urls, expiresAt}
POST /datasets/{id}/upload/complete    {version, parts: [{part, etag, checksum}]}
DELETE /datasets/{id}/upload           {version}
```

- The API calls `CreateMultipartUpload` with no checksum settings and
  presigns `UploadPart` with a 1-hour expiry, signing only the host. S3
  keeps a `FULL_OBJECT` CRC64NVME of the completed file on its own
  (checked on dev 2026-12-17), so the client sends no part checksum and
  `complete` checks part numbers, sizes and ETags. (Built so; the first
  draft had the client send a CRC64NVME per part.)
- `GET /datasets/{id}/upload?version=n` lists the parts S3 holds, for a
  client that resumes; `DELETE` takes the version the same way.
- Part size: `max(64 MiB, ceil(size / 10,000))` rounded up to 1 MiB; S3
  allows 5 MiB to 5 GiB per part and 10,000 parts (S3 multipart
  limits). The stage cap `upload.maxBytes` defaults to 1 TiB.
- `complete` takes the client's list of parts 1 to n. It calls
  `ListParts` (pages of 1,000) and checks that every listed part is
  there, with the planned size (the last may be smaller) and the same
  ETag. Then it calls `CompleteMultipartUpload` with the checked list.
  AWS says not to complete from a `ListParts` result, because parts
  still in flight may be missing from it; the client's list is the
  source, the listing is the check. The S3 event starts ingest as
  today.
- The CLI (`services/internal/platform/client`) reads the file in parts
  with 4 workers, retries each part 5 times with jitter, and resumes from
  `ListParts` after a restart (it uploads only the missing parts and
  keeps its own list). The GUI uses the same flow with `File.slice`
  and 4 parallel `fetch` calls; the page shows parts done and a cancel
  button that calls `DELETE`.
- A presigned `UploadPart` runs with the signer's rights, so the API
  Lambda gains `s3:AbortMultipartUpload` and
  `s3:ListMultipartUploadParts` on `uploads/*`, and `kms:Decrypt` and
  `kms:GenerateDataKey` on the stage key with
  `kms:EncryptionContext:aws:s3:arn` equal to the landing bucket ARN.
  CORS on the landing bucket exposes `ETag` to the web origin.

## How 43 ties into 39a and 41

- **Units (41a, 41b1).** A source belongs to one unit. Registering needs
  `approve` on it; an import needs `build` on the dataset's unit. Both
  routes get declarations in the 41b1 table.
- **Ownership (41d).** Version 1 of an imported dataset writes the
  owner item with the source's unit and the starting person as
  steward.
- **Budgets (41d).** Every Glue state, copy and heavy Athena query in
  every state machine reserves on the unit path through the gate state;
  a stage with no units uses `limits.dataJobsUsd`.
- **Personal data (39a, 41c).** The copier cannot read bytes, the
  ingest role alone reads raw values and writes `ceap-<stage>-personal`,
  and the sample table holds hashes.
- **IAM files.** The copier role, the gate and settle Lambdas, the heavy
  runner and the API role's new grants live in `api-access.ts` and
  `control-stack.ts`; 43 edits both.

## Proof plan

Proof data:

| Source | Pin | License | Use |
|---|---|---|---|
| NYC TLC yellow taxi trips, monthly Parquet | AWS Open Data registry [nyc-tlc-trip-records-pds](https://registry.opendata.aws/nyc-tlc-trip-records-pds/); months chosen so that the footer row counts add to 1,000,000,000 or more (2011-01 onward, list to check); keys and ETags in the manifest | NYC terms of use ([link](http://www1.nyc.gov/home/terms-of-use.page)), free; cite as the registry asks | 43c proof, dataset `nyc_yellow` (not `taxi_trips`, which the taxi load job owns: `ingest-jobs.ts`, lines 26-27) |
| Generated 6 GiB CSV | a test Lambda writes rows from a seed straight into parts | repo-owned, generated | 43d proof |

Steps on dev, all from AWS:

1. Register an `open` source `nyc-tlc` with the yellow prefix and the
   month include list. Check access.
2. Create the import, read the estimate, start it. Record copy time and
   cost. The host makes 4 API calls and polls.
3. Ingest runs from the manifest. Record workers, time, cost, rows from
   footers against rows in the table, schema groups, partition choice
   and file sizes.
4. Profile, checks and anomaly run. Record each step's time, cost and
   result, and the confirm counts against the estimate.
5. Rerun the same import: nothing is copied again, and the version is
   the same.
6. A second import of one month where a test object changes during the
   copy (a proof-bucket object rewritten between list and copy):
   refused with `412` and the key named.
7. With a dev unit limit below the ingest estimate, start an ingest
   from the state machine: the gate refuses it and no Glue run starts.
8. Open the dataset in the GUI: Summary, Columns and checks, a preview
   of 100 rows. No route answers more than 100 rows; the browser loads
   only aggregates.
9. On day 9, list all versions under `imports/nyc_yellow/`: none left.
10. Write the numbers into `docs/10-scale-and-availability.md` section 7
    and `docs/12-real-data.md`. `make check` passes.

Cost of the proof (estimate, before 43c's measurement): copy under $1
in the same Region. At the measured 4,900 rows per worker-second,
1 billion rows on 10 workers take about 5.7 hours, about $25 for
ingest; profile is another pass of the same size, so $15-50 for ingest
and profile together, plus under $1 for checks and anomaly on the
sample. The reservation is twice the estimate, so the dev limit must
allow about $50 per run.

## Things to check

Each item names the doc used. "To check" means the number was not
confirmed from an AWS page.

| Item | Value used | Status | Doc |
|---|---|---|---|
| Multipart: 10,000 parts, 5 MiB to 5 GiB a part, max object 48.8 TiB | as stated | confirmed | [S3 multipart limits](https://docs.aws.amazon.com/AmazonS3/latest/userguide/qfacts.html) |
| Single PUT up to 5 GB | as stated | confirmed | [Uploading objects](https://docs.aws.amazon.com/AmazonS3/latest/userguide/upload-objects.html) |
| `CopyObject` up to 5 GB, larger needs multipart copy | as stated | confirmed | [Copying objects](https://docs.aws.amazon.com/AmazonS3/latest/userguide/copy-object.html) |
| Multipart into SSE-KMS needs `kms:Decrypt` | granted to copier and API | confirmed (review) | [Multipart permissions](https://docs.aws.amazon.com/AmazonS3/latest/userguide/mpuoverview.html#mpuAndPermissions) |
| Do not complete from a `ListParts` result | client part list | confirmed (review) | same page |
| `FULL_OBJECT` CRC64NVME on an upload in parts with no checksum given | S3 default | confirmed on dev 2026-12-17: the 6 GiB upload in 97 parts reads `ChecksumType` `FULL_OBJECT` with a CRC64NVME in `HeadObject` | [Checking object integrity](https://docs.aws.amazon.com/AmazonS3/latest/userguide/checking-object-integrity.html) |
| `FULL_OBJECT` CRC64NVME | used | confirmed on dev 2026-12-16 for `UploadPartCopy`: a 6 GiB copy in 12 parts of 512 MiB completed with `ChecksumType` `FULL_OBJECT` and one CRC64NVME (81 s, parts in series) | same page |
| `x-amz-copy-source-if-match` and `x-amz-source-expected-bucket-owner` on `UploadPartCopy` | used | confirmed on dev 2026-12-16: a wrong ETag answers `412 PreconditionFailed`, a wrong owner `403 AccessDenied` | [UploadPartCopy](https://docs.aws.amazon.com/AmazonS3/latest/API/API_UploadPartCopy.html) |
| Batch Operations Copy: 5 GB per object, no ETag conditions | as stated | confirmed | [Batch Operations Copy](https://docs.aws.amazon.com/AmazonS3/latest/userguide/batch-ops-copy-object.html) |
| S3 Standard storage $0.023 per GB-month, transfer between Regions | used in estimates | to check | [S3 pricing](https://aws.amazon.com/s3/pricing/) |
| S3 Tables storage $0.0265 per GB-month, compaction $0.005 per GB | used | confirmed (review, us-west-2 example) | same page |
| Lifecycle on versioned buckets: `NoncurrentVersionExpiration`, `ExpiredObjectDeleteMarker`, `AbortIncompleteMultipartUpload` | used | to check live on day 9 (proof step 9) | [Lifecycle](https://docs.aws.amazon.com/AmazonS3/latest/userguide/mpu-abort-incomplete-mpu-lifecycle-config.html) |
| Lambda: timeout max 900 s, 625 Mbps, default concurrency 1,000 | the 1,800 s of the first draft is wrong: Lambda stops at 900 s; the dev account is at 1,000 (raise closed 2026-12-13), not 10 | checked on dev 2026-12-16 (`get-account-settings`, Service Quotas) | [Lambda quotas](https://docs.aws.amazon.com/lambda/latest/dg/gettingstarted-limits.html) |
| Step Functions distributed map: 10,000 children, `MaxConcurrency`, item file up to 10 GB, child input up to 256 KiB, S3 inventory input | as stated | confirmed (review); the JSON array reader with batches of 20 ran on dev 2026-12-16; child state names must be unique across the whole machine | [Distributed map](https://docs.aws.amazon.com/step-functions/latest/dg/state-map-distributed.html), [ItemReader](https://docs.aws.amazon.com/step-functions/latest/dg/input-output-itemreader.html) |
| JSONata `TimeoutSeconds` on a Glue task state, and the CDK way to set it | used | checked in 43b: CDK `taskTimeout` on a JSONata `GlueStartJobRun` writes the run's own `Timeout` in minutes and sets no state `TimeoutSeconds`; the gate reserves from that `Timeout`; a state ceiling at twice the estimate is 43c.1.2 | [Step Functions task state](https://docs.aws.amazon.com/step-functions/latest/dg/state-task.html) |
| Glue account quotas (workers per job, concurrent runs) | `glue.maxWorkers` 10 | read on dev 2026-12-16: 1,000 task DPUs, 2,000 concurrent runs per account, 4,000 per job, 1,000 queued runs; each CEAP job sets its own `MaxConcurrentRuns` (10 for checks) | [Glue quotas](https://docs.aws.amazon.com/general/latest/gr/glue.html) |
| Ingest and profile rates | Parquet 30,000, CSV 7,700, table jobs 25,000 rows per worker-second (`glue.*RowsPerWorkerSecond`) | measured on dev 2026-12-17 (43c.0): 99,435,446 TLC rows in 641 s on 2 workers and 337 s on 10 (`none`; `hash` 361 s); 38,294,489 NOAA CSV rows in 2,447 s on 2 workers; doc 10 section 7 | |
| Glue $0.44 per DPU-hour, G.1X = 1 DPU, 1-minute minimum | as stated | confirmed | [Glue pricing](https://aws.amazon.com/glue/pricing/) |
| Athena $5 per TB scanned, 10 MB minimum | as stated | confirmed | [Athena pricing](https://aws.amazon.com/athena/pricing/) |
| Athena per-query cutoff 10 MB to 7 EB; a cancelled query is billed | 200 GiB | confirmed (review) | [Data usage controls](https://docs.aws.amazon.com/athena/latest/ug/workgroups-setting-control-limits-cloudwatch.html) |
| `TABLESAMPLE BERNOULLI` scans all blocks | as stated | confirmed | [Athena SELECT](https://docs.aws.amazon.com/athena/latest/ug/select.html) |
| Athena `$files` on S3 Tables with `column_sizes`, null counts and bounds | used | confirmed on dev 2026-12-16 with a 150-column table written by Spark: `record_count`, `column_sizes`, `null_value_counts`, lower and upper bounds for all 150 columns with the property, 100 without it | [Athena Iceberg metadata tables](https://docs.aws.amazon.com/athena/latest/ug/querying-iceberg-table-data.html) |
| Iceberg metrics for the first 100 columns by default; strings `truncate(16)` | property set to 1,000 by the Spark writer | confirmed on S3 Tables 2026-12-16: string bounds are 16 characters; Athena `CREATE TABLE` refuses the property ("Unsupported table property key"), so only Spark sets it | [Iceberg configuration](https://iceberg.apache.org/docs/latest/configuration/) |
| S3 Tables compaction default 512 MB, range 64-512 MB | as stated | confirmed | [S3 Tables maintenance](https://docs.aws.amazon.com/AmazonS3/latest/userguide/s3-tables-maintenance.html) |
| NYC TLC bucket name, Region, owner account, prefix and monthly row counts | `nyc-tlc` is in us-east-1 but answers 403 to `ListObjectsV2` and `HeadBucket` from the dev account; the files are at `https://d37ci6vzurychx.cloudfront.net/trip-data/` with byte ranges and an ETag, so TLC comes in by URL import; the open S3 proof uses `noaa-ghcn-pds` (us-east-1, readable) | checked on dev 2026-12-16 | [Registry page](https://registry.opendata.aws/nyc-tlc-trip-records-pds/) |
| Dev stage Region | us-east-1, the same as `nyc-tlc` and `noaa-ghcn-pds` | checked 2026-12-16 | |
| A second dev account for `bucket-policy` | none in the repo | to check; without one the mode ships unproven (43a.5) | |

## Files

New: `services/internal/ingest/source/` (`source.go`, `check.go`,
`manifest.go`, tests), `services/internal/ingest/estimate/` (tests),
`services/cmd/copier/main.go`, `services/cmd/gate/main.go` (gate and
settle), `services/cmd/heavyquery/main.go`, `infra/lib/import-workflow.ts`,
`infra/lib/gate-state.ts`, `infra/test/import-workflow.test.ts`,
`infra/test/copier-iam.test.ts`, `infra/test/gate-states.test.ts`,
`jobs/src/ceap_jobs/ingest/manifest.py`, `jobs/src/ceap_jobs/ingest/union.py`,
`jobs/src/ceap_jobs/ingest/sample.py`, `jobs/src/ceap_jobs/profile/metadata.py`,
`web/src/pages/data/AddFromS3.tsx`, `web/src/pages/data/AddFromUrl.tsx`,
`web/src/lib/multipart.ts`.

Edited: `api/openapi.yaml` and generated code;
`services/internal/ingest/dataset/` (`dataset.go`, `presign.go`,
`sample.go`, `athena.go`, `count.go`, `personal.go`);
`services/internal/act/chooser/athena.go`;
`services/internal/prove/readout/athena.go` (`RunRows`);
`services/internal/platform/org/limits.go` (stage default limit);
`services/cmd/api/limits.go` (no `costOf` cache);
`services/internal/platform/appkit/csvurl/csvurl.go`;
`services/internal/platform/client/`; `infra/lib/ingest-jobs.ts`,
`ingest-workflow.ts`, `run-workflow.ts`, `train-states.ts`,
`data-stack.ts` (heavy workgroup), `foundation-stack.ts` (lifecycle,
CORS), `api-access.ts`, `control-stack.ts`, `stage-config.ts`;
`jobs/src/ceap_jobs/ingest/job.py`, `jobs/src/ceap_jobs/personal/split.py`,
`jobs/src/ceap_jobs/profile/`, `jobs/src/ceap_jobs/checks/`,
`jobs/src/ceap_jobs/anomaly/`; docs 02, 05, 06, 07, 10, 12, README.

## Testing

- Go: source validation and the access check text; manifest paging,
  the list loop and the include pattern; target allowlists and the
  mixed-format refusal; plan split at 512 MiB, the 10,000 part bound and
  the two plan files; copy conditions and the owner header; rerun skip
  from a landing listing; URL guard (private ranges, redirects, DNS
  answer pinned); estimate formulas from rows; the gate with run-sized
  reservations, with no unit tree, and settle from `DPUSeconds`; a
  state-machine-started ingest refused; `RunRows` refusals and the grep
  over `services/`; part size rule; `complete` refuses a missing part,
  a short part and a wrong ETag.
- Python: schema groups on fixtures that copy the 2011-01 and 2023-01
  TLC schemas (column order, `Airport_fee` against `airport_fee`, int
  against double, `timestamp_ntz` kept); partition choice from sample
  percentiles with one outlier row; sample size rule, strata floor,
  row identity and the same sample twice; personal detection finds a
  column empty in the first object; profile against an exact profile
  on a small table; confirm counts; append mode deletes only its run;
  a 150-column table keeps metrics past column 100.
- Property: for any object size up to 5 TB, the plan covers every byte
  once with at most 10,000 parts; for any file size up to the cap, the
  upload part plan does the same.
- Infra: the copier cannot read any landing object, reads only listed
  accounts and buckets, has the KMS grant with the context condition,
  and cannot touch tables, the personal bucket or the state table; only
  the ingest role reads `imports/` and `logwork/`; every Glue, copy and
  heavy Athena state has a gate state before it; only the runner may
  query the heavy workgroup; all lifecycle rules; the state machine
  ceiling.
- Dev: the TLC billion-row proof with all ten steps and the 6 GiB
  upload proof, with numbers in doc 10.
