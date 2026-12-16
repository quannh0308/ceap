# Requirements Document

## Introduction

A telco or a bank keeps network logs and app logs. CEAP cannot read
them today: no connector reads log files, and no step groups lines
into event types.

This milestone is the third of three that replace the old milestone 39
spec. It builds on milestone 39a (packs, personal data, the guard),
milestone 39b (entity outcomes) and milestone 43 (sources, server-side
import, cost estimate, ingest of any size). After it, a company can:

- name an S3 prefix of log files, and see the lines grouped into event
  types with stable ids that keep their meaning across runs;
- keep adding files, with each run reading only the new files and
  billions of lines in total;
- trust that IP addresses and emails in log lines are hashed before
  mining, and that a language model only ever sees template text;
- turn on the telco pack, and read subscribers, sessions and network
  events in telco words.

The log connector app only names the source. A platform job reads and
mines the files. The app has no write path and no batch runtime.

The milestone has two parts, each shipped alone:

| Order | Part | Name | Effort (days, estimate) | Depends on |
|---|---|---|---|---|
| 1 | 39c1 | Logs at scale | 7.5-9.5 | 39a, 43a, 43b, 43c |
| 2 | 39c2 | Accuracy, telco pack and the billion-line proof | 4-6.5 | 39c1, 39b |

The proof runs on Loghub HDFS v1 from Zenodo (CC BY 4.0) at full size,
the same data repeated to about 1 billion lines with shifted
timestamps, a repo-owned labelled log fixture, a repo-owned dated telco
fixture, and the IBM telco churn table. No proof data is downloaded to
the host.

Out of scope: https log sources (copy them to S3 first, for example with
a milestone 43 URL import), streaming logs, real-time alerts on log
events, and new model families.

## Changes for scale

39c is not built. This revision keeps the old decisions (one `drain3`
implementation in one platform job, masks before mining, typed and
hashed parameters, the telco pack) and changes these:

1. **Mining sample.** The old sample was 1% of unmatched lines, at least
   100,000 and at most 2 million, not stratified. Now: at most 1,000,000
   lines per run, stratified by source and day, with a floor per
   stratum, so a chatty source cannot fill it.
2. **Learn once, then update.** Each run mines only the unmatched lines
   of its new files, starting from the saved state. No run re-mines
   history.
3. **New files only.** The app no longer lists files. Each run is a
   milestone 43 import of the files new since the bookmark: a
   watermark on `LastModified` with a 1 hour overlap, and a ledger of
   keys and ETags in that overlap.
4. **Access.** The source is a milestone 43 `s3` source with the bucket
   policy statement for the copier. The old install step that wrote a
   bucket policy is gone, because it cannot work across accounts and
   43 forbids policy changes at run time.
5. **Matching on executors.** Masking and matching run on the Spark
   executors with the state broadcast, never on the driver. Mining runs
   on the driver on the capped sample only.
6. **Budget for the second pass.** When `other` is over 5% of a run's
   lines, the second mining pass is its own step with its own sample
   cap, a milestone 43 cost estimate and the unit's budget gate.
7. **AI sees templates only.** No raw line, parameter value or sample
   line reaches a language model; only template text passes the 39a
   guard.
8. **Billion-line proof.** Added, built on AWS from HDFS v1 with no
   local download.
9. **Size.** The work grew from 6.5-9 to 11.5-16 days, so it is split
   into 39c1 and 39c2. The first scale draft said 9-12.5; the review of
   2026-12-16 added items 10-14.
10. **One dataset, many runs.** A log dataset has the milestone 43 kind
    `append`: one version, and each run adds rows keyed by `_run`. The
    old draft made each run the next version, but a version is a full
    snapshot, so after the last run the dataset would hold only the
    last batch.
11. **One raw reader.** The log job runs under the ingest role, so the
    ingest role stays the only reader of raw values. Ingest skips
    personal detection on the typed parameter columns, which the log
    job already hashed.
12. **Ledger write.** File items go in with `BatchWriteItem`, then the
    watermark moves alone with a condition; one transaction cannot hold
    more than 100 files.
13. **First listing.** A first run may read an S3 Inventory report, and
    the `logs` target has its own object cap.
14. **Second pass input and archives.** The first pass stores masked
    `other` lines for the second pass under a 2-day prefix. Archives are
    unpacked into gz parts before Spark, with a size cap.

## Glossary

Use the words of milestones 39a, 39b and 43 and the term table in
`docs/13-how-ceap-learns.md`.

