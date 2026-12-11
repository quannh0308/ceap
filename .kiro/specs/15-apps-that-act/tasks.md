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

- [x] 2. Accept app channels in programs and the executor
  - [x] 2.1 Validate `app:<id>/<name>` against installed apps
  - [x] 2.2 Dispatch app channels in `cmd/executor` after approval
  - [x] 2.3 Tests, including one result per action under retries
  - _Requirements: 2.1, 2.2, 2.3, 2.4, 6.1_

- [x] 3. Checkpoint: make check green

- [x] 4. Add the per-app stack and Lambda install
  - [x] 4.1 Add the app stack construct and its synth to the artifacts
    bucket
  - [x] 4.2 Install and uninstall Lambda apps through CloudFormation
  - [x] 4.3 CDK assertions, including the cross-app secret test
  - _Requirements: 3.1, 3.2, 3.3, 3.4, 6.2_

- [x] 5. Add external apps
  - [x] 5.1 Store the endpoint and signing key at install
  - [x] 5.2 Tests for https only and the one-time key display
  - _Requirements: 4.1, 4.2_

- [x] 6. Ship `slack-ask` and `github-route`
  - [x] 6.1 Add both apps with manifests, handlers and tests
  - _Requirements: 5.1, 5.2_

- [x] 7. Final checkpoint
  - [x] 7.1 `make check` green with coverage at or above 80%
  - [ ] 7.2 Smoke tests for both apps on dev (written, not run: no Slack token or test GitHub repo in the dev stage)
  - [x] 7.3 Self-review against `code-standards.md`
  - _Requirements: 6.3, 6.4_

## Notes

- Slack uses a bot token (open decision 2 of `docs/08-app-store.md`).
- Depends on milestone 14 for the manifest, catalog and registry.
