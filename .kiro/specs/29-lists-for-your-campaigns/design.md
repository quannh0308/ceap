# Design Document: Lists for your campaigns

## Overview

Four additions on the existing flow: a schedule per program, a batch
action kind (`hand_off`), delivery receipts on the existing results route,
and success from an outcome query. A declarative app adds the value tiers
and three templates. The control group stays where it is today: assigned
before choosing, so it can never be handed off.

## Architecture

```mermaid
flowchart LR
  SCH[Scheduler<br/>daily / weekly] --> RUN[run workflow]
  RUN --> CH[choose + arbitrate<br/>budgets, cooldown]
  CH -->|hand_off actions| HO[hand-off executor<br/>one batch per run]
  CH -. control group .-> CG[(left alone)]
  HO --> S3[(customer S3 prefix<br/>CSV / JSONL)]
  HO --> WH[campaign tool webhook]
  S3 --> TOOL[campaign tool<br/>sends emails]
  WH --> TOOL
  TOOL -->|receipts| RES[POST /results<br/>or receipts file]
  RES --> ST[(action results)]
  LAKE[(later transactions)] --> OUT[outcomes job<br/>outcome query, window]
  ST --> RO[readout<br/>sent vs control]
  OUT --> RO
```

## Components and Interfaces

### Program spec additions

```yaml
program: win-back-at-risk
dataset: paysim
gaps: gaps.sql            # customers in tier at_risk with no offer in 60 days
subject: customer_id
schedule: weekly(MON) 06:00
actions:
  - kind: hand_off
    to: s3                # or webhook
    format: jsonl
    include: []           # personal-data columns to include, empty by default
    suggested: win_back_offer
eligibility:
  cooldown_days: 60
arbitration:
  budget: {hand_offs_per_run: 5000}
holdout: 0.10
success:
  query: outcomes.sql     # succeeded = spend in window >= 1.1 x previous window
  window_days: 30
receipts:
  window_days: 3
```

### Hand-off executor

`services/internal/executor/handoff`: collects the run's `hand_off`
actions, writes `handoff/<program>/<runId>.jsonl` (or CSV) to the
customer's prefix with server-side encryption, then for `webhook` sends one
signed request (`X-Ceap-Signature`, milestone 15) with the rows or a
presigned link when over 1 MB. Idempotent on run id; the result item
records the object key and a row count. The S3 destination is a bucket
the customer names at setup; the role gets `PutObject` on that prefix
only.

### Receipts

`POST /results` already takes signed results; it gains statuses `sent`,
`skipped`, `failed` for hand-off actions. A receipts file
`handoff/<program>/<runId>.receipts.jsonl` is read by the outcomes job.
Missing receipts after the window become `unknown`.

### Outcome query

The outcomes job runs `outcomes.sql` with `:subjects` (treated sent plus
control), `:action_time` per subject and `:window_days`, after the window.
Readout gains `value` mean and a bootstrap interval when present.

### customer-value app

Declarative: `checks` for value tiers (one SQL over transactions: spend
per customer over 90 days, their previous 90 days, last transaction date)
and three templates. Tiers are rules, not a model; a model can come later
through the evaluation harness (milestone 23).

### GUI

| Place | Change |
|---|---|
| Program Setup tab | Hand off card (destination, format, fields, test batch, receipt secret shown once), Schedule card |
| Program Runs tab | handed off / sent / skipped / failed / unknown per run, file link |
| Program Overview | result sentence from the outcome query, value with interval |
| New program flow | the three templates on transaction datasets; Hand off in Connect actions |
| Dataset page | tier chart (ECharts bar), tier "needs" lines |
| App Store | the pack lists `customer-value` |

## Correctness Properties

1. For any run, no control-group subject appears in a hand-off.
   (Requirement 2.3)
2. A run writes its hand-off at most once, whatever the retries.
   (Requirement 2.4)
3. The treated arm counts only `sent` actions; `unknown` is never counted
   as sent. (Requirements 3.2, 3.3)
4. The outcome query reads no data from before the action time for the
   window value. (Requirement 4.2)

## Error Handling

| Condition | Behaviour |
|---|---|
| Destination write fails | run step fails, retried; the run page shows the reason |
| Webhook returns an error | 3 retries with backoff, then the hand-off is marked failed and the file is kept |
| No receipts | actions become `unknown` after the window; readout says so |
| Outcome query fails | readout shows "result not available" with the reason |

## Testing Strategy

- Go unit and `rapid` tests for the executor, receipts and the four
  properties; Python tests for tier checks and the outcome query runner;
  CDK assertions for schedules and least-privilege S3 access; web tests
  with axe; Playwright for the Hand off and Schedule cards.
- Dev proof on PaySim as in Requirement 7.
