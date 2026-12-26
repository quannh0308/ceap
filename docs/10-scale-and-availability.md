# CEAP: scale, availability and high load

**Status:** draft for review, 2026-12-11. Read doc 02, high-level design,
first.

**Summary:** CEAP is serverless and scales to zero, so it is cheap when
idle and every managed part already spans several Availability Zones. Its
limits under high load are a few fixed settings in our own code, not the
services: one executor call per action kind per run (240 s), an API
throttle of 50 requests per second, 2 Glue workers, and outside channels
such as email and Slack. This doc states the targets, today's limits, how
CEAP behaves when load or a dependency goes wrong, and the plan to prove
it (milestone 26, plus milestones 19-21 in doc 09).

## 1. Targets

| What | Target | Today |
|---|---|---|
| API availability | 99.9% monthly for reads and writes | 99.92% in a 10-minute k6 test at 50 requests per second (25 of 30,001 failed, all Lambda throttles, 2026-12-13); SLO alarms on the stage topic since milestone 26 |
| API latency | p95 under 300 ms for reads | p95 131 ms, p99 157 ms, median 87 ms over 5 read routes (k6, 2026-12-13) |
| Run size | 10 million rows and 1 million gaps per run | 10,000,000 rows and 1,000,000 gaps measured: READY in 24 min, dry run 4 min, live run 3 min (load test, 2026-12-13) |
| Actions per run | 100,000 per action kind | about 1,000 measured; one executor call per kind caps it lower (section 2) |
| Programs per stage | 100 active, each with a daily run | 5 on dev |
| Data loss | none for confirmed data (RPO 0 in one Region) | DynamoDB point-in-time recovery on; artifacts bucket versioned |
| Online score latency | p95 under 50 ms after warm start | p95 28 ms, median 21 ms Lambda duration over 40 shadow scores of `review-request` (one cold start 649 ms, which loads `trees.json`); 40 of 40 agreed with batch within 0.01 (2026-12-13) |
| Recovery in one Region | under 1 hour (RTO) for any single-service fault | state table restored to a point in time in 274 s (game day, 2026-12-13) |

Targets are design goals for a single-tenant stage. Numbers marked
"measured" come from the dev stage; everything else is a goal to prove.

## 2. Where it breaks first

Ordered by which limit a growing customer hits first.

| Limit | Where it is set | Why it matters | Fix |
|---|---|---|---|
| Executor: one Lambda call per action kind per run, 235 s | `infra/lib/run-workflow.ts` (`EXECUTE_TIMEOUT_SECONDS`) | a run with tens of thousands of asks does not finish in one call | Step Functions distributed map over action batches of 500 (milestone 26) |
| Email sends | SES sandbox, the default for a new account: 200 per day, 1 per second | asks by email stop early | production access and a sending rate limit per channel (milestone 19) |
| Outside APIs (Slack, GitHub, Bedrock) | their quotas | 429s and bans | token buckets per channel (milestone 19) |
| API throttle | 50 rps, burst 100 (MCP 10 rps, burst 20) | many agents or GUI users at once | raise per stage in config; per-caller usage plans |
| Glue workers | sized from rows since milestone 43c: `clamp(ceil(rows / (rate x 2 h)), 2, glue.maxWorkers)`, with a Glue timeout of twice the estimate | a run above `ingest.maxHours` (12) is refused before it starts | raise `glue.maxWorkers`; the account allows 1,000 task DPUs |
| Connector runs, off the API path since milestone 20 | a 10-minute app call on the worker Lambda, 2 reserved slots; the 1,067,371-row file reached READY 6 min 17 s after the run started on dev (10 s to fetch and upload) | a source that takes longer than 10 minutes to fetch, or more than 2 runs at once wait in the queue | a connector that uploads in parts, or a Step Functions run per connector run |
| Athena | concurrent query quota per account | many readouts at once wait | readouts cached per window; 503 with Retry-After already in the API |
| Lambda concurrency | account quota, shared by all functions; a new account starts at 10, and the k6 test hit it (24 throttles at 50 requests per second) | one busy function can starve others | ask for a quota of 1,000 before real traffic; then reserved concurrency for the API and the worker |

