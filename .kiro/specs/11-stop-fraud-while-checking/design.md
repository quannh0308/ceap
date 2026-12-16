# Design Document: Stop fraud while checking

## Overview

This milestone adds the Hold action kind and the online fraud scorer. A new
route, `POST /programs/{id}/check`, goes to the `cmd/scorer` Lambda. The
scorer loads the `fraud-risk` champion from milestone 10, computes features
from the request fields only, and predicts with a pure-Go tree ensemble. A
risky payment gets a Hold action and an Ask to the account holder. The hold
ends only through a Result: confirm, deny or timeout. A daily batch path
uses the same program for payments that skipped the online check.

The arbiter gains priority rules, so fraud asks win the shared people
budget, and a separate `holds_per_day` budget.

## Architecture

```mermaid
flowchart LR
  CLIENT[payment system] --> CHECK[POST /programs/id/check]
  CHECK --> SCORER[cmd/scorer]
  ART[(artifacts bucket model.json)] --> SCORER
  SCORER --> ARB[internal/act/arbiter holds_per_day]
  ARB --> HOLD[internal/act/executor/hold]
  HOLD --> DDB[(state table Action held)]
  HOLD --> BUS[ActionExecuted]
  BUS --> ASK[internal/act/executor/ask]
  ASK --> HOLDER[account holder]
  HOLDER --> RES[POST /results]
  TIMER[Scheduler one-time at max_hold_hours] --> RES
  RES --> RESULT[internal/act/result]
  RESULT --> HOLD
  HOLD --> HOOK[release webhook signed]
  BATCH[ceap_jobs.score daily] --> GAPS[gaps job] --> ARB
```

## Components and Interfaces

### `services/internal/models/model` (tree scorer)

```go
type Ensemble struct {
    Trees    []Tree
    BaseScore float64
    Features []string
}

func LoadEnsemble(r io.Reader) (*Ensemble, error)
func (e *Ensemble) Predict(row map[string]float64) float64
```

`LoadEnsemble` reads the XGBoost JSON model format that `ceap_jobs.train`
writes. `Predict` sums leaf values and applies the logistic function.

### `services/cmd/scorer`

The Lambda keeps the ensemble in memory and reloads it when the `CHAMPION`
pointer version changes, checked at most once per 60 seconds.

```go
type Checker struct {
    Registry model.Registry
    Loader   ArtifactLoader
    Holds    hold.Deps
    Budgets  arbiter.BudgetStore
    Programs program.Reader
}

func (c *Checker) CheckPayment(ctx context.Context, programID string, p gen.Payment) (gen.CheckDecision, error)
func buildFraudFeatures(p gen.Payment) map[string]float64
```

`CheckPayment` implements `api.PaymentChecker`; `cmd/scorer` serves the
shared `api.NewHandler` with only `Deps.Checker` set, and `cmd/api`
answers the route with 404. The ensemble file is
`models/<name>/<version>/trees.json` in the artifacts bucket. The online
subject and the holdout key is the payment key
`<step>-<nameOrig>-<amount in cents>`, the same key `gaps.sql` and
`features.sql` build, assigned with `chooser.AssignArm` like the batch
path. The request `transactionId` is kept in the action `Value`. "Approved" means the program has
a live run with `approvedBy` (`store.Runs.HasApprovedRun`).
After a hold is placed, the scorer writes an `ask` action `<holdId>-ask`
to the account holder (`nameOrig`) on the program's ask channel and
invokes `cmd/executor` asynchronously with `event: online`. The answer
link of a `-ask` action signs the hold action id, so the answer settles
the hold.

### Route `POST /programs/{id}/check`

This route is new in this milestone. It is defined in `api/openapi.yaml`
and routed to `cmd/scorer`, not to `cmd/api`.

```json
{ "transactionId": "T-000184", "nameOrig": "C-55120", "type": "TRANSFER",
  "amount": 181000.0, "oldbalanceOrg": 181000.0, "newbalanceOrig": 0.0,
  "oldbalanceDest": 0.0, "newbalanceDest": 0.0, "step": 1 }
```

```json
{ "decision": "hold", "score": 0.94, "modelVersion": 2,
  "actionId": "A-7f3c", "reason": "score_above_threshold" }
```

