# Design: Logs

## Overview

Verdict: start 39c1 after milestones 39a and 43a-43c are on `develop`.
The review of 2026-12-16 changed five things: an `append` dataset in
place of one version per run, the log job under the ingest role, the
ledger write, the first listing, and a stored input for the second
pass (rows marked "review" in the table below).
The telco churn template in 39c2 also needs milestone 39b's entity path.
39c edits no milestone 37 file except the generated API code, which it
regenerates.

| Part | Reuses | Adds | Code |
|---|---|---|---|
| Log connector app | connector contract (16), work queue (20), 43 sources | `handoff` reply | `apps/log-connector`, `services/internal/platform/appkit/logconn` |
| New files and import | 43 import workflow and copier, `logs` target | bookmark and ledger, `append` runs | `services/internal/ingest/logrun` |
| Platform log job | Glue jobs (31), 43 estimate, gate state, ingest role and append ingest | unpack step, masks, miner state, stratified sample, template matching on executors | `jobs/glue/logs.py`, `jobs/src/ceap_jobs/logmine/`, `services/cmd/logunpack` |
| Personal data in logs | 39a normalisers, hashes, guard | typed parameters | `jobs/src/ceap_jobs/logmine/params.py` |
| Telco pack (39c2) | 39a packs, 39b entity outcomes | two new kinds, telco roles and templates | `packs/telco/` |
| Billion-line proof (39c2) | 43 URL import, proof bucket | a repeat job | `jobs/glue/logs_repeat.py` |

Contract (task 0): connector reply status `handoff` (beside
`StatusSent` in `services/internal/platform/app/contract.go`), and the
new kinds `duration` and `count`. The old `storage` app permission is
dropped: the app has no S3 rights.

The old spec ran Drain in Go inside the app's Lambda and `drain3` in a
`glue` app runtime, and asked for equal ids from both. That cannot
hold: Drain depends on line order, and the two modes mined different
lines. It also gave app code a Glue job and a write path into the lake.
This design has one implementation, `drain3` in Python, in one platform
job. The app only names the source.

## Changes for scale

The requirements list the changes. This table shows where each one
lands and why the old shape broke at billions of lines.

| Change | Old shape | Why it breaks at scale | New shape |
|---|---|---|---|
| Mining sample | 1% of unmatched lines, 100,000 to 2,000,000, one pool | one chatty source fills the pool and rare sources get no templates | at most 1,000,000 lines a run, stratified by source and day |
| History | state loaded, unmatched lines mined | not stated that old files are never re-read | each run mines only its new files |
| New files | the app lists files newer than the last READY run | a Lambda cannot list millions of keys in 10 minutes; equal timestamps and late files are lost or read twice | 43 import of keys after the watermark minus 1 hour, less the ledger |
| Access | install writes a bucket policy grant | cannot write another account's bucket policy; 43 forbids run-time policy changes | a 43 `s3` source with the copier statement |
| Matching | on executors, said once | unchanged, now a rule with a test on the plan | `mapPartitions` with one miner per partition |
| Second pass | mine `other` once more when over 5% | no cap, no budget | its own step: 500,000 lines, estimate, gate |
| AI input | template naming through the guard | unchanged | stated as the only model input |
| `max_clusters` | not set | stays unset: drain3 evicts clusters by LRU when it is set, which would drop ids | unset, with an attention item above 20,000 templates |
| Proof | HDFS v1, 11 million lines | does not show billions or the incremental path | plus 90 shifted copies, about 1 billion lines |
| Versions (review) | each run made the next dataset version | a version is a full snapshot (ingest deletes and rewrites it), so after run 9 the dataset held batch 9 only | an `append` dataset with one version; each run adds rows keyed by `_run` |
| Raw reader (review) | the log job had its own role with the 39a key | a second reader of raw values, against 43 Requirement 4.2 | the log job runs under the ingest role; ingest skips detection on the typed parameter columns |
| Ledger write (review) | one `TransactWriteItems` with one item per file | at most 100 actions and 4 MB per transaction | `BatchWriteItem` for file items, then the watermark alone with a condition |
| First listing (review) | a first run lists millions of keys | 43 refused more than 100,000 objects | an S3 Inventory report, or the `logs` cap of 5,000,000 |
| Second pass input (review) | mine `other` lines again | pass 2 is a new Glue run with no lines to read | pass 1 stores masked `other` lines under `logwork/`, removed after 2 days |
| Archives (review) | read `.zip` and `.tar.gz` in Spark | `binaryFiles` loads a whole file on one executor (2 GB limit); `.gz` does not split | an unpack step writes `.gz` parts of about 128 MB uncompressed; archives above a cap are refused |