## 3. How CEAP behaves under high load

- **Buffer, don't drop.** Work that can wait goes through a queue (runs,
  connector runs, agent tasks). A full queue means a delay, not a loss.
- **Budgets are the first brake.** Each program's daily caps hold even
  when a run finds a million gaps; extra gaps are counted as "over
  today's budget" and wait for the next day.
- **Back pressure at the edge.** API throttles answer 429 with
  Retry-After; the CLI and MCP client retry with jitter.
- **Fair share between programs.** A run's actions are batched, and the
  arbiter caps one program's share of a channel per hour, so one large
  program can't use up a shared Slack or email limit.
- **Idempotent retries everywhere.** Every action, connector run and app
  call has one key (milestones 16 and 19), so a retry storm repeats
  nothing.

- **One read of a family per request (fix round AY).** Every GET request carries
  its own family cache (`withFamilyCache`, `platform/api/familycache.go`), so a page
  that names one family many times, such as Models with a model page per row, loads
  it once, and the Data and Models lists read each dataset's links side by side. The
  Models list logs each stage's time as "read timing" in the API log. A model page
  finds its row in the rows that person's Models list served in the last minute,
  so opening a model from the list does not read the whole list again. Reading the
  dataset links side by side was tried and made the list slower on the
  one-CPU API function (5.5 s to 8.5 s), so they are read in turn.
- **One stored Models list per change (fix round AZ).** The Models list is built
  once and stored zipped per reach (`platform/api/models_stored.go`, item
  `MODEL_LIST/LIST#<reach>`), with its unit groups, so a read is three table reads
  instead of every family's models and every recipe's live pointer (5.2 to 5.9 s
  warm before, 0.27 to 0.34 s after on dev). Reaches that keep the same
  objects share one list (`access.Reach.ListKey`). Every successful write through
  the API that may change a count (`markWrites`), every event the API function
  handles but an audit stream batch, and the end of every recipe flow (rule
  `ceap-<stage>-model-list-changed`) mark the list changed and ask for a fresh
  build in the background; the build runs again while changes keep arriving. A
  list stored before a person's own change is never served; one stored before a
  system change is served for at most 2 minutes while its build runs, and any list
  older than 15 minutes, or made by another build, asks for a fresh one; older
  than 2 hours is built on the read. The API times the read itself: a Models list read over 1.5 s three times
  in a week is listed on Home as CEAP's own problem.

## 4. Availability and failure modes

Every managed service CEAP uses (Lambda, API Gateway, Step Functions,
DynamoDB, S3, SQS, EventBridge) runs across several Availability Zones in
one Region, so a zone failure needs no action from us. The table covers
the failures that remain.

| Failure | What the customer sees | Behaviour |
|---|---|---|
| Bedrock unavailable or throttled | schema proposals and grounded fills wait | Enrich falls through to Ask; schema confirm can be done by hand |
| An app or outside service down | asks through that channel are late | retries with backoff, then the dead-letter queue and an attention item |
| Athena or Glue slow | results show later | readout answers 503 with Retry-After; the GUI says "Results are being calculated" |
| A bad deploy | errors rise | CloudFormation rollback; one stage per deploy; dev before any other stage |
| Data deleted by mistake | lost rows or state | DynamoDB point-in-time recovery (35 days); S3 Tables snapshots; versioned artifacts bucket |
| Region outage | CEAP is down | out of scope for a single stage; section 5 gives the plan if needed |

**Degrade, don't fail.** A missing dependency turns one feature off, not
CEAP: the GUI shows the cause on the page that needs it, and the Home page
lists it as an attention item.

## 5. Beyond one Region (not planned)

If a customer needs a recovery time under an hour after a Region outage:
DynamoDB global tables for the state table, S3 replication for the lake
and artifacts, the CDK app deployed to a second Region in standby, and a
Route 53 health check in front of CloudFront and the API. Cost roughly
doubles the fixed part. No milestone builds this until a user asks for it.

