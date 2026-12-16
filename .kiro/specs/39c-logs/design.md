# Design: Logs

## Overview

Verdict: start after milestone 39a is on `develop`. The telco churn
template also needs milestone 39b's entity path. 39c edits no milestone
37 file except the generated API code, which it regenerates.

| Part | Reuses | Adds | Code |
|---|---|---|---|
| Log connector app | connector contract (16), work queue (20) | `handoff` reply, S3 list access | `apps/log-connector`, `services/internal/platform/appkit/logconn` |
| Platform log job | Glue jobs (31), ingest workflow | masks, miner state, template matching | `jobs/glue/logs.py`, `jobs/src/ceap_jobs/logmine/` |
| Personal data in logs | 39a normalisers, hashes, guard | typed parameters | `jobs/src/ceap_jobs/logmine/params.py` |
| Telco pack | 39a packs, 39b entity outcomes | two new kinds, telco roles and templates | `packs/telco/` |

Contract (task 0): connector reply status `handoff` (beside
`StatusSent` in `services/internal/platform/app/contract.go`), app permission
`storage` (read and list on one S3 prefix), and the new kinds
`duration` and `count`.

The old spec ran Drain in Go inside the app's Lambda and `drain3` in a
`glue` app runtime, and asked for equal ids from both. That cannot
hold: Drain depends on line order, and the two modes mined different
lines. It also gave app code a Glue job and a write path into the lake.
This design has one implementation, `drain3` in Python, in one platform
job. The app only names and lists the source.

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
  - key: source        # s3://bucket/prefix/
    required: true
  - key: format        # auto | jsonl | syslog | plain
  - key: timeField     # JSON key or regex group for the time
