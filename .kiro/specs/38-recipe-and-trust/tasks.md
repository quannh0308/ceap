# Implementation Plan: Training recipe and trust

## Tasks

- [ ] 0. Contract: optional `recipe`, `trust`, `reason` on `ModelVersion` and `LearnedModel`, `failed_checks` state, `make generate`

- [ ] 1. Trust package (`jobs/src/ceap_jobs/trust`)
  - [ ] 1.1 `check_labels` with the five checks and the base rate; 98.7% positives fails `negatives`
  - [ ] 1.2 Isotonic and Platt calibration, Brier score, reliability table
  - [ ] 1.3 Bootstrap 95% intervals for AUC, AUC gap and top-10% gain
  - [ ] 1.4 `build_recipe`, code versions, Iceberg snapshot ids
  - _Requirements: 1.1, 2.1-2.4, 3.1-3.2, 4.1_

- [ ] 2. Brain path
  - [ ] 2.1 Sorted examples, calibration slice, `scale_pos_weight`, checks before training
  - [ ] 2.2 Calibration gate, calibrated chances in scores; recipe and trust on the version and the state
  - [ ] 2.3 Reproducibility test from a saved recipe
  - _Requirements: 1.1-1.4, 2.3, 3.3-3.4_

- [ ] 3. SageMaker path
  - [ ] 3.1 Features job: checks, calibration slice, `score/` files, recipe in the manifest
  - [ ] 3.2 Evaluate job: calibration, intervals, gate, recipe and trust in `model.json`
  - [ ] 3.3 State machine: `ReadManifest`, `Checks` choice, recipe and trust on the version item
  - _Requirements: 1.1, 2.3, 3.1-3.3_

- [ ] 4. API and model cards
  - [ ] 4.1 Registry and brain state read `recipe`, `trust`, `reason`; old versions leave them out
  - [ ] 4.2 Trust line, intervals, reliability table and "Recipe" fold on both cards
  - _Requirements: 1.3, 5.1-5.2_

- [ ] 5. Deploy to dev, learn on `olist_orders_full`, check the cards live
