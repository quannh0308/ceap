# Implementation Plan: Ask for the data you need

## Tasks

- [ ] 1. Template and action requirements
  - [ ] 1.1 `requires` in app manifests and action kinds; manifest validation
  - [ ] 1.2 Requirement matching after schema confirm; need items
  - _Requirements: 1.1, 1.4_

- [ ] 2. Measured and proposed needs
  - [ ] 2.1 Role coverage needs from the profile (over 5% empty)
  - [ ] 2.2 Proposed domain needs from the language model; accept or reject
  - [ ] 2.3 Ranking by reach and measured effect
  - _Requirements: 1.2, 1.3, 2.1-2.3_

- [ ] 3. Checkpoint: make check green

- [ ] 4. GUI: "What your data is missing" and the story sentence
  - _Requirements: 2.4_

- [ ] 5. Data requests
  - [ ] 5.1 "Ask the owner" through Route, Ask or hand-off; "Copy request"
  - [ ] 5.2 Status through the results route; auto-close on a new version
  - [ ] 5.3 Gain shown on delivery; Home attention item after 30 days
  - _Requirements: 3.1-3.5, 4.1, 4.2_

- [ ] 6. Final checkpoint
  - [ ] 6.1 `make check` green, coverage at or above 80%
  - [ ] 6.2 Deploy; the dev check on `online_retail_full`
  - [ ] 6.3 Update docs 02, 05, 06, 08 and 11
  - _Requirements: 5.1, 5.2_
