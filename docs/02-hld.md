# CEAP: high-level design

**Status:** draft for review, 2026-12-09. Read doc 01, vision, first.

**Summary:** A Go control plane on Lambda runs the gap-to-action flow. A
Python data plane on Glue finds gaps and builds features and scores over
Iceberg tables. One executor per action kind closes the gaps. A
REST API, an MCP server and a React GUI are thin faces on the same Go service
code. Everything is in one GitHub repo and one CDK app.

## 1. Architecture

<picture><source media="(max-width: 700px)" srcset="figures/architecture-front-narrow.svg"><img src="figures/architecture-front.svg" alt="Architecture 1 of 2: how people and agents reach CEAP"></picture>

<picture><source media="(max-width: 700px)" srcset="figures/architecture-data-narrow.svg"><img src="figures/architecture-data.svg" alt="Architecture 2 of 2: how data gets in, is checked and is queried"></picture>

- **Control plane (Go):** program catalog, action chooser, arbiter, run
  workflow (Step Functions), result API, and the executors.
- **Executors, one per action kind:** Ask (SES, SNS), Auto-fill and Enrich
  (lookups, models, Bedrock, outside APIs), Fix (Glue job reruns), Hold (a
  flag on the record), Route (webhooks and tools on other MCP servers).
  Grounded Enrich (milestone 22) is the `rag-enrich` app's method: it
  answers at choose time from the passages it retrieves, cites them, and
  stays under the program's `api_spend_usd_per_day`; the Enrich executor
  then writes the chosen fills like Auto-fill does.
- **Data plane (Python, SQL):** Glue Spark jobs find gaps and build features
  and batch scores. Athena serves profiles, metrics and readouts against the holdout
  (control group).
- **Stores:** S3 Tables (Apache Iceberg) for the lake, partitioned by day.
  DynamoDB for actions, budgets and the model registry.
- **Everything scales to zero** except small fixed items such as S3 storage
  and logs. Fraud scoring runs in a Lambda, not on an always-on endpoint.

## 2. A program is one YAML file

```yaml
program: catalog-fill
gaps: gaps.sql
subject: stock_code
eligibility: { exclude: [discontinued] }
actions:
  - kind: auto_fill
    method: lookup_same_key
    min_confidence: 0.9
  - kind: ask
    who: catalog_owner
    channel: webhook
choose: best_value_minus_cost
arbitration: { priority: 40, budget: { asks_per_owner_per_day: 20 } }
holdout: 0.10
success: description_present_and_correct
```

The chooser tries the actions in order of expected value minus cost. A
filled value below `min_confidence` falls through to the next action. The
arbiter reads `priority` and the budgets of all programs at once. A new
program needs a spec, a SQL file and maybe a template, and no new code.

### Combine datasets (milestone 31)

A program reads one main dataset and may name up to 4 more under `joins`.
The gap SQL reads the main one as `{{dataset}}` and each joined one as
`{{dataset:<name>}}`:

```yaml
program: m31-review-reach
dataset: m31_orders
joins:
  customers: m31_customers
  reviews: m31_reviews
subject: order_id
```

```sql
SELECT o.order_id AS subject, 'review' AS field
FROM {{dataset}} o
JOIN {{dataset:customers}} c ON c.customer_id = o.customer_id
LEFT JOIN {{dataset:reviews}} r ON r.order_id = o.order_id
WHERE o.status = 'delivered' AND r.order_id IS NULL AND coalesce(c.email, '') <> ''
```

- **Checked when saved.** A join name matches `^[a-z][a-z0-9_]{0,30}$`,
  the SQL must read every join and no other, and every joined dataset
  must exist with a READY version and a confirmed schema.
- **Reproducible.** Each run picks one version of every dataset (the
  newest READY and confirmed one loaded on or before the run day), records
  them as `datasetsRead`, and the gaps job reads each at that version.
- **Relation checks.** A combined run also counts, per join, the main
  rows with no matching row in the joined dataset, matched on the joined
  dataset's key (or the main key when the joined dataset holds it). It is
  a `relation` finding on the main dataset: "20 orders have no matching
  row in m31_customers (matched on customer id)".

### Hand-off programs (milestone 29)

A program can hand its list to the customer's own tool instead of acting
itself. CEAP decides who, why and how many; the campaign tool contacts them.

```yaml
program: win-back-at-risk
dataset: paysim
subject: name_orig
schedule: weekly(MON) 06:00      # or daily HH:MM, or manual (default)
actions:
  - kind: hand_off
    to: s3                       # or webhook: one signed call per run
    format: jsonl                # or csv
    suggested: win_back_offer
holdout: 0.1
success: outcome_query
outcome:
  window_days: 30
  sql: |
    SELECT name_orig AS subject, <did it happen> AS succeeded, <amount> AS value
    FROM {{dataset}}
receipts: { window_days: 3 }
```

- **One file per run.** The executor writes
  `handoff/<program>/<runId>.jsonl` once (a conditional put, so a retry
  never writes twice). Each row has `runId`, `actionId`, `subject`,
  `reason`, `suggested`, `tier`, `expiresAt` and a signed `receiptToken`.
- **The holdout is never exported.** Holdout actions are left out
  before the file is built; a property test checks it for any assignment.
- **Receipts.** The campaign tool posts `POST /results` with
  `kind: receipt`, the row's token and `sent`, `skipped` or `failed`, or
  drops `handoff/<program>/<runId>.receipts.jsonl` (one `receiptToken` and
  `status` per line) next to the file. An EventBridge rule on the artifacts
  bucket hands that key to the API function, which passes each line through
  the same token check. An action with no receipt is `pending` inside the
  receipt window and `unknown` after it, never `sent`. The run counts and
  the Runs tab show sent, skipped, failed and the rest per run.
- **Hand off card.** The program's Setup tab names the file, its fields and
  both receipt paths, and downloads a test batch of three made-up rows in
  the same format, so the campaign tool can be set up before the first run.
- **Success from later data.** The outcomes job runs `outcome.sql` once the
  window has passed. The treated arm counts only actions with a `sent`
  receipt; the control arm counts every held-out customer.

## 3. Data model

The examples are invented, to show how the entities relate.

| Entity | What it is | Example |
|---|---|---|
| Program | one YAML spec, versioned | catalog-fill v3 |
| Gap | one thing that is missing or wrong, on one subject | stock code 85123A has no description |
| Action | the chosen fix for a gap, with its kind, cost and confidence | auto_fill from 12 matching rows, confidence 0.97 |
| Result | what came back: an answer, a filled value, a job status | description "WHITE HANGING HEART T-LIGHT HOLDER" |
| Outcome | the program's success metric per gap, treated or held out | correct on a masked check: yes |
| Model | a registered model with its version and metrics | response-propensity v5 |

## 4. Datasets and test data