permissions:
  - storage: [s3://<bucket>/<prefix>/]   # read and list, named at install
```

`logconn.Pull` lists the files under the prefix that are newer than the
last READY run, and answers
`{"status":"handoff","result":{"files":[{"key":..., "bytes":...}]}}`.
The manifest check in `services/internal/platform/app/manifest.go` (line 292)
keeps `lambda` as the only connector runtime. Install writes one
read-only bucket policy grant for the platform log job's role on the
named prefix, and shows "CEAP reads files under s3://... and never
writes there".

## Part 2: The platform log job

On `handoff`, `work.go` marks the run `handoff` and starts
`ceap-<stage>-logs` with the file list, the dataset, its next version
and a staging prefix `s3://<lake>/landing/<dataset>/<version>/`. The
platform owns the job and its role. The job:

1. Detects the format per file from the first 200 lines: valid JSON
   objects, an RFC 3164 or RFC 5424 header, else plain. It records the
   format per file.
2. Masks variables with the typed tokens of `jobs/src/ceap_jobs/logmine/masks.json`:
   `<NUM>`, `<IP>`, `<HEX>` (8 or more hex digits), `<UUID>`, `<PATH>`
   and `<EMAIL>`. `drain3` masking reads the same file. Its own
   `parametrize_numeric_tokens` is off, so only the mask file decides.
3. Loads the miner state from `s3://<lake>/state/logs/<dataset>/drain3.state`.
   A first run starts empty.
4. Matches every line against the known clusters with `drain3`'s
   `match` (no new clusters). Lines with no match go to a sample: 1% of
   them, at least 100,000 and at most 2 million lines.
5. Mines the sample with `add_log_message` (tree depth 4, similarity
   0.4, at most 100 children per node), saves the new state, then
   matches every unmatched line again. Lines that still match nothing
   get the template id `other`. When `other` is over 5% of lines, the
   job mines those lines once more.
6. Writes Parquet parts partitioned by event day into the staging
   prefix and ends. The core then starts the ingest workflow with
   format `parquet`, as for an upload.

Matching runs on the Spark executors with the state broadcast. Mining
runs on the driver, on the sample only. The sample is sorted by file
and line number, so the mining order is fixed.

Run timeout: 2 hours. The 10-minute connector limit applies to the
app's Lambda only.

### Template ids

A template id is `t<cluster_id>` from the saved state. `drain3` keeps a
cluster's id when its template text becomes more general, so the id
keeps its meaning across runs. The job stores each template on
`LOGTPL#<dataset>`/`T#<id>` with its text per dataset version, count,
first seen and last seen. When two clusters merge, it stores
`LOGTPL#<dataset>`/`MAP#<old>` pointing to the current id, and readers
follow the map.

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

The raw line is not kept.

## Part 3: Personal data in logs

A per-column detector misses personal values in `param_n`, because
each column mixes values from many templates. So the job types each
parameter from its mask token. For `<IP>` and `<EMAIL>` it writes the
39a hash of the normalised value in place of the raw value. The 39a
stage key grant extends to the log job's role.

A user name is a plain word, so the masks do not catch it, and it can
stay in a template ("Accepted password for alice"). Template text goes
to a language model only for naming, and only through the 39a guard.
A blocked template keeps its rule name: the template text cut to 80
characters. The docs say this limit plainly.

## Part 4: Grouping accuracy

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

## Part 5: The telco pack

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

## Proof data

| Source | Pin | License | Use |
|---|---|---|---|
| Loghub HDFS v1 | [Zenodo record 8196385](https://zenodo.org/records/8196385), `HDFS_v1.zip`, 186,645,559 bytes; sha256 recorded at load | CC BY 4.0, with attribution to the Loghub authors | full-size run, time and cost |
| Loghub 2k samples (opt-in only) | `github.com/logpai/loghub` commit `dd61d0952749ee7963bde24220d1be5ede023033` | Loghub license: research or academic use only | local benchmark scores only; never in CI or the repo |
| Labelled log fixture | `jobs/tests/logmine/fixtures/`, written for this repo | repo-owned | CI accuracy |
| Dated telco fixture | `jobs/src/ceap_jobs/data/telco.py`, seed 42 | repo-owned, generated | telco pack, churn, network complaint |
| IBM Telco Customer Churn | `github.com/IBM/telco-customer-churn-on-icp4d` commit `d5371f5d83a446ad5673cbcca3b814b926491f8a`, `data/Telco-Customer-Churn.csv`, 7,043 rows, sha256 `16320c9c1ec72448db59aa0a26a0b95401046bef5d02fd3aeb906448e3055e91` | Apache 2.0 (repository) | churn refusal |

## Files

New: `apps/log-connector/app.yaml`, `services/cmd/app-log-connector/main.go`,
`services/internal/platform/appkit/logconn/` (`logconn.go`, tests),
`jobs/glue/logs.py`, `jobs/src/ceap_jobs/logmine/` (`job.py`,
`formats.py`, `masks.json`, `params.py`, `state.py`),
`jobs/tests/logmine/`, `infra/lib/logs-job.ts`, `packs/telco/`,
`jobs/src/ceap_jobs/data/telco.py`, `scripts/log-bench.sh`.

Edited: `services/internal/platform/app/contract.go`, `connector.go`, `work.go`,
`manifest.go` (the `storage` permission), `services/internal/platform/app/install/`,
`api/openapi.yaml` and generated code, `infra/lib/control-stack.ts`,
`app-stack.ts`, `ingest-jobs.ts`, `personal-grants.ts`,
`services/internal/understand/packs/` (two kinds), `Makefile` (`log-bench`),
`jobs/pyproject.toml` (`drain3`), docs 02, 05, 08, 12, 15, README.

## Testing

- Go: `handoff` reply; `storage` permission in the manifest check and
  the install text; unknown kinds read as `other`.
- Python: format detection; masks; the same input and state give the
  same ids and rows; a generalised template keeps its id; the merge
  map; typed parameters and hashed `<IP>` and `<EMAIL>`; `other` share
  and the second mining pass; CI fixture accuracy at 0.95 or more.
- Infra: the log job role reads the named prefix only; the app role
  has no write grant.
- Dev: HDFS v1 to READY with time and cost; the telco fixture with the
  telco pack; IBM churn refused; numbers in `docs/12-real-data.md`.
