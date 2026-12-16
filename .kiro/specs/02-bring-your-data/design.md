# Design Document: Bring your data

## Overview

A user registers a dataset with `POST /datasets` and gets a presigned POST
to the landing bucket. The upload fires an S3 event that starts the ingest
workflow, a Step Functions state machine that runs two Glue jobs: ingest
writes the file to `ceap.ds_<id>`, and profile writes one row per column to
`ceap.profiles`. The workflow updates the dataset version item in DynamoDB
at each step. `GET /datasets/{id}` and `GET /datasets/{id}/profile` read
the result. This milestone builds on the stacks, config and client from
milestone 1 and adds no new stack.

## Architecture

```mermaid
flowchart LR
  CLI[ceap dataset upload] -->|POST /datasets| API[cmd/api]
  API -->|put VERSION item| T[(ceap-stage-state)]
  API -->|presigned POST| CLI
  CLI -->|upload file| LB[landing bucket uploads/]
  LB -->|Object Created| EB[default event bus rule]
  EB --> SF[ceap-stage-ingest state machine]
  SF -->|status INGESTING| T
  SF --> GI[Glue job ceap-stage-ingest]
  GI --> DS[(ceap.ds_id)]
  SF -->|status PROFILING| T
  SF --> GP[Glue job ceap-stage-profile]
  GP --> PR[(ceap.profiles)]
  SF -->|status READY, counts| T
  CLI -->|GET /datasets/id/profile| API
  API -->|Athena query| PR
```

## Components and Interfaces

### REST routes

```text
POST /datasets
```

```json
{ "id": "online_retail", "format": "csv", "fileName": "online_retail.csv" }
```

```json
{ "id": "online_retail", "version": 1, "status": "PENDING_UPLOAD",
  "upload": { "url": "https://...", "fields": { "key": "uploads/online_retail/1/online_retail.csv", "policy": "...", "x-amz-signature": "..." }, "expiresAt": "2026-12-10T10:15:00Z" } }
```

```text
GET /datasets/{id}
```

```json
{ "id": "online_retail", "version": 1, "status": "READY", "table": "ceap.ds_online_retail", "rowCount": 3000, "columnCount": 8, "reason": null }
```

```text
GET /datasets/{id}/profile
```

```json
{ "id": "online_retail", "version": 1, "columns": [
  { "name": "description", "type": "string", "rowCount": 3000, "nullCount": 61, "nonNullCount": 2939, "distinctCount": 412, "min": "ALARM CLOCK", "max": "ZINC HEART", "mean": null, "topValues": [ { "value": "WHITE HANGING HEART T-LIGHT HOLDER", "count": 38 } ] } ] }
```

### `services/internal/ingest/dataset`

```go
type Status string

type Dataset struct {
    ID          string
    Version     int
    Format      Format
    FileName    string
    Status      Status
    Table       string
    RowCount    int64
    ColumnCount int
    Reason      string
    CreatedAt   time.Time
    UpdatedAt   time.Time
}

type Repository interface {
    GetLatestDataset(ctx context.Context, id string) (Dataset, error)
    PutDatasetVersion(ctx context.Context, d Dataset) error
}

type Presigner interface {
    PresignUpload(ctx context.Context, key string, maxBytes int64, ttl time.Duration) (Upload, error)
}

type ProfileReader interface {
    ReadProfile(ctx context.Context, id string, version int) ([]ColumnProfile, error)
}

func ValidateDatasetID(id string) error
func RegisterDataset(ctx context.Context, repo Repository, p Presigner, req Registration, now time.Time) (Dataset, Upload, error)
func ReadDatasetProfile(ctx context.Context, repo Repository, r ProfileReader, id string) (Dataset, []ColumnProfile, error)
```

`RegisterDataset` returns `ErrBusy` when the latest version is
`INGESTING` or `PROFILING`, and writes version `n+1` with a not-exists
condition; a lost write returns `ErrVersionTaken`. `ReadDataset` validates
the id and reads the latest version. `services/internal/platform/store` implements
`Repository`; `GetLatestDataset` queries `pk = DATASET#<id>` newest first,
`Limit=1`. The adapters `S3Presigner` (S3 presigned POST with a
`content-length-range` of 1 byte to 1 GiB and an exact `key`) and
`AthenaProfileReader` (parameterized query on
`"<catalog>"."ceap"."profiles"`, top values as JSON) live in
`services/internal/ingest/dataset` behind small SDK interfaces. File names match
`^[A-Za-z0-9][A-Za-z0-9._-]{0,199}$`.

### API, client and CLI

