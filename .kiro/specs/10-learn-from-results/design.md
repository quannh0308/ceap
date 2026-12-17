# Design Document: Learn from results

> SageMaker was retired in milestone 42. Program models now train in the Glue train job. The current picture is [How CEAP learns and scores](../../../docs/figures/models.svg).

## Overview

This milestone adds generic model training and creates the
`ceap-<stage>-ml` stack. A program declares a `rank` block. A weekly Step
Functions workflow in that stack builds
point-in-time features in Glue, trains XGBoost in SageMaker, evaluates the
candidate against the champion at the same action budget, and writes the
result to the model registry in DynamoDB. A daily Glue job scores gaps with
the champion. The chooser and the readout read those scores. The first user
is the review request program with the `response-propensity` model.

Promotion is decided in the evaluation code, not in the workflow. The
workflow only moves data and writes the decision.

## Architecture

```mermaid
flowchart LR
  SCH[Scheduler weekly] --> SFN[train workflow]
  API[POST /models/name/train] --> SFN
  SFN --> FEAT[Glue ceap_jobs.features]
  FEAT --> FT[(features_program)]
  SFN --> TRAIN[SageMaker XGBoost ceap_jobs.train]
  FT --> TRAIN
  TRAIN --> ART[(artifacts bucket)]
  TRAIN --> SFN
  SFN --> DDB[(state table MODEL items)]
  SFN --> BUS[ModelPromoted on bus]
  SCH2[Scheduler daily] --> SCORE[Glue ceap_jobs.score]
  DDB --> SCORE
  SCORE --> ST[(scores_program)]
  ST --> GAPS[gaps job]
  GAPS --> CH[internal/act/chooser]
  DDB --> RO[internal/prove/readout]
```

## Components and Interfaces

### `services/internal/act/program`

The spec model gains an optional `Rank` field.

```go
type Rank struct {
    Model        string  `yaml:"model"`
    Label        string  `yaml:"label"`
    Features     string  `yaml:"features"`
    MinLift      float64 `yaml:"min_lift"`
    BudgetPerDay int     `yaml:"budget_per_day"`
}

func validateRank(r *Rank, dir fs.FS, owners ModelOwners) []ValidationError
```

`ModelOwners` is a small interface over the store that returns the program
that owns a model name, so the 422 check needs no AWS in tests.

### `services/internal/models/model`

```go
type Registry interface {
    GetChampion(ctx context.Context, name string) (Version, bool, error)
    ListVersions(ctx context.Context, name string, limit int) ([]Version, error)
}

func NewRegistry(db DynamoReader, table string) *DynamoRegistry
func DescribeModel(ctx context.Context, r Registry, name string) (View, error)
func PlanPromotion(champion *Version, candidate Version, decision string) []Version
```

### `services/internal/platform/api`

`GET /models/{name}` calls `describeModel`. `POST /models/{name}/train`
starts the workflow through a `WorkflowStarter` interface.

```json
{ "name": "response-propensity", "program": "review-request",
  "champion": { "version": 3, "status": "champion",
    "metrics": { "k": 20, "valueAtBudget": 0.31, "championValue": 0.27,
      "lift": 0.148, "precisionAtK": 0.31, "auc": 0.71, "replayAuc": 0.78 },
    "trainedAt": "2026-12-07T03:41:00Z" },
  "versions": [ { "version": 4, "status": "rejected", "lift": 0.004 } ] }
```

`POST /models/{name}/train` returns `202 { "executionId": "..." }`.

### `jobs/src/ceap_jobs/features`

```python
def build_features(spark: SparkSession, program: ProgramSpec, run_day: date) -> DataFrame: ...
def join_as_of(actions: DataFrame, events: DataFrame, key: str) -> DataFrame: ...
def attach_labels(features: DataFrame, outcomes: DataFrame, label: str) -> DataFrame: ...
```

### `jobs/src/ceap_jobs/train`

Evaluation entry point. The SageMaker built-in XGBoost container trains on
the CSV that `format_xgboost_csv` writes (label first, no header), and a
batch transform scores the validation rows. This job then reads the
validation labels and predictions, evaluates and writes `model.json` and
`metrics.json`. The functions take plain sequences, not pandas: the Glue
image has no pandas or numpy.

```python
def split_by_time(rows: Sequence[Row], validation_days: int) -> tuple[list[Row], list[Row]]: ...
def value_at_budget(scores: Sequence[float], labels: Sequence[int], k: int) -> float: ...
def evaluate_candidate(candidate: Sequence[float], champion: Sequence[float], labels: Sequence[int], k: int) -> Metrics: ...
def decide_promotion(metrics: Metrics, min_lift: float) -> Decision: ...
```

### `jobs/src/ceap_jobs/score`

```python
def score_gaps(spark: SparkSession, program: FeatureProgram, champion: ChampionRef, run_day: date, scorer: Scorer) -> DataFrame: ...
```

The production `Scorer` loads the SageMaker `model.tar.gz` with `xgboost`,
which the Glue job installs through `--additional-python-modules`. The
daily schedule passes the ranked programs as `--programs_json`.

```python
```

### `services/internal/act/chooser` and `services/internal/prove/readout`

