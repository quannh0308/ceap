# Design Document: Describe a goal

## Overview

A program is one YAML spec and one gap SQL file. This milestone adds the
spec model in `internal/act/program`, versioned storage in DynamoDB, three REST
routes, a draft helper that uses a template or the LLM, and two CLI
commands. Validation is pure Go code with no AWS calls, so the CLI and the
API share it. The dataset check reads the confirmed schema from milestone 3.

The spec keeps the shape of the catalog-fill example in doc 02, section 2,
and adds one key, `dataset`, that names the dataset the program reads.

## Architecture

```mermaid
flowchart LR
  CLI[cmd/ceap program validate/create] --> PRG[internal/act/program]
  CLI --> API
  API[cmd/api + internal/platform/api] --> PRG
  API --> DRAFT[internal/act/program draft]
  DRAFT --> TPL[programs/*/ templates]
  DRAFT --> LLM[internal/platform/llm masked prompt]
  LLM --> BR[Bedrock]
  PRG --> DS[internal/ingest/dataset confirmed schema]
  API --> ST[internal/platform/store Program items]
  ST --> DDB[(ceap-stage-state)]
```

## Components and Interfaces

### `services/internal/act/program`

```go
type Spec struct {
    Program     string       `yaml:"program"`
    Dataset     string       `yaml:"dataset"`
    Gaps        string       `yaml:"gaps"`
    Subject     string       `yaml:"subject"`
    Eligibility Eligibility  `yaml:"eligibility"`
    Actions     []Action     `yaml:"actions"`
    Choose      string       `yaml:"choose"`
    Arbitration Arbitration  `yaml:"arbitration"`
    Holdout     float64      `yaml:"holdout"`
    Success     string       `yaml:"success"`
    Rank        *Rank        `yaml:"rank,omitempty"`
}
type Eligibility struct {
    Exclude      []string `yaml:"exclude"`
    CooldownDays int      `yaml:"cooldown_days"`
}
type Action struct {
    Kind          string   `yaml:"kind"`
    Method        string   `yaml:"method,omitempty"`
    MinConfidence *float64 `yaml:"min_confidence,omitempty"`
    Who           string   `yaml:"who,omitempty"`
    Channel       string   `yaml:"channel,omitempty"`
}
type Arbitration struct {
    Priority int                `yaml:"priority"`
    Budget   map[string]float64 `yaml:"budget"`
}
type Rank struct{ Model string `yaml:"model"` }

type Problem struct{ Path, Message string }
type Warning struct{ Path, Message string }

type Bundle struct {
    Spec     Spec
    SpecYAML string
    GapsSQL  string
}

func parseSpec(data []byte) (Spec, []Problem)
func ParseBundle(specYAML, gapsSQL []byte) (Bundle, []Problem)
func ValidateRules(b Bundle) ([]Problem, []Warning)
func ValidateAgainstSchema(b Bundle, s dataset.Schema, cols []dataset.ColumnProfile) []Problem
func MarshalSpec(s Spec) ([]byte, error)
func HashBundle(b Bundle) string
func LoadDir(dir string) (specYAML, gapsSQL []byte, err error)
```

`ParseBundle` decodes with `KnownFields(true)` and applies defaults.
`ValidateRules` checks Requirement 2 and the SQL shape rules. The SQL check
is a token scan: strip comments and string literals, then look for a second
statement or a banned keyword. `ValidateAgainstSchema` checks Requirement 3
against `dataset.Schema` from milestone 3 and the column profiles of the
same dataset version from milestone 2.

### Gap SQL contract

The file uses two placeholders that milestone 5 fills: `{{dataset}}` (the
Iceberg table `ceap.ds_<dataset>`) and `{{run_day}}` (a `yyyy-mm-dd` date).
Each output row is one gap with these columns:

| Column | Type | Rule |
|---|---|---|
| `subject` | string | value of the spec's subject column |
| `field` | string | the column that is missing or wrong |
| `detail` | string, optional | short reason, at most 200 characters |
| one per `eligibility.exclude` name | boolean | true means the gap is not eligible |

