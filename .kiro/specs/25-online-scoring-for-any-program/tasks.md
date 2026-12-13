# Implementation Plan: Online scoring for any program

## Tasks

- [x] 1. General scorer
  - [x] 1.1 Scorer loads any program's champion; reload on promotion
  - [x] 1.2 Serverless Inference path for non-tree models
  - _Requirements: 1.1-1.3, 4.1_

- [x] 2. Feature parity
  - [x] 2.1 Split the feature job; feature lookup table
  - [x] 2.2 Shared parity test
  - _Requirements: 1.4_

- [x] 3. Checkpoint: make check green

- [x] 4. Shadow and agreement
  - _Requirements: 2.1, 2.2_

- [x] 5. Drift watch (weekly PSI and ModelDrifted item; drift per feature on the Candidates tab)
  - _Requirements: 3.1, 3.2_

- [ ] 6. Final checkpoint
  - [ ] 6.1 `make check` green, coverage at or above 80% (Go 95.0%, Python 95%; only the demo e2e fails: /data/online_retail_full scrolls 151 px sideways at 320 and 390 px, from the milestone 30 data needs card)
  - [x] 6.2 Deploy; one day of shadow scores on dev; cost in the preview (40 shadow scores agreed 40 of 40 on 2026-12-13; on dev the review-request preview shows online scoring for 2,000 records a month, under $0.01)
  - [x] 6.3 Update doc 02 section 5
  - _Requirements: 4.2_
