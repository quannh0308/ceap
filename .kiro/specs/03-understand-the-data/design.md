# Design Document: Understand the data

## Overview

When the ingest workflow from milestone 2 sets a version to `READY`, a new
state `ProposeSchema` invokes the proposer Lambda. The Lambda reads the
profile and 20 sample rows through Athena, runs rule-based key, time and PII
detection on the raw values in memory, masks everything that is not
categorical-safe, and asks Bedrock to pick and label. Code merges the LLM
answer with the rules and stores the proposal on the dataset version item.
The user confirms with `PATCH /datasets/{id}/schema`. Dataset status stays
`READY` throughout; a separate schema status tracks the proposal.

## Architecture

```mermaid
flowchart LR
  SF[ceap-stage-ingest state machine] -->|after READY| PS[ProposeSchema state]
  PS --> PL[cmd/proposer Lambda]
  PL -->|profile + 20 rows| ATH[Athena ceap.profiles, ceap.ds_id]
  PL --> DET[dataset: detect key, time, PII]
  DET --> MASK[llm: mask values, build prompt]
  MASK --> BR[Bedrock Converse]
  BR --> MERGE[dataset: merge proposal]
  MERGE -->|schema block| T[(ceap-stage-state)]
  CLI[ceap dataset confirm] -->|GET /datasets/id| API[cmd/api]
  CLI -->|PATCH /datasets/id/schema| API
  API --> T
  API -->|masked profile| ATH
```

## Components and Interfaces

### `services/cmd/proposer` (new)

A Lambda named `ceap-<stage>-proposer`, arm64, 256 MB, 60 second timeout.
Input from the state machine: `{"datasetId":"online_retail","version":1}`.
It builds the Athena, DynamoDB and Bedrock clients and calls
`dataset.ProposeSchema`.

### `services/internal/ingest/dataset`

```go
type SchemaStatus string

type Schema struct {
    Status      SchemaStatus
    Source      string
    EntityKey   []string
    TimeColumn  string
    PIIColumns  []string
    Meanings    map[string]string
    Reasons     []string
    SuggestedKey []string
    ConfirmedBy string
    ConfirmedAt time.Time
}

type RowSampler interface {
    SampleRows(ctx context.Context, d Dataset, n int) (Sample, error)
}

type Labeler interface {
    LabelSchema(ctx context.Context, p llm.Prompt) (llm.SchemaLabels, error)
}

type ProposeDeps struct {
    Repo     Repository
    Profiles ProfileReader
    Sampler  RowSampler
    Labeler  Labeler
    Logger   *slog.Logger
}

func DetectKeyCandidates(cols []ColumnProfile, pii []string) []Candidate
func DetectTimeCandidates(cols []ColumnProfile) []Candidate
func SuggestKeyPair(cols []ColumnProfile) []string
func DetectPIIColumns(cols []ColumnProfile, s Sample) []PIIHit
func BuildRuleProposal(cols []ColumnProfile, s Sample) RuleProposal
func ProposeSchema(ctx context.Context, d ProposeDeps, id string, version int) (Schema, error)
func MergeProposal(rules RuleProposal, labels llm.SchemaLabels, ok bool) Schema
func ReuseSchema(prev Schema, prevCols, cols []ColumnProfile) (Schema, []string)
func ConfirmSchema(ctx context.Context, repo Repository, profiles ProfileReader, req Confirmation, actor string, now time.Time) (Schema, error)
func ValidateConfirmation(req Confirmation, cols []ColumnProfile) error
func MaskProfile(cols []ColumnProfile, s Schema) []ColumnProfile
```

`Dataset` from milestone 2 gains a `Schema` field. `Repository` gains
`GetDatasetVersion(ctx, id, version)` and `PutSchema(ctx, id, version,
Schema)`; `PutSchema` uses a condition on `status = READY`.

### `services/internal/platform/llm`