## Part 1: The log connector app

`apps/log-connector/app.yaml`:

```text
provides:
  connectors:
    - name: daily
      schedule: rate(1 day)
      runtime: lambda
      handler: handler.zip
config:
  - key: source        # a milestone 43 s3 source id
    required: true
  - key: format        # auto | jsonl | syslog | plain (the 43 `logs` target)
  - key: timeField     # JSON key or regex group for the time
```

`logconn.Pull` answers `{"status":"handoff","result":{"source":"<id>"}}`.
The manifest check in `services/internal/platform/app/manifest.go`
(line 292) keeps `lambda` as the only connector runtime. Install checks
that the source exists, is on the program's unit, and passed its 43
access check, and that the source's target is `logs`, and shows "CEAP
copies new files under s3://... and never writes there".

## Part 2: New files and the import

### One dataset, many runs

A log dataset has the 43 kind `append`. It has one version, version 1,
for all time. Each run `r` adds its event rows to version 1 with
`_run = r`; no run deletes another run's rows. This is option (a) of
the review. A view over many versions (option b) was not taken,
because every reader (profile, checks, pins, Athena reads) already
filters on one version.

| Thing | How it updates per run |
|---|---|
| Event rows | ingest deletes `_dataset_version = 1 AND _run = r` (so a rerun is safe), then appends run `r`. Partitions: `_dataset_version`, `_run`, then the event-day transform the 43 time rule picked at run 1 |
| Rows, nulls, min, max | from `$files` of partition `_dataset_version = 1`: metadata of all runs together, no scan |
| Distinct counts | the profile pass over run `r` only writes one HLL sketch per column (`hll_sketch_agg`) to `ds_<id>__sketch` with `_run = r`; the distinct count is `hll_union_agg` over all runs, with no rescan of old runs |
| Confirm counts | nulls and value-class counts of run `r` are added to the stored totals. A duplicate check of a key column across runs is its own heavy job (estimate and gate), run only when a check names a key column |
| Sample table | run `r` writes its own stratified sample (43 size rule on the run's rows) with `_run = r`. When the sample table passes 20,000,000 rows, a thin step lowers the hash threshold of older runs so each run keeps a share in proportion to its rows, and rewrites their `_sample_weight`. The same runs give the same sample |
| Top values, checks, anomaly | read the sample table across all runs, weighted; checks also judge run `r` on its own counts, and freshness on the newest `event_time` |

The dataset page says "version 1, run 9 of 9, 1,005,806,610 rows".

### New files

On `handoff`, `work.go` marks the run `handoff` and calls
`logrun.Start(source, dataset)`:

1. Reads the bookmark `LOGBM#<dataset>` / `WATERMARK` (`lastModified`,
   `run`).
2. Starts a 43 import of the source (target `logs`, run `r`) with a
   filter: `LastModified > watermark - overlap`. The overlap is the
   stage setting `logs.overlapMinutes` (default 60). The 43 list step
   drops keys whose `LOGFILE#<dataset>` / `K#<key>` item has the same
   ETag. A key with a new ETag is kept and marked `rewritten`.
3. No keys: the run ends `READY` with zero lines and starts no Glue.
4. After the log job and the append ingest of run `r` are `READY`, the
   core writes one `K#<key>` item per file with `BatchWriteItem` (25
   items a call, retried on unprocessed items), each with a TTL of the
   overlap plus 1 day. Then it moves the watermark to the largest
   `LastModified` read with one `UpdateItem` whose condition is the old
   watermark. `TransactWriteItems` is not used: it takes at most 100
   actions and 4 MB, and one day of real logs holds more than 100
   files.

A crash between the file items and the watermark leaves file items with
an old watermark. That is safe: run `r` is committed, so the next run
skips those files by their file items and moves the watermark itself. A
failed run writes neither.

A multipart object's `LastModified` may be its upload start time (to
check). Then a slow shipper's file can land with a time before the
watermark. The overlap is a setting for that reason, and a test puts a
file in with a time inside the overlap after the watermark moved.

### Listing at scale

