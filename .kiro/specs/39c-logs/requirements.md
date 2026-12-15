# Requirements Document

## Introduction

A telco or a bank keeps network logs and app logs. CEAP cannot read
them today: no connector reads log files, and no step groups lines
into event types.

This milestone is the third of three that replace the old milestone 39
spec. It builds on milestone 39a (packs, personal data, the guard) and
milestone 39b (entity outcomes). After it, a company can:

- name an S3 prefix of log files, and see the lines grouped into event
  types with stable ids that keep their meaning across runs;
- trust that IP addresses and emails in log lines are hashed before
  mining, and that no personal value reaches a language model;
- turn on the telco pack, and read subscribers, sessions and network
  events in telco words.

The log connector app only names and lists the source. A platform job
reads and mines the files. The app has no write path and no batch
runtime.

The proof runs on Loghub HDFS v1 from Zenodo (CC BY 4.0), a repo-owned
labelled log fixture, a repo-owned dated telco fixture, and the IBM
telco churn table.

Out of scope: https log sources (copy them to S3 first), streaming
logs, real-time alerts on log events, and new model families.

## Glossary

Use the words of milestones 39a and 39b and the term table in
`docs/13-how-ceap-learns.md`.

- **Log line:** one raw line of a log file.
- **Template:** the fixed text of a log line with its variable parts
  replaced by typed tokens such as `<IP>`, `<NUM>` or `<*>`.
- **Template id:** a stable id for one template cluster. It keeps its
  value when the template text becomes more general.
- **Event type:** the plain name of a template.
- **Event row:** one parsed log line: time, source, event type,
  template id and typed parameters.
- **Miner state:** the saved clusters of the template miner for one
  dataset, so the next run starts from them.
- **Grouping accuracy:** the share of lines whose template group equals
  the labelled group exactly (the Loghub "parsing accuracy").

## Requirements

### Requirement 1: The log connector app

1. CEAP SHALL ship a `log-connector` app of the existing connector kind,
   with the `lambda` runtime only. It SHALL read an S3 prefix the person
   names at install.
2. A run SHALL list the files newer than the last READY run, and answer
   the new reply status `handoff` with the file list and sizes.
3. The app SHALL get read and list access on its prefix only. It SHALL
   have no write access anywhere. Install SHALL show the access in plain
   words.

### Requirement 2: The platform log job

1. On `handoff`, the core SHALL start the platform job `ceap-<stage>-logs`.
   The job is owned by the platform, not by the app.
2. The job SHALL read JSON lines, syslog (RFC 3164 and RFC 5424) and
   plain application logs, also inside `.gz`, `.zip` and `.tar.gz`
   files. It SHALL detect the format per file and record which one it
   used.
3. The job SHALL mask numbers, IP addresses, hex ids, UUIDs, paths and
   emails with typed tokens before mining.
4. The job SHALL use one procedure for every size. It loads the miner
   state and matches each line against known templates. It mines the
   lines with no match on a sample, then matches every line again.
5. The job SHALL write event rows as Parquet into one staging prefix
   for its run, and the core SHALL start the normal ingest from there.
   The column set SHALL stay the same across runs; new JSON keys go
   into one `extra` column.
6. Loghub HDFS v1 (11,175,629 lines, as Loghub states) SHALL reach READY, with run time
   and cost recorded in `docs/12-real-data.md`.

### Requirement 3: Stable template ids

1. The job SHALL save the miner state per dataset after each run, and
   load it at the start of the next.
2. A template id SHALL keep its value when its template text becomes
   more general. The job SHALL store each template's text per run, and
   a map from any old id to its current id when two clusters merge.
3. Running the job twice on the same input with the same state SHALL
   give the same template ids and the same rows.

### Requirement 4: Personal data in logs

1. Each parameter SHALL carry the type of its mask token. A parameter
   whose type is personal (`<IP>`, `<EMAIL>`) SHALL be written as its
   39a hash, after the 39a normaliser.
2. A template text SHALL pass the 39a guard before a language model
   names it. A blocked template SHALL keep its rule name (the template
   text cut to 80 characters).
3. The docs SHALL not claim that templates hold no personal value. A
   plain word, such as a user name, can stay in a template.

### Requirement 5: Grouping accuracy

1. CI SHALL check grouping accuracy on a repo-owned labelled fixture of
   at least 600 lines in the three formats, at 0.95 or more.
2. An opt-in local benchmark SHALL download the 16 Loghub 2,000-line
   samples at run time, commit nothing, and publish scores only, with
   the citation.
3. The benchmark target SHALL be: per system, within 0.02 of the
   published Drain score; across the 16 systems, a mean of at least
   0.85. The published scores SHALL be checked against the paper
   before the target is set.

### Requirement 6: The telco pack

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

### Requirement 7: Proof

1. HDFS v1 SHALL load through the log connector and the log job, with
   the Requirement 2.6 numbers.
2. The CI fixture accuracy and the opt-in benchmark scores SHALL be in
   `docs/12-real-data.md`.
3. Every source SHALL be pinned with its license and attribution. No
   downloaded data SHALL be in the repository.