| Dataset | Size and license | Used for |
|---|---|---|
| [UCI Online Retail II](https://archive.ics.uci.edu/dataset/502/online+retail+ii) | 1,067,371 rows, CC BY 4.0 | catalog fill program, real data for CI |
| [Olist e-commerce](https://www.kaggle.com/datasets/olistbr/brazilian-ecommerce) | 100K orders, about 126 MB, CC BY-NC-SA 4.0 | review request program, response model |
| [PaySim](https://www.kaggle.com/datasets/ealaxi/paysim1) | about 494 MB, CC BY-SA 4.0, synthetic | fraud check program, fraud model |
| [NYC taxi trips](https://www.nyc.gov/site/tlc/about/tlc-trip-record-data.page) | monthly Parquet, public | data fix program (later) |

- **Fixtures in git:** a seeded script builds a few thousand synthetic rows
  in the Online Retail, Olist and PaySim shapes. Unit tests and CI use only these.
- **Real data on demand:** `make data` downloads into your own S3 bucket.
  Raw files stay out of git, which respects the NC-SA licenses. Kaggle needs a
  free account token on your machine, never in the repo.

### Import from S3 and URLs (milestone 43a)

- **Sources.** A person with `approve` on a unit registers a source: an S3
  bucket and prefix (an open data bucket the stage lists, or a company bucket
  in an account listed in `sourceAccounts`) or one https URL.
- **Copier.** The Lambda `ceap-<stage>-copier` copies server side with
  `CopyObject` and `UploadPartCopy` (512 MiB parts), each pinned by the
  listed ETag and the expected bucket owner, or fetches URL ranges and writes
  them with `UploadPart`. It has no read on any landing object, and no right on
  tables, the personal bucket, the state table or secrets.
- **Workflow.** `ceap-<stage>-import` lists and plans the copy, writes the
  estimate and stops at `ESTIMATED`. A start with the same estimate id runs two
  distributed maps (copies, then multipart completes) and starts
  `ceap-<stage>-ingest` on `imports/<id>/<version>/data/`. A failure aborts
  the open uploads and marks the version `FAILED`.
- **Lifecycle.** Landing copies under `imports/` expire after 7 days, and old
  versions after 1 day, so the versioned bucket keeps no bytes.
- **Many URLs.** A URL source lists up to 1,000 https files (`urls`), for
  example one TLC month each. They land under their own names in one version.

### Log files (milestone 39c1)

- **Source.** A `logs` source is a 43 source with target `logs`: an S3 prefix
  or https URLs of text, syslog (RFC 3164 and 5424) or JSON lines files, also
  in `.gz`, `.zip` and `.tar.gz`. The `log-connector` app names one such
  source and answers each run with `handoff` and the source id. It lists no
  file and holds no S3 right. An import of a logs source
  (`POST /datasets/{id}/imports`) starts the same run.
- **One dataset, many runs.** A log dataset has kind `append`: one version,
  version 1, and each run adds its rows with `_run = r`. The append ingest
  deletes only `_dataset_version = 1 AND _run = r`, so a rerun keeps the row
  count. Each run also writes one HLL sketch per column; the sample table
  keeps a share per run in proportion to its rows.
- **New files only.** The copier lists keys after the watermark less the
  overlap (`logs.overlapMinutes`, default 60) and drops keys whose ledger item
  has the same ETag. After the run is READY the logwork Lambda writes one
  ledger item per file with `BatchWriteItem`, then moves the watermark with a
  condition on its old value. Ledger items older than the overlap plus one day
  are deleted. A run with no new files ends before any copy or Glue job.
- **Run.** `ceap-<stage>-logrun`: list, gate, copy, gate, unpack, gate, the
  log job `ceap-<stage>-logs`, an optional second mining pass behind its own
  gate, the append ingest, then the commit. The unpack step
  (`ceap-<stage>-logwork`, 10 GB disk) cuts `.zip`, `.tar.gz` and `.gz` files
  over 256 MB into `.gz` parts of about 128 MB uncompressed and counts their
  lines; archives over `logs.archiveMaxBytes` (default 2 GiB) are refused.
  The log job, the unpack step and the ingest run as the ingest role, the only
  reader of raw lines.
- **Mining.** The job masks numbers, IP addresses, hex ids, UUIDs, paths and
  emails with typed tokens (`masks.json`), matches each line against the saved
  `drain3` state on the executors, mines a sample of at most 1,000,000
  unmatched lines on the driver (stratified by source and day, seeded by
  dataset and run), and matches again. It writes the masked lines once under
  `logwork/<id>/<run>/parsed/` (2-day lifecycle) and the event rows under
  `events/`. When more than 5% of a run's lines match no event type, a second
  pass mines at most 500,000 of them if the budget gate allows it; otherwise
  the version lists a skipped step with the share.
- **Personal data.** Parameters carry their mask type; `<IP>` and `<EMAIL>`
  values are written as their 39a hash. Ingest skips personal detection on
  `param_1` to `param_8` and `param_types`. A plain word such as a user name
  can stay in a template. Event types carry the template text cut to 80
  characters; no line, parameter or template goes to a model in 39c1.
- **Size and price (39c2).** A log run aims at `logs.targetMinutes` (default
  120): more lines get more workers, up to `glue.maxWorkers`, instead of more
  hours. With `logs.flex` the log job runs in Glue Flex; the gate reserves and
  the settle books it at 0.29 USD per DPU hour, not 0.44. The sample step
  picks 20% more than its take per stratum, then trims to the take, so a
  stratum is never short.
- **Syslog structured data (39c2).** An RFC 5424 line's structured data
  parameters become JSON key columns, and its `event` or `type` parameter
  becomes the event type.
- **Proof data (39c2).** A stage with `proofBucket` gets
  `ceap-<stage>-proof-<account>` (objects expire after 7 days), read as an
  open bucket, and the `ceap-<stage>-logs-repeat` job. One run of it writes
  batch b of the billion-line proof: 10 copies of HDFS v1 from the landed
  zip, copy k with every date moved by k days, as 12 `.gz` parts each. It
  also writes the telco network log, so no proof file comes from the host.

### Upload in parts (milestone 43d)

- **When.** `POST /datasets` with a `size` over 1 GiB opens an S3 multipart
  upload on `uploads/<id>/<version>/<file>` and answers the upload id, the
  part size (`max(64 MiB, size / 10,000)`, a whole MiB) and the part count.
  A file up to 1 GiB keeps the presigned POST. The stage caps the size with
  `upload.maxBytes` (default 1 TiB).
- **Parts.** `POST /datasets/{id}/upload/parts` signs `UploadPart` URLs for at
  most 100 parts, each valid for 1 hour; the bytes go straight to S3.
  `GET /datasets/{id}/upload` lists the parts S3 holds, so a client that
  restarts puts only the missing ones.
- **Complete.** `POST /datasets/{id}/upload/complete` takes the client's list
  of parts 1 to n, checks it against `ListParts` (each part there, with its
  planned size and the same ETag), and completes with that list. S3 then
  keeps a full-object CRC64NVME of the file, and the `Object Created` event
  starts ingest as for any upload, with the cost gate before each Glue job.
- **Cancel.** `DELETE /datasets/{id}/upload?version=n` aborts the upload and
  fails the version; the `uploads` lifecycle rule aborts any upload left
  open after 2 days.
- **Clients.** The CLI (`ceap dataset upload`, `--version n` to resume) and
  the web page put 4 parts at a time, retry a part 5 times with backoff, and
  sign again when a URL is refused or about to expire. Parts stream from the
  file, so memory stays flat. The landing bucket's CORS rule lets the web
  origin post, put and read the `ETag`.

### Big ingest and profiling (milestone 43c)

- **Size first.** Before the ingest, the verify Lambda (it runs as the ingest
  role, the one role that reads landed bytes) counts the rows: Parquet footer
  row counts, or for CSV the bytes over the row size of the first MB of up to
  10 files. The estimate gives the workers and a Glue `Timeout` of twice the
  estimated hours, at least 30 minutes. The ingest and run machines stop at
  `ingest.maxHours` (12); an estimate above it is refused with both numbers.
- **Schema groups.** Ingest reads the import's `_manifest.json`. Files with
  the same schema (Parquet footer or CSV header) are one group; each group's
  names are normalised alone, so `Airport_fee` and `airport_fee` meet. The
  widest type wins (int, bigint, double, else string); timestamps without a
  zone stay `timestamp_ntz`. The groups go to
  `ingest/<id>/<version>/schemas.json`.
- **Partitions.** A new table is partitioned by `_dataset_version`, then by
  the finest of day, month or year of a time column (one that parses for 99%
  of sample rows) whose partitions hold 256 MB or more, judged between the 0.1
  and 99.9 percentiles; else by `_ingest_day`. Tables from before 43 keep
  their partitions and the exact profile.
- **Sample table.** `ds_<id>__sample` holds `min(N, max(1M, min(N/100, 20M)))`
  rows, at least 10,000 from each time partition, picked by a hash of the
  dataset, the version and the row (file and row index for Parquet, all values
  for CSV), with `_sample_weight`. Personal columns are found on it.
- **Profile.** A version over 20 million rows and 1 GiB reads rows and nulls
  from Iceberg metadata, distinct counts, min and max from one pass, and top
  values and charts from the weighted sample; the Columns card says so, with
  the sample size and error. Smaller versions keep the exact profile.
- **Checks and anomaly.** On a big version the checks plan on the sample and
  count every row; each count finding stores the SQL that counts it again
  (`pinSql`). The anomaly scan reads the sample thinned to `anomalyRowCap`.
  A step that fails or times out is listed in the version's `skipped` list,
  and Data health never says the checks passed.

### Know your data

Every new dataset version runs one loop before any program exists:

```mermaid
flowchart LR
  V[new version] --> P[profile job<br/>histograms, rows per day]
  P --> L[proposer<br/>story, roles]
  L --> C[checks job<br/>built-in checks,<br/>fill share]
  C --> A[anomaly job<br/>isolation forest]
  C --> F[(findings)]
  A --> F
  F --> G[dataset page<br/>story, charts,<br/>data health, fit]
```

- **Two default apps.** `data-insights` adds the built-in checks (empty
  values, duplicate keys, negative amounts, odd code shapes, freshness, busy
  days) and the column charts. `anomaly-watch` adds the learned scan. The
  stage installs both; a person can turn either off in the App Store, and
  the dataset page then says which cards are gone.
- **Value tiers are rules.** On a dataset with a person key, a time
  column and an amount, the checks job also stores one `value_tier:<amount>`
  item with customers per tier (top 5% by spend, dormant, at risk, new,
  growing). It is not a failing finding; insights return it as
  `valueTiers`, and the customer-value templates act on three tiers.
- **One Glue pass per job.** The checks job counts every check in one
  aggregate. The anomaly job fits an isolation forest on a sample of up to
  1 million rows and scores every row; versions above `anomalyRowCap` are
  skipped with a note.
- **Fit reuses the chooser's rules.** For an empty value, the checks job
  hides 5% of the filled rows (at most 10,000, seeded) and fills them from
  other rows of the same key, the way `lookup_same_key` does. At 80% right
  or more the fit is Auto-fill; below that it is Ask when the data names a
  person, else Explain only. On `online_retail_full` the share for
  `description` is 86%.
- **An LLM words, code counts.** The story's "what it needs" numbers come
  from the findings at read time, so they stay true after the next load.

### Data story and clean data (milestone 46a)

<picture><source media="(max-width: 700px)" srcset="figures/insight-narrow.svg"><img src="figures/insight.svg" alt="From data to a measured action: the data story, questions and guidance"></picture>

The Summary opens with a short story told from one aggregate table per
dataset, the cube, written once per version by a Glue step in the ingest
workflow. Code is in `jobs/src/ceap_jobs/cube`,
`services/internal/understand/clean` and `services/internal/understand/cube`.

```mermaid
flowchart LR
  A[anomaly step] --> P[PlanCube<br/>api Lambda: shape,<br/>grain, clean rules]
  P --> G[GateCube<br/>cost gate]
  G --> R[RunCube<br/>cube job, ingest role]
  R --> T[(ds_id__cube<br/>CUBE# item)]
  T --> S[story API<br/>cube queries]
  S --> U[Summary, Quality,<br/>Columns]
  P -. no shape .-> K[CubeSkipped]
  R -. fails .-> F[CubeFailed:<br/>Story not built]
```

- **Clean rules are data.** `clean.Rules` names each bound from column
  roles: a negative distance, duration or money value, a ride over 24
  hours, and on trips a distance over 100 miles, a fare or tip over 500,
  and the plausibility rules (under 1 minute, over 3 hours, under 0.1
  miles, over 80 mph, fare under 2.50). A negative money value with a
  void, refund or dispute code (taxi `payment_type` 3 or 4) is a reversal,
  not an error. A balance is signed and has no rule. Each rule renders as
  an Athena `WHERE` predicate and as a Spark column; there is no view.
- **One plan, one pass.** `PlanCube` reads the version's profile and
  returns the plan: the shape, its key columns, the measures, the empty
  columns, the small columns for empty counts by value and the rules. The
  job reads the table at the version's snapshot, so a new version during
  the build does not mix in. No key, masked or personal column is a
  dimension; a zone id with at most 1,000 values stays coarse.
- **Grain per shape.** Trips: month × hour × day type × place, with
  rollups by month, by hour and day type, and by place, day type and
  hour band, a place by day grain (day × place × day or night band) for
  the guidance pairs (46d), and a day grain read from the rows (day × day type), which
  outside data by date joins on (46c). Transactions: day × hour × type × amount band (powers of 10);
  an hour index with no start date, such as PaySim `step`, gives an hour
  and a day index and no month. Customer snapshots: tenure band, and each
  segment column with at most 10 values × tenure band. Logs: day × hour ×
  level × source × template. Each cell keeps its rows, clean rows,
  impossible rows, sums, empty counts, rule counts, counts above zero and
  t-digest centroids (10 per measure, from the quantiles of the cell).
  Transactions keep their digests on month × type × band, because a
  digest per day and hour cell cost more than the rest of the cube. Trips
  keep digests on the month rollup only, the one the story reads, and the
  cube runs on Glue Flex (46b). A negative transaction amount with no
  void or refund code is a likely refund or reversal: kept out of the
  story, counted apart from impossible values.
- **Totals before commit.** The base rows must equal the version's rows,
  or the job writes nothing and the Summary says "Story not built: counts
  do not match". An append dataset cubes only its new partitions. A
  stopped or timed-out run reads "Story not built" from the Glue end
  event.
- **The story.** `cube.Tell` reads the cube in a handful of parallel
  queries and keeps at most 6 statements, ranked by the size of the change
  over the range, then by the share of rows covered. Rates are ratios of
  sums; medians and the 99th percentile come from merged digests. The
  wording check refuses "because", "leads to", "causes" and "drives" in a
  claim about a metric. The story is kept as `STORY#<id>` and told again
  when the cube changes.
- **Repeated logs.** Append partitions with the same rows and counts by
  level, whose template counts agree on 99.9% of rows, read "The data
  repeats: N copies of one D-day window", and the story reports no trend.
- **Field starts.** From the cube's empty counts by month and by value:
  a column not recorded for a value before a month, a gap of empty months
  with filled months on both sides, a charge that holds zero before a
  month, and a column empty only where another holds one value. The rows
  they explain leave the data requests.
- **Errors apart from findings.** An outlier fact goes to Quality, never
  to What stands out. A rate fact compares the group mean with the overall
  mean over the same filled rows and skips a column not collected.

### Question engine (milestone 46b)

The question engine asks the questions that matter for the owner's goal
and role, and answers each from the cube as far as the data allows. Code is
in `services/internal/understand/cube` (`engine.go`, `roles.go`,
`ask_trip.go`, `ask_other.go`, `ladder.go`, `phrase.go`) and
`services/internal/platform/api/asked.go`.

```mermaid
flowchart LR
  B[brief goals<br/>or the role's goal] --> E[Engine<br/>grammar per shape]
  R[ROLE# item<br/>owner role] --> E
  C[(ds_id__cube)] --> E
  E --> L[method ladder<br/>aggregate, change test,<br/>model, holdout test]
  L --> K[rank<br/>value x confidence<br/>x actionability]
  K --> P[phrase<br/>aggregates only,<br/>grounding check]
  P --> A[(ASKED# item)]
  A --> UI[Actions page<br/>Questions CEAP asked]
```

- **Roles.** Each shape offers three roles: trip operator, regulator and
  fleet owner; customer retention lead, pricing lead and finance;
  transaction risk lead, finance and product owner; log service owner,
  on-call engineer and capacity planner. Until the owner picks one
  (`PUT /datasets/{id}/role`), CEAP uses the first. Goals come from the
  brief; with none, the role's goal serves.
- **Grammar.** Trips: {weekday hour, zone} × {rides, trip speed, fare
  per mile, tip share}. Customers: outcome rate by each segment (the 6 that
  spread it most), by tenure band, money at risk, and the segment and band
  that hold the most outcomes. Transactions: outcome rate by type and by
  amount band, money by type. Logs: rows by level. Every question comes
  from a template with filled slots, and its SQL reads the cube. A cell
  under 1,000 rows, or 20 events for a rate, is not used. A protected trait
  (gender, age, partner, dependents) is never a segment.
- **Method ladder.** An aggregate answer is *observed*. A dated change in a
  price or rule column (a step of more than 5% that stays for 3 months, or
  a charge that starts) is tested as a natural experiment: the outcome in
  the 4 months from the change against the same months a year earlier,
  with the noise band from the 12 months before. Inside the band it reads
  "no change larger than X% found"; outside the band, with 75% of the
  months before moving the same way, it reads "cannot separate"; the label
  is *estimated from a change*, with its confounders. A charge in force the
  whole range, and a lever no change in the data tested, read "needs a
  test" with the unit, size and duration of a holdout test.
- **Ranking.** Score = value × confidence × actionability, each 0 to 1 with
  its reason. Value is the share of rows or money the answer covers.
  Confidence is 0.3 for an aggregate, 0.6 for a change, 1 for a test,
  scaled by row support. Actionability is 1 when the role holds the lever,
  0.3 when another role must act, 0 when nobody can.
- **Phrasing.** The model words the top 20 from the slot, the metric and
  the aggregate numbers, never rows, and writes no SQL. Every number of
  the text must be in `Answer.Numbers` as shown, and no claim without a test
  may state a cause; a phrasing that fails keeps the template words.
- **Cost.** Each run counts Athena's scanned bytes at 5 USD per TB (10 MB
  minimum per query) and stops at 1 USD. The run is kept as `ASKED#<id>`
  and asked again when the cube, the role or the goals change.

### Enrichment and the model rung (milestone 46c)

CEAP proposes outside data only when a ranked question needs it and the
source raises that question's readiness. Code is in
`services/internal/understand/cube` (`enrich.go`, `ask_enrich.go`,
`ask_model.go`, `zones.go`) and `services/internal/platform/api/enrich.go`.

```mermaid
flowchart LR
  E[Engine<br/>ranked questions] --> N{needs a source<br/>and readiness rises?}
  N -->|yes| P[proposal<br/>license, key, overlap,<br/>cost, unlocks]
  P --> L[POST enrichments<br/>license check]
  L -->|import| I[S3 or URL import<br/>copy, ingest]
  L -->|table| T[api Lambda reads<br/>the zone polygons]
  I --> D[(ds_source table)]
  T --> B[(ENRICH# item<br/>zone pairs)]
  D --> J[join on the cube<br/>or a small table]
  B --> J
  J --> E
```

- **Source records.** Each source has an id, a title, a license, a terms
  page, a join key, a date range, a refresh rule, a size, a load cost
  estimate and what it unlocks. The license must be a named license,
  "public domain" or an https terms page link. CEAP refuses a source with
  an empty license field and never keeps its record (`CheckSource`). A
  family's loaded sources are `ENRICH#<family>` / `SOURCE#<id>` items.
- **Sources for trips.** Daily weather for Central Park (GHCN-Daily
  `USW00094728`, 2011-01-01 to 2016-12-31, public domain, from the open
  bucket `noaa-ghcn-pds`). The TLC zone lookup (265 zones). The TLC zone
  polygons, read as a table of zones that touch. The TLC for-hire trip
  records 2015-01 to 2016-12. NYC data is used under the City's terms of
  use, cited on every card. A point-to-zone lookup is known but is not
  proposed when the place column holds a zone id in every month.
- **Proposal rule.** A question names what it needs and the readiness the
  source gives it. The engine proposes a source only when that readiness
  is higher (cannot answer, needs enrichment, needs a test, ready), and
  shows the months the source overlaps the data. A source with no
  overlapping month is not proposed; the reason goes to "What this data
  cannot answer".
- **Loads.** An import source goes through the existing S3 or URL import:
  a person reads the copy estimate and starts the copy, and the ingest
  workflow loads it as a dataset. A table source loads at once: the api
  Lambda reads the TLC zone polygon zip from its fixed URL, reads the
  `.shp` and `.dbf` files, adds a point every 10 feet along each border
  and pairs the zones whose points share a 10-foot grid cell.
- **Joins.** Every join reads the cube or a small table, never the raw
  trips. The trip cube has a day grain (one row per day and day type), and
  the weather joins on it by date. The zone lookup joins on the place
  grain. The for-hire trips are counted by zone over the months both
  cover and joined on the cube's base grain for the same months.
- **Need check.** For each known source the engine says whether this data
  needs it, with the evidence, for example "pu_location_id holds a zone id
  in 72 of 72 months".
- **Model rung.** A family's outcome model that passed its judge answers a
  question of its own: which rows it ranks highest, its AUC on held-out
  rows against the best one-column rule, and what goes with a high score.
  Drivers that follow from the label definition are left out. Strength is
  *observed*; confidence is 0.3 times (AUC - 0.5) / 0.25, capped at 1;
  under AUC 0.65 the answer says "use it for ranking only".

### Business actions and guidance (milestone 46d)

Ranked answers become business actions under their goal, above the data
requests. Code is in `services/internal/understand/cube` (`actions.go`,
`guidance.go`, `holidays.go`, `claims.go`), `services/internal/act/program/guidance.go`
and `services/internal/platform/api` (`briefs.go`, `guidance.go`, `brain.go`).

```mermaid
flowchart LR
  A[(ASKED# run)] --> B[one action per lever<br/>best answer leads,<br/>the rest are evidence]
  K[ask check<br/>person key, contact] --> B
  B --> P[GET proposals<br/>business, ask]
  C[(cube place_day)] --> G[guidance plan<br/>15 pairs that do not touch,<br/>A/A power check, replay]
  G --> B
  P --> S[POST guidance<br/>power and goal checks]
  S --> R[guidance program<br/>route executor,<br/>fixed pair arms]
```

- **One action per lever.** Each answer with actionability above 0 and
  readiness ready or needs a test joins the action of its lever. The
  best-ranked answer leads; the others are its evidence. An action shows
  what to do, where, the expected effect with its strength or "Effect
  unknown, needs a test.", who can do it and the next rung. An effect comes
  only from a natural experiment or a test on the same lever. At most 5
  actions show, ranked by their lead's score.
- **Ask check.** A person key (an id column with more than 1,000 values
  that names a customer, account, user or rider) and a contact column
  (email, phone or mobile with more than 1,000 values) give Ask with a
  holdout. A key alone gives Route to the owner's system. No key gives what
  is not possible and what is: for trips, guidance by zone and hour and a
  where-to-wait list for drivers.
- **Guidance plan.** The trip cube's `place_day` grain holds rides,
  distance and duration per day, place and day or night band. The plan
  reads weekday daytime rides per weekday by week. Weeks that hold a
  federal holiday are left out. The 30 busiest zones of the last 20 weeks
  pair greedily by log rides and trip speed, never two zones that touch. A
  coin seeded by the dataset and version holds out one zone of each pair.
- **Power check.** The A/A read takes the last 8 weeks: the first 4 are the
  base, the last 4 the "after" of a test that sent nothing. The per-pair
  difference is the treated zone's rides against its base less the
  held-out zone's. The noise splits into a part between pairs and a weekly
  part, so the minimum detectable effect at 80% power and 5% two-sided
  falls with the duration. CEAP refuses a test whose 5% target is below
  that minimum and says how many weeks it would need.
- **Test read.** A started test reads only weeks dated inside its window,
  whatever version brought them, against the 4 weeks before. The effect is
  the mean per-pair difference with a t interval over pairs. The half-way
  read stops the program when its upper bound is below zero. A test is
  *proven by test* only after its stated duration. With no new version the
  card reads "This test cannot report: no new data".
- **Replay.** Pairs are picked on January to May of the last full year and
  June is read as after. It is labelled "replay, not a test" and never
  *proven by test*.
- **Program.** `guidance` is a program action kind whose executor is the
  route kind. Its gaps rows name each zone's arm (`pair_treated`,
  `pair_held`), and the arbiter keeps that arm, so the pairs stay fixed.
  The holdout is 0.5. CEAP sends no rider message.
- **Models.** A transaction or customer model leads its own action, such
  as a review queue within the alert budget. A trip or log model says
  "No action uses these scores" with the reason. Each model card gives its
  alert count with the budget it came from, and "weak: use for ranking
  only" under AUC 0.65.
- **Holidays.** `us_holidays` holds the US federal holidays of
  5 U.S.C. 6103 by the day they are kept, worked out from the law's rules
  (public domain). A holiday question compares each weekday holiday with
  the other weekdays of its month, and the weather question leaves the
  holidays out.
- **Claim check.** A phrasing whose "largest", "most", "highest", "more
  than" or "less than" the numbers contradict keeps the template words.

### Questions CEAP asks (milestone 33)

CEAP mines the data for notable facts and asks about the strongest ones,
in `services/internal/understand/business`.

- **The group:** the dataset, the datasets its programs join, and READY
  datasets linked by a key whose distinct values overlap by 50% or more
  (at most 6 tables, test datasets skipped). On Olist this finds
  reviews, order lines, customers and products from `olist_orders_full`.
- **Facts from the profile:** a value that holds a large share, a long
  text repeated 5 or more times, a maximum 50x the average, a day with 5x
  the median rows. These cost no query.
- **Facts from pinned SQL:** dates in the unusual order in a table or
  across a link, id values that repeat, the top 1% of an id that holds
  most rows, days between dates that move with a score, and a score or
  flag rate that is 2x higher in one category. Columns qualify by type
  and values, never by dataset name.
- **Version pin:** every query reads
  `(SELECT * FROM "ds_<id>" WHERE _dataset_version = <n>)` at the current
  READY version; an unpinned join counts each row once per loaded version.
- **Questions:** facts sort by score and support; at most 2 per kind come
  first and 8 in total, each with its SQL and the action it leads to.
  `GET /datasets/{id}/questions` and MCP `list_questions` return them.
- **Segments:** a table with a person, a time and an amount column gets
  RFM segments: each person's recency, frequency and spend in fifths,
  counted in the RFM segments Champions, Loyal, New, At risk and Dormant.
- **Stored once per version:** after the anomaly step, the ingest
  workflow starts mining asynchronously and stores the result (questions,
  SQL, chart rows, scores, versions read) as `QUESTIONS#<id>` /
  `LATEST`. The GET reads that item and answers `ready` when every
  version it read is still current; otherwise it starts mining again and
  answers `mining` with the previous questions.
- **Next step:** every question carries a prefilled next step. A date
  contradiction proposes a check rule, repeats and segments start the
  `customer-value` template, days by score start `review-request`, and
  repeated placeholder text opens the data request card.
- **Who to ask for reviews:** some groups get a review-targeting fact.
  The group needs an order key, a status, a person, a table with a score
  on that key and a line table with an item. The fact lists the items
  with no review. It also lists the people who own them in done orders
  with no review. They are ranked by item sales, then the latest delivery,
  then the person's past reviews. A program with `success: answered` may
  have a champion rank model. Then its batch scores (`scores_<program>` at
  the champion model version) rank people after item sales. The
  prefilled spec then gets a `rank:` block with that model. The fact says
  how many of the people the champion model scored, or that the rule sets
  the order. Its next step opens a prefilled review program (joins, gap
  SQL, 30-day cooldown).
- **Pattern floor:** when mining finds fewer than 3 facts, the most
  common item and person values are added as questions.
- **Wording and drill-down:** at mining time, not per request, Titan
  embeddings rank passages from the profile, roles, schema summary and a
  short glossary against each fact (in memory, the same embedder as
  grounded Enrich); the stage model words the question and proposes one
  drill-down (a condition and a group column). The number guard keeps
  the worded question only when every number and quoted value is in the fact and it
  keeps a number of the mined question (a number inside a name such as
  `sales_2010` does not count). The meaning guard also asks it to keep
  the fact's meaning:
  every column word it uses must belong to the fact's columns, their
  roles or a short synonym list (price, amount, cost; customer, buyer;
  product, item), else the GUI shows the mined sentence. The drill-down condition must pass the milestone 27 rule
  validator, and code builds the pinned SQL; it runs only when a person
  clicks it (`POST /datasets/{id}/questions/{n}/drill`), and the rows are
  stored under the question.
- **Column roles:** rules tag each column from its name, type and value
  profile (key, time, score, person, item, status, amount, flag,
  category). Columns under 0.8 confidence are compared with short role
  descriptions by Titan embeddings, cached as `EMBED#<hash>` / `TITAN`;
  an embedding wins only by a margin of 0.1 over the next role, because
  Titan similarities stay low (0.34 against 0.13 for a comment column).
  Columns still under 0.6 go to the stage model in one call per group,
  and an answer outside the role list is dropped. The roles are stored
  with the questions; the person's meanings form still decides.
- **Link confirm:** Discover keeps each link it found with its value
  overlap and name match. `POST /datasets/{id}/links` stores the join as
  `GROUP#<id>` / `JOINS` and mines again; `LoadGroup` loads confirmed
  joins like program joins, so questions and prefilled programs read
  them.

### Ask for the data you need

The checks say what is wrong with the columns a dataset has. Data needs say
what it does not have. `GET /datasets/{id}/needs` builds one ranked list at
read time from three sources:

- **Required by a template.** Each template in an app manifest lists the
  columns it needs (`requires`: what, why, column name parts, a suggested
  column and type); the Ask action kind needs a contact. A requirement no
  column matches is a need that names every template it would unlock.
- **Measured.** A required column that exists but is empty on more than 5%
  of rows is a need with its exact row count, ranked first.
- **Proposed.** The proposer's one Bedrock call also returns up to 5 columns
  this kind of data usually has (for example a product category); each
  waits for a person to accept or reject it.

"Ask the owner for this data" sends a data request through the dataset's
owner channel, set with `PUT /datasets/{id}/owner`: `copy` (the default,
the text to copy), `webhook` (a signed POST to an https url, the secret kept
in `ceap/<stage>/dataset/<id>/owner`) or `hand_off` (one JSON line at
`handoff/needs/<dataset>/<need>.jsonl` in the artifacts bucket). The request
carries the need, the reach, what it unlocks, a suggested column, a link to
the dataset page and a receipt token valid for 30 days. The owner answers
with `POST /results`, kind `data_request`, answer `accepted` or `declined`;
no sign-in is needed, the token is the proof. A webhook that does not
accept the post fails the ask with `502 owner_unreachable`. When a
new version brings the column, the need is no longer raised and its
request shows as delivered, with the gain kept from the time of asking:
rows now actionable and templates now available. Home shows one attention
item for open requests older than 30 days. The story names the top need in
one sentence. Asking by email or Slack (the Ask channel) is not built.

### Data home (milestone 35)

A dataset opens as the home of its family: the main table and the tables
its programs join or its confirmed links name. The package
`services/internal/understand/home` gives each table a role from its column roles
(order lines, products, reviews, customers, orders or other) and builds
the pages from stored facts only.

- **Summary:** one sentence, up to 4 headline numbers, the family tables,
  up to 2 mined facts, up to 5 quality issues with who can fix each one
  (the data owner, customers or CEAP), and the top 3 actions. The page
  shows the 3 largest issues and the top 2 actions, so it fits two
  screens at 1280 px (milestone 42); Quality and Actions list the rest.
- **Product rollup:** the Glue job `ceap-<stage>-rollup` writes one row per
  product to `rollup_<dataset>_product`: units, orders, buyers, revenue,
  reviews, score, buyers with no review, photos, completeness and flags.
  It needs an item key in an order lines table; without one, Products is
  `unavailable` with the reason.
- **Customers:** one Athena query over the family counts people, repeat
  buyers, people active in 90 and 180 days, the top region, people with
  a contact value and the value segments. It stores counts, never values.
- **Actions:** rules turn the facts into campaigns, data requests, segment
  programs and status columns, ranked by records reached. A campaign
  creates a scheduled program with a holdout of at least 10% and a 30-day
  cooldown. With no contact column it is `blocked`; replay can still run
  it. Starting an action twice returns the same program.
- **Status columns:** when turned on, the Glue job `ceap-<stage>-status`
  writes `status_<dataset>`, one row per record with its quality flags,
  segment, next action (`wait`, `fix_data`, `ask_review` or `none`), last
  ask and campaign.

Every result keeps the table versions it read. The rollup and the status
columns refresh at these points:

1. A page read starts the rollup when a version it read changed.
2. The ingest workflow calls the API function after mining, which
   rebuilds a stale rollup and, when turned on, the status columns.
3. The run workflow does the same after each program run.
4. Turning status columns on writes them at once.

Both tables are Iceberg tables in the S3 table bucket, replaced per run
and partitioned by `bucket(1, key)`. Without a partition, Spark tasks
that write no rows tried to delete files, which S3 Tables refuses
(HTTP 403).

**The brain (milestone 36).** For each outcome (a bad review, a written
review, a repeat order) CEAP trains a model on past examples and judges
it against the rule baseline on a time-based test set: the newest 20% of
examples by label time. The model becomes the champion model only when it
beats the rule clearly. Its AUC gap must be above 0 at the lower 95%
bound, its top-10% gain over the rule (`gainAtTop`) must be at least
0.10, and its calibration error after calibration must be at most 0.05.
Otherwise its status is `rejected`, and the rule decides with band
rates: each band of the rule gets the outcome rate measured on the
training examples. Either way each record gets a predicted probability
(chance), and each action gets its expected outcomes: treated records
times the chance. Expected outcomes are not the effect of the action;
the effect needs uplift, which is planned. A campaign's expected outcomes
count people, with the chance that a person gives at least one review
over their orders. A champion model counts only against the current
rule: when the rule changes, the old champion model is retired on the
next learn. The terms are in
[how CEAP learns](13-how-ceap-learns.md).

**Recipe and trust (milestone 38).** Before it trains, the brain runs
six label checks on each outcome: enough positives and negatives in the
train split and the test set, enough positives for a top-10% list,
label maturity, no entity in both splits, and no feature that predicts
the label alone (AUC above 0.98). A failure sets the state
`failed_checks`, and no model is trained. A passing model is fitted on
the train split minus its newest 15%, the calibration slice. An isotonic
calibration map, fitted on that slice, turns its scores into calibrated
chances. Each version saves a `Recipe` (data and snapshot ids, features,
label, split, settings, seed, class weight, rule, promotion bar, code
versions) and a `ModelTrust` (base rate, checks, calibration error and
Brier score before and after calibration, a reliability table and
bootstrap 95% intervals). On Olist version 9 (2026-12-15) the
`review-writer` model is the champion model, with calibration error
0.0173 after calibration; the other two are `rejected` and the rule
decides. See [how CEAP learns](13-how-ceap-learns.md) for each field.

The API has 7 operations: `GET /datasets/{id}/home`, `/products`,
`/customers`, `/actions` and `/status`, `POST
/datasets/{id}/actions/{actionId}/start` and `PUT /datasets/{id}/status`.
The 5 reads are also MCP tools: `data_home`, `list_products`,
`dataset_customers`, `list_actions` and `status_columns`.

### Brief and proposals (milestone 37)

CEAP starts from the data alone, or from the data plus a brief: free text
of up to 4,000 characters with what the data means, the goals and the
limits. Both inputs run through one pipeline in `services/internal/understand/brief`.

- **Read:** the stage model `amazon.nova-pro-v1:0` splits the brief into
  claims of three kinds: definitions, goals and limits. Each claim keeps
  the sentence it came from. `ValidateClaims` drops a claim whose sentence
  is not in the brief, or that names a table or column the family lacks.
- **Check:** the model only picks a check template and its columns. Code
  builds the version-pinned SQL. The identity template compares distinct
  counts (for example 99,441 `customer_id` values against 96,096
  `customer_unique_id` values). The rule template counts the rows where a
  condition breaks; the condition passes the milestone 27 rule validator.
  The result is confirmed, contradicted or cannot test, with its numbers.
  A contradicted claim changes nothing; CEAP keeps the data's reading.
- **Goals:** without a brief, CEAP proposes at most 5 goals from the
  outcomes the family supports, its mined facts (score relations, products
  with no review, repeats, 0/1 flag columns) and data requests, ranked by
  the expected outcomes of their actions, then by reach. Each goal states
  its assumptions. With a brief, the brief's feasible goals come first,
  then at most 2 of CEAP's own. A goal that matches one of CEAP's own is
  marked as coming from both. Other parts of CEAP can offer goals as
  `brief.Candidate` values; `CheckLabel` checks their labels the same way.
- **Outcomes:** a goal uses a built-in outcome when its words fit one.
  Otherwise its label is a table and a condition: an order counts when a
  row of the table matches within the horizon (30 days by default).
  `CheckLabel` runs the rule validator, the version pin test and a leak
  screen that refuses a condition on a column the brain reads as a
  feature. A pinned count gives the examples and positives. A label with a
  base rate above 95% or below 1% is not learnable ("too few negatives" or
  "too few positives"); a brief goal like that falls back to the built-in
  outcome its words fit, and says so. The brain job
  then learns the label with the milestone 38 label checks and the same
  judge, against the rule of the buyer's earlier orders.
- **Proposals:** one per goal, built from stored facts only: what CEAP
  saw (statements with numbers, near copies dropped), the actions that
  serve the goal, the expected outcomes and who ranks the records (model
  or rule), rule-based risks (small sample, the rule decides, an outcome
  CEAP cannot learn), a test-run note on campaigns without a contact
  column, and at most 3 questions for claims CEAP cannot test and limits
  it cannot enforce. An action's expected outcomes count only for the goal
  whose outcome they measure. Each proposal says what Accept starts, or
  why it starts nothing; Accept is refused when no action serves the goal,
  and an edit or accept whose cadence breaks a weekly limit is refused.
  Proposals that start the same action name each other. A claim the data
  contradicts is listed once per page, and each proposal that relies on it
  carries a tag. Cadence, holdout and cooldown limits are applied to
  campaigns and marked "does not apply" on proposals without one; other
  limits are shown as "cannot apply yet". A repeat-buyer goal on data that
  spans less than 180 days says so with the dates.
- **Decisions:** accept starts the proposal's startable actions with the
  limits applied; edit stores a cadence and actions for a later accept;
  reject closes it. Every decision is stored for the learning loop.

Storage: `BRIEF#<family>` / `LATEST` holds every brief version and the
checked claims and goals of the latest; `GOALS#<family>` / `LATEST`
holds the current goals with their source and outcome name;
`PROPOSAL#<family>#<goal>` / `LATEST` holds the decisions. Routes: `GET`
and `PUT /datasets/{id}/brief`, `GET /datasets/{id}/claims`, `GET
/datasets/{id}/proposals` and `POST
/datasets/{id}/proposals/{goal}/decision`. MCP read tools: `read_brief`,
`list_claims` and `list_proposals`. `PUT` saves the version and reads it
in the background (`{"readBrief": "<family>"}` to the API function).
`GET /datasets/{id}/brain` now computes the act step of the loop on the
server from the actions.

### Bank meaning and personal data (milestone 39a)

CEAP reads a family through **role packs**: versioned files of column
meanings and outcome templates (`packs/`). It ships `general`, `shop`, `bank` and
`telco`. Since milestone 44b a family with no choice reads general and
the pack its own data suggests, never shop by default. Full rules:
`docs/15-company-data.md`.

- **Suggest and confirm:** `packs.Suggest` names a pack when at least 30%
  of the columns match it and it leads the next pack by 0.15. `PUT
  /families/{id}/packs` confirms it and starts mining again.
- **Outcome templates:** each template of an active pack is shown as can
  learn, needs more data or cannot test fairly. The fraud template is
  learned by the Fraud check app, not by CEAP's own models, which learn
  order outcomes only. The shop outcomes show only with the shop pack.
- **Summary:** the top 3 mined facts ("What stands out"), "What your data
  can answer", the pack card and a one-line top proposal. Products and
  Customers show only when a table has an `item` or a `person` column.
  Since 44b both are shop pages and also need the shop pack.
- **Personal data:** ingest detects personal columns, keeps raw values in
  the personal table bucket `ceap-<stage>-personal`, and writes
  `<column>__h` hashes to the shared lake. Only the ingest role writes the
  personal bucket and reads the hash key. From milestone 41c a reader of
  raw values (the executor, the match job) reads one dataset's table only,
  through the role `ceap-<stage>-personal-read` and a session tagged with
  that dataset.
  Every Bedrock call passes the prompt guard. A sample value sent to the
  model is masked to its shape first: each letter becomes `a` or `A` and
  each digit `#`, so `2017-10-02 10:56` is sent as `####-##-## ##:##`.
  Counts CEAP computed (rows, empty and distinct values) are written with
  thousands separators, `962,681,221`, so a large count never reads as a phone.
  The same holds for the table row counts in the prompt that drafts a recipe.
  A shape holds no digit, so the guard never reads one as a phone, card or
  date and never refuses a reading because of it.

Routes: `GET /packs`, `GET` and `PUT /families/{id}/packs`. MCP read tool:
`list_packs`.

**Workbench (milestone 40a).** A family's Pipeline page draws loop 1 and
loop 2 as one card per step (`services/internal/models/pipeline`). The step table
in `steps.go` names each step's capability state; the API reads each run
state and its counts from the family's facts, brain state, brief and
actions. Every count carries a **pin** (`services/internal/prove/pin`), stored
once as `PIN#<sha256>`: kind `sql` (SQL, dataset versions, Iceberg snapshot
ids, Athena query id, result), `job` (job, run id, output) or `derived`
(formula and input pins). The writer refuses SQL that could show a
personal value or that reads the clock; results over 32 KB go to
`pins/<id>.json`. Run again reads `FOR VERSION AS OF` each snapshot, and the
ingest workflow turns off S3 Tables snapshot expiry on each dataset table
so the snapshot stays. The data home headline and action counts carry pins
too. Routes: `GET /families/{id}/pipeline`, `GET /pins/{id}`, `POST
/pins/{id}/rerun`, `GET /lineage?model=`, `GET /search?q=`, `GET
/about/capabilities`. MCP read tool: `get_pipeline`.

**Memos, reports, portfolio and audit trail (milestone 40d).** A decision
memo (`services/internal/prove/memo`) is one page per goal, proposal or model in
six parts, stored as `MEMO#<id>` / `V#<n>`, each version written once. Every
number is a pin. The expected outcome is a 95% predictive interval: a rate
drawn from Beta(k + 1, n − k + 1) of the band, then a binomial count of the
treated records, 10,000 draws with seed 7, pinned as `derived` pins. The
stage model may word the problem and the summary through the guarded
client, with `{pin:<id>}` and `{label:<n>}` tokens and no digits; any digit
or unknown token keeps CEAP's own text. A report (`services/internal/prove/report`,
`REPORT#<id>` / `V#<n>`) is an ordered list of blocks with a layout hint per
block for a later slide export; Export PDF is the browser print. `GET
/models` (`services/internal/prove/portfolio`) lists every model with a verdict,
the actions it drives, the expected outcomes per week at stake and the
health from the newest monitor record (40b). The audit trail is `AUDIT#<account>` /
`T#<time>#<id>`, written once with a `unit` field (`u_root`); the API role
has an IAM deny on `UpdateItem` and `DeleteItem` for `AUDIT#` keys, and a
DynamoDB stream copies each entry into the `ceap-<stage>-audit-<account>`
bucket with Object Lock (governance, 400 days). `services/cmd/auditcopy`
copies older histories in once. The data home headline, the Products,
Customers, fact and readout numbers now carry pins too; a number a query
makes is a `sql` pin where the pin rules allow it, and the same pin on every
page. Routes: `GET /models`, `GET/POST /memos`, `GET/PUT /memos/{id}`,
`GET/POST /reports`, `GET/PUT /reports/{id}`, `GET /audit`. MCP read tools:
`list_models`, `get_memo`, `list_audit`.

**Model health and shadow inference (milestone 40b).** Each brain learn
saves a reference distribution (`REF#<version>` under the model) from
`build_scoring` on its own data version, the training-serving skew between
the train split and those scoring records, a 20,000-record sample and the
saved booster under `models/brain/` in the artifacts bucket.
`settle_champion` writes `PREV#` each time the pointer moves. The ingest
sends `DatasetReady` to the CEAP bus after `MarkReady`; the state machine
`ceap-<stage>-monitor-gate` waits 15 minutes (a later load restarts the
wait) and asks the API function to check the caps (2 runs per family per
day, USD 5.00 a month in `MONITORCOST#<family>`) before it starts the Glue
job `ceap-<stage>-monitor` (`jobs/src/ceap_jobs/monitor/`). The job
compares the scoring records of the newest 60 days with the reference: PSI
per feature, KS on continuous features, the missing share, PSI of the
chances, each against a null quantile from 500 draws; concept drift on new
labels with 1,000 bootstrap draws; label delay; and shadow scores of the
champion (or the rule) and the challenger in `shadow_<family>_<outcome>`.
It writes `HEALTH#<model>` / `T#<version>` and raises `ModelDrifted` once
per state change (`HEALTHSTATE#<model>`). The program model path writes
the same record from `score/online.py`. No action role, lake grant or
program SQL may read a `shadow_` table. Routes: `GET /models/{name}/health`,
`GET /models/{name}/drift`. MCP read tool: `get_model_health`.
`GET /models/{name}/view` (MCP `get_model_view`) is one model of any kind
as a page from its recorded training, gate and run outputs: verdict
against its baseline, the chart of its kind, drivers, score groups,
versions, health, lineage and uses; it reads only models on the caller's
Models list.

**Slice error analysis and the remedy ladder (milestone 40c).** When a
health record has a flag, the monitor job also runs slice error analysis
(`jobs/src/ceap_jobs/remedy/slices.py`): excess log loss per slice on the
new labels or the test set, ranked on half A and confirmed on half B with
2,000 draws at 99.5%, plus the drift impact of each feature, written to
`GAPS#<model>` / `T#<version>`. It also measures the gates of rungs 0 to 2
on new labels (`remedy/gates.py`) into the health record, and sends
`ModelChecked`. The rule `ceap-<stage>-model-checked` passes that to the API
function, which runs `remedy.Decide` (`services/internal/models/remedy/`), checks
the automatic roll back, and in `auto` mode applies a passed rung 0 to 2
within its cap as an override (`REMEDYSTATE#<model>`); rung 0 also runs in
`propose` mode. The weekly relearn is rung 3: for an outcome with a
champion the learn run trains on the newest 180 days plus a 30% replay of
older examples, judges the AUC gain over the champion on its own test
split, and either proposes (`PROPOSAL#3`) or, in `auto` mode, moves the
pointer and keeps the old one in `PREV#`. Events, proposals and costs live
in `REMEDY#<model>` and `REMEDYCOST#<model>`; every change writes an audit
entry. The learn run reads the pointer and the override when it writes the
score tables. Routes: `GET /models/{name}/gaps`, `GET` and `PUT
/models/{name}/remedy`, `POST /models/{name}/remedy/{rung}/run`, `POST
/models/{name}/rollback`. MCP read tool: `get_model_gaps`.


### Meaning from the data (milestone 44b)

- **Packs from evidence:** `packs.Choose` gives the confirmed choice, else
  general and the pack `packs.Suggest` picks. A two-value column whose
  name matches a pack's label role (`is_fraud` for bank) counts 3, a name
  match counts 1. With no winner the family reads general and `GET
  /families/{id}/packs` offers the top two packs with their reasons.
  Released pack files never change: the card roles and the card payment
  table are in `bank@1.1.0`, and `shop@1.1.0` no longer calls a flag a
  fraud marker.
- **Label columns:** mining finds at most one label per table
  (`business.FindLabels`): a two-value column whose name reads as an
  outcome or a pack label role. A column named like a rule flag
  (`isFlaggedFraud`) is the rule baseline. Generator columns, copies and
  the columns of a table joined on a generator column are leakage. Each
  label is a suggested action of kind `outcome`, a brain outcome in state
  `suggested` and a proposal; nothing learns it until a person accepts it
  (44c).
- **Words:** shop roles, the Products and Customers pages, "Ask for
  reviews after delivery" and the segment words "champions" and "loyal"
  need the shop pack. Other data reads "most active", "regular", "new",
  "slowing" and "inactive". A person can correct a table's row noun
  (`PUT /families/{id}/nouns`).
- **Re-mine:** a result that recorded no packs was mined with general and
  shop, so it is stale. `POST /families/remine` (right `administer`)
  checks every family in the background and stores a report with an
  Athena estimate per family; `dryRun: false` mines each stale family
  once through the existing mining path.
### Organizations and teams (milestones 41a to 41e)

CEAP keeps one tree of **org units** per deployment. The root is the
**organization**. Full rules: `docs/15-company-data.md`, section
"Organizations and teams".

- **Roles live in the state table.** A member item `MEMBER#<sub>` /
  `UNIT#<unit>` holds one of five roles: viewer, analyst, scientist,
  approver, admin. A role on a unit holds on its whole subtree. The API
  reads roles per request and keeps them for 60 seconds, so a change holds
  within a minute with no sign-out.
- **Only unit items store a path.** `UNIT#<unit>` / `META` holds the unit
  path, the depth (at most 8) and a `rev`. Member and owner items store the
  unit id. A unit move rewrites only unit items, in one `TransactWriteItems`
  with a condition on each `rev`, so a request sees the old tree or the new
  one. A move of more than 99 units is refused.
- **One owner item per object.** `<KIND>#<id>` / `OWNER` names the owning
  unit, and index `gsi2` (`UNITOBJ#<unit>`) lists a unit's objects.
- **The move to a root unit.** `make org-move STAGE=<stage>` runs
  `services/cmd/orgmove`. It refuses an empty `approvers` group, writes only
  with `attribute_not_exists` conditions, checks that every object has an
  owner item and every pool user a role, and only then writes the
  organization and sets the stage switch to `log`. `DRY=1` writes nothing.
- **The stage switch.** `ORGCONFIG` / `ENFORCE` is `off`, `log` or `on`,
  read by the guard with the 60-second cache.
- **One guard for every caller (milestone 41b1).** Each operation in
  `api/openapi.yaml` declares its right and object (`x-ceap-right`,
  `x-ceap-object`, `x-ceap-also`). `services/internal/platform/access/gen` writes
  `table_gen.go` and `guard_gen.go`; the build fails when an operation has
  no declaration. `api.NewHandler`, `mcp.NewServer` and the agent's tools
  take `access.Guarded`, which only `access.Wrap` makes, so a raw server
  does not compile there. The guard answers 404 outside reach, 403 with
  "needs <right> on <unit>" inside reach, and 409 `id_taken` when a create
  names an id owned outside reach. A new object's owner item goes to the
  picked unit (`unit` in the body, or the person's only unit). Program
  inputs need `use`. The run approval rule allows `approve` on the
  program's unit, or a listed approver with `build`, and is checked again
  at each use of an approval token. The ops agent is a viewer of the root
  unit. In mode `log` each refusal is logged as `access_denied_shadow` and
  nothing is refused; in mode `on` the handlers' own approver checks give
  way to the guard. Scheduled events (`RouteEvents`) pass no guard; since
  41b2 they work with the reach of the object's owning unit.
- **Reach inside lists, mining and responses (milestone 41b2).** The
  guard puts the person's reach (`access.InReach`) on each call. Every
  catalog read takes a reach: `Catalog.ListDatasets` and `ListPrograms`
  have a reach argument, and a test fails when code in `services/internal`
  names `CATALOG#DATASET` or `CATALOG#PROGRAM` outside the store. Lists
  (datasets, programs, models, memos, reports, proposals, search) keep
  only objects in reach and take `unit` to keep one subtree. Mining,
  link discovery, the data home and the brain of a family use the reach
  of the family's owning unit (`access.ObjectReach`), so a scheduled event
  no longer runs over every dataset. A dataset of another unit joins a
  family only through a `use` grant, and on a `__h` key only with
  `joinHashed`. A grant holder gets `getDataset` and
  `getDatasetInsights` without personal column findings and with
  `personalHidden`. Lineage drops sources outside reach and counts them
  (`otherUnitSources`); a memo number over such a source shows its value
  with `otherUnit`. Alarms and agent settings need a role on the root
  unit. In mode `log` each of these filters keeps the object and logs
  `access_denied_shadow`; a log metric filter counts them per operation
  (`ceap-<stage>/access`, `ShadowRefusals`), and `GET /org/enforce`
  returns the last 7 days.
- **Jobs and personal data by unit (milestone 41c).** Every job start
  carries `--unit`, the owning unit of its object: the API reads the
  owner item for checks, rollup, status, brain, monitor, runs and
  trainings, and the ingest and train state machines read it themselves.
  A program that reads another unit's dataset needs a `use` grant, at
  save and at each run start; a join on a `__h` key also needs
  `joinHashed`. The executor holds no right on the personal bucket; per
  ask it assumes `ceap-<stage>-personal-read` with the tag `dataset` and
  reads raw contact values in the workgroup `ceap-<stage>-personal`. A
  Glue job takes the same session from a run secret and uses it on the
  personal bucket's Iceberg REST catalog only.
- **Ownership, sharing, data requests and limits (milestone 41d).** A
  dataset has one owning unit and one steward, a person with a role on
  that unit. An admin of both units moves an object with one write on its
  owner item; child records have no unit, so they follow. The brain job
  writes a brain model's owner item at its first version, on the unit of
  the family's main dataset, and the train machine does the same for a
  response model, on the unit of its program. A grant
  (`GRANT#<KIND>#<id>` / `UNIT#<unit>`) lets one unit and its subtree read
  an object, or also use it as a job input. It never gives build, approve
  or administer, and it ends after 90 days. A daily sweep
  (`ceap-<stage>-org-daily`) tells the admins of both units 7 days before,
  and deletes an expired grant with an audit entry. A data request goes
  to the dataset's inbox (`INBOX#<dataset>`). **Programs > Requests**
  shows it to every approver of the dataset's unit or a unit above it,
  and to its steward. It is also delivered to the nearest unit channel
  on the path, or to the dataset's channel kept from before units when
  that differs from the root unit's. A unit sets an AI budget and a Glue
  budget per month and contact rules. Spend counts toward the unit and
  every unit above it (`BUDGET#UNIT#<unit>#<ai|glue>` / `MONTH#<yyyy-mm>`).
  Each Glue start from the API holds its largest cost (DPU count times
  timeout times 0.44 USD) on every unit of the path in one conditional
  transaction. The Glue state change rule settles the real cost at the
  job end, and the daily sweep releases a reservation whose job never
  ended. A model call checks the AI budgets of the path first. The
  arbiter applies the strictest contact rule on the program's path: the
  lowest asks per person in 30 days, counted over every unit by the
  person's hash, and every quiet hour. The daily score job now runs once
  per ranked program with its unit, through the API, and fix jobs carry
  `--unit`.
- **The gate on every heavy job (milestone 43b).** The Glue budget is
  named "Data jobs" and also counts copies and large queries. Every
  state machine that starts a Glue job or a copy map runs a `Gate<Step>`
  state just before it: the gate Lambda `ceap-<stage>-gate` reserves the
  run's own workers times its timeout times 0.44 USD (a copy reserves
  its estimate) on the unit path, or ends the step with `BudgetRefused`
  and writes `refusal` (unit, limit, spend, estimate) on the version.
  Nothing starts. The run carries `--reservation` and `--cost_step`, and
  the Glue state change rule settles its `DPUSeconds` and writes
  `costs.<step>` (held and spent) on the version, which the dataset page
  shows. When no unit on the path sets a Glue limit, the stage limit
  `limits.dataJobsUsd` (default `monthlyBudgetUsd`) holds on the root
  unit, and before a stage has units it holds on the root record too.
  The API's Glue wrapper sizes the reservation from the run, not from a
  cached job default. Large queries run only in `ceap-<stage>-heavy`
  (cutoff `athena.heavyCutoffBytes`, default 200 GiB) through the gated
  runner `ceap-<stage>-heavy-query`. Every Athena statement of the Go
  code goes through one runner (`platform/athenarun`), and no API list
  of data rows holds more than 100 rows.
- **Unit picker, rollups and audit by unit (milestone 41e).** The top
  bar has a **unit picker**: it reads `GET /me/units` and lists only the
  units in reach, with "All of <unit>" for a unit with units below it. The
  pick goes in the URL (`?unit=u_care`), and the menu links keep it. Home,
  Data, Models, Reports and Programs send it as `unit` on their lists, so
  each shows the subtree of the picked unit. Each object page (data home,
  program, model health, memo, report) reads
  `GET /objects/{kind}/{id}/owner` and says which unit owns the object
  and, for a dataset, who its steward is. `GET /org/tree` adds a
  **rollup** to each unit in reach: members, datasets, rows, models,
  models in attention, memos waiting and spend this month. A rollup is
  the unit's own part plus the rollup of each child unit, and each number
  is a `derived` pin whose inputs are the pins of the child units. Spend
  comes from the unit spend items, which already add up the subtree, so
  the own part of spend is the unit's item less its children's.
  `groupBy=unit` on `GET /models` groups the portfolio by owning unit,
  with a `derived` pin over the at stake per week of the unit's models.
  On `GET /memos` it groups memos by unit and counts those waiting for a
  decision. Leader Home shows one row per child unit of the picked unit.
- **Audit by unit (milestone 41e).** Each audit entry names the unit that
  owns its object at the time of the decision: the API reads the owner
  item of the object (for a proposal or an action, its dataset; for a
  run, its program). Each new entry gets an index item
  `AUDITIDX#<unit>` / the entry's sort key, with `ref` (the `AUDIT#` key)
  and `path`, in the same `TransactWriteItems` as the entry; the brain
  job writes both the same way. The index key is the unit id, so a unit
  move does not make old index items wrong. `make audit-index
  STAGE=<stage>` writes the index item of each older entry, each with
  `attribute_not_exists`, and changes no `AUDIT#` item; a second run
  writes nothing. `GET /audit?unit=` runs one `Query` per unit of the
  subtree, merges by time and reads the entries with `BatchGetItem`. A
  person whose reach is not the whole organization reads the index of
  the units in reach. The API role keeps its deny on `UpdateItem` and
  `DeleteItem`, now on `AUDIT#*` and `AUDITIDX#*`.
- **Routes.** `GET/POST /org/units`, `GET/PUT/DELETE /org/units/{id}`,
  `POST /org/units/{id}/move`, `GET /org/units/{id}/members`,
  `PUT/DELETE /org/units/{id}/members/{sub}`, `GET /me/units`,
  `GET/PUT /org/enforce`. From 41d: `PUT /datasets/{id}/owner` (unit and
  steward), `POST /objects/{kind}/{id}/move`,
  `GET /objects/{kind}/{id}/grants`, `PUT/DELETE
  /objects/{kind}/{id}/grants/{unit}`, `GET /org/inbox`,
  `POST /org/inbox/{dataset}/{needId}`, `GET/PUT /org/units/{id}/limits`,
  `PUT /org/units/{id}/channel`, `GET /org/units/{id}/objects` and
  `GET /org/units/{id}/received`. From 41e: `GET /org/tree`,
  `GET /objects/{kind}/{id}/owner`, `groupBy=unit` on `GET /models` and
  `GET /memos`, and `unit` on `GET /audit`. MCP read tools `list_units`
  and `get_unit`.

### Pictures in your pages (milestone 45, built)

<picture><source media="(max-width: 700px)" srcset="figures/drawings-45-narrow.svg"><img src="figures/drawings-45.svg" alt="Built in milestone 45: CEAP draws what it understood and the flows it runs, in your words"></picture>

- **The drawings app** is declarative and installed by default. It
  draws two pictures in the card style of these figures: what CEAP
  understood about a family (tables and their links, the cube and the
  story, labels and models, and a count of what CEAP proposes), and the
  flows CEAP runs for it. The first picture replaces the Summary's
  "What it contains" card. Its cards only link, so it repeats no other
  card of the Summary.
- **From live state.** `GET /families/{id}/understood` and
  `GET /families/{id}/flows` read what CEAP keeps at request time. The
  understood reader reads the stored story and questions and never
  starts the question engine. No drawing is stored or drawn by hand.
- **In your words.** Titles come from row nouns, time spans, the cube
  grain, outcome words and proposal titles, for example "Taxi rides
  2011-2016" or "Tip model (weak)". A test fails on any table or column
  id in the customer view. The engineer view adds AWS icons and ids.
  See `.kiro/specs/45-see-your-pipelines/`, Requirements 11 to 14.
- **Flows bound to the stacks.** `services/internal/models/pipeline/flows.go`
  holds 12 templates. Each plain step names the machine states, Glue
  jobs, rules or schedules behind it. `testdata/bindings.json` lists
  them, and `infra/test/flows.test.ts` checks both ways: every bound
  name exists in the synthesised stacks, and every state of a bound
  machine is drawn or on the hidden list. A read checks the bound
  states against `DescribeStateMachine` and marks a flow "This drawing
  is out of date" when one is missing.
- **Read-only AWS reads.** `services/internal/platform/awsflows` reads
  schedules, rules, executions and Glue job runs with a 10-second
  cache. Execution history is read with `includeExecutionData` false.
  On dev the failure `error` and `cause` still come back in that mode,
  and so do the task `parameters`, which CEAP drops. Only the API role
  holds these reads; the MCP role holds none. Runs are found by name:
  campaign runs by run id, imports, log runs and checks by a name that
  starts with the dataset id, and ingest by the execution id the
  workflow writes on the version item.
- **Times and cost.** A flow's typical time is the median of its newest
  10 succeeded runs, with none under 3. Gated flows take cost from the
  43b step costs; the health check, status columns and relearn take it
  from Glue `DPUSeconds` at 0.44 USD a DPU-hour, labelled "measured
  from the job run".

### Flow diagrams from the run record (built 2026-12-24)

Each recipe flow on the Pipeline tab draws a diagram on top of its
cards. The diagram is built on the server from the recipe's blocks and
the newest run record, and nothing is drawn by hand for a family.

- **What a run records.** The block runner records, for each block,
  what ran it: the Lambda function by its own name, or the Glue job by
  its job name. It also records every AWS resource the block's own SDK
  calls read or wrote. `services/internal/platform/touch` is an AWS SDK
  middleware on the block runner's clients. For each call it reads the
  service and the resource the call names (an S3 bucket and its top
  folder, a DynamoDB table, the tables after FROM and JOIN in an Athena
  query, a Lambda function, a Glue job, an SNS topic, an SQS queue, a
  Bedrock model, an EventBridge bus, and so on). It keeps each resource
  and direction once, at most 40 a block, on `BlockState.Ran.Touches`
  in the run record. A call writes unless its operation reads (Get,
  Describe, List, Query, Scan, Head, Select, Retrieve, Search, Lookup).
  A Glue job's own reads happen in Python and are not recorded, so the
  diagram shows only the job and the output the runner collects.
- **The diagram object.** `GET /families/{id}/flows` gives an engineer
  `Flow.diagram`: the Step Functions state machine and its state
  (in use or proposed), one node per step, one per function or job
  that ran steps, one per resource, and edges for runs, reads and
  writes. A node is in use when a run record names it, else proposed.
  The customer response has no diagram. Its stage diagram comes from
  the steps' stages, counts and honest ticks, with no AWS names.
- **Self-check.** CEAP's Pipeline check reads the same diagram object
  the page draws. It records as a quality issue a step that ran but
  whose record names nothing that ran it, a function, job or resource
  that no step's record names, and a recipe flow that ran but has no
  diagram.
- **Icons.** The page uses the official AWS Architecture Icons. The
  build copies them from the checksum-pinned AWS icon package
  (`docs/figures/build.py`, `PACKAGE_URL` and `PACKAGE_SHA256`) into
  `web/dist/aws-icons` (`web/scripts/aws-icons.mjs`), so the app serves
  them itself and loads none from another site. The repository holds no
  icon file. AWS's terms on the icon page
  (https://aws.amazon.com/architecture/icons/) say: "We allow customers
  and partners to use these toolkits and assets to create architecture
  diagrams." CEAP uses them only that way, unchanged. When the package
  is missing, the page shows a plain glyph instead.

Which AWS service runs what in a recipe flow, as the dev run records
named it on 2026-12-24:

| Flow | State machine | Step | Runs on | Reads | Writes |
|---|---|---|---|---|---|
| Learn | `ceap-<stage>-recipe-train` | Read the data, Build the features, Judge, Accept | Lambda `ceap-<stage>-blockrun` | DynamoDB `ceap-<stage>-state`, the S3 artifacts bucket | the S3 artifacts bucket |
| Learn | `ceap-<stage>-recipe-train` | Mark the target, Train the model | Glue job `ceap-<stage>-recipe` | the S3 artifacts bucket | the S3 artifacts bucket |
| Pick targets | `ceap-<stage>-recipe-score` | Score each unit | Lambda `ceap-<stage>-blockrun` | DynamoDB state, S3 Tables tables in `ceap-<stage>-tables` through Athena (the score or forecast table, and the family's data table) | the S3 artifacts bucket |
| Pick targets | `ceap-<stage>-recipe-score` | Store, Watch, Drop who may not be asked, Pick | Lambda `ceap-<stage>-blockrun` | DynamoDB state, the S3 artifacts bucket, S3 Tables tables (the cube, the anomaly table, some in the personal table bucket) | the S3 artifacts bucket |
| Pick targets | `ceap-<stage>-recipe-score` | Hold some back to measure | Lambda `ceap-<stage>-recipe-arm` | DynamoDB state, the S3 artifacts bucket, the recipe's arm secret in Secrets Manager | the S3 artifacts bucket, the arm secret |
| Pick targets | `ceap-<stage>-recipe-score` | Send the list | Lambda `ceap-<stage>-blockrun` | DynamoDB state, the S3 artifacts bucket | the S3 artifacts bucket, DynamoDB state, and it starts the Glue job `ceap-<stage>-recipe-lists` |
| Pick targets | `ceap-<stage>-recipe-score` | Measure the result | Lambda `ceap-<stage>-blockrun` | DynamoDB state, the S3 artifacts bucket, S3 Tables tables | DynamoDB state, the S3 artifacts bucket |

Most steps run on one Lambda function, `ceap-<stage>-blockrun`. The
diagram draws it once, with an arrow to each step it runs, and the
data nodes show how the steps differ. The table is what the records
named; a new block or service shows up in the diagram from its own
calls, with no change to the page.

- **Flow slots (`services/internal/models/modelrecipe/runs.go`,
  `runner/start.go`).** At most four recipe flows run at once. The
  Start step claims a `FLOWS/SLOT#<n>` item in `ceap-<stage>-state`
  (holder: the execution name; its flow; a 12 h hold) and answers
  `SlotsBusy`, which the machine retries every 60 s, when all four are
  held. Every way a flow ends frees its slot. Finish and FinishFailed
  release it in the flow. The EventBridge rule
  `ceap-<stage>-recipe-flow-ended` (statuses SUCCEEDED, FAILED,
  TIMED_OUT and ABORTED on the three recipe machines) sends the block
  runner `{"op": "release"}` for the execution, so a timed out or
  aborted flow, which runs no state of its own, frees it too. And when
  all four are held, Start reads each holder with
  `states:DescribeExecution` and frees, at once, every slot whose holder
  is no longer RUNNING. A holder it cannot read keeps its slot.
- **What the end of a flow also does.** The same release frees every
  SageMaker lease the run's candidates hold (holder `<run>/<candidate>`
  in each pool listed under `SMSLOTS/POOL#<pool>`). A run whose flow
  ended without its own Finish reads as such, only while its record
  still says `running`: ABORTED and TIMED_OUT become state `stopped`
  ("This run was stopped before it finished. The blocks after the last
  one shown did not run." or the time-limit sentence), FAILED becomes
  `failed` with "failed outside its blocks", and a run that passed,
  failed or parked keeps what it said. The recipe page shows `Stopped`
  with that reason on the first block the run did not reach, and when
  it stopped. Every sentence CEAP writes into a run record's `error`
  (these stop sentences, the expired and resumed lines, and the words a
  failed Finish stores) carries CEAP's own mark (`permanent: `), so the
  API's failure wording reads it as CEAP's words and never as an
  unexpected error. The API's `RecipeRun` has `endedAt`.
- **Glue step sizes and logs.** The export Glue run takes the worker
  type, worker count and timeout the runner computed
  (`$prep.export.size`), and the job's defaults when there is none. The
  block runner gets `CEAP_GLUE_LOG_GROUP`, the recipe job's error log
  group `/aws-glue/jobs/ceap-<stage>-glue-role/ceap-<stage>-glue-<region>/error`
  (role `ceap-<stage>-glue-<region>`, security configuration
  `ceap-<stage>-glue`), whose stream is the job run id, so a failed
  export or train step can link its log.

## 5. Model training

<picture><source media="(max-width: 700px)" srcset="figures/models-narrow.svg"><img src="figures/models.svg" alt="How CEAP learns, repairs and scores: one training path in Glue"></picture>

| Part | Design |
|---|---|
| Scope | any program declares `rank.model` |
| Trigger | EventBridge Scheduler weekly, or on demand |
| Features | Glue Spark jobs, point in time, so no data from after the action leaks in (no data leakage); the Gate B test checks it |
| Label checks | the features job runs the six label checks of milestone 38 and writes a manifest; on a failure the state machine records `failed_checks` or `no_labels` and stops at `FailedChecks` before training |
| Train | the Glue train job, XGBoost 2.1.3 with the exact tree method and a base score of 0.5, seed 7, `scale_pos_weight` from the manifest |
| Evaluate | offline in the job on the newest 28 days (a time-based split), must beat the champion model at a fixed action budget and have a calibration error of at most 0.05 after calibration; the result is written as a candidate with its `Recipe` and `ModelTrust` |
| Register, deploy | model file in S3, record in DynamoDB |
| Score | Glue batch job daily for gaps; Go Lambda online for any program with `rank.serving: online` (milestone 25); both serve raw scores, not calibrated chances |
| Experiments | notebook toolkit for tuning, comparison and promotion |

A model replaces a program's rule baseline only after it beats the rule
on the test set at the same budget. The test set is offline evaluation
data; the holdout is a group of people that actions leave out.

**Evaluation (milestone 23).** Models, prompt versions and fill methods
are all candidates in one registry (`CANDIDATE#<program>` in the state
table). Each practice run scores every fill method on the same frozen
set of hidden values, with a 95% bootstrap interval, coverage and cost
per action. The first fill method of the spec is the champion method;
another method passes offline only when its lower bound is above the
champion method's
upper bound and its cost per correct fill, times the expected daily
fills, fits within the program's daily spend cap.
Trained XGBoost versions are written as `model` candidates. The
Candidates tab and the MCP tools `list_candidates` and
`explain_candidate` show the scorecards. In a live run, a fill method
that passed offline runs as a challenger on a stable 20% of treated
gaps; the holdout is split off first and keeps its share. Each arm runs
one fill method. The readout shows the champion method, the challenger
and the holdout, and
applies the live rule: after 100 outcomes per arm, a challenger whose
uplift interval (treated minus holdout) is above the champion method's is promoted, otherwise it is
retired.

**Online scoring (milestone 25).** A program declares
`rank.serving: online`. `POST /programs/{id}/score` on the scorer Lambda
scores one subject with the champion model's `trees.json`, held in memory per
model and checked again every 60 seconds, so a promotion is served within
a minute. The daily score job writes each subject's batch feature vector
to the state table (`FEATURES#<program>`); the scorer reads that row and
lays any fields sent with the record on top, with the same zero default
as batch. Online scores are stored as shadow scores
(`ONLINE#<program>#<day>`). The next score run compares them with the
batch scores and writes `AGREEMENT#<program>`; a program may leave shadow
only when 99% agree within 0.01. Weekly (Mondays, or with `--drift`) the
job computes PSI per feature between the training features and today's
vectors, writes `DRIFT#<program>`, and sends a `ModelDrifted` attention
item when any PSI is above 0.2; the Candidates tab shows the newest
check per feature (`drift` in `GET /programs/{id}/candidates`). The
preview of an online program adds `cost.online`: the monthly cost of
scoring as many new records as the dataset holds now, at Lambda request
and arm GB-second prices for a 512 MB, 20 ms score plus one DynamoDB read
and one write, about $1.08 per million records. The online scorer serves
tree models only.

### Learn from any kind of data (milestone 51, being built)

Milestone 51 adds a SageMaker path beside the Glue path, which stays exactly as it is
([spec](../.kiro/specs/51-learn-from-any-kind-of-data/design.md)). Each lane writes only its own subsection below.

#### Shared files and the candidate path (lane I, built 2026-12-24)

- **Where a train run goes.** The train block asks the backend rule (`modelrecipe/backend.go`) for a plan. When the
  rule keeps today's Glue flow, the block runs as before, state for state. When it picks candidates, the block's
  prepare step returns them, and the recipe train machine takes a new branch (`infra/lib/candidate-states.ts`): a
  preflight of the whole run's estimate, a Map over the candidates, then the Glue judge step (the recipe job with
  `--entry judge`) and today's collect and settle.
- **One candidate.** The Map reserves the candidate's estimate at the gate under its kind (`sagemaker`), fits it, and
  settles it with the measured cost. A SageMaker fit is `sagemaker:createTrainingJob.sync`; a start that hits
  `ResourceLimitExceeded` retries at 30 s, 2 min and 8 min. A throttle or a SageMaker service fault (for example `ThrottlingException`, which Step Functions reports as the
  generic `SageMaker.AmazonSageMakerException`) is tried again up to 6 times after a random wait of up to 5 x 2^n s, at
  most 120 s; the error code in the cause decides, so any other error fails the candidate at once. This holds for
  CEAP's own candidates and customer apps alike, since both train in the same `TrainJob` state. Any other fit is a `blockrun` task (`op: task`). A
  candidate that fails or is refused is kept in the list with its reason, and the others are still judged.
- **Compute budget.** The gate has an all-compute budget beside today's Glue budget: `StageComputeUSD`, from
  `limits.computeUsd` in the stage config (`CEAP_COMPUTE_USD`). SageMaker, Bedrock batch and endpoint tasks reserve
  under it, and Glue spend counts against it. Glue starts keep today's check alone. With no figure set, no SageMaker,
  Bedrock batch or endpoint task starts. Dev holds 150 USD a month.
- **Model records.** `MODEL#` items gain how a version was made (input kind, learner, backend, split, data version,
  snapshot, manifest, code, job, image digest, embedding, serving, endpoint, package and card). An older item reads
  "not recorded" in `GET /families/{id}/recipes/{rid}/models/{version}`. `LINEAGE#<table>#<dataVersion>` lists the
  models of a data version (`GET /families/{id}/data-lineage`), and `SMSLOTS#<pool>` holds the SageMaker slot leases.
  A move runs its `PostMoveHooks` after `LIVE` is written; a failed hook never undoes the move.
- **Contracts.** `modelrecipe/contracts/files/` holds `backend`, `candidates`, `card`, `kinds` and `scores`, read and
  written in Python by `contract.write_file` and `contract.read_file`; `contract.row_id` is the row id of every
  exported row.
- **Checks.** `scripts/check-glue-frozen.sh` fails when a frozen Glue file changed since the milestone base
  (3b3e00a9). `jobs/tests/golden` trains a committed fixture through today's train block and compares every output
  with the committed one. `scripts/check-docs.sh`, part of `make check`, fails on a relative doc link to a file that
  does not exist.
- **Test stage setting.** `sagemaker.fixtureTasks` makes every candidate a fixture fit that starts no job and spends
  nothing, so the candidate path can be proven on dev before SageMaker training is built.

#### Input kinds and object sets (lane K)

- **Kinds in the profile.** The profile job (`profile/job.py`) calls `profile/kinds.py` after it writes the column
  profiles. Each column gets one `inputKind` with a `why` in words. Settings live in one file, `profile/kinds.json`
  (text: median length 40, 50% distinct, 3 words; 100 values at least; 200 objects probed; 20 days for event time).
  - A string column is `text` when its business role is text, or when all three text numbers hold. Under 100
    non-empty values it stays `tabular` and says so.
  - A string column whose values are S3 URIs is `image` or `video` from the magic bytes of at most 200 objects, the
    content type only breaking a tie. An object table reuses the bytes its load read; another table reads the heads
    (lane K asks the integrator for that read right; until then the column stays `tabular` with the S3 error).
  - The event-time column is the time column with the most distinct days, at least 20. With a label column
    (`--label_column` or the table property `ceap.label_column`) only labelled rows count and the label itself
    is never event time; with no label set yet, or a label column that is not in the table, every non-empty row
    counts and the reason says which. Columns that
    describe the files of an object load (for example `modified`) are never event time. The split counts the
    days again on labelled rows.
  - Out: `ds_<id>__kinds` (one row per column and data version, plus one table row with the event-time reason) and
    `kinds.json` (contract `kinds/1`) beside the profile summary.
- **Object sets.** The Glue job `ceap-<stage>-objects` (`ingest/objects.py`, construct `objects-import.ts`) loads a
  prefix in place, with no copy, as `ds_<id>`:
  - from a manifest (CSV or JSON Lines, a required `key`, other columns typed as at ingest), from segment rows
    (`start_seconds`, `end_seconds` on a video), or, with no manifest, from a listing (`key`, `modified`,
    `folder_1` .. `folder_n`; a folder is never a label by itself);
  - each object is probed with ranged reads in the executors: `content_type` from magic bytes, `bytes`, image
    `width` and `height` (PNG, JPEG, GIF, BMP, WebP, TIFF, HEIF, AVIF), video `duration_seconds`,
    `frames_per_second`, `width`, `height` (MP4 and QuickTime from the `moov` box, AVI from its main header);
  - an object is kept only when the whole file is present and decodes, not just its header. First its kind's
    facts are read (an image's width and height; a clip's length, frame rate, width and height). Then three
    checks run in order:
    - size: an image whose declared width x height is over 89,478,485 pixels (`wholeImagePixels`) is skipped
      before any decoder reads it, whatever its format, so a hostile size never reaches a decoder. A HEIF or
      AVIF size is the primary item's `ispe`, after its `clap` crop and `irot` turn, as a decoder shows it;
    - structure: PNG chunks pass their checksums up to IEND; JPEG segments reach the scan and the end marker;
      GIF blocks reach the trailer; BMP, WebP and AVI sizes equal the object size; every TIFF image directory,
      next-directory offset, tag value array and strip or tile lies inside the file; HEIF/AVIF and MP4/QuickTime
      boxes cover the file, and a sample of up to 64 MP4 chunk offsets lies inside the media data;
    - decoding: an image is fully decoded with Pillow (every frame of a GIF; HEIF/HEIC through pillow-heif's
      libheif and libde265, AVIF through Pillow's libavif); a decoder error, or a decoder
      warning about a truncated or corrupt image or a decompression bomb, means broken. libjpeg only warns on
      short or corrupt scan data and Pillow does not raise those warnings, so a JPEG is also decoded with
      FFmpeg's mjpeg decoder set to stop at the first error, and a JPEG with no scan data before its end marker
      is broken. A clip's first 8 frames, then one frame at 25%, 50% and 75% of its length, are decoded with
      PyAV (FFmpeg) set to stop at the first error; reads are 1 MB ranges, so a long clip costs a few reads.
    Images are read whole up to 256 MB (`wholeImageBytes`). A cut file, a header with no body, a body that does
    not decode, a larger image or a container CEAP cannot measure is skipped with the reason in
    words, for example "the file is not whole: its image data does not decode (mjpeg: overread 8)".
  - limits: WebM, MPEG and FLV clips are skipped,
    as CEAP cannot measure them yet; bytes that every decoder reads as a valid picture can be kept: raw pixels in
    a BMP or an uncompressed TIFF, random VP8 data in a WebP, a change inside JPEG scan data that still forms
    valid codes, and random bytes inside a HEIF image's tile data, which libde265 decodes without an error.
  - an object it cannot open, a span on a non-video and a span past the clip are skipped and counted, up to 20 named
    in `objects.json`; a row key (`key` plus the span) that appears twice refuses the load; a prefix it cannot list
    refuses it with the S3 error;
  - the data version records the manifest's SHA-256 (or the listing's) and the object count as table properties,
    which the profile copies into `kinds.json`.
- **Role.** `ceap-<stage>-glue-objects-<region>` reads the sources the copier may read (`sourceAccounts`,
  `openBuckets`), manifests under `uploads/` and `imports/`, writes `ingest/` summaries, the warehouse and the lake.

#### Embeddings (lane E)

- **One embed job, two steps.** `ceap-<stage>-embed` (`infra/lib/embed-job.ts`) is a Glue job and a state machine.
  `prepare` (`jobs/src/ceap_jobs/embed/job.py`) reads the values (a Parquet prefix, a JSON Lines object or a lake
  table, with `--columns name:kind`), masks personal values in text, hashes each value and reads the family's cache
  `ds_<family>__embed_cache`. New values take one of three paths:
  - at most 5,000 new values of one model: `InvokeModel`, 16 at a time, with backoff on throttling;
  - more than that (and at least Bedrock's 100): a JSON Lines batch file under `embed/<family>/<runId>/batch/`;
  - video longer than 30 seconds, or a span cut from one: `StartAsyncInvoke` with 10-second segments; a span is the
    mean of the segments that overlap it.
- **Batch jobs wait in the machine, not in a job.** Each batch file reserves its estimate as `bedrock_batch` at the
  gate, runs as a Bedrock batch job with the role `ceap-<stage>-bedrock-batch` (embed/ only), and is polled every
  2 minutes until it completes. `collect` then reads the output by record id, fills the cache and writes
  `vectors/<column>.parquet` (`key`, `e_0`..`e_1023`), `facts.json`, `drift.json` and `result.json`.
- **Models.** Text: `amazon.titan-embed-text-v2:0`. Images and video: `amazon.nova-2-multimodal-embeddings-v1:0`,
  read in place from S3. Both give 1024 numbers.
- **Personal values.** `services/internal/ingest/personal/patterns.json` is the one list of personal values in text.
  Go (`text.go`, used by the Bedrock guard) and Python (`ceap_jobs/personal/detect.py`, used before embedding) read
  it; a shared fixture (`testdata/text-cases.json`) proves both find the same values. A match is replaced by
  `[<kind>]` and the rest of the text is embedded; the masked share is in the column's facts.
- **Phones in any country's form, with no country list.** A run of digits with spaces, dots, dashes, slashes or
  brackets is a phone when its written shape says so:
  - `+` with 8 to 15 digits, or a dial-out prefix (`00`, `011`) with separators and 10 to 18 digits. The prefix is
    part of the number whatever separator follows it (`0049/30/...`, `+49.30...`, `011 44 ...`, `+39-(06)-...`): a
    run that starts with one is judged whole and never cut, so the mask covers the prefix and every digit;
  - a trunk `0` with 9 to 12 digits (10 to 12 written plain);
  - 9 to 12 digits in 2 to 5 groups of 1 to 8 digits (a 1-digit lead group only in an 11-digit number);
  - 9 to 12 plain digits: 9 or 10 when they do not start with `0` or `1`, and 11 or 12 as a country code written
    without `+`.

  The words just before the number decide the rest, in many languages, as a general rule:
  - a phone word (`tel`, `call`, `phone`, `whatsapp`, `telefon`, `appelez`, `llama`, `电话` and the like) lets any
    7 to 15 digit run count;
  - an ID word (`isbn`, `order`, `sku`, `po`, `awb`, `booking`, `case`, `voucher`, `build`, `lat`, `epoch` and
    the like), or a `#` right before the number, means it is not a phone, unless the number starts with `+` or a
    dial-out prefix and a separator. An ID word never hides a card or a citizen ID.
  - A date needs a real day, month and year (1800-2099), so `49/30/2847` is not a date. A plain card number needs
    15 to 19 digits, so a 13 or 14 digit EAN or GTIN code is not a card.

  These are never phones: dates (also a compact `yyyymmdd` start), a date with its hour (`2253-08-23 07:56`, any
  year, since a time column can hold an odd year), decimals, IP addresses, thousand-grouped counts
  (`8 336 817`), year lists, and digit runs inside an ID token (a hex hash or UUID, or a token that switches between
  letters and digits 3 or more times, such as `1Z999AA1...`). A plain number touching letters counts only with a
  trunk `0`; with letters on both sides it is an ID. A run holding more than the phone is tried less up to 3 groups
  (split at spaces and slashes) at its back or front, or less a glued 1-2 digit price fraction. Brackets never hide or
  split a phone: a bracket pair around the whole run (`((21) 3456-7890)`, `(8 (495) 123-45-67)`) and an unmatched
  bracket at either end (`(tel. (030) 1234 5678)`) belong to the text around it and are trimmed off before the number
  is judged, so the mask covers the whole number and only the number. Known limit:
  `TsCs0871...Win`, a phone with letters on both sides, stays unmasked, because the same shape is a digit run inside a
  hash. Known limit: an ID behind a label that is not in `idWords` (`member 4455667788`), or behind `No.` alone, is
  masked as a phone when its shape is a phone's; masking an ID is the safer error. The fixture
  (`testdata/text-cases.json`, 122 cases) holds national forms from 15 countries and near misses
  (dates, money, years, order IDs, hashes, UUIDs, ISBNs, IPs, versions, coordinates, epochs, counts).
- **What a column holds.** On a sample of at most 5,000 values: k-means groups (2 to 8, by silhouette), named by
  Bedrock from at most 5 examples only when two half-samples agree (ARI at least 0.8, the segment bar); near-duplicate
  share (cosine distance at most 0.02); and for text the top 3 languages (`lingua-language-detector==2.1.1`,
  Apache-2.0, pinned on the job), length percentiles and empty share. `understand/writeup/media.go` turns these into
  brief facts.
- **Drift.** Given the training run's `facts.json`, `collect` assigns each value to the nearest training group and
  writes a `Drift.Features` item of kind `embedding_share` (bins are the groups; PSI against a null drawn from the
  training shares), which lane R puts on `HEALTH#`.
- **Cost.** Every call goes to the cost ledger (`COST#<family>`, `embedTokens`, `embedNanoUsd`; group naming under
  its model).
- **Proof.** On dev 2026-12-25 with public NHTSA complaints (a family the lane was not tuned on): 2,000 values through InvokeModel, 60,000 through one Bedrock batch job (10 m 45 s, 0 failed), a second run of each embedded 0 new values, a 40-second clip and a 20-second span of it through async segmentation, and a planted phone and email reached Bedrock as `[phone]` and `[email]` with the rest of the text

#### SageMaker training and the private network (lane S)

- **Window export (`jobs/src/ceap_jobs/deep/export.py`, recipe job entry `export`).** Reads the target block's
  Iceberg feature table, splits it with Glue's cuts when the target has them, else with lane J's
  `split.spark_windows`, applies today's frequency codes (`generic.fit_codes` on the train window, read only), adds
  today's rule column, joins each text, image or video input of the recipe from the source table on the entity key,
  and writes `sagemaker/<familyId>/<runId>/target/window=<w>/*.parquet` plus `manifest.json` (label kind, features,
  features left out with their rule, media columns, classes, rows per window, split, codes, baseline rule). Every
  row carries `row_id`, SHA-256 of the entity key and label time, plus the `k_` and `rule_given` columns the judge's
  baseline reads.
  - It builds the label spec for each label kind a classify recipe compiles to: a column label from the compiled
    `brain` spec and its own table; an event label (repurchase, a plan outcome or a custom goal) from the compiled
    plan, its orders table and key, and the given rule of that outcome. A forecast, segment or rank recipe is refused
    with its purpose named, because the export does not take those purposes yet.
  - Three general rules leave a feature out, each named in the manifest and the block sentence: it reads a leakage
    column; it reads a column of the label condition (quoted values do not count); or it has no value or one value in
    the train window.
  - A model must learn from the data. When no feature from a data column is left (the calendar of the label time,
    `t_hour` and `t_weekday`, does not count) and the recipe has no text, image or video input, the export fails
    before any training job starts. The reason names the feature columns the recipe lists, each feature left out and
    its rule, the leakage columns and what is left.
  - The baseline rule never rates a leakage column or a column of the label condition (unless the recipe's own rule
    names it), so the gate does not compare the model with the label itself.
  - Each `row_id` is written once. Rows that share an entity key and label time (so the same `row_id`) collapse to
    the one whose values hash lowest, so the same data always keeps the same row; the count removed is in the
    manifest (`repeats`) and the block sentence. If a repeated `row_id` is still found in a window, the export fails
    before training.
- **Jobs (`services/cmd/blockrun/sagemaker.go`).** One `CreateTrainingJob` request per candidate, run by the
  state machine's `createTrainingJob.sync`. The code is the `jobs/src` zip, which every deploy adds under
  `sagemaker-code/` in the artifacts bucket and never removes, in a `code` channel, unpacked by `ContainerEntrypoint`;
  a job planned before another deploy still reads its own bundle; the export windows, the manifest and, for a fine-tune, the cached base are
  channels too. Learners: `xgboost` and `embed_xgboost` run `deep/xgb.py` on `sagemaker-xgboost` 3.0-5,
  `embed_kmeans` runs `deep/segments.py` on the same image, `finetune` runs `deep/text.py` on the Hugging Face
  PyTorch training image on `ml.g5.xlarge`, then `ml.g4dn.xlarge`. Images are pinned by digest in
  `deep/images.json`. Every job has `VpcConfig`,
  `MaxRuntimeInSeconds` at twice the estimate, a `CheckpointS3Uri`, managed spot when the spot quota is above 0, and
  the tags `ceap:stage`, `ceap:family`, `ceap:recipe`, `ceap:run`. A fine-tune of image or video inputs is refused
  as not built yet.
- **Machine sized to the data (`services/cmd/blockrun/smsize.go`, `jobs/src/ceap_jobs/deep/size.py`).** The rule: a
  CPU training job needs `rows x (160 + 32 x classes) + values x 32 bytes + 2 GB` (the class term is 0 for a run with no label), where values are rows times
  columns (an embedded text, image or video value counts 1024 columns) and classes are the label's values, at least
  2: a `multi:softprob` learner keeps a gradient, a prediction and a score per class per row (measured on 2,000,000
  rows: 50 classes used 2.7x the memory of 2). A Go test reads `size.py` and fails when the two copies differ. The
  job may count on 60% of its machine's listed memory (a job sees about 77% of it: 12.37 GB on `ml.m5.xlarge`,
  measured on dev, and its own check counts on 80% of that). The planner takes the target step's rows, the
  label's class count from the target's own output (its `classes` when it writes one; 2 when it counted `positives`
  and `negatives`, as today's column and event targets do; else 50, the export's class limit, so a labelled run's
  label of unknown width is never sized small; a run with no label, a segment, forecast, anomaly or changes run, has
  no class term and passes no `classes` hyperparameter; a test fails if the targets stop writing those counts; the job's own check then uses
  the manifest's real classes, and the training job gets the count as its `classes` hyperparameter), and the larger
  of the columns the target and the features block named (32 when a train step builds its own
  features and names none) and asks for the smallest machine that holds the need, from `ml.m5.xlarge` (16 GB),
  `ml.m5.2xlarge`, `ml.m5.4xlarge`, `ml.r6i.4xlarge` (128 GB) up to `ml.r6i.32xlarge` (1 TB), each in its quota
  order; data that no machine holds is refused before any spend with the size and the limit ("the training data
  needs about 2267 GB of memory (4,000,000,000 rows, 48,000,000,000 values, 2 classes), more than the 615 GB CEAP may
  count on of ml.r6i.32xlarge ..."), and a fitting machine whose quotas are all 0 is refused with the size and the
  quota to ask for. The job checks again on the export it reads: it counts each window's rows from the parquet
  footers, reads only `row_id`, `label` and the features, keeps the calibration window whole, scores the test window
  one file at a time, and when the train window still does not fit, learns from the share of train rows that does,
  picked by the first 8 hex digits of `row_id`, so a rerun keeps the same rows. `metrics.json` records `memory`
  (`machineGb`, `planGb`, `needGb`, `peakGb`, `trainShare`, `trainRows`, `trainRowsOf`, `exportRows`). If not even
  the calibration window fits, the job writes its reason to `/opt/ml/output/failure` and stops before it reads a
  row, so SageMaker shows that reason. A job that still runs out of memory reads on the candidate and the run as
  "the machine was too small: the SageMaker training job <name> ran on <instance>, which has <n> GB, and CEAP had
  estimated it needs about <m> GB ...", from the job's `machineGb` and `memoryGb` hyperparameters, and any other
  failed job as "the SageMaker training job <name> failed: <reason>", never as the job's raw description
  (`job_failure` in `blocks/candidates.py`). The candidate also gets `logUrl`, the CloudWatch console page of the
  job's own stream in the job's region (`/aws/sagemaker/TrainingJobs`, stream `<job>/algo-1-<start epoch>`, or the
  job's stream list when it never started), on the judge output, the card, the API and the run view. The fine-tune
  keeps its GPU machines.
- **Export sized to the data (`services/cmd/blockrun/exportsize.go`).** The window export is a Glue run of the
  recipe job, sized from the same rows and columns: one G.1X executor writes about `20 + 2 x columns` microseconds a
  row after a 2-minute start (measured on dev: 47,305,026 rows of 13 columns in about 1,050 s, 24,937,300 of 6 in
  about 780 s). The planner asks for enough executors that the export should end in about 18 minutes, at most 39
  (40 workers), and a time limit of three times its estimate, at least 30 minutes; the run's `Export.Size`
  (`workerType`, `workers`, `timeoutMinutes`) goes to the `RunExport` state's `StartJobRun`, and the export's gate
  reserves that size. An export whose estimate on 40 workers is over 160 minutes is refused before it starts, because its
  time limit, three times the estimate, would pass the 8-hour cap; the refusal names its rows, columns and that limit. Before this, every export ran on 2 workers for at most 30 minutes, and a
  77,072,751-row table timed out.
- **A step a job stopped (`runner/jobcause.go`).** When a train step fails on its Glue or SageMaker job's own
  description, the run reads "The <step> step stopped: <cause>." with the cause in words, such as "the Glue job
  ceap-dev-recipe ran past its 30-minute time limit" or "the SageMaker training job <name> ran past its time limit
  of 2 minutes", and the step gets a failed record with that sentence and a link to the job's own CloudWatch log
  stream: the Glue run's stream in `CEAP_GLUE_LOG_GROUP`, or the training job's stream. The API's run block carries
  the link in `logs`, and the recipe page's block card shows the step as failed with the cause and the link, where
  it showed "Not run yet" before.
- **What a job writes.** `candidates/<id>/scores/{calibration,test}.parquet` with `row_id` and one raw score per class
  (`score`, or `score_<i>` for multi-class), `metrics.json`, and the model: trees as `trees.json` plus the isotonic
  calibrator under `models/<recipeId>/<version>/<candidate>/`, a network as `model.tar.gz` with `deep/infer.py` as
  its `code/inference.py`, so the job, Batch Transform and an endpoint score with one file. `<version>` is the model
  version the run makes (the data block's `newModel`), so two versions trained under one champion never share a
  folder; files stored earlier under the champion's number stay as they are, and serving finds a version through its
  training job's `out` folder.
- **Wiring.** A SageMaker champion's score block swaps to the recipe job's `serve` entry (`swapServing` in blockrun),
  and the Endpoints Lambda gets its code asset, network and stage parts from the ML stack. Every store that can move
  runs `mr.EndpointsAfterMove` after `mr.SyncAfterMove`, and the API holds `CEAP_ENDPOINTS_FUNCTION` and
  `lambda:InvokeFunction` on `ceap-<stage>-endpoints`.
- **Checkpoints and spot.** `xgb.py` saves each finished search setting and its result; `text.py` saves the model,
  optimizer, schedule and step ten times per epoch into `step-<n>/`, keeping the newest two. A job started again with
  the same `CheckpointS3Uri` (after a spot interruption, or after it was stopped) goes on from the newest save that
  loads whole; a save cut off by the stop is skipped, and a cut-off tree setting is trained again.
- **Quotas and slots (`services/internal/models/smslot/`).** Before any spend the planner reads the Service Quotas
  of each instance type in order, spot first; a type whose quotas are all 0 is refused with the quota to ask for
  ("ml.g5.xlarge for training job usage is 0; ask for 1"). The pool is `<instance>:<spot|ondemand>`; its slot count is
  the quota. `slot_take` leases the first free `SMSLOTS#<pool>` item until twice the estimate plus 30 minutes and
  answers `SlotsBusy` when all are held, which the Map retries every 60 s for 30 minutes; `slot_release` ends it.
  When a pool is full, `slot_take` first frees, at once, each lease whose holder run no longer runs under any recipe
  flow (`states:DescribeExecution`), then tries again; a holder it cannot read keeps its lease. The end of a flow
  frees the run's leases too (see "What the end of a flow also does").
- **Roles (`infra/lib/sagemaker-roles.ts`, `services/cmd/smroles/`).** The boundary `ceap-<stage>-sm-boundary` caps
  every SageMaker role at the artifacts `sagemaker/` and `models/` prefixes, the landing bucket and the model cache,
  the job network, logs and image pulls, job metrics and alarm reads (`cloudwatch:DescribeAlarms`, which a
  blue/green endpoint update with rollback alarms needs); it grants no IAM, no STS and no other bucket. A test in
  `services/cmd/smroles` fails when the family policy grants an account-wide action the boundary does not allow. The broker Lambda
  `ceap-<stage>-sm-broker` may create roles only on `/ceap/<stage>/sm/` and only with that boundary. It makes
  `ceap-<stage>-sm-<familyId>`, trusted by SageMaker with `aws:SourceAccount`, whose policy reads and writes only
  `sagemaker/<familyId>/*` and the `models/<recipeId>/*` of the family's recipes; an update keeps every recipe and
  object prefix the role had, and a daily run rewrites every family role to today's policy.
- **Network (`infra/lib/sm-network.ts`).** Isolated subnets in two zones with no internet gateway and no NAT,
  interface endpoints for `sagemaker.api`, `sagemaker.runtime`, `ecr.api`, `ecr.dkr`, `logs`, `sts`, `kms`,
  `bedrock-runtime`, an S3 gateway endpoint, and one job security group. No job reaches the internet.
- **Model cache (`infra/lib/sagemaker-train.ts`).** The CodeBuild project `ceap-<stage>-sm-cache` downloads each
  base in `deep/bases.json` at its pinned revision into `model-cache/<name>/` with its licence, off the host.

#### The backend rule, split and judge step (lane J)

- **Split (`jobs/src/ceap_jobs/deep/split.py`).** On the SageMaker path only. `time` when the profile found an
  event-time column: the label-time quantiles 0.6 and 0.8, as Glue's `find_cuts`. Else `hash`: the first 13 hex
  digits of SHA-256 of `<seed>\x1f<group key>` as a share in [0, 1), cut at 0.6 and 0.8 (seed 51). The group key
  is the object `key` for segment rows, else the entity key, so every segment of one object lands in one window.
  `split_frame` (pandas, Python 3.9-safe for the SageMaker images) and `spark_windows` (Glue export) give the same
  windows. The caller names the columns by role, so a renamed table splits the same way.
- **Backend rule (`services/internal/models/modelrecipe/backend.go`, `PickBackend`).** A pure function of
  `RuleInput` (purpose, input kinds, label rows before sampling, their bytes with embedding columns, a two-value
  label or not, and the pins); it reads no name. Tabular, two-value and within 5,000,000 rows and 2 GB: today's Glue
  flow, no Map. Tabular otherwise: `xgboost` (`kmeans` for segment) on SageMaker. Any other kind, by purpose:
  classify and rank get `xgboost` on the tabular inputs alone when the recipe has any (Glue when that part fits,
  else SageMaker), then `embed_xgboost` and `finetune` on SageMaker; segment gets `kmeans` on the tabular inputs,
  then `embed_kmeans`; forecast gets `embed_xgboost` only and refuses image and video. Candidates come simplest
  first. A pin narrows the list and is refused with its reason when nothing is left. The choice and one sentence of
  why go into the train output as `backend.json`.
- **Judge step (`jobs/src/ceap_jobs/blocks/judge_step.py`, recipe job entry `judge`).** Reads the window export
  (`<exportKey>/manifest.json` and `window=<w>/` parquet for w in train, calibration and test, every row with `row_id` and `label`) and each
  candidate's `scoresKey/{calibration,test}.parquet` (`row_id` and `raw`, or one column per class). A missing,
  extra, repeated or not finite score fails the candidate with the counts (`blocks/candidates.py`). The manifest
  fields it reads are `purpose`, `kinds`, `classes` (three or more values), `split`, `rule`, `metadata` (the
  objects' own columns), `baseline` (forecast) and `k` (rank). Per purpose, all with today's code imported
  read-only: a two-value label by `fit_isotonic` on calibration, `build_rule` and `apply_rule`, `build_cells`,
  `judge_cells` and `decide`; rank by `train.job.evaluate_candidate` and `measure_ece` against the rule's order at the
  budget (gain at least 0.02, calibration error at most 0.05); segment by the mean ARI over the candidate's split
  seeds (at least 0.8); forecast by WAPE gain over the export's baseline (at least 0.10). A Glue candidate is
  re-scored on the export's test window from its `trees.json` and calibrator with today's `score_rows`.
- **Multi-class gate (`jobs/src/ceap_jobs/trust/multiclass.py`).** 3 to 50 values. A class with fewer than 500 train
  or 100 test rows folds into `other`, kept only if it meets the same minimums; fewer than 2 classes left refuses
  the run with the counts. Per-class isotonic calibration, renormalised. It passes when, over 1,000 paired Poisson
  resamples of test rows, the lower bounds of the macro one-vs-rest AUC gap and of the log-loss skill over the
  baseline are above 0 and the top-label calibration error is at most 0.05. The baseline is the train class shares
  within the category column that fits train best, else the train class shares.
- **Too good.** Today's rule (AUC 0.99 or more fails) holds for tabular candidates. A candidate that reads a
  non-tabular input clears it only when a small XGBoost of the manifest's `metadata` columns stays below
  `LEAK_AUC` (0.98); else it fails as a leak.
- **Winner.** Among passed candidates, simplest first, a more complex one takes over only when its gap over the
  current one has a 95% lower bound above 0 on the same resamples: `judge_cells` with it in the model slot and the
  other in the rule slot (two values), `paired_gap` (multi-class), or the paired ARI over the same seeds (segment).
  Every candidate keeps its numbers, `gapLow` and why it lost. The output is `measured` with `kind: "candidates"`.
- **Card (`jobs/src/ceap_jobs/blocks/card.py`).** `build` writes `<modelPath>/card.json` (contract `card/1`,
  validated before the write) with AX's `ModelView` parts (`verdict`, `chart`, `drivers`, `examples`, `lineage`
  with the split in words) and the 51 fields (`purpose`, `inputKind`, `learner`, `backend`, `candidates`, `winner`,
  `gate` with each check, number and bar, `split`, `cost`). Chart kinds: `roc_gains` for a label, plus `confusion`
  for multi-class, `gains` for rank, `segments`, `forecast`. `baselineWords` come from column roles only;
  `card_rule`'s stored words stay in the run output. `from_glue` builds the card of a Glue version from the train
  output it already has; the Glue jobs write nothing new.

#### Serving SageMaker versions (lane V)

- **Which path scores.** The score block reads the champion's `MODEL#` item. `backend` other than `sagemaker` keeps
  today's path. For a SageMaker version the block runner's swap (`swapServing`, `services/cmd/blockrun/serve.go`)
  turns the score block into a Glue run of the recipe job's `serve` entry, and its Collect reads the scores back.
- **Where a version's files are.** From the training job that `MODEL#.jobArn` names (`DescribeTrainingJob`): the
  candidate's own `out` folder (`<out>/model/trees.json`, `<out>/model/calibrator.json`), which no later run writes,
  the run's export manifest (`sagemaker/<family>/<run>/target/manifest.json`: features and frequency codes), the
  model archive and the family role. The request goes to `executions/<run>/score/serve-request.json`.
- **Serve job (`jobs/src/ceap_jobs/serve/batch.py`).** A column label rebuilds the rows with `build_features` and
  the manifest's codes (`apply_codes`); an event label with `build_scoring`, as practice scores. Trees are scored by
  `serve/trees.py`, a numpy copy of the Go scorer's walk (float32 compares, the default side for a missing value,
  float32 leaf sums), and calibrated by `np.interp`. A multi-class trees file is refused. A `finetune` network writes
  its text columns, joined with a newline as `deep/infer.py` joins them, as one `text` field per JSON line under `sagemaker/<family>/serve/<run>/in/`, runs one CPU Batch Transform
  (`huggingface-inference-cpu`, which holds the `transformers` that `inference.py` imports, as no job reaches the internet; `ml.m5.xlarge`, network isolation, private subnets, the family role) and reads the
  calibrated scores back. Scores go to `ds_<family>__serve_<recipe>` partitioned by `model_version`.
- **Serving copy (`endpoints.EnsureServingCopy`).** The image's model server reads a `manifest.json` at the model root
  as its own and stops, and the training archive holds one. So a network is served from a copy of its archive,
  `sagemaker/<family>/serving/<recipe>/v<N>/model.tar.gz` (the family role's own prefix), with that file kept as
  `ceap-manifest.json`; `inference.py` then reads its one `text` field. The copy is compressed because Batch Transform
  refuses an uncompressed `ModelDataSource`. It streams the archive through in 32 MB parts, refuses a path outside the
  archive, and writes `.ceap-complete` last, so a cut-off copy is made again. The serve swap and the endpoints Lambda
  both make it, once.
- **What the event lane reads.** `models/<recipe>/<version>/serving.json` (shape 1: features, the source column of
  each `r_`, each `c_` column with its type and codes, the time column, the history key, amounts, distinct columns
  and windows, the calibrator, the trees key or the endpoint, and the online partition key), the trees under
  `models/<recipe>/<version>/sagemaker/`, and online items `FEATURES#recipe:<recipe>@<version>`: `ROW#<entity key>` with
  one scored row's stored features (written only when a feature is stored, as an event label's are; `storedBy`
  is `entity` in the serving file) and `HIST#<key>` with the history key's rows within 90 days of its newest row (at most
  1,000, newest kept) and the newest time before them. Items expire after 35 days. `parity.jsonl` holds 200 scored
  rows with their source record for the batch against event check.
- **Event step (`services/internal/models/recipefeatures`).** `Spec.Build` makes the row from the event record as
  Spark does: `r_` casts to double, `c_` is the code of the value as Spark's cast to string writes it for the
  column's type (0 when unknown or null), `t_hour` and `t_weekday` in UTC, `h_` windows from `t - d days` to one
  second before `t`, `h_days_since_prev` from the newest earlier row, `e_` from Titan Text Embeddings V2 on the
  masked text, and stored features from the `ROW#` item of the row the record names: its `entityKey` field, else the
  values of the serving file's `entityColumns` (the data's own key columns, each cast to text as Spark does and
  joined by `|`). A version with stored features refuses (`ErrNotServable`) an event that names no row this way, an
  entity batch did not score, and a serving file without `storedBy: entity`. `Server.Serve` scores trees with the registry's Go scorer and
  the calibrator, or calls the endpoint. `recipeevents/lane.go` calls it only for `backend = sagemaker`; an event
  with `check: true` (self-checks only, never the API) scores and stores nothing.
- **Version guard.** The serving file must name the live recipe and version, and a tree file's features must equal
  the serving file's. An endpoint's reply names its production variant `v<N>`. Any difference refuses the event with
  both versions in words (`ErrMismatch`), counts it as `not_served` and forgets its dedup mark.
- **Endpoints (`services/internal/models/endpoints`, `services/cmd/endpoints`, `infra/lib/endpoints.ts`).** The
  Lambda `ceap-<stage>-endpoints` runs after a move (`mr.EndpointsAfterMove`), every 15 minutes and at 00:01 UTC.
  An endpoint exists while the live champion is a SageMaker network and the score block's `serving` is `online`.
  Create: reserve the day's hours at the gate (kind `endpoint`, held against the stage compute budget, so the
  `RESERVE#` item reads kind `compute`; record `RECIPE#<id>` / `ENDPOINT#COST`), then a model, three alarms and a
  config of `ml.m5.large`, all tagged `ceap:recipe` and `ceap:model-version`. Update:
  blue/green (`ALL_AT_ONCE`, 300 s bake) when the quota left holds the fleet again, else rolling one instance at a
  time; `AutoRollbackConfiguration` names the new version's alarms (`Invocation5XXErrors` sum 5 in a minute,
  `ModelLatency` p99 2 s and `OverheadLatency` p99 1 s over three minutes). A rolled-back version is recorded and
  tried again after 30 minutes. In service: scaling 1 to the smaller of 4 and the quota left, by invocations per
  instance; older configs, models and alarms deleted. No live model or no online serving: the endpoint, its scaling
  target, configs, models and alarms are deleted and its reservation settled at the hours used. Each check also
  lists, reading every page, every config, model and alarm whose name starts `ceap-<stage>-` and that has a `ceap:recipe` tag, and, for
  each tagged recipe with no live model, deletes all of them by name, whatever the rest of the name (a tagged
  resource without the prefix is left alone); then it deregisters scaling targets of endpoints that are
  gone. The move hook runs even when the move record or the champion read copy fails to write; the API then answers
  with the stored move and logs the failed write. The check then repairs the read copies (`RepairReadCopies`, one
  scan): a live champion whose `MODEL#<ref>` / `CHAMPION` is missing or on another version gets it written, and a
  copy a recipe wrote (`recipeCopy`) for a ref no live champion holds is deleted. Each step of the check runs
  whatever another step does, and inside a clear or a sweep each list and each delete runs whatever another does;
  a failure is logged and returned with the rest. The record is `RECIPE#<id>` /
  `ENDPOINT`.

#### Registry and health (lane R)

Built and live on dev (task 51r in [tasks](../.kiro/specs/51-learn-from-any-kind-of-data/tasks.md)): the move hook,
the daily schedule and the lineage write at accept are wired. A customer app's SageMaker winner gets a package too: the sync may read model archives under `app-runs/`. A version whose model archive SageMaker cannot read (deleted after its job, for one) is listed as skipped with why, and the check goes on. Only a version that wins its judge step gets a package;
a version that fails its gate names no winner, so it gets none.

- **Model packages.** `services/cmd/registrysync` mirrors CEAP's model versions into SageMaker model packages, one
  group per recipe (`ceap-<stage>-<recipeId>`, cut with a hash of the id past SageMaker's 63 characters).
  `MODEL#` and `LIVE` stay the truth: the live champion's package is `Approved`, a version that failed its gate
  `Rejected`, every other version `PendingManualApproval`. A package exists for every SageMaker-served version, one
  that records a `model.tar.gz` and its serving image, read from its training job (`DescribeTrainingJob`) when the
  version records only the job; any other version is listed as skipped with why. A version a judge step picked records
  how it was made from that step's output (the winner's learner, backend and job, the card, the split), read in one
  place (`modelrecipe/trainout.go`); a train output with its own made record keeps it.
  The logic is `modelrecipe/packages.go`; the function talks to SageMaker's JSON API, signed with its role.
- **Only writer of approval.** Each approval the sync writes leaves a mark with the state it set, in the package's
  metadata (`ceapApproval`), since SageMaker keeps an approval description only when the status changes. A package
  whose approval differs from that mark was changed elsewhere: the next check sets it back and records it on the
  family's Quality tab as a "Model registry" page check, kept a week past the last check that found one. A revert is
  recorded even when a later update of the same check fails. A SageMaker call that is throttled, gets a server error
  or gets no answer is tried up to 4 times, about 1, 2 and 4 seconds apart with jitter.
- **Version to package.** When the sync makes or finds a version's package it writes the package ARN once on the
  version's `MODEL#` record (`packageArn`, the one field a stored version gains later), so the version's lineage and
  its model page name the package. A link that fails is reported and does not stop the approvals of that check.
- **When it runs.** After each stored move, the post-move hook invokes the function without waiting; a failed hook
  never undoes the move. A daily rule (03:30 UTC) runs every recipe with a package group. The function reserves no
  concurrency, which a new account with a Lambda limit of 10 cannot grant, so two runs can overlap: each package
  create carries a client token from its group, version and state, so it is made once, and a group another run just
  made counts as made.
  `infra/lib/registry-sync.ts` holds the function, its role (packages of the stage prefix only, no delete) and the
  rule.
- **Lineage both ways.** `RecordLineage` (`modelrecipe/lineage.go`) files each trained version under
  `LINEAGE#<table>#<dataVersion>` / `<ref>#<modelVersion>`, so `GET /families/{id}/data-lineage` lists a data version's models (the read takes the whole partition: the store's query sends no `begins_with` when the prefix is empty, which DynamoDB refuses, and the test fake refuses it too); the version's own
  `MODEL#` fields give its data version, snapshot, manifest, code and job. A version whose training recorded no
  data version (today's Glue train records none) takes the one its run's data block read, so every backend's models
  are listed; with neither, it reads "not recorded" and the log says why.
- **Health.** The recipe monitor block writes `HEALTH#<ref>` / `T#<dataVersion>`, the key the monitor job writes,
  with the score drift and the embed job's `embedding_share` items (lane E's `drift.json`, named by the score output's
  `embeddingDrift` key) for each non-tabular input. The state follows the monitor job's rules: too few rows is not
  monitored, a flag held two data versions in a row needs attention, a new flag is watched. The data version is the one the scores
  name, or the newest stored version of the recipe's table when they name none.
