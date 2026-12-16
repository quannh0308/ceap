# Requirements Document

## Introduction

After this milestone, a user can clone the repository, run `make setup` and
`make deploy STAGE=dev`, create an admin user, sign in with the `ceap` CLI
and call `GET /health` with a token. The deploy creates the foundation, data
and control stacks with an empty lake, an empty state table and an empty
event bus. The repository has one `make check` that lints and tests every
build unit, and CI runs it on every push. Out of scope: datasets, programs,
runs, the MCP server, the ML stack and the web stack. Those arrive in later
milestones.

## Glossary

- **Stage**: a named copy of CEAP in one AWS account and region, such as
  `dev`. Every resource name starts with `ceap-<stage>-`.
- **Stage config**: the settings for one stage: account, region, alarm
  email, monthly budget and removal policy.
- **Admin user**: the first Cognito user, created by a person with a
  command, never by self sign-up.
- **Token**: a Cognito ID token sent as `Authorization: Bearer <token>`.
- **Smoke scenario**: a scripted check against a deployed stage, run with
  `make smoke STAGE=<stage>`.

## Requirements

### Requirement 1: One command to set up and check the repository

**User Story:** As a developer, I want one command to install the tools and
one command to check everything, so that a clean clone builds the same way
on every machine and in CI.

#### Acceptance Criteria

1. THE System SHALL pin Go, Python, Node and uv versions in `mise.toml`.
2. WHEN a developer runs `make setup` on a clean clone, THE System SHALL
   install all toolchains and dependencies and exit with code 0.
3. WHEN a developer runs `make check`, THE System SHALL run lint and unit
   tests for `services/`, `jobs/`, `infra/` and exit non-zero on the first
   failing unit.
4. WHEN code is pushed to `main`, THE System SHALL run `make check` in a
   GitHub Actions workflow and mark the commit failed if it fails.
5. THE System SHALL keep `make test-go`, `make test-py` and `make test-infra`
   runnable on their own.

### Requirement 2: Stage config is loaded and validated

**User Story:** As an operator, I want each stage to read its settings from
one place, so that a wrong setting fails before anything is deployed.

#### Acceptance Criteria

1. THE System SHALL read the stage name from `STAGE` and accept only names
   that match `^[a-z][a-z0-9]{1,7}$`.
2. IF the stage name is missing or invalid, THEN THE System SHALL stop
   `make deploy` before any CDK synth and print the rule it broke.
3. THE System SHALL read the alarm email and the monthly budget in USD from
   the stage config, with a default budget of 20 USD.
4. WHEN the API Lambda starts, THE System SHALL load `CEAP_STAGE`,
   `CEAP_TABLE_NAME`, `CEAP_BUS_NAME` and `CEAP_VERSION` from its
   environment, and IF any is empty, THEN THE System SHALL fail the cold
   start with an error that names the missing variable.

### Requirement 3: Deploy the empty platform

**User Story:** As an operator, I want `make deploy STAGE=dev` to create the
base stacks in my account, so that later milestones only add parts.

#### Acceptance Criteria

1. WHEN an operator runs `make deploy STAGE=dev`, THE System SHALL deploy
   `ceap-dev-foundation`, `ceap-dev-data` and `ceap-dev-control` in that
   order.
2. THE System SHALL create in the foundation stack a Cognito user pool, one
   KMS key, a landing bucket, an artifacts bucket and a monthly AWS Budgets
   alarm sent to the alarm email at 80% and 100% of the budget.
3. THE System SHALL create in the data stack an S3 table bucket, the
   namespace `ceap` and an Athena workgroup with a 1 GB scanned-bytes limit
   per query.
4. THE System SHALL create in the control stack the HTTP API, the API
   Lambda, the DynamoDB table `ceap-<stage>-state` and the EventBridge bus
   `ceap-<stage>`.
5. THE System SHALL block public access on every bucket, deny non-TLS
   requests and encrypt buckets and the table with the stage KMS key.
6. WHEN an operator runs `make destroy STAGE=dev`, THE System SHALL delete
   all three stacks and their data for stages whose removal policy is
   `destroy`.

### Requirement 4: Sign in

**User Story:** As an admin, I want to create my user and sign in from the
CLI, so that I get a token for the API without a GUI.

#### Acceptance Criteria

1. THE System SHALL disable self sign-up on the user pool and require
   passwords of at least 12 characters with upper case, lower case,
   digits and symbols.
2. WHEN an operator runs `make admin STAGE=dev EMAIL=<email>`, THE System
   SHALL create the user and Cognito SHALL send a temporary password to that
   email.
3. WHEN a user runs `ceap login --stage dev`, THE System SHALL prompt for
   email and password, sign in, and save the tokens to
   `~/.config/ceap/dev.json` with file mode 0600.
4. IF Cognito asks for a new password, THEN THE System SHALL prompt for it
   and finish the sign-in in the same command.
5. IF the sign-in fails, THEN THE System SHALL exit with code 1 and print
   the Cognito error type, never the password.

### Requirement 5: Health endpoint

**User Story:** As a user, I want a health endpoint, so that I can check
that the stage is up and that my token works.

#### Acceptance Criteria

1. THE System SHALL define `GET /health` in `api/openapi.yaml` and generate
   the Go server code from it with `oapi-codegen`.
2. WHEN a request with a valid token calls `GET /health`, THE System SHALL
   return 200 with `{"status":"ok","stage":"<stage>","version":"<version>"}`.
3. IF the request has no token or an invalid token, THEN THE System SHALL
   return 401 from the API Gateway JWT authorizer.
4. WHEN a user runs `ceap health --stage dev`, THE System SHALL call
   `GET /health` with the saved token and print the response.
5. THE System SHALL answer `GET /health` in under 300 ms at p50 after a warm
   start.

### Requirement 6: Cost stays near zero when idle

**User Story:** As an operator, I want an idle stage to cost almost nothing,
so that I can keep a dev stage running.

#### Acceptance Criteria

1. THE System SHALL use on-demand billing for the DynamoDB table.
2. THE System SHALL use arm64 Lambdas on `provided.al2023` with 128 MB to
   256 MB of memory.
3. THE System SHALL create no NAT gateway, no VPC endpoint and no
   always-on compute.
4. THE System SHALL set a 30-day retention on every log group it creates.

### Requirement 7: Tests and quality gates

**User Story:** As a developer, I want tools to enforce the code standards,
so that fast building does not lower quality.

#### Acceptance Criteria

1. THE System SHALL ship unit tests for config loading, the health handler,
   the token store and the sign-in flow, with every AWS client behind a fake.
2. THE System SHALL ship CDK assertion tests for each of the three stacks,
   covering buckets, KMS, the user pool, the budget, the table, the bus, the
   API authorizer and the Lambda settings.
3. THE System SHALL run `cdk-nag` with the AwsSolutions pack in
   `make test-infra` and fail on any finding without a written reason.
4. THE System SHALL fail `make check` below 80% line coverage for
   `services/internal`.
5. THE System SHALL fail `make check` when any function nests deeper than
   4 levels, using `nestif`, `PLR1702` and `max-depth: 4`.
6. THE System SHALL fail `make check` when `depguard` finds a domain package
   that imports `internal/platform/api`, `internal/platform/mcp` or `cmd`.
7. WHEN an operator runs `make smoke STAGE=dev`, THE System SHALL sign in
   as the smoke user, expect 200 from `GET /health` with a token and 401
   without one.
8. This milestone owns no property tests.
