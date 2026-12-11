# Requirements Document

## Introduction

After this milestone, an app can bring data into CEAP on a schedule through
a connector. A connector fetches a file and hands it to the normal ingest
of milestone 2, so profiling, schema confirmation and masking stay the same.
The first-party app `csv-url-connector` pulls a CSV from an HTTPS URL every
day. Out of scope: streaming ingest, connectors that write to the lake
directly, and the App Store page (milestone 17).

## Glossary

- **Connector:** an app entry that names a dataset, a schedule and a fetch
  step that ends in the normal ingest.
- **Connector run:** one scheduled fetch that creates a new dataset version.

## Requirements

### Requirement 1: Connector contract

**User Story:** As an app author, I want one contract for bringing data, so
that my connector never bypasses ingest.

#### Acceptance Criteria

1. THE System SHALL give a connector a presigned upload for the dataset's
   landing prefix and no other write access.
2. THE System SHALL start the normal ingest when the upload completes, and
   SHALL reject files above the stage's ingest size limit.
3. THE System SHALL sign connector calls with the channel contract's
   signature scheme.

### Requirement 2: Schedule connectors

**User Story:** As a customer, I want my data refreshed daily, so that gaps
use current data.

#### Acceptance Criteria

1. WHEN a connector is enabled for a dataset, THE System SHALL create the
   schedule `ceap-<stage>-app-<id>-<dataset>` in EventBridge Scheduler.
2. THE System SHALL run at most one connector run per dataset at a time.
3. WHEN a run fails, THE System SHALL keep the last good version and show
   the failure on the dataset.

### Requirement 3: `csv-url-connector`

**User Story:** As a customer, I want to pull a CSV from a URL, so that I do
not upload it by hand.

#### Acceptance Criteria

1. THE System SHALL ship `csv-url-connector`, which downloads an `https`
   URL from its config and uploads it through the presigned upload.
2. THE System SHALL reach only the URL's host, listed in the install
   permissions.

### Requirement 4: Tests and quality gates

**User Story:** As a maintainer, I want connectors tested, so that the
milestone keeps the quality bar.

#### Acceptance Criteria

1. THE System SHALL have unit tests for the contract, the schedule and the
   single-run lock with fakes.
2. THE System SHALL keep line coverage at or above 80%.
3. WHEN `make smoke STAGE=dev` runs, THE System SHALL pull a fixture CSV
   from a test URL and see the dataset reach `READY`.