## 6. How we prove it

Milestone 26, "Proven under load" (`.kiro/specs/26-proven-under-load/`):

- a synthetic data generator for 10 million rows and 1 million gaps;
- the distributed map executor in action batches;
- load tests of the API (k6) and of a full run, with results in this doc;
- SLO alarms for availability and latency, and a dashboard (milestone 21);
- game days: Bedrock denied, an app down, Athena slowed, a DynamoDB
  restore to a point in time, each with the expected behaviour above.

## 7. Measured results, 2026-12-13 (dev stage)

### API load test

`loadtest/run-api.sh` (k6) sent 50 GET requests per second for 10
minutes over `/health`, `/datasets`, `/programs`, `/apps` and
`/programs/{id}`.

| Measure | Result | Target |
|---|---|---|
| Requests | 30,001 | |
| Succeeded | 29,976 (99.92%) | 99.9% |
| Latency of successful reads | median 87 ms, p95 131 ms, p99 157 ms, max 830 ms | p95 under 300 ms |
| Failures | 25 answered 5xx; the API Lambda had 24 throttles at its peak of 10 concurrent calls | |

**Gap:** the account's Lambda concurrency quota is 10, the default for a
new account. At 50 requests per second the API reaches it, and API Gateway
answers 503 for the throttled calls. Before real traffic, raise the
account quota (Service Quotas, "Concurrent executions") and then reserve
concurrency for the API.

### Run of 10 million rows

`make load-run STAGE=dev` makes a synthetic catalog of 10,000,000 rows and
1,000,000 gaps, uploads it, confirms its schema and times a dry run and a
live run with Auto-fill. The run passed in 31 minutes
(`TestLoadRunOfALargeCatalog`, 1,874 s).

| Step | Time | Detail |
|---|---|---|
| Upload to READY | 23 min 49 s | ingest Glue job 1,016 s on 2 G.1X workers, profile 192 s |
| Dry run | 4 min 2 s | 1,000,000 gaps on 1,000,000 subjects, 100,000 eligible; gaps job 143 s on 5 workers (sized from the row count); preview cost estimate $0.09 |
| Live run | 3 min 0 s | 1,000,000 gaps, 9,913 held out, 90,087 with no action; gaps job 70 s on 5 workers |

**Gaps:**
- The ingest job does not size its workers yet: it ran on 2 workers and
  is 70% of the time to READY. Sizing ingest from the file size is the
  next fix.
- The synthetic catalog gives every stock code its own description, so
  the masked check blocked Auto-fill (accuracy 0 on 1,000 masked rows)
  and the live run executed no actions. The batch executor is proven by
  its property tests and the smaller runs, not by this run.

### Big ingest, 2026-12-17 (milestone 43c.0)

Seven TLC yellow months (2012-01 to 2012-07) came in as one URL source of 7
files and one import, with no byte on the host. The verify Lambda counted
99,435,446 rows from the Parquet footers, and the table holds exactly that.
Times are Glue `ExecutionTime`, which includes about a minute of start-up;
cost is DPU seconds at 0.44 USD per DPU-hour.

| Step | Workers | Time | DPU-s | Cost | Detail |
|---|---|---|---|---|---|
| Copy (URL, 14 ranged parts) | Lambda | 25 s | | 0.0081 USD (estimate 0.0081) | 1,275,430,511 bytes |
| Ingest, as sized by the workflow | 2 | 641 s | 1,283 | 0.16 USD (held 0.67) | 77,600 rows per worker-second; one schema group; year partitions (a month would hold 182 MB, under 256 MB); sample of 998,894 rows |
| Ingest, distribution `none` | 10 | 337 s | 3,375 | 0.41 USD | 29,500 rows per worker-second; 7 files of 157-195 MB |
| Ingest, distribution `hash` | 10 | 361 s | 3,619 | 0.44 USD | the same 7 files; 7% slower, so `none` stays the default for month and year partitions |
| Profile (exact: the table is 1,215 MB) | 2 | 927 s | 1,855 | 0.23 USD | exact top values over all rows |
| Checks | 2 | 153 s | 307 | 0.04 USD | |
| Anomaly (on the sample) | 2 | 141 s | 283 | 0.03 USD | |
| Whole flow, import to READY | | 40 min | | about 0.47 USD | |

