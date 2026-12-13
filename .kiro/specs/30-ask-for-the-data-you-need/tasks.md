# Implementation Plan: Ask for the data you need

## Tasks

- [x] 1. Template and action requirements
  - [x] 1.1 `requires` in app manifests and action kinds; manifest validation
  - [x] 1.2 Requirement matching after schema confirm; need items
  - _Requirements: 1.1, 1.4_

- [x] 2. Measured and proposed needs
  - [x] 2.1 Role coverage needs from the profile (over 5% empty)
  - [x] 2.2 Proposed domain needs from the language model; accept or reject
  - [x] 2.3 Ranking by reach and measured effect (model feature effects not built, see design.md)
  - _Requirements: 1.2, 1.3, 2.1-2.3_

- [x] 3. Checkpoint: make check green

- [x] 4. GUI: "What your data is missing" and the story sentence
  - _Requirements: 2.4_

- [x] 5. Data requests
  - [x] 5.1 "Ask the owner" through Route, Ask or hand-off; "Copy request" (built: the dataset's owner channel, `copy`, a signed `webhook` or a `hand_off` file, set with `PUT /datasets/{id}/owner`; asking by email or Slack not built, see design.md)
  - [x] 5.2 Status through the results route; auto-close on a new version (`POST /results` kind `data_request` with the request's receipt token; auto-close as delivered)
  - [x] 5.3 Gain shown on delivery; Home attention item after 30 days (the request keeps what, rows and unlocks, so a delivered need says how many rows are now actionable and which templates are now available; model score gain not built)
  - _Requirements: 3.1-3.5, 4.1, 4.2_

- [x] 6. Final checkpoint
  - [x] 6.1 `make check` green, coverage at or above 80% (Python 95.5%; demo e2e 18 of 18 after the chip wrap fix)
  - [x] 6.2 Deploy; the dev check on `online_retail_full` (see design.md, Dev check)
  - [x] 6.3 Update docs (02, 04, 06, 09 and the README, as the owner asked; 05, 08 and 11 not changed)
  - _Requirements: 5.1, 5.2_