Listing is a 43 list step: a loop of Lambda calls, 1,000 keys a page,
up to 10 minutes per call. The `logs` target's object cap is
`import.maxObjectsLogs` (default 5,000,000). A first run on a prefix
with more keys, or a source that has one, uses an S3 Inventory report
as the manifest input; the distributed map reads inventory manifests
natively. Later runs list the same prefix but keep only new keys. When
a prefix is laid out by date (`.../yyyy/mm/dd/`), the source may set
`startAfterFromWatermark`, so the list uses `StartAfter` and reads only
new days.

### Formats of the `logs` target

Accepted: any key whose content is plain text, RFC 3164 or RFC 5424
syslog, or JSON lines, also as `.gz`, `.zip` or `.tar.gz`. Archives above
`logs.archiveMaxBytes` (default 2 GiB) are refused with the key and the
cap.

## Part 3: The platform log job

The core starts the state machine `ceap-<stage>-logrun`, with three
steps.
Each Glue or Lambda step that reads bytes has a 43 gate state before
it.

- **Unpack.** A Lambda under the ingest role (10 GB ephemeral storage,
  1,800 s) streams each `.zip`, `.tar.gz` and each `.gz` over 256 MB
  into `.gz` parts of about 128 MB uncompressed under
  `logwork/<dataset>/<run>/in/`. Spark reads `.gz` in one task per
  file, and `binaryFiles` would load a whole archive on one executor,
  so no archive reaches Spark.
- **Log job.** `ceap-<stage>-logs` (Glue) runs under the ingest role,
  the only role that reads raw values (43 Requirement 4.2). It takes
  the landing manifest plus the unpacked parts, the dataset, the run
  `r`, and the staging prefix `logwork/<dataset>/<run>/events/`.
  Workers and timeout come from the 43 estimate on lines, counted as
  uncompressed bytes over the mean line length of the first 1 MB of 10
  files; gz bytes are not used, because compression ratios of logs
  vary 5 to 20 times.
- **Ingest.** The 43 append ingest of run `r` from the staging prefix.

The log job:

1. Detects the format per file from the first 200 lines: valid JSON
   objects, an RFC 3164 or RFC 5424 header, else plain. It records the
   format per file.
2. Masks variables on the executors with the typed tokens of
   `jobs/src/ceap_jobs/logmine/masks.json`: `<NUM>`, `<IP>`, `<HEX>`
   (8 or more hex digits), `<UUID>`, `<PATH>` and `<EMAIL>`. `drain3`
   masking reads the same file. Its own `parametrize_numeric_tokens` is
   off, so only the mask file decides.
3. Loads the miner state from `s3://<lake>/state/logs/<dataset>/drain3.state`
   and broadcasts it. A first run starts empty.
4. **Match.** `mapPartitions` builds one `TemplateMiner` per partition
   from the broadcast state and calls `match` (no new clusters). Each
   line gets a template id or `unmatched`. Counts per stratum (source,
   day) of unmatched lines go back to the driver.
5. **Sample.** For S strata with u_s unmatched lines each, stratum s
   first gets `min(u_s, floor(1,000,000 / S))` lines, then the room left
   is shared in proportion to `u_s` minus what it already got. Lines
   are picked by `xxhash64(dataset, run, file, line) mod 2^31` under a
   per-stratum threshold, so the sample is fixed per run. The sample is
   collected to the driver sorted by file and line number.
6. **Mine.** The driver calls `add_log_message` on the sample (tree
   depth 4, similarity 0.4, at most 100 children per node,
   `max_clusters` unset), saves the new state, and broadcasts it again.
7. **Match again** on the executors, for the lines still `unmatched`.
   Lines that match nothing get the template id `other`.
8. **Second pass.** The job writes every `other` line, masked, with its
   file and line number, as Parquet to `logwork/<dataset>/<run>/other/`.
   That prefix counts as raw: a user name survives the masks (Part 4).
   Only the ingest role reads it, and a lifecycle rule removes it after
   2 days (43 lifecycle). When `other` is over 5% of the run's lines,
   the job ends this step and the workflow asks for a 43 estimate for a
   second pass on the bytes of that prefix: at most 500,000 `other`
   lines, stratified the same way, one driver mining pass, and one more
   match over the stored `other` lines only. The
   pass starts only if the unit's budget gate allows it. A refusal
   finishes the run with `other` and writes an attention item:
   "12.4% of lines in run r_... matched no event type. A second pass
   would cost about $0.40 and the Data jobs budget has $0.10 left."