`services/internal/platform/api` adds `PostDatasets`, `GetDataset` and
`GetDatasetProfile`; `NewServer` takes `Deps` (the repository, presigner,
profile reader and a clock). Handlers return domain errors, and the strict
server's error hook calls `mapError`, which maps them to status codes and
the shared error body: `FieldError` to 400 with `details: [{field,
reason}]`, `ErrNotFound` to 404, `StatusError` (busy or not ready) to 409
with `details: [{status, version}]`, `ErrVersionTaken` to 409,
`ErrQueryFailed` to 502 (logged), anything else to 500. The API Lambda
reads `CEAP_LANDING_BUCKET`, `CEAP_ATHENA_WORKGROUP` and
`CEAP_TABLE_CATALOG` (`s3tablescatalog/<table bucket>`). The CLI
adds `ceap dataset upload <file> --id <id>`, which polls `GET
/datasets/{id}` every 10 seconds, and `ceap dataset show <id> [--profile]`.
`services/internal/platform/client` adds `API` (`RegisterDataset`, `FetchDataset`,
`FetchDatasetProfile`), `UploadFile` (multipart POST with a fixed
`Content-Length`, fields first, file last) and `WaitForDataset`, which
takes a `Clock` so tests run the 15 minute limit without waiting. The
format comes from the file extension unless `--format` is given.

### `jobs/src/ceap_jobs/ingest`

```python
def read_source(spark: SparkSession, uri: str, fmt: SourceFormat) -> DataFrame: ...
def normalize_column_names(names: list[str]) -> list[str]: ...
def infer_column_types(df: DataFrame) -> dict[str, str]: ...
def add_ingest_columns(df: DataFrame, version: int, ingest_day: date, source_file: str) -> DataFrame: ...
def write_dataset(df: DataFrame, table: str, version: int) -> int: ...
def main(argv: list[str]) -> int: ...
```

Job arguments: `--dataset_id`, `--dataset_version`, `--source_uri`,
`--format`, plus `--catalog` (Spark catalog name, default
`s3tablescatalog`), `--catalog_id` (`<account>:s3tablescatalog/<table
bucket>`) and `--warehouse` for the Glue Iceberg catalog. `write_dataset`
deletes rows of that version, then appends, so a rerun replaces the
version; `main` returns the version's row count.

A CSV has no header row when the file is empty or when a name on the first
line is empty or numeric. A CSV is not valid UTF-8 when a decoded value
holds the replacement character U+FFFD. CSV values are read as strings,
typed with `try_cast` in the order of requirement 2.4, and empty values
become null.

### `jobs/src/ceap_jobs/profile`

```python
@dataclass(frozen=True)
class ColumnProfile:
    column_name: str
    data_type: str
    row_count: int
    null_count: int
    non_null_count: int
    distinct_count: int
    min_value: str | None
    max_value: str | None
    mean: float | None
    top_values: list[tuple[str, int]]

def profile_columns(df: DataFrame) -> list[ColumnProfile]: ...
def write_profiles(spark: SparkSession, profiles: list[ColumnProfile], dataset_id: str, version: int, table: str) -> None: ...
def write_summary(s3: ObjectWriter, uri: str, rows: int, columns: int) -> None: ...
def main(argv: list[str]) -> tuple[int, int]: ...
def run(argv: list[str], s3: ObjectWriter) -> None: ...
```

`distinct_count` uses `approx_count_distinct(rsd=0.01)`; other counts
are exact. Top values for all columns come from one grouped pass, ties
broken by value. `write_profiles` deletes the rows of that dataset version,
then appends. The Glue entry script calls `run`, which writes
`{"rowCount": n, "columnCount": m}` to `--summary_uri`
(`s3://<artifacts>/ingest/<id>/<version>/summary.json`); the state machine
reads it to record the counts on the dataset version.

### `jobs/src/ceap_jobs/data`

```python
def generate_fixtures(out_dir: Path, seed: int = 42) -> list[Path]: ...
def download_online_retail(dest: Path, fetch: Callable[[str], bytes] = fetch_url) -> Path: ...
def convert_online_retail(xlsx: Path, out_csv: Path) -> int: ...
```

`make data STAGE=<stage>` runs `python -m ceap_jobs.data online-retail
data/raw` (download the UCI zip, extract the workbook, write both sheets to
`data/raw/online_retail.csv`), then `ceap dataset upload` with id
`online_retail`, so it needs `ceap login` first. `data/raw/` is
git-ignored. `make fixtures` rewrites `fixtures/` from seed 42.

### Infra

- Data stack: Glue 5.0 jobs `ceap-<stage>-ingest` and
  `ceap-<stage>-profile` (new), 2 G.1X workers, 30 minute timeout, one role
  scoped to the landing prefix `uploads/`, the artifacts prefix `ingest/`
  (run summaries) and the table bucket, and a Glue security configuration
  that encrypts logs, bookmarks and S3 with the stage key. The entry scripts
  are `jobs/glue/<job>.py`; `jobs/src` ships as a zip asset in
  `--extra-py-files`. The jobs reach the table bucket through the Glue
  Iceberg catalog `s3tablescatalog/<table bucket>`, which needs the S3
  Tables analytics integration turned on once per account and region.
- Foundation stack: the landing bucket turns on EventBridge notifications
  with the native `NotificationConfiguration`, so no custom resource; the
  key policy lets CloudWatch Logs use the key for `/aws-glue/*`.
