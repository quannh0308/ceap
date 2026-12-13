# Implementation Plan: Proven under load

## Tasks

- [x] 1. Runs of any size
  - [x] 1.1 Arbiter writes action batches; distributed map in the run
    workflow; executor takes a batch file
  - [x] 1.2 Glue worker count from dataset size
  - [x] 1.3 Fair share per channel
  - [x] 1.4 Property tests
  - _Requirements: 1.1-1.4_

- [x] 2. Checkpoint: make check green

- [x] 3. SLO alarms and attention items
  - _Requirements: 3.1, 3.2_

- [x] 4. Load tests
  - [x] 4.1 Synthetic generator
  - [x] 4.2 Run load test on 10 million rows; k6 API test
  - [x] 4.3 Write the results into doc 10
  - _Requirements: 2.1-2.4_

- [x] 5. Game days
  - [x] 5.1 Four scripts with undo, dev only
  - [x] 5.2 Run each; record results and gaps in doc 10
  - _Requirements: 4.1-4.3_

- [ ] 6. Final checkpoint
  - [x] 6.1 `make check` green, coverage at or above 80%
  - [ ] 6.2 Deploy; delete the synthetic dataset's landing files after the
    test; leave dev as before (deployed, game days undone, dataset and
    program records and the `ds_load_202612131805` table removed; the
    landing file and 8 run files in S3 still need deleting by hand)
  - [x] 6.3 Update doc 07 with the cost of a 10 million row run
