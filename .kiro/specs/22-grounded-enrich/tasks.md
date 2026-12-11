# Implementation Plan: Grounded Enrich

## Tasks

- [ ] 1. App skeleton and indexer
  - [ ] 1.1 Manifest, stack template with S3 Vectors index and Bedrock
    permissions for the configured models only
  - [ ] 1.2 Chunking, PII masking, changed-source detection, embedding
  - _Requirements: 1.1-1.3, 2.5_

- [ ] 2. Enrich method
  - [ ] 2.1 Retrieval, prompt, JSON parse, citation check, confidence
  - [ ] 2.2 Cost per action and the daily cap
  - [ ] 2.3 Property tests
  - _Requirements: 2.1-2.4, 3.1, 3.2_

- [ ] 3. Checkpoint: make check green, contract test kit passes

- [ ] 4. Program variant and GUI
  - [ ] 4.1 `catalog-fill` variant with exact match, then grounded Enrich,
    then Ask
  - [ ] 4.2 Citations on the run page; cost in the preview
  - _Requirements: 4.1_

- [ ] 5. Final checkpoint
  - [ ] 5.1 `make check` green, coverage at or above 80%
  - [ ] 5.2 Deploy; index the UCI descriptions; masked accuracy on dev
  - [ ] 5.3 Update doc 02 (executors), doc 08 (app list) and doc 01
    open decision on the Enrich source
  - _Requirements: 4.2_