```go
type Converser interface {
    Converse(ctx context.Context, in *bedrockruntime.ConverseInput, opts ...func(*bedrockruntime.Options)) (*bedrockruntime.ConverseOutput, error)
}

type Column struct {
    Name, Type             string
    RowCount, NullCount    int64
    DistinctCount          int64
    Min, Max, Mean         *string
    TopValues              []string
    Safe, PII              bool
}

type PromptInput struct {
    Columns []Column
    Rows    [][]string
}

type SchemaLabels struct {
    EntityKey  []string          `json:"entityKey"`
    TimeColumn string            `json:"timeColumn"`
    PIIColumns []string          `json:"piiColumns"`
    Meanings   map[string]string `json:"meanings"`
    Reasons    []string          `json:"reasons"`
}

func MaskValue(v string) string
func IsSafe(c Column) bool
func MaskColumns(in PromptInput) PromptInput
func BuildSchemaPrompt(in PromptInput) (Prompt, error)
func NewBedrockLabeler(c Converser, modelID string) *BedrockLabeler
func (b *BedrockLabeler) LabelSchema(ctx context.Context, p Prompt) (SchemaLabels, error)
```

`BuildSchemaPrompt` always calls `MaskColumns` first, so no caller can
build an unmasked prompt. `IsSafe` re-checks the categorical-safe rule
(type, at most 50 distinct values, not PII), so a wrong `Safe` flag cannot
unmask a column. The prompt asks Bedrock to answer through one
tool, `propose_schema`, whose input schema is `SchemaLabels`.

### `services/internal/platform/store` and the Athena sampler

`store` adds `GetDatasetVersion` and `PutSchema` on the dataset version
item. The Athena `RowSampler` is `dataset.AthenaRowSampler` in
`services/internal/ingest/dataset/sample.go`, next to the milestone 2
`AthenaProfileReader`, so both share one Athena poll loop. It takes the
`Dataset` because the sample percent needs the row count:

```sql
SELECT * FROM ceap.ds_<id> TABLESAMPLE BERNOULLI(<pct>)
WHERE _dataset_version = <version> LIMIT 20
```

`pct` is `min(100, 2000 * 100 / rowCount)` (`ChooseSamplePercent`). Rows stay in Lambda memory.

### REST routes

```text
GET /datasets/{id}
```

```json
{
  "id": "online_retail", "version": 2, "status": "READY",
  "schema": {
    "status": "PROPOSED", "source": "llm",
    "entityKey": ["stock_code"], "timeColumn": "invoice_date",
    "piiColumns": ["customer_id"],
    "meanings": { "stock_code": "product code", "price": "unit price" },
    "reasons": ["stock_code repeats per product and has a code name"],
    "suggestedKey": [], "confirmedBy": null, "confirmedAt": null
  }
}
```

```text
PATCH /datasets/{id}/schema
```

```json
{ "version": 2, "entityKey": ["stock_code"], "timeColumn": "invoice_date", "piiColumns": ["customer_id"], "meanings": { "stock_code": "product code" } }
```

The response is the schema block with `"status": "CONFIRMED"`.
`ConfirmSchema` reads the version's profile to check that each named
column exists, so it takes the `ProfileReader`. The actor is the JWT `sub`
claim from the API Gateway request context; a request without one gets 401.
A confirmed schema keeps the proposal's source, or `user` when there was
no proposal.
`GET /datasets/{id}/profile` keeps its milestone 2 shape and adds
`"masked": true|false` per column.

`ceap dataset confirm <id>` prints the proposal, asks for each field with
the proposed value as the default, and sends the PATCH.

### Infra

- Control stack: the proposer Lambda, and a `ProposeSchema` task after the
  `READY` update in `ceap-<stage>-ingest`, with a catch that writes schema
  status `NEEDS_INPUT` and the error type.
- Proposer IAM: `bedrock:InvokeModel` on the one model ARN, read and
  conditional update on the state table, Athena and Glue read on namespace
  `ceap`, and read on the table bucket.
- Stage config `bedrockModelId` (default
  `anthropic.claude-3-haiku-20240307-v1:0`, an on-demand foundation model, so
  one model ARN covers the IAM grant) is passed as `CEAP_BEDROCK_MODEL_ID`.