- **Log line:** one raw line of a log file.
- **Template:** the fixed text of a log line with its variable parts
  replaced by typed tokens such as `<IP>`, `<NUM>` or `<*>`.
- **Template id:** a stable id for one template cluster. It keeps its
  value when the template text becomes more general.
- **Event type:** the plain name of a template.
- **Event row:** one parsed log line: time, source, event type,
  template id and typed parameters.
- **Run:** one pass of the log connector. Its event rows carry `_run`
  in version 1 of the log dataset.
- **Miner state:** the saved clusters of the template miner for one
  dataset, so the next run starts from them.
- **Stratum:** the lines of one source on one day.
- **Bookmark:** the `LastModified` watermark of the last committed run
  and the ledger of keys with ETags seen in the overlap window.
- **Grouping accuracy:** the share of lines whose template group equals
  the labelled group exactly (the Loghub "parsing accuracy").

## Requirements

### Part 39c1: Logs at scale

#### Requirement 1: The log connector app

1. CEAP SHALL ship a `log-connector` app of the existing connector kind,
   with the `lambda` runtime only. It SHALL name one milestone 43 `s3`
   source chosen at install.
2. A run SHALL answer the new reply status `handoff` with the source id
   only. It SHALL not list files.
3. The app SHALL have no S3 rights and no write access anywhere.
   Install SHALL show the source and its access check in plain words.

#### Requirement 2: The platform log job

1. On `handoff`, the core SHALL start a milestone 43 import of the new
   files with target `logs` (Requirement 3), then the platform job
   `ceap-<stage>-logs` on the landing copy. The job is owned by the
   platform, not by the app, and SHALL run under the 43 ingest role.
2. The job SHALL read JSON lines, syslog (RFC 3164 and RFC 5424) and
   plain application logs, also inside `.gz`, `.zip` and `.tar.gz`
   files. Archives and `.gz` files over 256 MB SHALL be unpacked into
   `.gz` parts of about 128 MB uncompressed before the Spark read, and
   archives over the stage cap (default 2 GiB) SHALL be refused. It
   SHALL detect the format per file and record which one it used.
3. The job SHALL mask numbers, IP addresses, hex ids, UUIDs, paths and
   emails with typed tokens before mining, on the executors.
4. The job SHALL use one procedure for every size. It loads the miner
   state and matches each line against known templates on the
   executors. It mines the unmatched lines of a capped sample on the
   driver (Requirement 4), then matches the unmatched lines again on the
   executors.
5. The job SHALL write event rows as Parquet into one staging prefix
   for its run, and the core SHALL start the milestone 43 append ingest
   of the run from there. The column set SHALL stay the same across
   runs; new JSON keys go into one `extra` column.
6. Workers and timeout SHALL come from the milestone 43 estimate on the
   run's input lines (uncompressed bytes over the mean line length), and
   each step SHALL pass the 43 gate before it starts.
7. Loghub HDFS v1 (11,175,629 lines, as Loghub states) SHALL reach
   READY, with run time and cost recorded in `docs/12-real-data.md`.
8. A log dataset SHALL have the milestone 43 kind `append`. Each run
   SHALL add its rows to version 1 with `_run`, and a rerun of a run
   SHALL replace only that run's rows. After each run, the profile, the
   sample table and the checks SHALL cover all runs, as the design's
   "One dataset, many runs" table states.

#### Requirement 3: New files only

1. Each run SHALL read only files whose `LastModified` is after the
   watermark minus the overlap (stage setting, default 1 hour) and
   whose key and ETag are not in the ledger. A file that arrives late
   inside the overlap SHALL be read.
2. The job SHALL add the run's keys to the ledger, and then move the
   watermark with a condition on its old value, only after the event
   rows are READY. A failed run SHALL leave both unchanged. The ledger
   write SHALL work for any number of files.
3. Ledger entries older than the overlap window plus 1 day SHALL expire.
4. A file whose ETag changed after it was read SHALL be read again, and
   the run SHALL record it as rewritten.
5. A run with no new files SHALL end without starting Glue.
6. A first run on a prefix with more objects than the `logs` cap SHALL
   read an S3 Inventory report, or be refused with the count.

#### Requirement 4: Learn once, then update

1. The job SHALL save the miner state per dataset after each run, and
   load it at the start of the next. A first run starts empty.
2. The mining sample SHALL hold at most 1,000,000 unmatched lines per
   run, stratified by source and day: each stratum first gets
   `min(its unmatched lines, floor(1,000,000 / strata))` lines, and any
   room left goes to strata in proportion to their remaining unmatched
   lines.
