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

`services/internal/act/executor/handoff`: collects the run's `hand_off`
actions, writes `handoff/<program>/<runId>.jsonl` (or CSV) to the
customer's prefix with server-side encryption, then for `webhook` sends one
signed request (`X-Ceap-Signature`, milestone 15) with the rows or a
presigned link when over 1 MB. Idempotent on run id; the result item
records the object key and a row count. The S3 destination is a bucket
the customer names at setup; the role gets `PutObject` on that prefix
only.

### Receipts

`POST /results` already takes signed results; it gains statuses `sent`,
`skipped`, `failed` for hand-off actions. A receipts file (one JSON line
per action: `receiptToken`, `status`) is replayed through the same route
with `ceap receipts send <file>`, so every receipt passes one check.
The readout counts a hand-off with no receipt inside the window as
`pending` and after it as `unknown`; nothing is written for a missing
receipt, so it can never turn into `sent`.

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

## Build vs spec

What was built on 2026-12-13 differs from the design above in these ways.

- **Success key.** `success` stays a string, so existing programs keep
  parsing. An outcome query is `success: outcome_query` with a separate
  `outcome: {sql, window_days}` block; the SQL is inline in the spec, not an
  `outcomes.sql` file, because a program version stores one SQL file. The
  outcomes job replaces `{{dataset}}` and reads `subject`, `succeeded` and
  an optional `value` (stored as `amount`).
- **Receipt signing.** Each hand-off row carries its own `receiptToken`,
  signed with the stage answer key and valid for the receipt window. The
  campaign tool posts it to `POST /results` with `kind: receipt`, or
  replays a receipts file with `ceap receipts send`. There is no
  per-program hand-off secret yet. A receipts file dropped as
  `handoff/<program>/<runId>.receipts.jsonl` in the artifacts bucket fires an
  EventBridge rule that passes its key to the API function, which captures
  every line the same way.
- **`unknown`.** An action with no `sent` receipt is left out of the
  treated arm, so it can never count as sent. `unknown` is computed at read
  time from the receipt window (no sweep job writes it); the readout's
  `delivery` block and the Overview show handed off, sent, skipped, failed,
  unknown and pending, and the readout warns `receipts_unknown`.
- **Destination.** The executor writes to the stage artifacts bucket under
  `handoff/`; the executor role can put objects under that prefix only. A
  customer-named bucket and the webhook destination's URL and secret are
  not wired to a config record yet; the webhook path is built and
  unit-tested in the executor package.
- **`include` and `hand_offs_per_run`.** Personal-data columns are not
  joined into rows, and the per-run budget key is not added; a hand-off run
  is one batch of every allowed action.
- **Schedules.** `POST /programs` keeps one EventBridge Scheduler schedule
  `ceap-<stage>-program-<id>` per scheduled program (cron in UTC) and
  removes it when a new version is `manual`. The schedule invokes the API
  function with `{"scheduledRun": "<id>"}`, which starts a live run the
  same way `POST /programs/{id}/runs` does, so the first run of a version
  still waits for an approver. There is no program delete route, and
  `approve: every_run` is parsed but not enforced yet.
- **customer-value.** Three templates: `customer-value` (Win back
  at-risk customers), `customer-value-reward` (top 5% by amount) and
  `customer-value-dormant` (no payment in the last 7 days of the data,
  since PaySim covers 31 days, not 60). The PaySim fixture has one transaction per
  customer, so the tier is a rule on balance ("moved the whole balance out"),
  not spend over 90 days, and the outcome query is simulated.
- **GUI.** The App Store pack lists `customer-value`. The Hand off card is
  on the Setup tab, and its test batch is a browser download of three
  made-up rows, so it never writes to S3. The Runs tab and the run page show
  the file and the receipts per run.
