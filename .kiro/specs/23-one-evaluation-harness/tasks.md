# Implementation Plan: One evaluation harness

## Tasks

- [ ] 1. Evaluation sets
  - [ ] 1.1 Set job, frozen tables, training-overlap check
  - _Requirements: 1.1, 1.2_

- [ ] 2. Candidates and scorecards
  - [ ] 2.1 Candidate registry; XGBoost training writes candidates
  - [ ] 2.2 Scoring job with bootstrap intervals and cost and latency
  - [ ] 2.3 Offline gate
  - _Requirements: 2.1-2.3, 4.3_

- [ ] 3. Checkpoint: make check green

- [ ] 4. Challenger arm and live promotion
  - [ ] 4.1 Arm assignment in the arbiter; three-arm readout
  - [ ] 4.2 Live promotion rule
  - _Requirements: 3.1-3.3_

- [ ] 5. Candidates tab and MCP tools
  - _Requirements: 4.1, 4.2_

- [ ] 6. Final checkpoint and Gate C
  - [ ] 6.1 `make check` green, coverage at or above 80%
  - [ ] 6.2 Deploy; scorecards for exact-match fill and grounded Enrich on
    the UCI set; record Gate C in doc 04
  - [ ] 6.3 Update doc 02 section 5 (model training becomes evaluation)