A CSV slice, NOAA GHCN `2023.csv` (1,376,382,647 bytes) by open S3 import:
the sample of the first MB estimated 37,992,786 rows (0.8% under the
38,294,489 in the table); the ingest ran 2,447 s on 2 workers, 7,825 rows
per worker-second (0.60 USD). Its `DATE` column is a number, so the table
has no time partition.

Ten workers do not scale linearly on 100 million rows: about 100 s of each
run (start-up, one schema read per file, the sample) does not shrink with
workers. The stage defaults are the slower measured rates:
`glue.parquetRowsPerWorkerSecond` 30,000 and `glue.csvRowsPerWorkerSecond`
7,700.

### About a billion rows, 2026-12-17 (milestone 43c.5)

Dataset `nyc_yellow`: TLC yellow trips 2011-01 to 2016-12, one URL source
of 72 monthly files (12,544,285,247 bytes), imported, ingested, profiled
and checked on dev with no data file on the host. No local repack step is
needed: the ingest reads the 72 files as they are, in four schema groups.

| Step | Workers | Time | DPU-s | Cost (actual / estimate) | Result |
|---|---|---|---|---|---|
| Copy, 144 ranged parts | Lambda, 8 at a time | 56 s | | 0.08 / 0.08 USD | |
| Size from footers | Lambda | 3 s | | | 962,681,221 rows |
| Ingest | 5 | 1,759 s | 8,797 | 1.08 / 4.14 USD (held 8.29) | 962,681,221 rows in the table, the footer count; 4 schema groups; 6 year partitions of 12 files each (141-176 MB on average); sample of 9,633,592 rows |
| Profile (metadata, one pass, sample) | 3 | 1,226 s | 3,679 | 0.45 / 2.49 USD | rows and nulls exact; distinct counts within 1%; top values and charts from the sample |
| Checks (sample plan, counts over all rows) | 3 | 304 s | 914 | 0.11 USD | 28 checks; `fare_amount` below zero on 128,603 rows, and its pin SQL returned 128,603 in Athena (942 MB scanned, 3.1 s) |
| Anomaly (sample thinned to 10,000,000) | 3 | 240 s | 722 | 0.09 USD | 9,638 rows flagged on the sample |
| Whole flow, start to checks done | | 72 min | | about 1.8 USD | |

Ingest ran at 109,000 rows per worker-second, faster than the
30,000 default, so the default stays a safe upper bound on time and cost.
Step Functions saw each Glue run end up to 5 minutes after Glue did, from
the polling of the `.sync` integration. The dataset pages answered in 0.3
to 0.5 s; the Columns read is 172 KB and took 2.2 s, and the first Summary
read took 5.2 s, then 0.5 s.

A state machine ingest of the same 72 files under a team with a 1 USD
data jobs limit stopped at `GateIngest` with "the Data jobs budget of
Fraud has 0.09 USD of 1.00 USD used this month and this job may cost 8.29
USD"; no Glue run started.

### Upload in parts, 2026-12-17 (milestone 43d)

A test Lambda on dev, `ceap-dev-upload-proof` (2 GB memory, no AWS right
but its logs), generated a CSV of fixed-width 200-byte rows as it read it
and sent it through the API with the CLI's part uploader. No data file
existed on any host.

