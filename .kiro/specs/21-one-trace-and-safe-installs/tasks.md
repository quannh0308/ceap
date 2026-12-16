# Implementation Plan: One trace and safe installs

## Tasks

- [x] 1. Tracing and structured logs
  - [x] 1.1 X-Ray on every Lambda and the state machines (CDK)
  - [x] 1.2 `internal/platform/obs` JSON log handler with trace, run and action ids
  - [x] 1.3 `X-Ceap-Trace` to apps; Python jobs log JSON
  - [x] 1.4 One CloudWatch dashboard per stage; trace link on the run page
  - _Requirements: 1.1-1.5_

- [x] 2. Checkpoint: make check green

- [x] 3. Contract test kit
  - [x] 3.1 `appkit/contracttest` with the six checks
  - [x] 3.2 Run it on every first-party app in CI; doc 08 section
  - _Requirements: 2.1-2.3_

- [x] 4. Install saga
  - [x] 4.1 State machine with undo steps; install route answers 202
  - [x] 4.2 Fail-each-step tests; App Store page polls install status
  - _Requirements: 3.1-3.3_

- [x] 5. Final checkpoint
  - [x] 5.1 `make check` green, coverage at or above 80%
  - [x] 5.2 Deploy; trace one live run end to end; install and uninstall
    one app on dev and leave none installed (2026-12-13: practice run of
    `catalog-fill` traced as one X-Ray trace, 138 s, with `ceap-dev-api`
    and `ceap-dev-arbiter`; `github-route` installed through
    `ceap-dev-install` (SUCCEEDED) and uninstalled, stack gone)
  - [x] 5.3 Update doc 02 architecture and doc 07 operations
