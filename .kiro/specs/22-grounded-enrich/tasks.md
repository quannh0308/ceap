# Implementation Plan: Grounded Enrich

## Tasks

- [x] 1. App skeleton and indexer
  - [x] 1.1 Manifest, stack template with S3 Vectors index and Bedrock
    permissions for the configured models only
  - [x] 1.2 Chunking, PII masking, changed-source detection, embedding
  - _Requirements: 1.1-1.3, 2.5_

- [x] 2. Enrich method
  - [x] 2.1 Retrieval, prompt, JSON parse, citation check, confidence
  - [x] 2.2 Cost per action and the daily cap
  - [x] 2.3 Property tests
  - _Requirements: 2.1-2.4, 3.1, 3.2_

- [x] 3. Checkpoint: make check green, contract test kit passes

- [x] 4. Program variant and GUI
  - [x] 4.1 `catalog-fill` variant with exact match, then grounded Enrich,
    then Ask
  - [x] 4.2 Citations on the run page; cost in the preview
  - _Requirements: 4.1_

- [x] 5. Final checkpoint
  - [x] 5.1 `make check` green, coverage at or above 80% (Go 95.3%, Python 95.75%)
  - [x] 5.2 Deploy; index the UCI descriptions; masked accuracy on dev
    (the catalog text is indexed; grounded masked accuracy 20 of 20 next
    to Auto-fill's 1.0 at coverage 0.279: see the design's live result)
  - [x] 5.3 Update doc 02 (executors), doc 08 (app list) and doc 01
    open decision on the Enrich source
  - _Requirements: 4.2_
