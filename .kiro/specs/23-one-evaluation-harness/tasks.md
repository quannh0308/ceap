# Implementation Plan: One evaluation harness

## Tasks

- [x] 1. Evaluation sets
  - [x] 1.1 Set job, frozen tables, training-overlap check
  - _Requirements: 1.1, 1.2_

- [x] 2. Candidates and scorecards
  - [x] 2.1 Candidate registry; XGBoost training writes candidates
  - [x] 2.2 Scoring job with bootstrap intervals and cost and latency
  - [x] 2.3 Offline gate
  - _Requirements: 2.1-2.3, 4.3_

- [x] 3. Checkpoint: make check green

- [ ] 4. Challenger arm and live promotion
  - [ ] 4.1 Arm assignment in the arbiter; three-arm readout (partly: `chooser.AssignLiveArm` with its property test; the arbiter does not route to a challenger and the readout has two arms)
  - [ ] 4.2 Live promotion rule (partly: `candidate.DecideLive` with tests; nothing calls it yet)
  - _Requirements: 3.1-3.3_

- [x] 5. Candidates tab and MCP tools
  - _Requirements: 4.1, 4.2_

- [ ] 6. Final checkpoint and Gate C
  - [x] 6.1 `make check` green, coverage at or above 80% (Go 95.3%, Python 95.75%)
  - [ ] 6.2 Deploy; scorecards for exact-match fill and grounded Enrich on
    the UCI set; record Gate C in doc 04 (deployed; exact match scored
    live on 1,000 hidden values and Gate C recorded as open in doc 04;
    grounded Enrich not scored while milestone 22 fixes its retrieval)
  - [x] 6.3 Update doc 02 section 5 (model training becomes evaluation)