- Control stack: state machine `ceap-<stage>-ingest` (new, JSONata) and an
  EventBridge rule `ceap-<stage>-upload` on the default bus for `Object
  Created` on the landing bucket with prefix `uploads/`. The workflow:
  parse `uploads/<id>/<version>/<file>`, set `INGESTING` only if the version
  is `PENDING_UPLOAD` (else stop with no write), run ingest, set
  `PROFILING`, run profile, read the run summary, set `READY` with the
  counts. Every step after the first catches into `RecordFailure`, which
  sets `FAILED` with the Glue `ErrorMessage` (or the error name) as reason.
- The API Lambda (256 MB, 29 s) gets the state table, `s3:PutObject` on
  `uploads/*`, Athena on the workgroup, `athena/*` results, and read access
  to the table catalog.

## Data Models

### Dataset version item

| Attribute | Example |
|---|---|
| `pk` | `DATASET#online_retail` |
| `sk` | `VERSION#000001` |
| `status`, `reason` | `READY`, empty unless `FAILED` |
| `format`, `fileName`, `table` | `csv`, `online_retail.csv`, `ceap.ds_online_retail` |
| `rowCount`, `columnCount` | `3000`, `8` |
| `createdAt`, `updatedAt` | ISO 8601 UTC |

The version in `sk` is zero-padded to 6 digits so that it sorts.

### Iceberg `ceap.ds_<id>`

Source columns after normalization and typing, plus `_ingest_day date`
(partition), `_dataset_version int` and `_source_file string`.

### Iceberg `ceap.profiles`

`dataset_id string`, `dataset_version int`, `column_name string`,
`ordinal int`, `data_type string`, `row_count bigint`, `null_count bigint`,
`non_null_count bigint`, `distinct_count bigint`, `min_value string`,
`max_value string`, `mean double`,
`top_values array<struct<value:string,count:bigint>>`,
`profiled_at timestamp`. Partitioned by `dataset_id`.

### Fixture shapes

| File | Columns |
|---|---|
| `online_retail.csv` | Invoice, StockCode, Description, Quantity, InvoiceDate, Price, Customer ID, Country |
| `olist_orders.csv` | order_id, customer_id, order_status, order_purchase_timestamp, order_delivered_customer_date, review_score |
| `paysim.csv` | step, type, amount, nameOrig, oldbalanceOrg, newbalanceOrig, nameDest, oldbalanceDest, newbalanceDest, isFraud, isFlaggedFraud |

## Correctness Properties

1. For any generated table, every column profile has
   `null_count + non_null_count == row_count`, and the sum of top value
   counts is at most `non_null_count`. (Requirements 3.2, 3.3, 6.3)
2. For any list of raw column names, `normalize_column_names` returns names
   that are unique, lower snake case and match `^[a-z_][a-z0-9_]*$`.
   (Requirement 2.3)
3. For any column, the inferred type casts every non-empty value without a
   null. (Requirement 2.4)
4. For any dataset, ingesting one version twice gives the same rows for
   that version and leaves other versions unchanged. (Requirement 2.5)
5. For any seed, running the fixture generator twice gives byte-identical
   files. (Requirement 5.2)

Property 1 is the owned `hypothesis` test; 2-5 are example tests.

## Error Handling

| Condition | Behaviour | Status or event |
|---|---|---|
| Bad id, format or file name | reject, name the field | 400 |
| Version is ingesting or profiling | no new version | 409 |
| Upload URL expired | S3 rejects the POST; CLI registers again | 403 from S3 |
| File over 1 GiB | S3 rejects through the POST policy | 400 from S3 |
| No header, not UTF-8, no rows | ingest job fails with a reason | status `FAILED` |
| Glue job fails or times out | state machine catches, writes reason | status `FAILED` |
| Dataset not found | | 404 |
| Profile asked before `READY` | return current status | 409 |
| Athena query fails | log query id, no partial result | 502 |

## Testing Strategy

- **Unit, Go:** table tests for `ValidateDatasetID`, `RegisterDataset`
  (first version, next version, busy, conditional write lost),
  `ReadDatasetProfile`, `mapError` and the handlers, on fake AWS clients.
- **Unit, Python:** pytest with a `local[2]` Spark session for
  `normalize_column_names`, `infer_column_types`, `add_ingest_columns`,
  `profile_columns`, the fixture generator and `convert_online_retail` on a
  tiny workbook; `write_dataset` on a local Iceberg catalog.
- **Property:** `hypothesis` builds tables of 0-200 rows and 1-6 columns
  with mixed types and nulls, and checks property 1.
- **CDK assertions:** Glue runtime, workers, timeout; state machine catch
  paths; event rule pattern; IAM limited to `uploads/`, the table bucket
  and the workgroup; `cdk-nag` clean.
- **Smoke:** upload the retail fixture as `smoke_retail`, wait for
  `READY`, check 8 columns and 3,000 rows.
