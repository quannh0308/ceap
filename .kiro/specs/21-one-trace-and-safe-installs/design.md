# Design Document: One trace and safe installs

## Overview

Three independent pieces with one goal, operability: X-Ray plus structured
logs, a contract test kit, and an install saga run by a small Step
Functions state machine.

## Architecture

```mermaid
flowchart LR
  REQ[request] --> API[API] --> EX[executor] --> APP[app]
  API -. traceId .-> XR[(X-Ray)]
  EX -. traceId .-> XR
  APP -. X-Ceap-Trace .-> LOG[(logs)]
  INST[install route] --> SAGA[install state machine]
  SAGA --> CFN[CloudFormation] & SM[Secrets Manager] & ST[(state table)]
```

## Components and Interfaces

### Logging

One `slog` JSON handler in `services/internal/platform/obs` reads the trace id from
the Lambda context and adds it with the run and action ids. Python jobs
log JSON with the run id.

### Contract test kit

```go
contracttest.Run(t, contracttest.Target{
    Handler: slackask.Handler,
    Manifest: "apps/slack-ask/manifest.yaml",
})
```

Checks: rejects a bad signature, same key gives the same result, reply
fits the schema and 64 KB, no call to a host outside the manifest, answers
inside the time limit.

### Install saga

```text
Record(installing) -> CreateStack(wait) -> PutSecrets -> Record(installed)
undo:  DeleteRecord  <- DeleteStack       <- DeleteSecrets
```

The install route starts the state machine and answers 202 with the
install status; the App Store page polls it.

As built: the saga covers Lambda apps, the only runtime with a stack.
Declarative and external apps still install in one call (an external app
must get its signing key once in the reply). Each step is one call of the
`ceap-<stage>-installer` Lambda, so the signing key is made inside the
Lambda and never enters the execution history. A failed step runs the undo
steps of every step done so far, including its own, then `markFailed`
writes `status: failed` with `failedStep` and `reason` on the install item
(the undo deletes the item first, so nothing else is left). Undo of the
stack waits until CloudFormation reports `DELETE_COMPLETE`. Secrets are
deleted without a recovery window so a retry can create them again.

Tracing as built: functions use `Tracing.ACTIVE`; the API passes its
`_X_AMZN_TRACE_ID` header as `TraceHeader` when it starts the run and
install executions, so the Step Functions execution and the Lambdas it
calls join the API request's trace. The run page links to the run's
Step Functions execution page, which shows its X-Ray trace; the web
config carries `region` and `runMachineArn` for this. App call outcomes
on the dashboard come from a Logs Insights query over the executor's
`app call` log lines, since the executor emits no metric for them.

## Data Models

| Item | pk | sk | New fields |
|---|---|---|---|
| Install | `INSTALL#<stage>` | `APP#<appId>` | status (`installing`, `installed`, `failed`), failedStep, reason, executionArn |

## Correctness Properties

1. For any failing step, after the undo steps no installed or installing
   item, app stack or app secret exists; one `failed` item names the step
   and the reason, and a retry replaces it. (Requirements 3.2, 3.3)
2. Every log line of a traced request carries the same `traceId`.
   (Requirement 1.2)

## Error Handling

| Condition | Behaviour |
|---|---|
| Stack create fails | undo, status `failed` with the stack reason |
| Undo step fails | status `failed_cleanup`, alarm, the GUI shows what is left |

## Testing Strategy

- Go unit tests for the log handler and the kit; the kit runs on all three
  first-party Lambda apps in CI.
- Step Functions definition tests with each step failing; CDK assertions
  for tracing on every function.
- Dev check: one live run, then find its trace from the run page.
