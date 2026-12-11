# Implementation Plan: A GUI people understand

## Overview

Backend facts first, then the design system, then the shell, then pages in
the order a person meets them. Each task is one commit with its tests and
keeps `make check` green.

## Tasks

- [x] 1. Backend facts the pages need
  - [x] 1.1 Find and fix why the catalog-fill-full readout has no outcomes;
    record the cause in the commit message
  - [x] 1.2 Add `DatasetSummary.updatedAt`
  - [x] 1.3 Add the funnel remainder to `Preview` so the funnel adds up
  - [x] 1.4 Add `GET /programs/{id}/actions` without secret values
  - [x] 1.5 Regenerate the web API types; Go tests for each change
  - _Requirements: 9.1, 9.2, 9.3, 9.4_

- [x] 2. Material 3 design system
  - [x] 2.1 Replace `tokens.css` with M3 color roles (light and dark),
    type scale, elevation, shape and motion tokens
  - [x] 2.2 Add `web/src/ui/` components: Button, Card, Chip, Tabs, Dialog,
    Snackbar, DataTable, Skeleton, EmptyState, ErrorState, IdText,
    RelativeTime
  - [x] 2.3 Add `words.ts`, `format.ts` and `sentences.ts` with property tests
  - _Requirements: 2.1, 2.3, 2.4, 8.1, 8.2, 8.4, 8.5, 8.6_

- [x] 3. App shell and navigation
  - [x] 3.1 Navigation rail and bottom bar with Home, Data, Programs, Apps;
    top app bar with Settings
  - [x] 3.2 Remove the stage list; add the route redirects
  - [x] 3.3 Settings page with Models, Agent access and About
  - _Requirements: 1.1, 1.2, 1.3, 1.6, 7.2, 7.3_

- [x] 4. Checkpoint: make check green, no page wider than the viewport

- [x] 5. Home dashboard
  - [x] 5.1 Attention items, program cards with result sentence, next run
  - [x] 5.2 First-time empty state
  - _Requirements: 1.4, 1.5_

- [x] 6. Program page
  - [x] 6.1 `/programs/:id` with Overview (result sentence, result bars,
    window picker, funnel, waiting state)
  - [x] 6.2 Runs tab with the confirm dialog for a real run
  - [x] 6.3 Setup tab showing saved state with Edit per section
  - [x] 6.4 Model tab
  - [x] 6.5 Programs list as cards with goal first
  - _Requirements: 3.1-3.7_

- [x] 7. Run page with the funnel and example records
  - _Requirements: 5.1-5.4_

- [x] 8. New program flow
  - [x] 8.1 Six steps with progress, Back, Next and a saved draft
  - [x] 8.2 Dataset picker, goal examples and template cards, plain plan
  - [x] 8.3 Practice run, Connect actions and Start with the dialog
  - _Requirements: 4.1-4.6_

- [x] 9. Data pages
  - [x] 9.1 Data list table, dataset page with Overview and Columns tabs,
    confirm and edit states, Show more
  - [x] 9.2 Upload with formats, size and what happens next
  - _Requirements: 6.1-6.5_

- [x] 10. Apps pages in M3 with icons and categories
  - _Requirements: 7.1_

- [x] 11. Checkpoint: make check green

- [x] 12. Demo, guide and accessibility
  - [x] 12.1 Update demo handlers and the Playwright walk at 1280 and 390 px
  - [x] 12.2 axe checks in vitest and Playwright with no serious issue
  - [x] 12.3 New screenshots and `docs/06-gui-guide.md`
  - _Requirements: 8.3, 8.4, 10.1, 10.2, 10.3_

- [x] 13. Final checkpoint
  - [x] 13.1 `make check` green with web coverage at or above 80%
  - [x] 13.2 Deploy the changed stacks to dev
  - [x] 13.3 Repeat the `ux-review.md` walk on the deployed site and fix
    what still fails (done as a demo-mode walk; the signed-in walk of the
    deployed site is left to a person, see the status table in `ux-review.md`)
  - [x] 13.4 Self-review against `code-standards.md`
  - _Requirements: 10.1-10.3_

- [ ] 14. Polish after the design review
  - [x] 14.1 Run funnel second bar: a heading line ("Of the N CEAP acted on")
    and one colour role per segment
  - [x] 14.2 Programs that have not run: "Not run yet" and a "Start a
    practice run" text button to the Runs tab
  - [x] 14.3 Home: a filled "New program" button in the Your programs header
  - [x] 14.4 Example records show the filled value (Auto-fill) and the
    question (Ask), "--" when absent
  - [x] 14.5 Words: "control group" in app summaries, acronym casing in names
    made from ids
  - [x] 14.6 Navigation rail reaches the bottom of long pages
  - [x] 14.7 README status line
  - [ ] 14.8 `make check` green, new screenshots, deploy to dev, bundle check
  - _Requirements: 5.3, 8.1, 8.2, 10.1_

## Notes

- Depends on milestones 13-17 and on the sign-in fix of 2026-12-11.
- No UI framework is added; the components are ours, styled with the M3
  tokens.
