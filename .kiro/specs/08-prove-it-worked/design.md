# Design Document: Prove it worked

## Overview

This milestone closes the loop. The choose step of a live run first splits
eligible gaps into a treated arm and a holdout arm by subject. Held-out gaps
get an `actions` row and nothing else. A daily Glue job joins `gaps`,
`actions`, `results` and the dataset into one `outcomes` row per run and
gap. For review request, a replay job draws simulated answers from a
response model fitted on Olist, because every Olist buyer was surveyed. The
readout handler queries `outcomes` through Athena and returns the arms, the
lift and its interval, per-kind numbers and warnings. Gate A is the smoke
scenario that runs both programs and reads both readouts.

The holdout function is in Go, because the chooser (milestone 7) and the
online fraud scorer (milestone 11) both call it. The outcomes and replay
code is in Python, because it runs in Glue over Iceberg.

## Architecture

```mermaid
flowchart LR
  SFN[run workflow live] --> CH[cmd/arbiter choose]
  CH --> HO[chooser.AssignArm]
  HO -->|holdout rows| ACT[(actions)]
  HO -->|treated gaps| AR[arbitrate and execute]
  AR --> ACT
  SCH[Scheduler daily 02:00 UTC] --> OJ[Glue ceap_jobs.outcomes]
  SCH --> RJ[Glue ceap_jobs.outcomes.replay]
  RJ --> RES[(results)]
  OJ --> OUT[(outcomes)]
  ACT --> OJ
  RES --> OJ
  GAPS[(gaps)] --> OJ
  DS[(ds_dataset)] --> OJ
  API[cmd/api] -->|GET /programs/id/readout| RO[internal/prove/readout]
  RO -->|Athena| OUT
  CLI[ceap readout] --> API
```

## Components and Interfaces

### `services/internal/act/chooser`

```go
type Arm string

const (
    ArmTreated Arm = "treated"
    ArmHoldout Arm = "holdout"
)

func AssignArm(programID, subject string, share float64) Arm
func SplitArms(programID string, share float64, gaps []Gap) (treated, holdout []Gap)
```

`AssignArm` hashes `holdout|<programID>|<subject>` with SHA-256, reads the
first 8 bytes as a big-endian `uint64`, takes it modulo 10,000 and returns
`holdout` when the value is below `round(share * 10000)`. The key has no
version, so arms stay stable across versions with the same share.

### `services/internal/prove/readout`

```go
type QueryRunner interface {
    RunQuery(ctx context.Context, sql string, params []string) ([]Row, error)
}

func BuildReadout(ctx context.Context, q QueryRunner, p program.Spec, w Window, x Extras) (Readout, error)
func computeLift(t, h ArmStats) (Lift, bool)
func checkHoldoutShare(target float64, treated, holdout int) []string
```

`computeLift` returns `false` when either arm has fewer than 30 outcomes.
The interval is `d +- 1.96 * sqrt(pt(1-pt)/nt + ph(1-ph)/nh)`.
`RunQuery` uses the Athena workgroup from milestone 2 with positional
parameters, never string-built values, and the stage table catalog with
database `ceap` as the query context. `Extras` carries what Athena does not
hold: the masked checks of the latest live run's preview, the replay AUC and
the organic factor.

### `jobs/src/ceap_jobs/outcomes`

```python
def measure_outcomes(spark: SparkSession, program: ProgramSpec, as_of: date) -> DataFrame: ...
def measure_answered(gaps: DataFrame, actions: DataFrame, results: DataFrame, as_of: date) -> DataFrame: ...
def measure_description(gaps: DataFrame, actions: DataFrame, results: DataFrame,
                        snapshot: DataFrame, as_of: date) -> DataFrame: ...
def write_outcomes(spark: SparkSession, outcomes: DataFrame, program: str) -> int: ...
def main(argv: list[str]) -> None: ...
```

`METRICS: dict[str, Callable[..., DataFrame]]` maps `answered` and
`description_present_and_correct` to their functions. Job arguments:
`--program` (optional), `--as_of`, `--state_table`. `write_outcomes` uses Iceberg `MERGE` on
`(run_id, gap_id)`.

### `jobs/src/ceap_jobs/outcomes/replay.py`

```python
def fit_replay_model(orders: Sequence[Mapping[str, Any]], train_share: float = 0.8) -> ReplayModel: ...
def score_auc(model: ReplayModel, orders: Sequence[Mapping[str, Any]]) -> float: ...
def draw_answer(model: ReplayModel, features: Mapping[str, float], gap_id: str,
                arm: str, organic_factor: float, start: datetime) -> Answer | None: ...
def replay_results(spark: SparkSession, program: ReplayProgram, model: ReplayModel,
                   as_of: date) -> DataFrame: ...
```

The feature is the delivery delay in days, the only order feature the
`olist_orders` dataset and its fixture carry; the label is "the order has a
review". The logistic regression is plain Python, because the job image has
no numpy. The organic factor comes in as the job argument `--organic_factor`
from `EXECUTOR#ask.replay.organicFactor`. Replayed answers are merged into
`results` on `result_id`, so a rerun adds nothing. The model and its AUC are written to
`s3://<artifacts>/replay/<program>/model.json`. The seed for one draw is
the first 8 bytes of SHA-256 of `replay|<gap_id>`. An answer gets a
`captured_at` within the window, drawn from the same seed.

### REST route `GET /programs/{id}/readout`

Query: `from`, `to` (dates), `version` (optional). Response 200:

