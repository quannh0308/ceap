# Implementation Plan: The App Store page

## Overview

Add enable per program and the config route, then the GUI pages, then the
MCP read tools and the guide. Each task is one commit with its tests.

## Tasks

- [x] 1. Add enable per program and the config route
  - [x] 1.1 Add the routes to `api/openapi.yaml` and regenerate
  - [x] 1.2 Add the handlers, the audit writes and the enabled-app check in
    program validation and the draft path
  - [x] 1.3 Handler tests and CDK assertions
  - _Requirements: 2.2, 2.3, 2.4, 3.1, 3.2_

- [x] 2. Checkpoint: make check green

- [ ] 3. Build the App Store pages
  - [ ] 3.1 Add `/apps` and `/apps/:id` with install, config and uninstall
  - [ ] 3.2 Show enabled apps on the program page and filter templates
  - [ ] 3.3 Component tests with `msw`
  - _Requirements: 1.1, 1.2, 2.1, 3.3, 5.1_

- [ ] 4. Add `list_apps` and `explain_app`
  - [ ] 4.1 Generate the tools and test them
  - _Requirements: 4.1, 4.2_

- [ ] 5. Extend demo mode and the GUI guide
  - [ ] 5.1 Add demo handlers, a Playwright walk and a guide section
  - _Requirements: 5.2_

- [ ] 6. Final checkpoint
  - [ ] 6.1 `make check` green with coverage at or above 80%
  - [ ] 6.2 Smoke test install, enable and uninstall on dev
  - [ ] 6.3 Self-review against `code-standards.md`
  - _Requirements: 5.3, 5.4_

## Notes

- Depends on milestones 14-16.
- Only the four first-party apps are in scope until this milestone ships.
