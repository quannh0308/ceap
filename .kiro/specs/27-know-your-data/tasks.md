# Implementation Plan: Know your data

## Overview

GUI bugs first, then the data facts, then checks, then the learned scan,
then fit and the GUI. Each task is one commit with its tests.

## Tasks

- [x] 1. GUI bug sweep and fixes
  - [x] 1.1 Store the full schema explanation; "Show more" shows it
  - [x] 1.2 Playwright sweep: console errors, failed requests, dead links,
    cut-off text at four widths, light and dark
  - [x] 1.3 A failing test, then the fix, for each bug; list in `bugs.md`
  - _Requirements: 5.1-5.3_

- [ ] 2. What this data is
  - [x] 2.1 Profile job: histogram buckets and rows per day
  - [x] 2.2 Proposer: summary sentence; stored with the schema
  - [x] 2.3 "What this data is" card and column charts
  - [x] 2.4 Move the charts to Apache ECharts (`ui/Chart.tsx`, M3 theme,
    lazy-loaded) with text fallbacks (Requirement 1.6)
  - [x] 2.5 "About this data" story from the proposer, numbers from the
    findings, confirmed with the schema (Requirement 1.5)
  - _Requirements: 1.1-1.6_

- [x] 3. Checkpoint: make check green

- [ ] 4. Checks and findings (`data-insights`)
  - [x] 4.1 Manifest `checks` contribution; default install on first deploy
    (the App Store label is a web task, with 7.3)
  - [x] 4.2 Built-in checks compiled to one Glue pass; findings items
  - [ ] 4.3 Proposed checks with rule validation; Checks tab to review
    (done: rule validation, proposer output, `CHECK#` items, routes, the
    checks job; left: the Checks tab in the GUI and demo handlers)
  - [x] 4.4 Trend against the previous version; attention item on growth
  - _Requirements: 2.1, 2.2, 2.4, 2.5, 4.1, 4.2_

- [x] 5. Learned scan (`anomaly-watch`)
  - _Requirements: 2.3, 4.4_

- [ ] 6. Checkpoint: make check green

- [ ] 7. Fit and fix
  - [ ] 7.1 Fit from the chooser rules; predictability sample
  - [ ] 7.2 "Fix it with a program" into the new program flow;
    "Mark as expected"
  - [ ] 7.3 Data health card; disabled-app notes (done: the card with the
    fit chip, trend, source, "Fix it with a program" and the Data health
    chart, and the App Store "Installed by default" label; left: the
    disabled-app notes)
  - _Requirements: 3.1-3.4, 4.3_

- [ ] 8. Final checkpoint
  - [ ] 8.1 `make check` green, coverage at or above 80%
  - [ ] 8.2 Deploy; re-ingest check on `online_retail_full` shows the
    findings in Requirement 6.2
  - [ ] 8.3 Update docs 02, 05, 06, 08 and the guide screenshots
  - _Requirements: 6.1, 6.2_