`reason` is one of `score_above_threshold`, `score_below_threshold`,
`holdout`, `program_not_approved`, `hold_budget_exhausted`,
`scoring_error`.

### `services/internal/act/executor/hold`

```go
func ExecuteHold(ctx context.Context, deps Deps, a store.Action) (store.Action, error)
func ExecuteHolds(ctx context.Context, deps Deps, run store.Run) (Summary, error)
func ReleaseHold(ctx context.Context, deps Deps, runID, actionID string) (store.Action, error)
func KeepHold(ctx context.Context, deps Deps, runID, actionID string) (store.Action, error)
func signPayload(secret []byte, ts int64, body []byte) string
```

`cmd/executor` dispatches kind `hold` to `ExecuteHold`, as it does `ask` to
`ExecuteAsk`. `ReleaseHold` reads the Result item first and fails with
`ErrNoResult` when none exists. `signPayload` uses the milestone 7
`signWebhook` format. `ReleaseHold` also refuses a `deny` answer. The
release webhook URL is the enabled `webhook` channel of the
`EXECUTOR#hold` item, and its secret is
`ceap/<stage>/program/<id>/hold`. Hold status moves `allowed -> held`, then
`held -> released | kept`.

### `services/internal/act/arbiter`

```go
func orderAsks(asks []Pending) []Pending
func admitAsk(ctx context.Context, s BudgetStore, day string, a Pending, sent []Pending) (Decision, *Pending, error)
func holdKey(p program.Program) BudgetKey
```

Holds reserve `BUDGET#<program>#holds` through the milestone 7
`BudgetStore.Reserve`. `admitAsk` returns the lowest-priority unsent ask it
drops, if any, and that ask moves to `deferred` with reason `preempted`
through the new `BudgetStore.Preempt`, which gives back its budget in the
same transaction. `holdKey` takes the program `Spec`.

### `services/internal/act/result`

`CaptureResult` from milestone 7 accepts `kind: answer` with
`answer: confirm | deny` for hold actions, through the answer token link.
The timeout timer invokes `cmd/executor` directly with a timeout event, and
`CaptureResult` stores `kind: timeout` with `source: executor`. The
conditional write on the Result item makes a second result return 409.

### `jobs/src/ceap_jobs/score` and `programs/fraud-check`

`score_gaps` from milestone 10 runs for `fraud-check`. `gaps.sql` builds
the payment key `<step>-<name_orig>-<amount in cents>`, because PaySim has
no id column, and the scorer builds the same key online. It selects the
TRANSFER and CASH_OUT payments of the day whose key has no online decision:
the gaps job renders `{{online_decisions}}` as a view of the `actions`
subjects of `online-*` runs. Scores attach after the gap SQL runs, so the
`score >= min_score` filter is the chooser's: a `hold` option is available
only when the gap score reaches the action's `min_score`. `hold` is a kind
with an executor; the arbiter reserves batch holds on the hold budget and
the run workflow executes kind `hold`.

```yaml
program: fraud-check
dataset: paysim
subject: transaction_id
gaps: gaps.sql
actions:
  - kind: hold
    min_score: 0.8
    max_hold_hours: 24
    on_timeout: keep_held
    on_error: allow
  - kind: ask
    who: account_holder
    channel: push
rank: { model: fraud-risk, label: is_fraud, features: features.sql }
arbitration: { priority: 90, budget: { asks_per_person_per_day: 3, holds_per_day: 500 } }
holdout: 0.05
success: loss_vs_holdout
```

## Data Models

### DynamoDB

| Item | pk | sk | New fields |
|---|---|---|---|
| Action (hold) | `RUN#<runId>` | `ACTION#<actionId>` | kind `hold`, status `held`, `released` or `kept`, score, modelVersion, heldUntil |
| Result | `RUN#<runId>` | `ACTION#<actionId>#RESULT` | kind (`answer`, `timeout`), answer (`confirm`, `deny`), source (`person`, `executor`), capturedAt |
| Budget use | `BUDGET#fraud-check#holds` | `DAY#<yyyy-mm-dd>` | used, cap, ttl |
| Executor config | `PROGRAM#fraud-check` | `EXECUTOR#hold` | releaseWebhook, secretArn |

Online checks use the run id `online-<yyyy-mm-dd>`, one per day. Item keys
follow milestone 7; only the fields above are new.