| Step | Time | Cost | Result |
|---|---|---|---|
| Register `upload_big` with a size of 6,442,451,076 bytes | | | upload in parts: 97 parts of 64 MiB |
| Sign, put 4 parts at a time, complete | 86 s (about 75 MB/s) | under 0.01 USD (Lambda, requests) | S3 object of 6,442,451,076 bytes, `FULL_OBJECT` CRC64NVME, SSE-KMS |
| Ingest (gate held 1.20 USD) | 4,080 s on 2 workers | 1.00 USD (8,161 DPU-s) | 32,212,255 rows, the generated count |
| Profile, checks, anomaly | 177 s, 100 s, 207 s on 2 workers | 0.11 USD (968 DPU-s) | READY 79 minutes after the object landed |
| Register `upload_abort` (2 GiB), put 2 parts, cancel | 3 s | under 0.01 USD | S3 held 2 parts before; after: no open upload and no object under the prefix, version FAILED "the upload was cancelled" |

The ingest ran at 3,950 rows per worker-second on these wide rows, half
the 7,700 CSV default, so sizing CSV from rows alone underestimates wide
files: the run took 68 of its 82 minute timeout.

### Learn any outcome, 2026-12-18 (milestone 44c)

Measured on dev with the 44c.0 gate job and the live runs. Glue costs
0.44 USD per DPU-hour (Flex 0.29 USD).

| Step | Size | Workers | Time | Cost |
|---|---|---|---|---|
| One XGBoost fit, depth 8, 600 trees (gate) | 5,000,000 rows, 7.39 GB peak of 32 GB | 1 G.2X driver | 716 s | |
| Card features, one window pass (gate) | 24,937,300 rows | 4 G.1X | about 28 s | |
| PaySim first model, one Flex step | 6,362,620 rows | 2 G.1X Flex | 213 s | 0.027 USD |
| Card full run, features and learn | 24,937,300 rows; sample 1,838,132 | 3 G.1X, then 2 G.2X | 618 s, then 826 s | 0.63 USD |
| Taxi tip features | 525,461,703 card-paid trips | 20 G.1X | 278 s | 0.68 USD |
| Taxi tip learn | sample 9,998,457; 105,105,959 test rows | 9 G.2X | 1,333 s | 2.93 USD |
| Taxi tip score of one version | 525,461,703 trips | 20 G.1X | 265 s features, 407 s score; 15 min 52 s in all | 1.64 USD |

The taxi score was first refused by the stage month limit of 60 USD. It
ran after the limit was raised to 120 USD.



Each script is `scripts/gameday/<name>.sh dev start|undo`. Every change
was undone and checked after the probe.

| Game day | Expected (section 4) | What happened | Gap |
|---|---|---|---|
| Deny Bedrock (`deny-bedrock.sh`) | features that need the LLM wait; CEAP stays up | `POST /programs/draft` with a goal answered 503 `llm_unavailable` in 4.5 s; after undo the same call returned a draft in 5.9 s | the executor calls no Bedrock model yet, so grounded Enrich (milestone 22) was not tested; the schema proposal fallback to `NEEDS_INPUT` was not probed |
| An app returns 500 (`app-500.sh`) | retries with backoff, then the dead-letter queue and an attention item | the stage test webhook answered 500 to every call while on, and 401 (signature check) after undo | the first try had no effect, because the API Lambda on dev was older than the switch; a deploy fixed it. The route and hold retries were not run against the 500, because one route smoke takes about 32 minutes |
| Slow Athena (`slow-athena.sh`) | readout answers 503 with Retry-After | 30 heavy queries over the 1,067,371-row `ds_online_retail_full`, then 40 over the 10,000,000-row load table, all finished; the readout of `catalog-fill-full` stayed at 6.8-9.8 s and never answered 503 | the script cannot fill Athena's queue at this size, so the 503 path is proven by unit tests only. Every readout takes about 7 s, far above the 300 ms read target; readouts need a cache |
| Restore the state table (`restore-table.sh`) | point-in-time recovery restores lost state | `ceap-dev-state` restored into `ceap-dev-state-gameday` in 274 s; 2,783 items in the source, 2,780 in the copy (the restore point was the latest restorable time, a few minutes earlier); undo deleted the copy | none; the item count needs a paginated scan, fixed in the script |
