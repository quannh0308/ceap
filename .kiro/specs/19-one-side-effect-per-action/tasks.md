# Implementation Plan: One side effect per action

## Tasks

- [x] 1. Send the key from the executor
  - [x] 1.1 Derive the key, add the header and body field, update the
    contract in `docs/08-app-store.md`
  - [x] 1.2 Unit tests: same key on every retry
  - _Requirements: 1.1, 1.2_

- [x] 2. Keys in the appkit
  - [x] 2.1 Keys table in the app stack template with TTL
  - [x] 2.2 Conditional put, stored result, 409 on in progress, stale rule
  - [x] 2.3 `slack-ask` and `github-route` use it
  - [x] 2.4 `rapid` property test for at most one outside call
  - _Requirements: 2.1-2.4, 4.1_

- [x] 3. Checkpoint: make check green

- [x] 4. Channel rate limits
  - [x] 4.1 `rateLimit` in the manifest schema and validation
  - [x] 4.2 Token bucket in the executor, delay instead of fail
  - [x] 4.3 "Over the rate limit" count in the readout and the run page
  - _Requirements: 3.1-3.3_

- [x] 5. Final checkpoint
  - [x] 5.1 `make check` green, coverage at or above 80%
  - [x] 5.2 Deploy, then the dev smoke with a fake Slack endpoint (ran
    `TestSlackAskPostsOnceForOneKey` on dev: installs slack-ask, runs its
    handler against the deployed keys table with a fake Slack server, 3
    concurrent calls and 1 retry, one post; then uninstalls)
  - [x] 5.3 Self-review against `code-standards.md`
  - _Requirements: 4.2_