The chooser keeps the milestone 7 signatures. When a gap has a `score`,
`expectedValue` uses it as the chance of success in place of the rule
estimate, and `rankGaps` orders by that value.

```go
func expectedValue(g Gap, a program.Action, est Estimate, estimated bool) (pSuccess, ev float64)
func rankGaps(gaps []Gap) []Gap
func successChance(g Gap, a program.Action, est Estimate, estimated bool) float64
```

The score replaces the success chance of `ask` options only; auto-fill
keeps its estimate. The rule order is the milestone 7 order, `gap_id`
ascending. The readout adds a `ModelSection` built from the registry
champion and a holdout comparison of model order against rule order at the
same K (`rank.budget_per_day`, default 20).

### `infra` stack `ceap-<stage>-ml` (new)

State machine `ceap-<stage>-train`: look up the model in a synth-time map
of the programs that declare `rank` (unknown model fails), GetItem
champion, `UpdateItem ADD` on a `COUNTER` item for the next version, Glue
features job (writes `train.csv` and `validation.csv`), SageMaker
`createTrainingJob.sync`, `createModel` and `createTransformJob.sync` on the
validation rows, the Glue `train` job that evaluates and writes
`model.json` and `metrics.json`, an S3 read of the decision, then DynamoDB
`TransactWriteItems` for the version, pointer and old champion and
EventBridge `PutEvents` for `ModelPromoted`, or a `rejected` version item.
Two Scheduler schedules: weekly training per program and daily scoring. The
API reaches the machine by its conventional ARN, so the control stack does
not depend on the ml stack.

## Data Models

### DynamoDB

| Item | pk | sk | Fields |
|---|---|---|---|
| Model version | `MODEL#<name>` | `VERSION#<n>` | program, status (`candidate`, `champion`, `retired`, `rejected`), metrics, artifactUri, featureCutoff, datasetVersions, trainedAt |
| Champion pointer | `MODEL#<name>` | `CHAMPION` | version, promotedAt |

The `CHAMPION` sort key is new in this milestone.

### Iceberg

`features_<program>`: `subject string`, `action_id string`,
`action_time timestamp`, `label int`, feature columns, `day date`
(partitioned by `months(day)`: identity day partitions ran a local Spark
writer out of memory on the 600-day fixture).

`scores_<program>`: `subject string`, `score double`,
`model_version int`, `scored_at timestamp`, `day date` (partition).

`gaps` gains two nullable columns: `score double`, `model_version int`.

### Event `ModelPromoted`

```json
{ "source": "ceap", "detail-type": "ModelPromoted",
  "detail": { "model": "response-propensity", "program": "review-request",
    "version": 3, "previousVersion": 2, "lift": 0.148 } }
```

## Correctness Properties

1. For any set of source events and actions, every feature row uses only
   events with `event_time < action_time`. (Requirements 2.2, 8.2)
2. For any metrics with lift below `min_lift`, `decide_promotion` returns
   `rejected` and the champion pointer does not change. (Requirements 5.3,
   8.3)
3. For any candidate and champion scores, both are evaluated on the same
   rows and the same K. (Requirements 4.1)
4. For any model name, at most one version has status `champion`, and the
   `CHAMPION` pointer names it. (Requirements 5.2)
5. For any feature table, no column marked PII in the dataset schema is
   present. (Requirements 2.5)
6. For any program without a model champion, the chooser order equals the
   milestone 7 rule order. (Requirements 1.5, 6.4)

## Error Handling

| Condition | Behaviour | Status or event |
|---|---|---|
| Unknown model name | no workflow start | 404 |
| Model owned by another program | spec rejected | 422 `model_owned_by_other_program` |
| Fewer than 500 labels | workflow stops, no version | execution fails with `not_enough_labels` |
| Training job fails or times out | version saved as `rejected` with reason | no `ModelPromoted` |
| Champion artifact missing at scoring | scoring skipped, rule order used | CloudWatch metric `ScoringSkipped` |
| Concurrent training for one model | second start refused | 409 `training_in_progress` |
| Pointer write conflict | transaction cancelled, workflow retries twice | execution fails after retries |

## Testing Strategy

- **Go unit:** table tests for `validateRank`, `describeModel`,
  `rankGaps`, `expectedValue` and the readout model section. The registry
  uses a fake `store.Client`; the workflow starter is a fake.
- **Go property (`rapid`):** at most one champion per model after any
  sequence of promotions; rule order is kept when no champion exists.
- **Python unit (`pytest`, `local[2]`):** `join_as_of`, `attach_labels`,
  `split_by_time`, `value_at_budget`, `evaluate_candidate`, `score_gaps` on
  the Olist fixture.
- **Python property (`hypothesis`):** generated events and actions never
  produce a feature row with a future event; `decide_promotion` never
  promotes below `min_lift`.
- **CDK assertions:** the state machine, the SageMaker role with access only
  to the artifacts bucket and the features prefix, both schedules, and
  `cdk-nag` clean.
- **Smoke:** `make smoke STAGE=dev` starts training for
  `response-propensity` on the Olist fixture and polls
  `GET /models/response-propensity` until a version appears, at most 20
  minutes.
- **Faked:** SageMaker, Glue, Step Functions and DynamoDB in unit tests.
