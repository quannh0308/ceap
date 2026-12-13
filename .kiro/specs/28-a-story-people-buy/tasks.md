# Implementation Plan: A story people buy

## Tasks

- [ ] 1. One story source
  - [ ] 1.1 `story.yaml` with headline, steps, safe-by-design facts and
    packs; proof lines from `make story-proof STAGE=dev`
  - [ ] 1.2 Tests: every proof and safety fact has a source that exists
  - _Requirements: 1.1, 4.3, 5.2_

- [ ] 2. README rewrite
  - [ ] 2.1 Story block first (headline, fig9, proof, for / not for,
    packs, safe by design, try it), engineering after
  - [ ] 2.2 README check script in `make check`
  - [ ] 2.3 GitHub description and topics text in `positioning.md` for
    the owner to set
  - _Requirements: 1.1-1.4, 5.1_

- [ ] 3. Signed-out welcome page and "Try the demo"
  - _Requirements: 2.1, 2.2, 5.1_

- [ ] 4. Use case packs in the App Store, with the "coming soon" pack
  - _Requirements: 3.1-3.3_

- [ ] 5. Checkpoint: make check green

- [ ] 6. Bank walkthrough
  - [ ] 6.1 Record a real fraud-check run on the PaySim fixture into demo data
  - [ ] 6.2 Guided tour in demo mode
  - [ ] 6.3 `docs/11-for-banks.md`
  - _Requirements: 4.1-4.3, 6.2_

- [ ] 7. Same words everywhere: screen titles and empty states
  - _Requirements: 1.5_

- [ ] 8. Story review and final checkpoint
  - [ ] 8.1 Five-second and first-run tests by a no-context reviewer;
    fixes; `story-review.md`
  - [ ] 8.2 `make check` green; deploy web; new screenshots
  - _Requirements: 6.1_