This milestone checks only the static shape. Milestone 5 checks the output
columns when it runs the SQL.

### Draft

```go
type DraftRequest struct {
    DatasetID string
    Template  string
    Goal      string
}
type Draft struct {
    SpecYAML string
    GapsSQL  string
    Problems []Problem
    Warnings []Warning
}
type Drafter interface {
    DraftSpec(ctx context.Context, p llm.Prompt) (llm.DraftReply, error)
}
type DatasetReader struct {
    Repo     dataset.Repository
    Profiles dataset.ProfileReader
    Sampler  dataset.RowSampler
}

func ReadConfirmedDataset(ctx context.Context, ds DatasetReader, id string) (ConfirmedDataset, error)
func BuildDraftPrompt(in llm.PromptInput, d dataset.Dataset, goal string) (llm.Prompt, error)
func DraftProgram(ctx context.Context, req DraftRequest, ds DatasetReader, d Drafter, tpl fs.FS) (Draft, error)
```

`ReadConfirmedDataset` starts at the latest dataset version and walks back
to the newest version whose schema is `CONFIRMED`, then reads that
version's profile with PII masked. `BuildDraftPrompt` takes the dataset so
the prompt holds its id and confirmed schema. `llm.BedrockDrafter`
implements `Drafter` with one Converse call of at most 12 seconds and
wraps every Bedrock error in `llm.ErrUnavailable`. The draft always sets
`dataset` to the requested id, whatever the reply says.

A template draft reads `programs/<template>/program.yaml` and `gaps.sql`
from an embedded `fs.FS`, sets `dataset` and `subject` to the dataset id and
its confirmed entity key, and validates. An entity key with more than one
column gives a problem at `subject`, because a subject is one column. A goal
draft calls `BuildDraftPrompt`, which calls `llm.MaskColumns` first, on the
profile, the schema and the 20-row sample from milestone 3, asks for YAML and SQL in two fenced blocks, retries once on a
parse failure, then validates. Code, not the LLM, decides whether the draft
is valid.

### `services/internal/platform/store`

The domain package `internal/act/program` owns the type and the interface, so
`store` imports `program` and not the other way round. `store.Programs`
implements `program.Store`.

```go
type Version struct {
    ID, Hash, SpecYAML, GapsSQL, DatasetID, CreatedBy string
    Version   int
    CreatedAt time.Time
}
type Store interface {
    PutProgramVersion(ctx context.Context, v Version) error
    GetLatestProgram(ctx context.Context, id string) (Version, error)
    GetProgramVersion(ctx context.Context, id string, version int) (Version, error)
}
```

`PutProgramVersion` uses a condition `attribute_not_exists(sk)`, which gives
`version_conflict`. `GetLatestProgram` queries `pk` and `begins_with(sk, "VERSION#")` with
`ScanIndexForward=false`, limit 1, because run and executor items share
the `PROGRAM#<id>` key. Version numbers in `sk` are zero-padded
to 6 digits so they sort.

### REST routes, added to `api/openapi.yaml`

`POST /programs`

```json
{ "specYaml": "program: catalog-fill\n...", "gapsSql": "SELECT ..." }
```

201 or 200:

```json
{ "id": "catalog-fill", "version": 3, "hash": "sha256:9f2c...", "warnings": [] }
```

400:

```json
{ "code": "invalid_program", "message": "2 problems",
  "details": [ { "path": "actions[0].min_confidence", "message": "must be between 0 and 1" } ] }
```

`GET /programs/{id}?version=3` returns 200:

```json
{ "id": "catalog-fill", "version": 3, "hash": "sha256:9f2c...",
  "specYaml": "...", "gapsSql": "...", "createdBy": "user-sub", "createdAt": "2026-12-09T10:00:00Z" }
```

`POST /programs/draft`

```json
{ "datasetId": "online_retail", "template": "catalog-fill" }
{ "datasetId": "online_retail", "goal": "every product should have a description" }
```