- **Models page.** The `ModelView` builder reads the live version's `card.json` first, then its `MODEL#` lineage,
  then the judge and run outputs. From the card it copies the verdict, the chart and any further charts with their
  recorded data (curves, forecasts, segments, a confusion table, saliency images, video clips), drivers, examples,
  lineage, how the version was made, its candidates, gate and cost. A chart of any kind reaches the page only with
  recorded data behind it; one without is named in `absent` with why, and AX's page check counts the points of every
  kind. A recipe model's health line comes from its `HEALTH#` records; with none, it says why: the last score run
  failed and its reason, or no score run has run yet. The Models list reads the recipes of every family the caller
  can read (the learned index and every dataset), so a live recipe model is listed whether or not its family has a
  learned outcome.

#### Customer SageMaker apps (lane A)

A block app may name SageMaker instead of Glue (Requirement 11). Two runtimes:

- `sagemaker` fills the train block with the owner's image, pinned by digest, on a CPU instance. It is one more
  candidate judged by the same gate. `runAppSageMaker` (`services/cmd/blockrun/apps_sagemaker.go`) reconciles the
  install's role, copies each exported window into `app-runs/<install>/<run>/<candidate>/input/<channel>/` and
  returns the CreateTrainingJob request. `CheckAppJob` refuses a request with no network isolation, a VPC, another
  role, a channel or output outside the install's prefix, no data key, or a GPU instance.
