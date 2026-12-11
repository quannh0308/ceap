# Implementation Plan: Proven under load

## Tasks

- [ ] 1. Runs of any size
  - [ ] 1.1 Arbiter writes action batches; distributed map in the run
    workflow; executor takes a batch file
  - [ ] 1.2 Glue worker count from dataset size
  - [ ] 1.3 Fair share per channel
  - [ ] 1.4 Property tests
  - _Requirements: 1.1-1.4_

- [ ] 2. Checkpoint: make check green

- [ ] 3. SLO alarms and attention items
  - _Requirements: 3.1, 3.2_

- [ ] 4. Load tests
  - [ ] 4.1 Synthetic generator
  - [ ] 4.2 Run load test on 10 million rows; k6 API test
  - [ ] 4.3 Write the results into doc 10
  - _Requirements: 2.1-2.4_

- [ ] 5. Game days
  - [ ] 5.1 Four scripts with undo, dev only
  - [ ] 5.2 Run each; record results and gaps in doc 10
  - _Requirements: 4.1-4.3_

- [ ] 6. Final checkpoint
  - [ ] 6.1 `make check` green, coverage at or above 80%
  - [ ] 6.2 Deploy; delete the synthetic dataset's landing files after the
    test; leave dev as before
  - [ ] 6.3 Update doc 07 with the cost of a 10 million row run