200:

```json
{ "specYaml": "...", "gapsSql": "...", "problems": [], "warnings": [] }
```

### CLI, `services/cmd/ceap`

`ceap program validate <dir>` reads `<dir>/program.yaml` and the file named
by `gaps`, runs `ParseBundle` and `ValidateRules`, and prints problems.
`ceap program create <dir>` posts the bundle with the user's token.
`LoadDir` returns the raw bytes, not a parsed bundle, because the stored
hash covers the exact file text. Warnings go to stderr as
`warning <path>: <message>`.

### Templates

`programs/catalog-fill/` and `programs/review-request/` hold the first two
templates. The catalog-fill `gaps.sql` returns rows where `description` is
null or blank, with a `discontinued` flag column. The review-request
`gaps.sql` returns orders with no `review_score`, with `not_delivered` and
`too_recent` flag columns.

`programs/` is a small Go module (`github.com/quannh0308/ceap/programs`)
with one `embed.go`, because `go:embed` cannot reach above the `services`
module. `services/go.mod` requires it through a `replace` to `../programs`,
and `cmd/api` passes `programs.Templates` to the draft helper.

A template's `gaps.sql` names the subject column as `{{subject}}`. The
template draft replaces it with the entity key; a stored bundle may use
only `{{dataset}}` and `{{run_day}}`, so `ValidateRules` reports any other
placeholder at `gaps`.

## Data Models

Program item in `ceap-<stage>-state`:

| Attribute | Example |
|---|---|
| `pk` | `PROGRAM#catalog-fill` |
| `sk` | `VERSION#000003` |
| `hash` | `sha256:9f2c...` over spec bytes, a zero byte, SQL bytes |
| `specYaml`, `gapsSql` | stored text |
| `datasetId` | `online_retail` |
| `createdBy`, `createdAt` | Cognito `sub`, RFC 3339 time |

No Iceberg tables and no events change in this milestone.

## Correctness Properties

1. For any valid spec `s`, `parseSpec(MarshalSpec(s))` equals `s` with no
   problems. (Requirements 1.1, 7.2)
2. For any spec, `ValidateRules` returns the same problems in the same order
   on every call. (2.1)
3. For any bundle, `HashBundle` is the same before and after a store and
   fetch. (4.2, 7.5)
4. For any spec with at least one problem, no Program item is written.
   (4.3, 5.6)
5. For any gap SQL with a banned keyword outside comments and string
   literals, a problem is reported at `gaps`. (3.4)

## Error Handling

| Condition | Behaviour | Status or code |
|---|---|---|
| YAML malformed or unknown key | collect problems | 400 `invalid_program` |
| field rule broken | collect problems | 400 `invalid_program` |
| dataset has no confirmed schema | stop | 409 `schema_not_confirmed` |
| same hash as latest | return existing | 200 |
| concurrent write of same version | condition fails | 409 `version_conflict` |
| program or version missing | stop | 404 `program_not_found` |
| LLM reply not parseable twice | stop | 502 `draft_failed` |
| Bedrock throttled or down | stop | 503 `llm_unavailable` |
| body over size limit | stop | 413 `too_large` |

## Testing Strategy

- **Unit (Go):** table tests for parse, each rule, the SQL scan, schema
  checks, hash, the store with a fake DynamoDB client, each handler with a
  fake store and a fake `Drafter`, and the CLI against a test HTTP server.
- **Property (rapid):** properties 1, 2 and 5. A generator builds valid
  specs from the allowed kinds, methods, channels and budget keys.
- **CDK assertion:** the API Lambda role gets `dynamodb:PutItem` and
  `dynamodb:Query` on the state table and `bedrock:InvokeModel` on one model
  ARN only.
- **Smoke:** create catalog-fill from the template on the fixture dataset,
  fetch it, compare hashes, and run one real goal draft.
- **Faked:** DynamoDB, Bedrock and the dataset reader in unit tests.