- `sagemaker-endpoint` fills the score block with an endpoint the owner runs in the same account and tags
  `ceap-app`. `endpointHandler` (`apps_endpoint.go`) sends the block's hashed copy, makes a contract call on the
  first 5 rows, and writes the reply where a Glue app writes its output, so the score check, the holdout trial and
  promote apply unchanged. The contract call lives in `services/internal/platform/app/endpointcall`; the
  upload and every recipe save (create or propose) run it on 5 probe rows before they store the app
  (`platform/api/apps_endpoint_check.go`), and refuse with the reason. `runAppEndpoint` runs it by hand. Endpoint
  names compare without case, and IAM denies `InvokeEndpoint` on `endpoint/ceap-*`. CEAP never creates, updates or deletes an app's endpoint.

One role per install (`role/ceap/<stage>/app/<app>-<hash12>`, the hash of the family and the bundle SHA-256), made at run time by blockrun under the boundary
`ceap-<stage>-app-boundary` (`infra/lib/app-roles.ts`). The role reads and writes only its own install's prefix,
uses the data key only through S3 on this bucket (`kms:ViaService`, and `kms:EncryptionContext:aws:s3:arn` naming the bucket, since S3 Bucket Keys hide the object), and pulls only its own image's
repository. The recipe machines deny `sagemaker:CreateTrainingJob` on `ceap-<stage>-app-*` when
`sagemaker:NetworkIsolation` is false or absent.

