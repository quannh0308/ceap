# Implementation Plan: Online scoring for any program

## Tasks

- [ ] 1. General scorer
  - [ ] 1.1 Scorer loads any program's champion; reload on promotion
  - [ ] 1.2 Serverless Inference path for non-tree models
  - _Requirements: 1.1-1.3, 4.1_

- [ ] 2. Feature parity
  - [ ] 2.1 Split the feature job; feature lookup table
  - [ ] 2.2 Shared parity test
  - _Requirements: 1.4_

- [ ] 3. Checkpoint: make check green

- [ ] 4. Shadow and agreement
  - _Requirements: 2.1, 2.2_

- [ ] 5. Drift watch
  - _Requirements: 3.1, 3.2_

- [ ] 6. Final checkpoint
  - [ ] 6.1 `make check` green, coverage at or above 80%
  - [ ] 6.2 Deploy; one day of shadow scores on dev; cost in the preview
  - [ ] 6.3 Update doc 02 section 5
  - _Requirements: 4.2_