```json
{ "programId": "review-request", "window": { "from": "2026-11-11", "to": "2026-12-08" },
  "metric": "answered", "status": "ok",
  "arms": { "treated": { "outcomes": 1820, "successes": 528, "rate": 0.290 },
            "holdout": { "outcomes": 201, "successes": 7, "rate": 0.035 } },
  "lift": { "abs": 0.255, "ci95": [0.226, 0.284] },
  "kinds": [ { "kind": "ask", "executed": 1640, "successRate": 0.322, "answersPer1000": 322 } ],
  "autofill": null,
  "budget": [ { "key": "asks_per_person_per_day", "used": 1640, "deferred": 180 } ],
  "holdoutShare": { "target": 0.10, "actual": 0.099 },
  "replayed": true, "replayAuc": 0.68, "organicFactor": 0.1,
  "warnings": [] }
```

For catalog fill `autofill` is
`{ "maskedAccuracy": 0.94, "checked": 412, "expectedCorrectRate": 0.88 }`.

### CLI and infra

- `cmd/ceap`: `ceap readout <program> [--from d] [--to d] [--json]`.
- `ceap-<stage>-data`: Glue jobs `ceap-<stage>-outcomes` and
  `ceap-<stage>-replay`, the Iceberg table `outcomes`, and two Scheduler
  schedules: `ceap-<stage>-replay-daily` at 01:30 UTC and
  `ceap-<stage>-outcomes-daily` at 02:00 UTC, so replayed answers land
  first. Without `--program`, each job selects the programs with a live
  `actions` row in the last 30 days; the replay job then keeps those whose
  `EXECUTOR#ask` has `replay.enabled`.
- `ceap-<stage>-control`: the readout route on `cmd/api`, with Athena and
  Glue Data Catalog read grants only.

## Data Models

### Iceberg `outcomes`, partitioned by `program` and `run_day`

| Column | Type |
|---|---|
| `run_id`, `program`, `gap_id`, `subject`, `arm`, `kind`, `status` | string |
| `program_version` | int |
| `run_day`, `window_end` | date |
| `success`, `final`, `replayed` | boolean |
| `closed_by` | string, null unless the metric is `description_present_and_correct` |
| `measured_at` | timestamp |

### Changes to earlier tables

- `actions` gains `arm string`, null for dry runs.
- `results` rows with `source` `replay` may have a null `action_id`, so a
  replayed holdout answer names only its `gap_id`.
- `EXECUTOR#ask` gains `replay: { enabled: bool, organicFactor: float }`.

### Event

`ActionsChosen` for live runs gains `treated` and `holdout` counts. No new
event types.

## Correctness Properties

1. For any program id, any share from 0.01 to 0.5 and any 100,000 or more
   distinct subjects, the holdout share is within 0.01 of the target.
   (Requirements 1.1, 7.2)
2. For any subject, `AssignArm` gives the same arm for the same program and
   share, whatever the version or run. (Requirements 1.2)
3. For any live run, no held-out gap has an Action item, a budget increment
   or a sent message. (Requirements 1.3)
4. For any inputs and any number of reruns, `outcomes` holds exactly one
   row per run and gap. (Requirements 2.1)
5. For any outcome with `final` true, a rerun with a later `--as-of` gives
   the same `success`. (Requirements 2.4)
6. For any inputs, two replay runs give the same answers and timestamps.
   (Requirements 3.3, 3.5)
7. For any arm stats, the readout returns a lift only when both arms have at
   least 30 final outcomes, and the interval contains the lift.
   (Requirements 4.2, 4.3)

## Error Handling

| Condition | Behaviour | Status or event |
|---|---|---|
| Unknown program | no query | 404 `program_not_found` |
| `from` after `to`, or a window over 365 days | no query | 400 `invalid_window` |
| Athena slower than 25 s | query left running | 503 `readout_pending`, `Retry-After: 10` |
| Fewer than 30 outcomes in an arm | no lift | 200 `status: insufficient_data` |
| Metric not implemented | program skipped by the job | log `metric_not_supported` |
| Replay model missing | replay job fits it first | job log `replay_model_fitted` |
| Replay model AUC below 0.55 | replay stops, no results | job fails with `replay_model_weak` |
| Holdout share off by more than 1 point | readout still returned | warning `holdout_drift` |
| Outcomes job fails | earlier outcomes stay | Glue job state `FAILED`, CloudWatch alarm |

## Testing Strategy

- **Go unit:** table tests for `AssignArm` edge shares, `splitArms`,
  `computeLift` (zero rates, equal arms, small arms), `checkHoldoutShare`,
  `BuildReadout` against a fake `QueryRunner`, the handler and the CLI.
- **Go property (`rapid`):** properties 1, 2, 3 and 7. Property 3 runs the
  choose and arbitrate path with fake budget and executor stores and counts
  calls for held-out gaps.
- **Python unit (`pytest`, `local[2]`):** `measure_answered` and
  `measure_description` on small hand-built frames, window edges, `final`
  flags, the `MERGE` overwrite, `fit_replay_model` and `score_auc` on the
  Olist fixture.
- **Python property (`hypothesis`):** properties 4, 5 and 6 on generated
  gaps, actions and results.
- **CDK assertions:** both Glue jobs, the `outcomes` table, the schedule,
  the readout Lambda grants, and `cdk-nag` clean.
- **Smoke:** `make smoke STAGE=dev SCENARIO=readout` runs catalog fill and
  review request (replay on) on the fixtures, approves both, starts the
  outcomes and replay jobs with `--as-of` run day plus 15, and checks both
  readouts. Review request must return `status: ok`.
- **Faked:** Athena, Glue, S3 and DynamoDB in unit tests.
