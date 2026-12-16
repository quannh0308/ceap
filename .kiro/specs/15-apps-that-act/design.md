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
  EX --> DISP[internal/platform/app Dispatch]
  DISP -->|lambda:Invoke| AL[ceap-stage-app-id Lambda]
  DISP -->|HTTPS signed| EXT[external endpoint]
  AL --> SM[(secrets ceap/stage/app/id/)]
  AL --> PROXY[egress allow list]
  PROXY --> SLACK[slack.com api.github.com]
  AL -.answer.-> RES[POST /results]
  INST[POST /apps/id/install] --> CFN[CloudFormation app stack]
```

## Components and Interfaces

### `services/internal/platform/app` (dispatch)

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

`internal/act/executor/appcall` runs the allowed actions of one kind of a live
run through the app. The executor takes this path before the built-in kinds
when the program's action for that kind names an `app:` reference. A Lambda
app's target is `ceap-<stage>-app-<id>`; an external app's target is the
endpoint stored on its install. The conditional move from `allowed` keeps
one result per `actionId` when the executor runs again.

### App stack

`ceap-<stage>-app-<id>` holds one arm64 Lambda, a log group and a role with
`secretsmanager:GetSecretValue` on
`arn:...:secret:ceap/<stage>/app/<id>/*` only, and an environment variable
`CEAP_ALLOWED_HOSTS` with the manifest's `network` hosts. The template takes
two parameters, `CodeBucket` and `CodeKey`, so it has no CDK assets. The
control stack synthesizes one template per Lambda app in `apps/` and
publishes it with the app's `handler.zip` to
`apps/<version>/<id>/` in the artifacts bucket. Install writes the signing
key, then calls CloudFormation `CreateStack` with that template URL and the
`ceap-<stage>-app-deployer` role, which may create only `ceap-<stage>-app-`
functions, roles and log groups. Uninstall calls `DeleteStack` and marks the
signing key for deletion (7-day recovery window). An external app's install
stores its manifest `endpoint` on the install item and returns the signing
key once in the install response.

### Egress allow list

The app handlers send every outbound call through an HTTP transport that
refuses any host not in `CEAP_ALLOWED_HOSTS`. A network egress proxy (VPC,
NAT and a proxy fleet) would cost a fixed monthly amount per stage, so it
is left for a later milestone.

### First-party apps

`apps/slack-ask/` and `apps/github-route/` hold the manifests. Their Go
handlers live in the services module, `cmd/app-slack-ask` and
`cmd/app-github-route`, on top of `internal/platform/appkit` (signature check,
egress allow list, replies); `make build-lambdas` zips them to
`services/build/apps/<id>/handler.zip`.

- `slack-ask` posts `chat.postMessage` with the bot token from
  `ceap/<stage>/app/slack-ask/bot_token` to `config.channel` or
  `config.default_channel`. For an `ask` action the executor adds the
  signed `answerUrl` to the gap, and the message carries it as an Answer
  button, so the answer comes back through `POST /results`.
- `github-route` reads `ceap/<stage>/app/github-route/token`, looks for an
  issue labelled `ceap:<actionId>` in `config.repo` and creates one only
  when none exists.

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
