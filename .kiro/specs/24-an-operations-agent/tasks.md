# Implementation Plan: An operations agent

## Tasks

- [ ] 1. Attention events and the agent queue
  - _Requirements: 1.1_

- [ ] 2. Agent loop
  - [ ] 2.1 Converse tool-use loop, tool set, wrapper for tool results
  - [ ] 2.2 Limits: 20 tool calls, 2 minutes, daily budget
  - [ ] 2.3 Property tests: no write route but `propose_change`
  - _Requirements: 1.2, 1.3, 3.1, 3.2_

- [ ] 3. Checkpoint: make check green

- [ ] 4. Proposals in the GUI
  - [ ] 4.1 Proposal under its attention item, Accept and Dismiss,
    audit entries
  - [ ] 4.2 Off by default; on and accept rate in Settings
  - _Requirements: 2.1-2.4, 3.3, 4.2_

- [ ] 5. Incident evaluation set in CI
  - _Requirements: 4.1_

- [ ] 6. Final checkpoint
  - [ ] 6.1 `make check` green, coverage at or above 80%
  - [ ] 6.2 Deploy; seed one failing run on dev; check the proposal
  - [ ] 6.3 Update doc 02 (API and MCP) and doc 03 (customer journey)
