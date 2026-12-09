# Requirements Document

## Introduction

After this milestone, a user can register a dataset, upload a CSV or
Parquet file to a presigned URL, and read the dataset as an Iceberg table
`ceap.ds_<dataset>` with a profile of every column. Each upload under the
same name creates a new dataset version. The repository also gets the
seeded fixture generator and `make data` for UCI Online Retail II. Out of
scope: linking an existing S3 prefix, streaming ingest with Firehose, the
Olist and PaySim downloads, and any meaning of columns (keys, time, PII),
which milestone 3 adds.

## Glossary

- **Dataset**: a named table of customer data. Its id matches
  `^[a-z][a-z0-9_]{1,39}$`.
- **Dataset version**: one upload of a dataset, numbered from 1.
- **Dataset status**: `PENDING_UPLOAD`, `INGESTING`, `PROFILING`, `READY`
  or `FAILED`.
- **Profile**: one row per column in the `profiles` table with counts,
  range and top values.
- **Fixture**: a small synthetic file in `fixtures/`, built by a seeded
  script and committed.

## Requirements

### Requirement 1: Register a dataset and get an upload URL

**User Story:** As a data owner, I want to register a dataset and get a
place to upload my file, so that I do not need direct bucket access.

#### Acceptance Criteria

1. WHEN a user calls `POST /datasets` with a valid `id`, `format` and
   `fileName`, THE System SHALL create the next dataset version with status
   `PENDING_UPLOAD` and return 201 with the version and a presigned POST.
2. THE System SHALL accept `format` values `csv` and `parquet` only.
3. IF the `id` does not match `^[a-z][a-z0-9_]{1,39}$` or the format is not
   supported, THEN THE System SHALL return 400 with the field name.
4. THE System SHALL limit the presigned POST to 1 GiB per file and 15
   minutes, and to the key `uploads/<id>/<version>/<fileName>`.
5. IF a version of the dataset is `INGESTING` or `PROFILING`, THEN THE
   System SHALL return 409 and create no new version.

### Requirement 2: Ingest the file into Iceberg

**User Story:** As a data owner, I want my file stored as a table, so that
CEAP can query it with SQL.

#### Acceptance Criteria

1. WHEN a file lands under `uploads/<id>/<version>/`, THE System SHALL
   start the ingest workflow and set the status to `INGESTING`.
2. THE System SHALL write the rows to `ceap.ds_<id>`, partitioned by
   `_ingest_day`, with the columns `_dataset_version` and `_source_file`
   added.
3. THE System SHALL normalize column names to lower snake case, so that
   `Customer ID` becomes `customer_id` and `InvoiceDate` becomes
   `invoice_date`, and SHALL make duplicate names unique with a `_2` suffix.
4. THE System SHALL type each CSV column as `bigint`, `double`,
   `timestamp`, `boolean` or `string`, choosing the first type that every
   non-empty value casts to.
5. WHEN the same version is ingested twice, THE System SHALL replace that
   version's rows and leave other versions unchanged.
6. IF the file has no header row, is not valid UTF-8, or has no data rows,
   THEN THE System SHALL set the status to `FAILED` with a reason.

### Requirement 3: Profile every column

**User Story:** As a data owner, I want a profile of every column, so that
I can see what my data holds before I write a program.

#### Acceptance Criteria

1. WHEN ingest succeeds, THE System SHALL run the profile job and set the
   status to `PROFILING`, then `READY` when it ends.
2. THE System SHALL write one row per source column to `ceap.profiles`,
   skipping columns that start with `_`, with row
   count, null count, non-null count, distinct count, min, max, mean for
   numbers, and up to 10 top values with their counts.
3. THE System SHALL make `null_count + non_null_count` equal the row count
   for every column.
4. THE System SHALL record the dataset's row count and column count on the
   dataset version when it is `READY`.

### Requirement 4: Read a dataset and its profile

**User Story:** As a data owner, I want to read my dataset's status and
profile through the API and the CLI, so that I know when it is ready.

#### Acceptance Criteria

1. WHEN a user calls `GET /datasets/{id}`, THE System SHALL return 200 with
   the latest version, status, table name, row count, column count and any
   failure reason.
2. WHEN a user calls `GET /datasets/{id}/profile` on a `READY` version, THE
   System SHALL return 200 with one entry per column in table order.
3. IF the dataset does not exist, THEN THE System SHALL return 404.
4. IF the latest version is not `READY`, THEN `GET /datasets/{id}/profile`
   SHALL return 409 with the current status.
5. WHEN a user runs `ceap dataset upload <file> --id <id>`, THE System SHALL
   register the dataset, upload the file and wait until the status is
   `READY` or `FAILED`, for up to 15 minutes.

### Requirement 5: Fixtures and public data

**User Story:** As a developer, I want small synthetic fixtures and a
download for the real data, so that tests are fast and demos are real.

#### Acceptance Criteria

1. THE System SHALL generate `fixtures/online_retail.csv` (3,000 rows),
   `fixtures/olist_orders.csv` (2,000 rows) and `fixtures/paysim.csv`
   (5,000 rows) from seed 42, in the public datasets' column shapes.
2. WHEN the generator runs twice with the same seed, THE System SHALL write
   byte-identical files.
3. THE System SHALL make about 2% of `online_retail.csv` rows have an empty
   description, so that milestone 5 has gaps to find.
4. WHEN an operator runs `make data STAGE=dev`, THE System SHALL download
   UCI Online Retail II, convert both sheets to one CSV and upload it as
   dataset `online_retail`.
5. THE System SHALL keep downloaded raw files out of git.

### Requirement 6: Tests and quality gates

**User Story:** As a developer, I want every part of this milestone tested
and linted, so that ingest is safe to build on.

#### Acceptance Criteria

1. THE System SHALL ship Go unit tests for dataset id validation, version
   numbering, the presigned POST request and the dataset handlers, with
   DynamoDB, S3 and Athena behind fakes.
2. THE System SHALL ship pytest tests on a local Spark session
   (`local[2]`) for column normalization, type inference, ingest mapping and
   profile stats.
3. THE System SHALL ship a `hypothesis` property test: for any generated
   table, each column's profile counts add up to the row count.
4. THE System SHALL ship CDK assertion tests for the Glue jobs, the ingest
   workflow, the S3 event rule and their IAM scopes, and pass `cdk-nag`.
5. THE System SHALL keep line coverage at or above 80% for
   `services/internal` and `jobs/src`, and nesting at 4 levels or less.
6. WHEN an operator runs `make smoke STAGE=dev`, THE System SHALL upload
   `fixtures/online_retail.csv`, wait for `READY` and check that the
   profile has 8 columns and a row count of 3,000.
