# Implementation Plan: A story people buy

## Tasks

- [x] 1. One story source
  - [x] 1.1 `story.yaml` with headline, steps, safe-by-design facts and
    packs; proof lines from the dev readouts of 2026-12-13, kept in
    `docs/proof/2026-12-13.md`
  - [x] 1.2 Tests: every proof and safety fact has a source that exists
  - _Requirements: 1.1, 4.3, 5.2_

- [x] 2. README rewrite
  - [x] 2.1 Story block first (headline, fig9, proof, for / not for,
    packs, safe by design, try it), engineering after
  - [x] 2.2 README check in `make check` (a vitest test in
    `web/src/content/story.test.ts`, run by `make test-web`)
  - [x] 2.3 GitHub description and topics text in `positioning.md` for
    the owner to set
  - _Requirements: 1.1-1.4, 5.1_

- [x] 3. Signed-out welcome page and "Try the demo" ("Try the demo" opens
  the README's laptop demo, because the deployed build ships no demo data)
  - _Requirements: 2.1, 2.2, 5.1_

- [x] 4. Use case packs in the App Store, with the "coming soon" pack
  (packs live in `story.yaml`; `GET /apps` is unchanged)
  - _Requirements: 3.1-3.3_

- [ ] 5. Checkpoint: make check green

- [ ] 6. Bank walkthrough
  - [x] 6.1 Record a real fraud-check run on the PaySim fixture into demo data
    (`make demo-record`, recorded 2026-12-13 on dev; the gap SQL's payment
    clock is shifted so fixture day 7 is the run day; the run found 59
    payments and held none, because none scored at or above 0.8, so the
    walkthrough shows no held payment and the result has no outcomes yet)
  - [x] 6.2 Guided tour in demo mode (five steps, skippable, keyboard
    reachable; the furthest step is counted in this browser only and shown
    in Settings > About in demo mode)
  - [x] 6.3 `docs/11-for-banks.md`
  - _Requirements: 4.1-4.3, 6.2_

- [x] 7. Same words everywhere: screen titles and empty states
  - _Requirements: 1.5_

- [ ] 8. Story review and final checkpoint
  - [x] 8.1 Five-second and first-run tests by a no-context reviewer;
    fixes; `story-review.md` (run as a written checklist by the builder,
    because the host refused a separate reviewer agent; a fresh-reader pass
    is still owed)
  - [ ] 8.2 `make check` green; deploy web; new screenshots
  - _Requirements: 6.1_