9. Writes Parquet parts partitioned by event day into the staging
   prefix and ends. The core then starts the 43 append ingest of run
   `r` from that prefix with `--skip_detect` naming `param_1` to
   `param_8` and `param_types` (Part 4).

Mining never sees lines of earlier runs: its input is the unmatched
lines of this run's files only.

Throughput is not measured. `drain3` `match` runs masking regexes in
Python per line. The rate is in lines, not bytes. Task 2.5 measures lines per executor-second on HDFS v1
and sets the stage rate that the 43 estimate uses. A first guess is
10,000 lines per core-second (estimate): 1 billion lines on 10 G.1X
workers (4 vCPU each) then take about 0.7 h, about $3 at $0.44 per
DPU-hour.

### Template ids

A template id is `t<cluster_id>` from the saved state. `drain3` keeps a
cluster's id when its template text becomes more general, so the id
keeps its meaning across runs. The job stores each template on
`LOGTPL#<dataset>`/`T#<id>` with its text per dataset version, count,
first seen and last seen. When two clusters merge, it stores
`LOGTPL#<dataset>`/`MAP#<old>` pointing to the current id, and readers
follow the map. Above 20,000 templates in one dataset, Home shows an
attention item: usually a mask is missing.

### Event row columns

Fixed at the first run of a dataset:

| Column | Meaning |
|---|---|
| `event_time` | parsed time, UTC |
| `source` | file path without the date part, or the syslog app name |
| `host` | syslog host or JSON `host`, when present |
| `level` | INFO, WARN, ERROR or the JSON level |
| `event_type` | JSON `event` or `type` when present, else the template name |
| `template_id` | stable template id |
| `param_1` .. `param_8` | the template's variable values, in order |
| `param_types` | the mask token type of each parameter, for example `IP,NUM` |
| top 20 JSON keys | flattened, from the first run |
| `extra` | other JSON keys as one JSON object |

The raw line is not kept in the table. It exists only in the landing
copy and in `logwork/` until their lifecycle rules remove them. Event
rows go through the 43 append ingest, so the table gets the 43
partitioning, the sample table and the profile per run (Part 2).

## Part 4: Personal data in logs

A per-column detector misses personal values in `param_n`, because
each column mixes values from many templates. So the job types each
parameter from its mask token. For `<IP>` and `<EMAIL>` it writes the
39a hash of the normalised value in place of the raw value, on the
executors. The log job runs under the ingest role, which already holds
the 39a key, so no key grant changes.

The 43 ingest then skips detection on `param_1` to `param_8` and
`param_types` (`--skip_detect`). Without that, `find_personal` would
run on the hashed parameters (`personal/split.py`, lines 34-45) and
hash them again or flag them, and a second hash breaks 39b joins on
hashed IP addresses. Detection still runs on `host`, the top JSON keys
and `extra`.

A user name is a plain word, so the masks do not catch it, and it can
stay in a template ("Accepted password for alice"). The only model input
of this milestone is template text, for naming, and only through the
39a guard. No raw line, parameter value or sample line goes to a model.
A blocked template keeps its rule name: the template text cut to 80
characters. The docs say this limit plainly.

## Part 5: Grouping accuracy (39c2)

The Loghub 2,000-line labelled samples on GitHub are for research or
academic use only, so CI does not use them.

- CI: `jobs/tests/logmine/fixtures/` holds a repo-owned labelled
  fixture: 600 or more lines in JSON lines, RFC 5424 syslog and plain
  form, written for this repo, with the true template per line. The
  target is 0.95 or more.