3. A run SHALL mine only the unmatched lines of its own new files. No
   run SHALL read files of earlier runs to mine.
4. The sample SHALL be seeded by dataset and run, and sorted by file and
   line number before mining, so the mining order is fixed.
5. The first pass SHALL store the masked `other` lines with file and
   line number under a run prefix that only the ingest role reads and
   that a lifecycle rule removes after 2 days. When `other` is over 5%
   of a run's lines, the job SHALL run one second mining pass on at most
   500,000 of those stored lines, stratified the same way, as its own
   step. That step SHALL pass the milestone 43 cost
   estimate and budget gate. When the gate refuses it, the run SHALL
   still finish with `other`, and Home SHALL show an attention item with
   the share and the estimate.

#### Requirement 5: Stable template ids

1. A template id SHALL keep its value when its template text becomes
   more general. The job SHALL store each template's text per run, and
   a map from any old id to its current id when two clusters merge.
2. Running the job twice on the same input with the same state SHALL
   give the same template ids and the same rows.

#### Requirement 6: Personal data in logs

1. Each parameter SHALL carry the type of its mask token. A parameter
   whose type is personal (`<IP>`, `<EMAIL>`) SHALL be written as its
   39a hash, after the 39a normaliser. The milestone 43 ingest SHALL
   skip personal detection on the parameter columns, so no value is
   hashed twice.
2. Only template text SHALL go to a language model, for naming, and only
   through the 39a guard. No raw line, parameter value or sample line
   SHALL go to a model. A blocked template SHALL keep its rule name (the
   template text cut to 80 characters).
3. The docs SHALL not claim that templates hold no personal value. A
   plain word, such as a user name, can stay in a template.

### Part 39c2: Accuracy, telco pack and the billion-line proof

#### Requirement 7: Grouping accuracy

1. CI SHALL check grouping accuracy on a repo-owned labelled fixture of
   at least 600 lines in the three formats, at 0.95 or more.
2. An opt-in local benchmark SHALL download the 16 Loghub 2,000-line
   samples at run time, commit nothing, and publish scores only, with
   the citation. The samples are small (2,000 lines each), so this is
   the one download the milestone allows on a developer machine.
3. The benchmark target SHALL be: per system, within 0.02 of the
   published Drain score; across the 16 systems, a mean of at least
   0.85. The published scores SHALL be checked against the paper
   before the target is set.

#### Requirement 8: The telco pack

1. CEAP SHALL ship a telco pack: subscriber (person), plan (category),
   cell (category), session (key), call duration (`duration`, a new
   kind), event type (category), device (entity) and data volume
   (`count`, a new kind).
2. The telco pack SHALL bring two outcome templates:
   - churn on a subscriber, learned through the 39b entity path when a
     churn date exists;
   - network complaint, from network events with a cell and an event
     type.
3. On the IBM telco churn table, churn SHALL be refused, because the
   table has no label time.
4. On the repo-owned dated telco fixture, churn SHALL be learned or
   refused with a reason, and network complaint SHALL read event rows
   from the log job.

#### Requirement 9: Billion-line proof

1. HDFS v1 SHALL reach S3 through a milestone 43 URL import from Zenodo.
   A Glue job SHALL write 90 copies to a dev proof bucket, copy k with
   every timestamp shifted by k days, as `.gz` files in 9 batches of 10
   copies, about 1 billion lines in total.
2. Each batch SHALL arrive as new files for one run. Run 1 SHALL learn
   the templates; runs 2-9 SHALL mine at most the capped sample and SHALL
   keep every template id of run 1. After run 9, version 1 SHALL hold
   all 9 runs, about 1 billion rows, and a rerun of one run SHALL leave
   the row count unchanged.
3. The proof SHALL record per run: lines, bytes, matched share, `other`
   share, mining time on the driver, matching time on the executors,
   workers, the estimate and the actual cost.
4. No proof file SHALL be written on the host.
5. The docs SHALL say plainly that repeated data proves throughput and
   the incremental path, not grouping accuracy, which Requirement 7
   covers.

#### Requirement 10: Proof and docs

1. HDFS v1 SHALL load through the log connector and the log job, with
   the Requirement 2.7 numbers.
2. The CI fixture accuracy, the opt-in benchmark scores and the
   billion-line numbers SHALL be in `docs/12-real-data.md`.
3. Every source SHALL be pinned with its license and attribution. No
   downloaded data SHALL be in the repository.
