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

One `slog` JSON handler in `services/internal/obs` reads the trace id from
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

## Data Models

| Item | pk | sk | New fields |
|---|---|---|---|
| Install | `INSTALL#<stage>` | `APP#<appId>` | status (`installing`, `installed`, `failed`), failedStep, reason, executionArn |

## Correctness Properties

1. For any failing step, after the undo steps no install item, app stack
   or app secret exists. (Requirements 3.2, 3.3)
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
