# Design Document: Apps that act

## Overview

The executor gains one dispatch path: when an action's channel is
`app:<id>/<name>`, it calls the app through the channel contract instead of
a built-in sender. Install of a Lambda app deploys a small CDK stack from a
template the control stack ships; install of an external app stores its
endpoint and signing key. The core keeps all decisions; the app only
performs the action.

## Architecture

```mermaid
flowchart LR
  ARB[arbiter allowed] --> EX[cmd/executor]
  EX --> DISP[internal/app Dispatch]
  DISP -->|lambda:Invoke| AL[ceap-stage-app-id Lambda]
  DISP -->|HTTPS signed| EXT[external endpoint]
  AL --> SM[(secrets ceap/stage/app/id/)]
  AL --> PROXY[egress allow list]
  PROXY --> SLACK[slack.com api.github.com]
  AL -.answer.-> RES[POST /results]
  INST[POST /apps/id/install] --> CFN[CloudFormation app stack]
```

## Components and Interfaces

### `services/internal/app` (dispatch)

```go
type Invoker interface {
    InvokeApp(ctx context.Context, target Target, call SignedCall) ([]byte, error)
}

func SignBody(key, body []byte) string
func DispatchAction(ctx context.Context, d Dispatcher, req ChannelRequest) (ChannelReply, error)
func ParseChannelRef(ref string) (appID, name string, ok bool)
```

`DispatchAction` marshals the request, signs it, calls with a 30 second
timeout, retries 3 times with backoff on timeouts and 5xx, and checks the
reply. `Target` is a Lambda name or an HTTPS URL. `SignedCall` carries the
body and its signature: an HTTPS call sends the signature as the
`X-Ceap-Signature` header, a Lambda call wraps both in
`{ "headers": {...}, "body": "..." }`. The `Dispatcher` holds the invoker,
the target and the app's signing key, read by the executor from
`ceap/<stage>/app/<id>/signing-key`.

### Program validation

`program.ValidateRules` checks the shape of an `app:` reference in an
action's `channel` or `method` and skips the built-in list for that field.
`program.CreateProgram` then checks every reference through an
`InstalledApps` reader (`Submission.Apps`): it must name an installed app
that provides that name for the action's kind. The action's `arguments` map
is sent as the contract's `config`.

### Executor

`internal/executor/appcall` runs the allowed actions of one kind of a live
run through the app. The executor takes this path before the built-in kinds
when the program's action for that kind names an `app:` reference. A Lambda
app's target is `ceap-<stage>-app-<id>`; an external app's target is the
endpoint stored on its install. The conditional move from `allowed` keeps
one result per `actionId` when the executor runs again.

### App stack

`ceap-<stage>-app-<id>` holds one arm64 Lambda from the app zip, a role
with `secretsmanager:GetSecretValue` on
`arn:...:secret:ceap/<stage>/app/<id>/*` only, and an environment variable
with the allowed hosts. Install calls CloudFormation `CreateStack` with the
synthesized template from the artifacts bucket; uninstall calls
`DeleteStack`.

### First-party apps

`apps/slack-ask/` (Go handler, bot token, `chat.postMessage`, Slack
interaction answers forwarded to `POST /results`) and `apps/github-route/`
(Go handler, `POST /repos/{owner}/{repo}/issues`, label `ceap:<actionId>`
for idempotency).

## Data Models

| Item | pk | sk | Fields |
|---|---|---|---|
| App install (extended) | `INSTALL#<stage>` | `APP#<id>` | runtime, target, stackName, stackStatus |
| App call | `RUN#<runId>` | `ACTION#<actionId>#APPCALL` | appId, attempts, lastStatus |

## Correctness Properties

1. For any body and key, the app's check of `SignBody` succeeds and any
   changed byte fails. (Requirements 1.2)
2. For any sequence of timeouts and retries, at most one result is stored
   per `actionId`. (Requirements 1.3)
3. For any two apps, neither role can read the other's secret prefix.
   (Requirements 3.1)

## Error Handling

| Condition | Behaviour | Status |
|---|---|---|
| App times out 4 times | action `failed`, run continues | `ActionExecuted` failed |
| Reply not in contract | action `failed` | `ActionExecuted` failed |
| App not installed | program rejected | 400 with path |
| Stack create fails | install `failed`, stack rolled back | 502 `install_failed` |

## Testing Strategy

- **Go unit:** signing, dispatch with a fake invoker, reply checks, channel
  reference parsing, validation with a fake installed-apps reader.
- **Go property (`rapid`):** signature tamper; one result per action.
- **CDK assertions:** app stack role scope, no state table access, cross-app
  secret test.
- **Smoke:** `slack-ask` and `github-route` against test accounts.