#### Self-checks (lane Q)

Lane Q fills this.

#### Web pages (lane W, built 2026-12-25)

- **Pages.** Columns and checks reads `inputKind` from the column profile (`DatasetColumns.tsx`); the recipe page reads
  `RecipeDetail.backend` for the rule, split, candidates and winner (`RecipePage.tsx`); Settings > Compute reads
  `GET /settings/compute` (`SettingsPage.tsx`). None adds a route, so the MCP tool tables do not change.
- **Model page charts.** `ModelViewPage.tsx` keys its chart switch on `ModelViewChart.kind` and draws `confusion`,
  `saliency` and `clip_frames` with `web/src/components/charts/{Confusion,Saliency,ClipFrames}.tsx` beside AX's
  gains, forecast and segments charts, plus any extra charts in `ModelView.charts`. The charts are plain HTML and CSS
  (no chart library), so they read with a screen reader as tables, images with alt text and lists.
- **Absent parts.** Each page part names what is not recorded and why, from a missing field and never from a
  dataset name: a profile with no `inputKind`, a trained recipe with no `backend`, and a chart with no points.
  The Go check `chartPoints` and the card copy in `applyCard` are lane R's, after the schema adds the chart fields.
- **Images.** The web stack's content security policy allows images from the site itself and `data:` URIs only, so a
  card's thumbnails and heat maps must arrive as `data:` URIs or through the site's own origin; a signed S3 URL is
  blocked by the browser.
