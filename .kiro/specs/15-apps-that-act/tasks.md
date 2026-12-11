# Implementation Plan: Apps that act

## Overview

Add the channel contract and dispatch, accept app channels in programs, add
the per-app stack and install for Lambda and external apps, then ship the
two first-party apps. Each task is one commit with its tests.

## Tasks

- [x] 1. Add the channel contract
  - [x] 1.1 Add `SignBody`, `DispatchAction` and `ParseChannelRef`
  - [x] 1.2 Tests with a fake invoker and the `rapid` tamper test
  - _Requirements: 1.1, 1.2, 1.3, 1.4, 1.5_

- [ ] 2. Accept app channels in programs and the executor
  - [ ] 2.1 Validate `app:<id>/<name>` against installed apps
  - [ ] 2.2 Dispatch app channels in `cmd/executor` after approval
  - [ ] 2.3 Tests, including one result per action under retries
  - _Requirements: 2.1, 2.2, 2.3, 2.4, 6.1_

- [ ] 3. Checkpoint: make check green

- [ ] 4. Add the per-app stack and Lambda install
  - [ ] 4.1 Add the app stack construct and its synth to the artifacts
    bucket
  - [ ] 4.2 Install and uninstall Lambda apps through CloudFormation
  - [ ] 4.3 CDK assertions, including the cross-app secret test
  - _Requirements: 3.1, 3.2, 3.3, 3.4, 6.2_

- [ ] 5. Add external apps
  - [ ] 5.1 Store the endpoint and signing key at install
  - [ ] 5.2 Tests for https only and the one-time key display
  - _Requirements: 4.1, 4.2_

- [ ] 6. Ship `slack-ask` and `github-route`
  - [ ] 6.1 Add both apps with manifests, handlers and tests
  - _Requirements: 5.1, 5.2_

- [ ] 7. Final checkpoint
  - [ ] 7.1 `make check` green with coverage at or above 80%
  - [ ] 7.2 Smoke tests for both apps on dev
  - [ ] 7.3 Self-review against `code-standards.md`
  - _Requirements: 6.3, 6.4_

## Notes

- Slack uses a bot token (open decision 2 of `docs/08-app-store.md`).
- Depends on milestone 14 for the manifest, catalog and registry.
