# Requirements Document

## Introduction

After this milestone, an app can add a channel or a method to an existing
action kind, and a program can use it with
`send: { channel: app:<id>/<name> }`. App code runs outside the core, in its
own Lambda stack `ceap-<stage>-app-<id>` or behind a signed HTTPS endpoint.
Two first-party apps ship: `slack-ask` (Ask through Slack with a bot token)
and `github-route` (Route a gap to a GitHub issue). The chooser, the arbiter,
the approval step and the holdout stay in the core and are unchanged. Out of
scope: connectors (milestone 16), the App Store page (milestone 17) and apps
from outside this repository.

## Glossary

- **Channel contract:** the request and reply between the executor and an
  app channel or method, version `contract: 1`.
- **App stack:** the CloudFormation stack `ceap-<stage>-app-<id>` that holds
  one Lambda app's function and role.
- **Channel reference:** the string `app:<id>/<name>` in a program spec.

## Requirements

### Requirement 1: Channel and method contract

**User Story:** As an app author, I want one stable contract, so that my app
works for every action kind it names.

#### Acceptance Criteria

1. THE System SHALL send `{ "actionId", "kind", "gap", "config" }` and
   expect `{ "status": "sent" | "filled" | "failed", "result": {} }`.
2. THE System SHALL sign every request with `X-Ceap-Signature:
   sha256=<hmac of body>` using the app's signing secret.
3. THE System SHALL time out a call after 30 seconds and retry up to 3 times
   with backoff, with the same `actionId`.
4. THE System SHALL treat a reply that does not match the contract as
   `failed` and keep the reply size under 64 KB.
5. THE System SHALL support the previous contract version for one release.

### Requirement 2: Use an app channel in a program

**User Story:** As a customer, I want to pick an app channel like a built-in
one, so that I need no new program syntax.

#### Acceptance Criteria

1. THE System SHALL accept `app:<id>/<name>` wherever a program names a
   channel or method, and SHALL reject it when the app is not installed in
   the stage or does not provide that name for that kind.
2. WHEN the executor runs an action with an app channel, THE System SHALL
   call the app only after the arbiter allowed the action and the run was
   approved.
3. THE System SHALL count app actions in the same budgets and holdout as
   built-in channels.
4. WHEN an app answers later, THE System SHALL accept the answer only
   through `POST /results`.

### Requirement 3: Lambda runtime and per-app stack

**User Story:** As an operator, I want each Lambda app isolated, so that one
app cannot read another app's secrets or reach other hosts.

#### Acceptance Criteria

1. WHEN an approver installs a Lambda app, THE System SHALL deploy
   `ceap-<stage>-app-<id>` with the app's zip and a role that can read only
   secrets under `ceap/<stage>/app/<id>/`.
2. THE System SHALL give the app Lambda no access to the state table, the
   lake or the bus.
3. THE System SHALL limit outbound calls to the hosts in the manifest
   `network` permission through an egress allow list in the app's HTTP
   transport.
4. WHEN an app is uninstalled, THE System SHALL delete its stack and mark
   its secrets for deletion.

### Requirement 4: External runtime

**User Story:** As an app author, I want to run my app anywhere, so that I
am not tied to Lambda.

#### Acceptance Criteria

1. THE System SHALL call an external app only on `https` endpoints listed
   in its manifest.
2. THE System SHALL store the signing secret at
   `ceap/<stage>/app/<id>/signing-key` and show it once at install.

### Requirement 5: First-party apps

**User Story:** As a customer, I want Slack and GitHub out of the box, so
that I can ask and route without writing code.

#### Acceptance Criteria

1. THE System SHALL ship `slack-ask`, which posts an Ask to a channel or a
   direct message with a bot token and returns answers through
   `POST /results`.
2. THE System SHALL ship `github-route`, which opens one issue per gap in a
   configured repository and is idempotent by `actionId`.

### Requirement 6: Tests and quality gates

**User Story:** As a maintainer, I want app execution tested, so that the
milestone keeps the quality bar.

#### Acceptance Criteria

1. THE System SHALL have unit tests for signing, timeouts, retries and reply
   checks with a fake app, and a `rapid` test that a retried action never
   produces two results.
2. THE System SHALL have a CDK test that no app role can read another app's
   secrets.
3. THE System SHALL keep line coverage at or above 80%.
4. WHEN `make smoke STAGE=dev` runs, THE System SHALL send one Ask through a
   test Slack workspace and route one gap to a test repository.