- **Fixture cards.** `web/src/components/charts/fixtures.ts` holds one card per new chart kind. The unit tests and
  `web/e2e/dev.kinds.spec.ts` (on a live stage, with the model view answer replaced by each fixture) draw them, so the
  pages are checked before lanes J and R record real cards.

#### CEAP proposes its own recipes (recipe filer, built 2026-12-25)

- **Rule.** Every family CEAP understood gets recipe version 1 for each model its own reading supports, filed as a
  proposal: no live pointer, no run, nothing sent. Only a person makes one live. A family that already has a recipe,
  from a person, a prompt, an app, the migration or an earlier filing, is never touched.
- **What it files.** `(*Server).proposals` (`platform/api/recipes_filer.go`) builds each candidate from what CEAP read,
  never from a dataset name: each outcome `brain.PlanOutcomes` says the family can learn (`FromPlanOutcome`), each label
  column with enough positives (`brain.LabelSpec`, `FromBrainSpec`), and each finder whose newest run on the family's
  story table succeeded and passed its judge (`modelrecipe.FinderRecipe`). A finder recipe's unit is the zone-hour when
  `cube.BuildPlan` reads that table as trips between places, else the whole dataset (`modelrecipe.FinderUnit`); a group
  finder on other data groups the first person, order or trip unit CEAP's reading names whose key is in the table
  (`entityUnit`), a trip forecast counts rides per zone-hour, and a proposal that scores units gets a `top_n` select of a
  tenth of its table's rows, at most 10,000. The migration's `zoneTables` list stays the migration's own record of the
  old account. Each candidate goes through the
  same save checks as a person's recipe (`checkRecipe`, `RunProblems`), is stored with `madeBy: CEAP`,
  `madeHow: filer`, and its block versions are stored. A refused candidate is kept with its reason.