### Iceberg

`actions` gains `score double` and `hold_status string`. `outcomes` gains
`amount double` and `fraud_confirmed boolean` for the fraud program. The
outcomes job measures `loss_vs_holdout` by joining each decided payment
to the dataset on the payment key: `success` means a hold was placed,
`amount` and `fraud_confirmed` (from `is_fraud`) come from the dataset.
The readout's `fraud` section reports, per arm, loss (the amount of fraud
that was not held) and friction (holds on payments that were not fraud)
per 1,000 payments, plus released, kept and timed-out holds counted from
the hold results (`confirm`, `deny`, `timeout`).

### Training artifacts

The evaluate step of the train workflow writes
`models/<name>/<version>/trees.json` with `export_trees`, read by the Go
scorer. When `rank.label` names a column of the features SQL (fraud-risk:
`is_fraud`), the features job labels every dataset row from that column
instead of joining outcomes.

### Events

`ActionExecuted` with `kind: hold` and `ResultCaptured` with
`answer: confirm | deny | timeout`. No new event types.

## Correctness Properties

1. For any sequence of check, result and timer calls, a hold reaches
   `released` only when a Result item for its action exists.
   (Requirements 3.3, 8.2)
2. For any PaySim fixture row, the Go score equals the Python score within
   0.000001. (Requirements 2.4, 8.3)
3. For any set of asks to one person on one day, the admitted asks are the
   highest-priority ones and their count never exceeds the cap.
   (Requirements 5.1, 5.2)
4. For any day, holds placed never exceed `holds_per_day`, and holds never
   change the people budget. (Requirements 5.3, 5.4)
5. For any action, at most one Result is stored. (Requirements 4.5)
6. For any large set of payments, the held-out share stays within 1 point
   of 5%. (Requirements 7.3)

## Error Handling

| Condition | Behaviour | Status or event |
|---|---|---|
| Program not approved | allow, no action | 200 `program_not_approved` |
| No `fraud-risk` champion | apply `on_error` | 200 `scoring_error` |
| Artifact load fails | keep previous ensemble if loaded, else `on_error` | 200, metric `ScorerLoadFailed` |
| Request field missing or wrong type | no score | 400 with field name |
| Hold budget full | allow | 200 `hold_budget_exhausted` |
| Release webhook fails | retry 3 times with backoff, hold stays `released` in CEAP | `ActionExecuted` with `deliveryFailed: true` |
| Second result for an action | nothing changes | 409 |
| Release without a result | refused | `ErrNoResult`, alarm |

## Testing Strategy

- **Go unit:** `LoadEnsemble` and `Predict` on a small model,
  `buildFraudFeatures`, `checkPayment` for every `reason`, `ExecuteHold`,
  `ReleaseHold`, `signPayload`, `orderAsks`, `admitAsk`, `holdKey`, and
  the result handler for confirm, deny, timeout and 409.
- **Go property (`rapid`):** random sequences of check, result and timer
  calls never release a hold without a result; admitted asks never exceed
  the cap and keep priority order.
- **Parity:** a Python test writes a golden file of scores for the PaySim
  fixture (`fixtures/fraud_scores.json`) from the fixture model
  `fixtures/fraud_model.json`, with `ceap_jobs.train.trees`, a pure-Python
  reader of the XGBoost JSON trees; the Go test reads it and compares.
  `ceap_jobs.train.trees.export_trees` writes a trained booster in that
  JSON format, so a real `fraud-risk` artifact uses the same reader.
- **Python unit:** `gaps.sql` on the PaySim fixture with `local[2]`, and the
  readout loss and friction query.
- **CDK assertions:** the scorer Lambda (arm64, 512 MB, read access only to
  the `models/` artifacts prefix; read and write on the state table, since
  it writes hold actions and budget use; `scheduler:CreateSchedule` in the
  `ceap-<stage>-holds` group), its route with the Cognito
  authorizer, and the timer schedule group; `cdk-nag` clean.
- **Smoke:** train `fraud-risk` on the fixture, approve the first run, call
  `check` with a known fraud row, answer `confirm`, and assert `released`.
- **Faked:** S3, DynamoDB, SNS, Scheduler and the webhook server in unit
  tests.