- The proposer reads `config.LoadProposerConfig`: stage, table, workgroup,
  table catalog and model id.

## Data Models

### Dataset version item, new attributes

| Attribute | Example |
|---|---|
| `schemaStatus` | `PROPOSED` |
| `schema` | map with `source`, `entityKey`, `timeColumn`, `piiColumns`, `meanings`, `reasons`, `suggestedKey` |
| `confirmedBy` | Cognito `sub` of the user |
| `confirmedAt` | ISO 8601 UTC |

Versions without `schemaStatus` read as `NONE`.

### Masking policy

| Column | Sample and top values | Min, max, mean |
|---|---|---|
| categorical-safe | raw | raw |
| other `string`, not PII | masked | masked |
| numeric, `timestamp` or `date`, not PII | masked | raw |
| PII (detector, LLM or confirmed) | masked | dropped |

`MaskValue("85123A")` returns `"99999A"`; `MaskValue("a.b@x.org")` returns
`"a.a@a.aaa"`.

## Correctness Properties

1. For any table and any value of 4 or more letters or digits planted in a
   PII column or a non-categorical-safe `string` column, `BuildSchemaPrompt` output
   does not contain that value. (Requirements 2.3, 3.2, 3.3, 8.2)
2. For any prompt input with more than 20 rows, `BuildSchemaPrompt`
   returns an error. (Requirements 3.1, 3.4)
3. For any LLM labels, the merged PII list is a superset of the detector
   hits. (Requirements 2.4, 4.3)
4. For any LLM labels, the merged entity key and time column pass the
   rules of Requirement 1. (Requirement 4.2)
5. For any profile response, no PII column carries a non-null `min`, `max`
   or `topValues`. (Requirement 6.2)
6. For any confirmed schema whose columns and types are unchanged in the
   next version, the next proposal equals it with source `previous`.
   (Requirement 7.1)

Property 1 is the `rapid` test this milestone owns. Properties 2-6 are
table tests.

## Error Handling

| Condition | Behaviour | Status or event |
|---|---|---|
| Bedrock error, timeout or bad tool output | store rules-only proposal | source `rules` |
| Prompt over 20 rows or 24,000 characters | do not call Bedrock | source `rules` |
| No key candidate | suggest a pair, ask the user | schema status `NEEDS_INPUT` |
| Proposer Lambda fails | state machine catch | schema status `NEEDS_INPUT`, error type in reasons |
| PATCH with unknown column or bad type | name the field | 400 |
| PATCH on an old or not `READY` version | | 409 |
| Dataset not found | | 404 |

## Testing Strategy

- **Unit, Go:** table tests for `DetectKeyCandidates` and
  `DetectTimeCandidates` on profiles shaped like the three fixtures,
  `DetectPIIColumns` (name parts, email, phone, Luhn, IPv4, no false hit on
  `invoice` or `description`), `MaskValue`, `MaskColumns`,
  `BuildSchemaPrompt`, `MergeProposal`, `ReuseSchema`, `ConfirmSchema` and
  the PATCH handler.
- **Property:** `rapid` builds tables of 1-8 columns and 0-20 rows, plants
  generated emails, phones and random strings in PII and unsafe columns,
  keeps planted values distinct from safe values, and checks property 1.
- **Fakes:** a fake `Converser` that returns fixed tool output, bad JSON,
  throttling then success, and a timeout. Athena and DynamoDB are fakes.
- **CDK assertions:** proposer Lambda settings, its IAM limited to one
  Bedrock model ARN, the new state and its catch, `cdk-nag` clean.
- **Smoke:** upload the retail fixture as `smoke_schema_<yyyymmddhhmm>`,
  wait for `PROPOSED`, expect source `llm`, key `stock_code`, time
  `invoice_date` and `customer_id` in PII, check the profile masks
  `customer_id`, then confirm with PATCH and expect `CONFIRMED`.