- **When.** The `ceap-<stage>-recipe-filer` schedule sends `{"fileRecipes":"hourly"}` to the API function every hour,
  with 3 retries that Scheduler spaces out, so a throttled invoke (the account allows 10 concurrent Lambda runs) is
  tried again; nothing reserves concurrency. The moment a version is first understood (`closeUnderstood`), the same
  filer runs on that family in the same call.
- **Once only.** A run claims a family with one conditional write (`RECIPES#<family>/FILER`, `ClaimFiling`): it wins only
  when no filing exists, the last finished filing read other data versions, or an unfinished one's 15-minute lease ran
  out. It reads the recipe list again after the claim. Recipe ids are fixed per outcome and family, and version 1 is a
  conditional put, so two runs never store a second version 1. The filing names the filer's rules (`filerRules`) beside
  the data versions, so a family that got nothing is tried again when the rules or its data change.
- **Approve.** The recipe list shows proposals under "Proposed by CEAP" with when and why, and an Approve button. Approve
  is `POST .../accept {"recipeVersion":1}` and then, for any purpose that trains, `POST .../runs {"flow":"train"}`; a
  finder that only finds (anomaly, changes) runs on its next data version. Accept makes zone-hour pairs only for a
  recipe that selects and sends; one that only finds holds nothing back, so it needs no guidance window. The filer does not propose a zone-hour
  recipe that selects while its family has no guidance window, since Accept would refuse it (`acceptRefusal`). Through the API a customer makes the same
  two calls.
- **Self-check.** The Quality page of a family understood more than two hours ago (`FilerWindow`) with no listed recipe
  shows the issue `recipes-unfiled`, fixed by CEAP, with the filer's own reason: it never ran, it did not finish, or the
  save checks refused every proposal (each named).

#### A recipe that saves runs (recipe check, built 2026-12-25)

- **One list of run checks.** `modelrecipe.RunProblems` (`runnable.go`) is every check a run makes on the recipe's own
  shape: each block CEAP does not own is a stored block version that writes its block's contract (the chain check),
  the recipe compiles (the data block), and a column outcome names a time column and real column names, with no
  leakage column as a feature (`brain.Spec.CheckShape`, the same checks the frozen Glue target step makes in
  `check_spec`). The save adds that a column outcome's columns are in its table (`brain.Spec.Check`).
- **One answer.** A save runs every check kind in one pass and returns every problem at once, each once: the save
  rules, number ranges, columns and their types, required settings, data versions, the run's own checks and app
  problems. `TestOneSaveAnswerListsEveryKindOfProblem` fails when any kind waits for another.
- **Columns and required settings, from the settings types.** Every field of every block's settings type carries a
  `col` tag that says how the save checks it: `key`, `time`, `number` or `any` for a field that names columns, `rule`
  or `group` for columns checked by their rule checks, `nested` for a struct or list whose own fields are tagged, `-`
  for a field that names no column, and `need` for a required field. A number field carries `min` (and `max` where it has one), so a setting out of
  its range, such as `horizonDays: -7`, is refused ("must be at least 1; it is -7"); the meta-test fails on a number
  field with no `min` tag. `modelrecipe.ColumnProblems` walks the decoded
  settings at any depth and checks each named column against the family's profile: it is in its table (the block's
  `table` setting, else the recipe's) and has the type its role needs (a `time` is a date or time column, a `number`
  is a number column), and each `need` field is set, naming the field (`blocks.filter.settings.rules[0].rule: is
  required`). `TestEverySettingABlockReadsHasAColumnRole` fails when a settings field has no `col` tag, so a new block
  field cannot skip the check. A column label must also name a key column (`brain.Spec.CheckShape`). A code block's
  settings are its app's, and a table the profile does not know (a derived table) is left to the run. Shortcut: a
  key is checked to exist, not to be unique, since the jobs group rows by it.
- **Pinned data versions.** `modelrecipe.Pins` lists each data version a block reads by number: the data block's table
  and its plan's tables, the target's label table and a custom outcome's table. `PinProblems` refuses a pin that is not
  the table's current data version, as the dataset store records it (`DATASET#<table>` `VERSION#`, the record the data
  block reads), in words such as "the target block reads fin_loan version 1, and the current data version of fin_loan
  is 2; set version 2". The Glue jobs read exactly the pinned version, and an older one may no longer be readable. Save
  and the recipe check run it on every recipe; the run's start check runs it on train runs only, since a score run of a
  live model reads the version that model was trained on. An event label's plan is CEAP's, not the owner's, so a save
  writes the family's plan at its tables' current versions instead of refusing it.
- **Who runs it.** Every save path (`POST /families/{id}/recipes` from JSON or a prompt, and a block proposal from
  settings or a prompt) runs it and refuses with the reason in words. The recipe check (`checks` on the recipe list and
  page) runs it on the newest stored version and says "Its next run would be refused: ...". A run's own start check
  runs the chain check and `ShapeProblems`, so a stored recipe in that state is refused before any spend, in words.
- **Blocks are stored on save.** A save stores every non-default block version it names (`BLOCK#<block>#<n>`), so its
  run's chain check finds them. Before this, a recipe made from a prompt or from JSON with a `prompt` or `code` block
  saved but its train run was refused ("version 1 is not stored"); the next save of such a recipe stores its blocks.
- **Event labels keep their plan.** An event label (repurchase, custom) compiles with the family's plan on save, and
  the save now keeps that plan in the data block, since the run compiles the recipe with no family at hand.