- Opt-in benchmark: `make log-bench` downloads the 16 samples from
  `github.com/logpai/loghub` commit `dd61d0952749ee7963bde24220d1be5ede023033`
  at run time into an ignored folder, runs the job's mining code, and
  prints scores. It commits nothing. `docs/12-real-data.md` publishes
  the scores only, with the citation (Zhu et al., "Tools and
  Benchmarks for Automated Log Parsing", ICSE-SEIP 2019).

The target is relative to the published Drain scores. Drain scores
under 0.90 on several systems even with masks tuned per system. The
review names Proxifier, Linux, OpenStack, HealthApp, Mac, OpenSSH and
HPC from memory of the paper. One generic mask file will score lower.
Task 4.1 reads the paper's table and records each published score
before the target is set.

## Part 6: The telco pack (39c2)

`packs/telco/pack.yaml` adds the kinds `duration` and `count` to the
39a kind list. Readers that do not know a kind treat it as `other`, so
no shop or bank result changes.

| Pack role | Kind |
|---|---|
| subscriber | person |
| plan | category |
| cell | category |
| session | key |
| call duration | duration |
| event type | category |
| device | entity |
| data volume | count |

Table roles: subscribers, plans, sessions, cells, network events.

| Template | Needs | IBM churn table | Dated telco fixture |
|---|---|---|---|
| churn | subscriber, a churn date | refused: no label time ("churn is a snapshot; a fair test needs a date") | learned on subscribers through the 39b entity path, horizon 90 days |
| network-complaint | network events with cell and event type, a complaint table | missing: no events | can learn: complaint within 7 days of a cell's error events |

The dated telco fixture `jobs/src/ceap_jobs/data/telco.py` (seed 42)
writes 5,000 subscribers and 200,000 sessions over 12 months. 8% of
subscribers get a churn date. It also writes 40 cells, a complaint
table, and network events as RFC 5424 syslog lines for the log job.

## Part 7: The billion-line proof (39c2)

All steps run on AWS; the host only calls the API.

1. A 43 URL import fetches `HDFS_v1.zip` (186,645,559 bytes) from
   Zenodo record 8196385 into the landing bucket. Whether Zenodo takes
   ranges decides the ranged or stream path; both fit.
2. `ceap-<stage>-logs-repeat`, a Glue job that runs on dev only, reads
   the zip once and writes 90 copies to the dev proof bucket (43's
   `proofBuckets`) under `hdfs-1b/batch=<b>/copy=<k>/part-*.gz`, each
   part about 128 MB uncompressed. Copy k shifts every timestamp by k
   days; lines are otherwise equal. 90 times
   11,175,629 lines is 1,005,806,610 lines.
3. A 43 `s3` source names the prefix. The log connector runs 9 times;
   before run b the repeat job releases batch b (10 copies, about 112
   million lines), so each run sees only new files.
4. Expected: run 1 learns the HDFS templates; runs 2-9 find almost no
   unmatched lines, mine at most the capped sample, and keep every
   template id. After run 9 the dataset is version 1 with 9 runs and
   about 1 billion rows; the profile, sample table and checks cover all
   9 runs. A rerun of run 5 leaves the row count unchanged. Per run the proof records lines, bytes, matched and
   `other` shares, driver mining time, executor matching time, workers,
   estimate and actual cost.
5. The proof bucket and its objects are deleted after the numbers are in
   `docs/12-real-data.md`.

Repeated data has the same template mix in every copy. It proves
throughput, the bookmark and the incremental path, not grouping
accuracy; Part 5 covers accuracy. RCAEval (a root cause benchmark with
logs) is the alternative with real variety; its license and size are
to check before it replaces the repeat.

## Proof data

| Source | Pin | License | Use |
|---|---|---|---|
| Loghub HDFS v1 | [Zenodo record 8196385](https://zenodo.org/records/8196385), `HDFS_v1.zip`, 186,645,559 bytes; sha256 recorded at import | CC BY 4.0, with attribution to the Loghub authors | full-size run, time and cost; source of the billion-line repeat |
| HDFS v1 repeated 90 times | generated on dev by `logs_repeat.py`, deleted after the proof | as HDFS v1 | billion-line and incremental proof |
| Loghub 2k samples (opt-in only) | `github.com/logpai/loghub` commit `dd61d0952749ee7963bde24220d1be5ede023033` | Loghub license: research or academic use only | local benchmark scores only; never in CI or the repo |
| Labelled log fixture | `jobs/tests/logmine/fixtures/`, written for this repo | repo-owned | CI accuracy |
| Dated telco fixture | `jobs/src/ceap_jobs/data/telco.py`, seed 42 | repo-owned, generated | telco pack, churn, network complaint |
| IBM Telco Customer Churn | `github.com/IBM/telco-customer-churn-on-icp4d` commit `d5371f5d83a446ad5673cbcca3b814b926491f8a`, `data/Telco-Customer-Churn.csv`, 7,043 rows, sha256 `16320c9c1ec72448db59aa0a26a0b95401046bef5d02fd3aeb906448e3055e91` | Apache 2.0 (repository) | churn refusal |

## Things to check

| Item | Value used | Status | Doc |
|---|---|---|---|
| `drain3` `match` is exact-only and creates no clusters; `max_clusters` evicts by LRU | as stated | confirmed | [Drain3 README](https://github.com/logpai/Drain3) |
| `drain3` match throughput per core | 10,000 lines per second (estimate) | to measure in task 2.5 | |
| Driver memory for 1,000,000 sample lines and 20,000 clusters on G.1X (16 GB) | fits (estimate) | to measure in task 2.5 | [Glue worker types](https://docs.aws.amazon.com/glue/latest/dg/worker-types.html) |
| Zenodo answers `Range` requests | either path works | to check | |
| Multipart `LastModified` is the upload start time | overlap is a setting, late-file test | to check | |
| `hll_sketch_agg` and `hll_union_agg` in Glue 5.0 (Spark 3.5) | per-run distinct sketches | to check | [Spark SQL functions](https://spark.apache.org/docs/latest/api/sql/index.html) |
| Lambda ephemeral storage 10 GB for the unpack step | as stated | to check | [Lambda quotas](https://docs.aws.amazon.com/lambda/latest/dg/gettingstarted-limits.html) |
| `TransactWriteItems` 100 actions and 4 MB | not used | confirmed (review) | [TransactWriteItems](https://docs.aws.amazon.com/amazondynamodb/latest/APIReference/API_TransactWriteItems.html) |
| RCAEval license and size | not used | to check | |

## Files

New: `apps/log-connector/app.yaml`, `services/cmd/app-log-connector/main.go`,
`services/internal/platform/appkit/logconn/` (`logconn.go`, tests),
`services/internal/ingest/logrun/` (bookmark, ledger, tests),
`services/cmd/logunpack/main.go`, `infra/lib/logs-workflow.ts`,
`jobs/glue/logs.py`, `jobs/glue/logs_repeat.py`,
`jobs/src/ceap_jobs/logmine/` (`job.py`, `formats.py`, `masks.json`,
`params.py`, `state.py`, `sample.py`), `jobs/tests/logmine/`,
`infra/lib/logs-job.ts`, `packs/telco/`,
`jobs/src/ceap_jobs/data/telco.py`, `scripts/log-bench.sh`.

Edited: `services/internal/platform/app/contract.go`, `connector.go`, `work.go`,
`services/internal/platform/app/install/`, `api/openapi.yaml` and
generated code, `infra/lib/control-stack.ts`, `app-stack.ts`,
`ingest-jobs.ts`, `import-workflow.ts` (the `LastModified` filter,
the ledger check and the `logs` target), `jobs/src/ceap_jobs/ingest/`
(`--skip_detect`, append mode),
`services/internal/understand/packs/` (two kinds), `Makefile`
(`log-bench`), `jobs/pyproject.toml` (`drain3`), docs 02, 05, 08, 12,
15, README.

## Testing

- Go: `handoff` reply with the source only; install refuses a source on
  another unit, with a failed access check or with an `ingest` target;
  bookmark filter (overlap setting, equal timestamps, a rewritten ETag,
  a late file inside the overlap); file items by `BatchWriteItem` for
  more than 100 files, then the conditional watermark; a crash between
  the two; the watermark and ledger move only on READY; archives over
  the cap refused; the unpack step's part sizes; a run with no new files starts no Glue;
  unknown kinds read as `other`.
- Python: format detection; masks; stratified sample size and the cap
  for 1, 10 and 10,000 strata; the same run gives the same sample;
  mining input holds only this run's files; the same input and state
  give the same ids and rows; a generalised template keeps its id; the
  merge map; typed parameters and hashed `<IP>` and `<EMAIL>`; `other`
  share, the stored `other` lines and the second pass request on them;
  `--skip_detect` leaves typed parameters alone; append mode deletes
  only its run; per-run sketches give the same distinct count as one
  pass; the sample thin step keeps shares by run rows; the Spark plan runs `match` inside
  `mapPartitions` (no `collect` of lines except the sample); CI fixture
  accuracy at 0.95 or more.
- Infra: the log job, the unpack Lambda and the ingest share the
  ingest role; no other role reads `imports/` or `logwork/`; the
  `logwork/` lifecycle rule; a gate state before every Glue and unpack
  step; the app role has no S3 grant.
- Dev: HDFS v1 to READY with time and cost; the billion-line repeat in 9
  runs with stable ids, all runs in version 1, and a rerun of one run; the telco fixture with the telco pack; IBM churn
  refused; numbers in `docs/12-real-data.md`.
