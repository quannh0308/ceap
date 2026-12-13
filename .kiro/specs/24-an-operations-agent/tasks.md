# Implementation Plan: An operations agent

## Tasks

- [x] 1. Attention events and the agent queue
  - _Requirements: 1.1_

- [x] 2. Agent loop
  - [x] 2.1 Converse tool-use loop, tool set, wrapper for tool results
  - [x] 2.2 Limits: 20 tool calls, 2 minutes, daily budget
  - [x] 2.3 Property tests: no write route but `propose_change`
  - _Requirements: 1.2, 1.3, 3.1, 3.2_

- [x] 3. Checkpoint: make check green

- [x] 4. Proposals in the GUI
  - [x] 4.1 Proposal under its attention item, Accept and Dismiss,
    audit entries
  - [x] 4.2 Off by default; on and accept rate in Settings
  - _Requirements: 2.1-2.4, 3.3, 4.2_

- [x] 5. Incident evaluation set in CI
  - _Requirements: 4.1_

- [x] 6. Final checkpoint
  - [x] 6.1 `make check` green, coverage at or above 80%
  - [x] 6.2 Deploy; seed one failing run on dev; check the proposal
  - [x] 6.3 Update doc 02 (API and MCP) and doc 03 (customer journey)

Open after the build (see design.md, As built): publishers for
`ConnectionDisabled`, `InstallFailed`, `ConnectorStalled` and
`ReadoutDropped`; the `search_logs` and `get_trace` tools; a program diff
view on Accept; decisions by approval token.