- **Only CEAP's words reach the owner.** A failure reaches a run, its blocks, the API and the web app only when it
  carries a mark only CEAP's code writes: `permanent:` (a Go block's worded error), `BlockError:` (a Python job's
  worded error) or `refused:` (the run's own refusals; older stored refusals are matched by their opening words).
  Anything else, whatever its shape (a Python, Java, py4j or Go SDK error, a shell exit code, any other text), reads
  "A step stopped on an error CEAP did not expect while it <step>, so the run failed ..." (`plain.UnexpectedWords`),
  and an access denial in any layer's words reads "CEAP could not read <table> version <n>, which the <block> step
  reads: access to it was denied ..." (`plain.DeniedWords`; the table's version is named when the block pins one). The raw text goes to the stage's log first, as the bullet "The raw text is in the
  stage's log first" below says (`runner.Handle` and `logRaw`, "recipe block failed; the owner reads it in words"). `plain.Failure` applies the same rule when a
  stored run is read, so rows written before the rule read in words with no stored row edited. `plain.Scrub`, run by
  `plain.Text` on every shown line and on save problems, takes out SDK response dumps, ARNs, account ids, request
  ids, file paths, S3 object keys and stored file names, store keys and Go decoder errors (`invalid character ...`,
  `unexpected end of JSON input`, read as "it is not valid JSON") even from CEAP's own words. A failed candidate's Step Functions
  cause (a SageMaker or Lambda error dump) is worded by `failure_words` in `blocks/judge_step.py` before the candidate
  row, the card and the judge sentence are written, and an endpoint call that fails at save or upload says why in
  words (`endpointcall.callWords`), with the AWS text in the log.
- **The raw text is in the stage's log first.** Wherever CEAP words or scrubs an error for the owner, it writes the
  full raw error to the stage's log once before, so "the stage's logs have the details" is true. `runner.Handle`
  logs every block error whose owner words were scrubbed or chosen by CEAP ("recipe block failed; the owner reads it
  in words", with recipe, run, flow, block, op and the raw text; `BlockPermanent.RawText` is its `Cause` or its
  words before the scrub), which covers `collect`, the main-input read, `classify`'s unexpected errors and every
  other runner op. The finish step logs a Step Functions cause only when it is really raw ("recipe run failed on a raw
  error", with the block that stopped); a cause already in CEAP's clean words, which `Handle` logged when the block
  op failed, gives no second line (`TestCleanWordsAtFinishAreNotLoggedAsRaw`). `writeError` logs a 4xx whose message the read rule rewords ("request refused; the reply
  reads it in words"), and 5xx as before. The endpoint call and the judge job log their raw text the same way.
  `TestEveryScrubbedBlockErrorIsLoggedRawFirst`, `TestARunFailureTheOwnerReadsInWordsIsLoggedRawWithItsBlock` and
  `TestARefusalTheReplyScrubsIsLoggedRawFirst` fail when any of these log lines is removed. Text stored before this
  rule keeps its raw form in its own record (the run row or the S3 output), which the read rule scrubs on the way out.
- **CEAP's words and the error under them travel apart.** A failure carries CEAP's sentence and the text under it in
  separate fields, in Go (`runner.Stopped(words, err)`, `CauseWords`, `RunRefused.Cause`) and in Python
  (`BlockError(words, cause)`, written as `error.words` and `error.cause` in the envelope). The cause goes to a log
  once, with the run, block and op; the block output route drops it. An access denial in any wording reads as the
  access sentence.
- **Owner words pass one guard (`plain.Guard`).** Every failure's words are checked where the runner stores them
  (`Worded` for a run's error, `ownerWords` for a failed block's sentence, Go or Python) and where the API returns
  them (`plain.Failure`, the block output route). The guard splits the words at `: `, `; `, `. ` and `, ` and
  checks each fragment against CEAP's sentence catalogue: every string literal, constant and format string CEAP's Go
  and Python code holds, a slot taking only a few bounded tokens (ids, names, numbers, quoted values, or words of
  CEAP's own sentences). Words that do not match become CEAP's generic sentence for the step, and the original goes
  to the step's log once. The catalogue is `plain/catalogue_go.txt` and `plain/catalogue_py.txt`; a Go test and
  `scripts/sentence_catalogue.py --check` fail when either is not current. **What the guard guarantees:** no text
  that is not built from CEAP's own sentences reaches an owner. **What it does not:** an error whose text happens to
  be made only of CEAP's words and ids could pass a slot, and a new sentence that skips the catalogue update reads
  as the generic sentence until it is added.
- **A behavioural leak test proves the split, not the shape of the code.** Go
  (`TestNoErrorOrReplyTextEverReachesOwnerWords`, runner): every method of every client interface the runner reads
  (DynamoDB, S3, secrets, metrics, read by reflection) and every block handler's Run and Collect fails in turn, on
  each call a clean run makes, with an error that carries a marker, and S3 also as a reply that carries it; the test
  drives every fixture's train, score and Accept runs, with their approvals and resumes, through start, prepare, run,
  collect, park and finish, and fails when the marker is in the words any failure built, in what the guard heard, or
  in any stored run error or block sentence, or when a failure held it and no log line did. Python (`test_leak.py`):
  each fake a block driver installs fails in turn as an error and as a reply that is the marker throughout, and every
  block handler runs with every boto3 client poisoned; the envelope's words and sentence may never hold the marker,
  and exactly one log line holds it when the cause does. **What the leak tests guarantee:** no failure path the fakes
  can reach puts a reply's or an error's text into owner words. **What they do not:** a path no fake reaches is not
  driven. The old name-based scans (`TestNoCallSitePutsAnErrorsTextIntoOwnerWords`,
  `test_no_block_error_words_hold_a_reply`) stay as a lint for the common shapes only; they do not catch helpers,
  field copies or later assignments.
- **Owner words are an allowlist.** `plain.Scrub` (and so `plain.Text`, `plain.Failure` and every reply's owner
  fields) keeps only words CEAP wrote. It first strips CEAP's marks (`permanent: `, `BlockError: `, `refused: `), then
  every non-word character at the start, then turns store keys, decoder text and stored file names into CEAP's words.
  It then reads the line as sentences (`; `) of clauses (`: `), split only where no bracket, brace or parenthesis is
  open (`allowOwn`). In each sentence it keeps the clauses up to the first one CEAP did not write. That clause and the
  rest of the sentence, whatever their shape, become CEAP's plain cause by kind (`sdkWords`: "AWS asked CEAP to slow
  down", "access was denied", "something it needs was not found", SageMaker's install role, a quota, or "an error
  CEAP did not expect; the stage's logs have it"). A later sentence that opens on such text is dropped. A clause is
  CEAP's own words when it holds none of `{ } [ ] & # $ \ | ~ ^` (data, map, struct, pointer and shell forms), no SDK
  or runtime error text (an exception or error class, the SDKs' service and status fields, botocore's "An error
  occurred (", a traceback, py4j, `[Errno n]`), no JSON key, and no runtime form (a hex address, a Go type print, `exit
  status n`, Glue's "Command failed with exit code", a signal, a panic). CEAP's `{{placeholder}}` names and quoted
  values are its own. Last, ARNs, S3 URLs, request and host ids, account ids and absolute paths are replaced. So
  "permanent: the job failed: &{Code:500 Msg:boom}" reads "the job failed: an error CEAP did not expect; the stage's
  logs have it", and `permanent: {"Error":"x"}` reads as that cause alone. A `permanent: `-marked sentence with no
  wrapped error reads as written. `TestOnlyCEAPsOwnWordsReachTheOwner` feeds a short JSON object, a Go map, a struct
  print, a pointer print, a list and a marked dump, alone, marked and after CEAP's words, through `Failure`, `Scrub`
  and `Text`. `TestAMarkedCEAPSentenceWithNoWrappedErrorReachesTheOwnerUnchanged` holds the mark. The endpoint check
  states the reply shape in words, not as a JSON sample. A failed finder run (`recipes_finder_runs.go`), whose reason
  is the Step Functions cause the understanding machine stored, goes through `plain.Failure` like every other run
  failure. The finish step's raw log line holds the whole Step Functions cause (`cause`).
- **The digits of a name stay whole.** `plain.Text` groups thousands, words ISO dates, turns snake_case keys into
  words and replaces account ids only where the number, date or key stands alone (`standalone`, `inName`). A match
  touching a letter, digit, `_`, `-`, `/`, `#`, `@` or `=`, or a `.` or `:` that runs on into a name, is part of an
  id, ARN, job, run or log name and is left as it is; a snake_case word with digits is a name, not a key. So
  "ceap-dev-r-01MAQZ3PMJ4T2641J29HCAEVBV-xgboost-sagemaker" and "jr_0123456789abcdef1234567" reach the owner
  unchanged, and "1234567 rows" still reads "1,234,567 rows".
- **CEAP's earlier sentences stay its own.** Run records written before CEAP marked its stop sentences hold them
  unmarked. `ownedLines` lists them for any stored record: the stop, time-limit and flow-failure sentences ("This run
  was stopped before it finished..."), "resumed as r-...", and the old expiry text, which `earlierWords` reads as
  today's "No one approved this run in 7 days, so it expired.". Each matches only from the start of the line, and
  the expiry text only whole, so raw text after it still reads as raw.
- **A plain subject always.** `plain.Scrub` turns store keys into their subject (`RECIPE#x/VERSION#000099` reads
  "recipe x version 99", a block key "version n of the b block of recipe x", any other key "a stored record"), drops
  any non-word character left at the start (a line that opens on a quoted value with its closing quote keeps it), and never leaves an owner line empty ("the step could not finish; the stage's logs
  have the details"). An empty field stays empty. `TestNoOwnerMessageIsLeftWithoutASubject` fails on any owner
  message that is empty or opens on punctuation after the scrub; `TestADumpIsNeverAnOwnerLine` fails when the
  empty-message fallback is removed (`Scrub("RequestId: 1A2B3C")` would read ""), and
  `TestALineOpeningOnAnyNonWordCharacterGetsItsSubject` when the trim narrows.
- **Checked before a run starts.** A request body field whose generated enum type does not hold the value (a `flow`
  of `nosuchflow`) is a 400 that names the field, on every route (`badEnum` beside the required-field check in
  `api/required.go`). A run, experiment, accept or rollback that names a recipe version the recipe does not have is a
  400 ("recipe x has no version 99", `versionExists`) before anything starts or moves.
  `TestARunThatCannotStartIsRefusedBeforeItStarts` covers both.
- **One read rule for every reply.** `withOwnerWords` wraps the whole API handler, so every JSON reply of every route,
  including routes added later, passes through it (`TestTheHandlerAppliesTheReadRuleToAReplyNoHandlerScrubbed` fails
  when `NewHandler` stops wrapping): the fields that carry the owner's words (`reason`, `sentence`,
  `words`, `error`, `why`, `message`, `note`, `failure`, `cause`, `detail`, at any depth) go through `plain.Scrub`.
  That covers `GET .../runs/{runId}/blocks/{block}`, which returns a stored block output (candidate reasons, judge
  sentences, `data.sentence`), and error replies such as a 404 that names a store key. `plain.Scrub` rewords, in a
  line of CEAP's words, the clause that holds SDK or runtime text (an exception or error class name, the SDKs'
  `(Service: ...)`, `Error Code:`, `operation error`, `api error`, an AWS error code such as `NoSuchKey`,
  `AccessDenied` or `ResourceLimitExceeded`, botocore's `An error occurred (`, a traceback, py4j, `[Errno n]`) by its
  kind, with SageMaker's "Could not assume role" naming the app whose install role it is: "AWS asked CEAP to slow down", "access was denied", "something it needs was not
  found", or "an error CEAP did not expect". CEAP's words before the clause stay, so "own-fit on sagemaker: Rate
  exceeded (Service: AmazonSageMaker ...)" reads "own-fit on sagemaker: AWS asked CEAP to slow down, so it can run
  again later". A Go block's worded error is scrubbed where it is worded (`BlockPermanent.Error`), on every path that returns it,
  `collect` and the main-input read included, so a marked message that wraps an AWS
  call's error (`the block job wrote no output: <S3 error>`) is stored in words too.

#### Proofs (lane P)

Lane P fills this.

## 6. API and MCP

<picture><source media="(max-width: 700px)" srcset="figures/api-mcp-narrow.svg"><img src="figures/api-mcp.svg" alt="API and MCP: two doors to the same service"></picture>

- **The REST API is the contract.** It covers uploads, programs, runs,
  approvals, answers and webhooks. OpenAPI 3.1 is the source, and the Go
  server code is generated with `oapi-codegen`.
- **The MCP server is a thin adapter.** Its tools come from tagged API
  operations: `explain_dataset`, `list_gaps`, `draft_program`, `preview_actions`,
  `explain_action`, `get_readout`, `list_findings`, `list_data_needs` and the data home reads
  (`data_home`, `list_products`, `dataset_customers`, `list_actions`,
  `status_columns`) and the brief reads (`read_brief`, `list_claims`,
  `list_proposals`) and the pipeline read (`get_pipeline`) and the unit reads (`list_units`, `get_unit`). Read tools are open. Tools that execute
  actions need an approval token.
- **An operations agent only proposes (milestone 24).** When a run fails,
  the Lambda `ceap-<stage>-agent` reads the run, program, dataset and apps
  in process with the same read handlers (`get_run`, `list_runs` and the
  MCP read tools) through a Bedrock Converse tool-use loop, then calls
  `propose_change`, which only stores a proposal. Routes: `GET /proposals`,
  `POST /proposals/{itemId}/decision`, `GET` and `PUT /agent`. Limits: 20
  tool calls, 2 minutes, $0.25 a day per stage; off by default.
- **CEAP is also an MCP client.** A Route or Fix action can call a tool on another MCP
  server, such as GitHub `create_issue`, with no custom connector code.

### Ask in your own words (milestone 47, built)

<picture><source media="(max-width: 700px)" srcset="figures/ask-47-narrow.svg"><img src="figures/ask-47.svg" alt="Built in milestone 47: ask CEAP in your own words"></picture>

- **What it does.** A person or an agent asks one free-text question
  about a family through `POST /families/{id}/asks`, tagged
  `x-mcp-tool: ask_ceap`, so the MCP server lists it with no extra code.
  A long run answers "running", and `GET /families/{id}/asks/{askId}`
  reads it later. A new Athena run needs the `analyse` right; a `read`
  caller gets earlier answers only.
- **What the knowledge base holds.** "The knowledge base holds only
  CEAP's understanding, never raw rows." One Bedrock knowledge base per
  stage, on S3 Vectors: column meanings, keys, personal-data flags,
  stories, findings and "not collected" notes, questions and answers
  with their SQL, proposals, outside sources and model cards. Each
  entry carries its dataset, the datasets its numbers came from, and
  its data version. A refresh starts when question mining ends, as a
  background event of the API Lambda, and reads stored records only.
- **Where the numbers come from.** The model picks a typed query plan:
  a cube table and one of its grains, cube measures (rows, sums, means,
  shares, quantiles from digests), and at most one lookup join (zones
  today; weather and holidays are refused), or a base table with
  count, sum, avg, min, max or a percentile. A base-table plan runs
  through the heavy query runner. Code checks it (no hidden, key or personal
  columns, at least 20 rows a group, at most 100 rows), renders the SQL
  and runs it in Athena under a new `athena` budget kind. Code writes
  every number phrase; the model writes only the words around them.
  The answer shows "CEAP read this as: ...", the number, the strength
  label, the SQL and the data date. An earlier answer with the same
  plan, version, cube build, clean rules and sources is reused.
- **Questions about the data itself.** A question about what the data
  is, covers, means or can be used for, such as "which city is this?",
  has no number to compute. The plan model reads it as `describe`, and
  only then CEAP answers from a line it wrote: a line of the family's
  brief, a stored column meaning, or a knowledge base entry that
  retrieve kept for the caller's datasets. The answer quotes that line
  in `sources` (kind, quote, link), and the link is a CEAP page such as
  `/data/<family>/brief`. Code checks the reply: the quote must stand in
  its source letter for letter, a name in the answer must be in the
  source or the question, a number must come from a source whose numbers
  code computed on the current version and must show in the quote, and
  a number spelled in words is refused. A question the plan model plans
  or declines never gets a descriptive answer, so number questions keep
  the checked Athena path. CEAP keeps each descriptive answer, given or
  refused, with its source text, and its Quality page lists one whose
  quote is not in its source as CEAP's own issue to fix.
- **Why not Bedrock's own text-to-SQL.** It runs on Amazon Redshift
  only, not Athena, and it writes SQL over raw tables.
- **Proof.** On dev, 130 test asks over six datasets, 3 phrasings by 3 runs (1,170 runs), gave 0 confident wrong answers; 57 of the 918 runs that have a true answer were declined or asked to clarify (6.2%). A free ask took 2.0 s at the median and 3.7 s at p95, and cost about 0.008 USD. The frozen set of 60 asks waits for the owner's
  reviewer. See `.kiro/specs/47-ask-ceap-in-your-own-words/`.

### The written brief (milestone 49, planned)

The Summary opens with CEAP's brief: Analysed, Learnt (3 items), Built,
Runs on its own, Cost and Suggests (3 actions), at most 260 visible
words with a budget per section. It replaces the subtitle, the
headline tiles, Suggested actions and What CEAP learned, so the Summary
stays within 475 words.

- **Composer** (`understand/writeup`): picks facts from the 46a story,
  the 46b answers, the 48 findings, the models and the practice checks;
  code writes every number phrase with its direction; Bedrock (Haiku
  4.5) writes only the linking words with placeholders, and checks on
  the rendered text (`CheckClaims`, `doubleSign`, keep-words, ids,
  cause and fee words) refuse the rest. Stored per family state (main
  table version and a hash of all table versions).
- **Snapshots and ledger**: the hourly understanding Lambda writes a
  built snapshot (S3 Tables, landing S3, personal tables, S3 Vectors,
  state records) and a runs snapshot (the flows reader, now with
  "Understand with models"). Cost comes from a ledger per family and
  day: Glue from `limitedGlue.Settle`, Athena from `athenarun.Run` with
  the 10 MB minimum, Bedrock from one metered wrapper every caller
  uses, storage from the built snapshot; one Go price table; a monthly
  Cost Explorer check on the `ceap:stage` tag.
- **Domain and playbook**: with column meanings, Bedrock picks a domain
  from a closed list and code checks its cube plan fields; without
  them the domain is "not recognised" and the owner picks.
  `playbook/<domain>.yaml` holds cited practices whose checks are 47
  plans, now with derived measures (fare per minute, mph). Each
  practice shows a pair: in force, agrees, against or not checked; and
  you or not you set it.
- **Actions**: `ask` by place and hour for data with no person key, and
  `price_test`, which is a letter to the price setter when the owner
  does not set the price (no fee policy needed for a letter).

See `.kiro/specs/49-the-written-brief/`.

## 7. Tech stack

| Layer | Choice |
|---|---|
| Languages | **Go** 1.26+ (API, MCP server, action chooser, arbiter, executors, online scorer, CLI); **Python** 3.11 (Glue PySpark jobs, training scripts, data download); **TypeScript** (React GUI, CDK); **SQL** (Athena, Spark SQL); **Rust** optional (online scorer stretch goal) |
| AWS | Lambda, API Gateway HTTP API, Step Functions, EventBridge and Scheduler, Firehose, S3 Tables (Iceberg), Glue, Athena, DynamoDB, Bedrock, Cognito, Secrets Manager, SES, SNS, CloudFront, Budgets |
| Go libraries | aws-sdk-go-v2, aws-lambda-go, oapi-codegen, the official MCP Go SDK, a pure-Go tree-model library for scoring (to be checked) |
| Python libraries | PySpark, XGBoost, scikit-learn, uv, pytest |
| Web | React, Vite, TanStack Query, Vitest |
| Infra and CI | AWS CDK (TypeScript), GitHub Actions, mise for tool versions |

## 8. Repository

**One GitHub repo**, with four build units inside:

```text
ceap/
  services/   Go module: cmd/api, cmd/mcp, cmd/arbiter, cmd/executor, cmd/scorer, cmd/ceap (CLI)
  jobs/       Python uv project: Glue jobs, training, data download
  apps/       app manifests; template apps hold a program spec, SQL and templates
  web/        React GUI (npm workspace)
  infra/      CDK app (npm workspace)
  fixtures/   seeded synthetic test data
  docs/       these docs and figures
```

- **Why one repo:** one change can touch a spec, a job, the API and the GUI,
  and one CI run tests it all.
- **When to split:** only if a program pack gets an outside owner.

## 9. Reliability, AI actions and scale

- **Reliability (milestones 19-21):** each action call has one
  idempotency key (`Idempotency-Key: ceap:<actionId>:<n>`). Each app keeps
  it for 24 hours in its keys table `ceap-<stage>-app-<id>-keys`
  (milestone 19). Each channel has a rate limit, a token bucket in the
  state table (`RATE#<stage>`, milestone 19). A full bucket delays the
  action and never fails it. Long app calls go through SQS with a
  dead-letter queue. Milestone 21 adds X-Ray traces on every Lambda and
  state machine. The API passes its trace to the run and install
  executions. JSON logs carry `traceId`, `runId` and `actionId`, and apps
  get `X-Ceap-Trace`. One dashboard `ceap-<stage>` shows them. Apps get
  contract tests (`appkit/contracttest`). The install state machine
  `ceap-<stage>-install` has an undo step for each step. Details in doc 09.
- **AI actions (milestones 22-25):** grounded Enrich with S3 Vectors and a
  Bedrock text model, one evaluation harness for models, prompts and fill
  methods, an operations agent that only proposes (built in milestone 24:
  failed runs get a proposal on Home that a person accepts or dismisses),
  and online scoring
  with a drift watch. Details in doc 09.
- **Know your data (milestone 27):** after every dataset version CEAP
  profiles it, runs built-in checks, checks the language model proposed and
  a person accepted, and a learned anomaly scan, then proposes the cheapest
  action for each finding. Two default-installed apps, `data-insights` and
  `anomaly-watch`, provide the checks and charts.
- **Training recipe and trust (milestone 38, built):** both training
  paths run six label checks before they train, calibrate chances with
  isotonic regression, gate promotion on a calibration error of at most
  0.05 and save a recipe and bootstrap 95% intervals on every version.
  Details under "The brain" in section 4, datasets and test data, and in
  doc 13, how CEAP learns.
- **Scale and availability (milestone 26):** targets, today's limits,
  behaviour under high load and failure modes are in doc 10, with the
  load tests and game days that prove them.

## 10. Plan

**Total: about 78-104 focused days**, tests included, in 27 milestones with
3 gates. The milestones, their dependencies and the test plan are in doc 04,
implementation plan, and each milestone has its spec in `.kiro/specs/`.

**Risks:**

- **Scope grows.** Only Ask and Auto-fill before Gate A; Fix, Route and
  Enrich after Gate B.
- **Simulated answers.** The replay model can flatter results. Its accuracy
  is reported next to every uplift.
- **Cost surprises.** A Budgets alarm is part of the CDK app, and nothing
  bills by the hour when idle.
