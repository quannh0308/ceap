# Requirements Document

## Introduction

After this milestone, a user can describe a goal for one dataset as a
program: one YAML spec plus one gap SQL file. The user can write the spec by
hand, start from a template such as catalog fill, or ask CEAP to draft it
from a sentence like "every product should have a description". CEAP
validates the spec against the dataset's confirmed schema and stores each
change as a new version. Nothing runs in this milestone: dry runs come in
milestone 5, actions in milestones 6 and 7.

## Glossary

- **Program spec:** the YAML file `program.yaml` that defines one program.
- **Gap SQL:** the file `gaps.sql`, one `SELECT` that returns one row per gap.
- **Program version:** an immutable stored copy of a spec and its gap SQL,
  numbered from 1.
- **Template:** a sample program under `programs/<name>/` that a draft can
  start from.
- **Draft:** a spec that CEAP proposes and validates but does not store.
- **Validation problem:** one error found in a spec, with a field path and a
  message.

## Requirements

### Requirement 1: Parse a program spec

**User Story:** As a data owner, I want CEAP to read my program YAML, so that
I can describe a goal in a plain file.

#### Acceptance Criteria

1. WHEN a spec in the shape of the catalog-fill example is parsed, THE System
   SHALL return a program with the keys `program`, `dataset`, `gaps`,
   `subject`, `eligibility`, `actions`, `choose`, `arbitration`, `holdout`,
   `success` and the optional key `rank`.
2. IF the YAML has a key that is not in the schema, THEN THE System SHALL
   report a validation problem at that key's path.
3. IF the YAML is not well formed, THEN THE System SHALL report one problem
   with the line and column of the error.
4. THE System SHALL apply defaults: `choose` is `best_value_minus_cost`,
   `eligibility.cooldown_days` is 0 and `arbitration.priority` is 50.
5. THE System SHALL reject a spec larger than 64 KB or a gap SQL file larger
   than 32 KB.

### Requirement 2: Validate the spec rules

**User Story:** As a data owner, I want every mistake in my spec listed at
once, so that I can fix them in one pass.

#### Acceptance Criteria

1. THE System SHALL collect all validation problems before it returns, and
   sort them by field path.
2. IF `program` does not match `^[a-z][a-z0-9-]{2,39}$`, THEN THE System
   SHALL report a problem at `program`.
3. IF `actions` is empty, or two actions have the same `kind` and `method`,
   THEN THE System SHALL report a problem at `actions`.
4. IF an action `kind` is not one of `ask`, `auto_fill`, `enrich`, `fix`,
   `hold` or `route`, THEN THE System SHALL report a problem at that action.
5. IF an `auto_fill` action has no `method` from the known set
   (`lookup_same_key`) or a `min_confidence` outside 0 to 1, THEN THE System
   SHALL report a problem at that field.
6. IF an `ask` action has no `who`, or a `channel` other than `email`, `sms`,
   `push` or `webhook`, THEN THE System SHALL report a problem at that field.
7. IF `holdout` is outside 0.01 to 0.5, or `arbitration.priority` is outside
   0 to 100, THEN THE System SHALL report a problem at that field.
8. IF a budget key is not one of `asks_per_owner_per_day`,
   `asks_per_person_per_day`, `api_spend_usd_per_day`,
   `holds_per_day`, `job_reruns_concurrent` or `job_reruns_per_day`, or its value is not a positive number, THEN THE
   System SHALL report a problem at that key.
9. IF `success` is not a known metric (`description_present_and_correct`,
   `answered`, `loss_vs_holdout`, `time_to_fix`), THEN THE System SHALL report
   a problem at `success`.
10. WHEN an action kind has no executor yet, THE System SHALL return a
    warning, not a problem, so the spec can still be stored.

### Requirement 3: Check the spec against the dataset

**User Story:** As a data owner, I want CEAP to check my spec against my
data, so that a typo in a column name fails now and not at run time.

#### Acceptance Criteria

1. IF the dataset named in `dataset` does not exist, THEN THE System SHALL
   report a problem at `dataset`.
2. IF the dataset has no version with a confirmed schema, THEN THE System
   SHALL return status 409 with code `schema_not_confirmed`.
3. IF `subject` is not a column of the confirmed schema, THEN THE System
   SHALL report a problem at `subject`.
4. IF the gap SQL is not one `SELECT` or `WITH` statement, or contains
   `INSERT`, `UPDATE`, `DELETE`, `MERGE`, `CREATE`, `DROP`, `ALTER` or a second
   statement, THEN THE System SHALL report a problem at `gaps`.
5. IF the gap SQL does not reference `{{dataset}}`, THEN THE System SHALL
   report a problem at `gaps`.
6. IF a name in `eligibility.exclude` is not a valid SQL identifier, THEN
   THE System SHALL report a problem at that entry.

### Requirement 4: Store and fetch program versions

**User Story:** As a data owner, I want each change to my program kept as a
version, so that every later run can name the exact spec it used.

#### Acceptance Criteria

1. WHEN `POST /programs` receives a valid spec and gap SQL, THE System SHALL
   store version 1, or the latest version plus 1, and return status 201 with
   the program id and version.
2. WHEN `POST /programs` receives content whose hash equals the latest
   version's hash, THE System SHALL return status 200 with the existing
   version and store nothing.
3. IF the spec has validation problems, THEN THE System SHALL return status
   400 with code `invalid_program` and every problem, and store nothing.
4. WHEN `GET /programs/{id}` is called, THE System SHALL return the latest
   version, and WHEN the query `version=<n>` is set, THE System SHALL return
   that version.
5. IF the program or version does not exist, THEN THE System SHALL return
   status 404 with code `program_not_found`.
6. WHEN two requests store a version at the same time, THE System SHALL
   store exactly one of them as each version number and return 409 with code
   `version_conflict` to the other.

### Requirement 5: Draft a program from a goal

**User Story:** As a data owner, I want CEAP to draft a spec from one
sentence or a template, so that I do not start from a blank file.

#### Acceptance Criteria

1. WHEN `POST /programs/draft` receives a dataset id and a template name,
   THE System SHALL fill the template with the dataset's entity key and
   return the spec and gap SQL without an LLM call.
2. IF the dataset's entity key has more than one column, THEN THE System
   SHALL return the draft with a problem at `subject`.
3. WHEN `POST /programs/draft` receives a dataset id and a goal sentence of
   at most 500 characters, THE System SHALL send the LLM only the dataset
   profile, the confirmed schema and at most 20 masked sample rows.
4. THE System SHALL validate every draft with the same rules as
   `POST /programs` and return the problems and warnings next to the draft.
5. IF the LLM reply is not valid YAML after 2 attempts, THEN THE System SHALL
   return status 502 with code `draft_failed`.
6. THE System SHALL NOT store a draft as a program version.

### Requirement 6: Validate and create from the CLI

**User Story:** As a developer, I want to validate a program folder on my
machine, so that CI can check program files before they reach a stage.

#### Acceptance Criteria

1. WHEN `ceap program validate <dir>` runs, THE System SHALL check the schema
   and field rules offline and exit with code 0 if there are no problems and
   1 otherwise.
2. WHEN `ceap program create <dir>` runs, THE System SHALL send the folder's
   spec and gap SQL to `POST /programs` and print the program id and version.
3. THE System SHALL print each problem as `<path>: <message>`, one per line.

### Requirement 7: Tests and quality gates

**User Story:** As the maintainer, I want this milestone covered by tests and
lint, so that later milestones build on a spec model that holds.

#### Acceptance Criteria

1. THE System SHALL have table tests for YAML parsing, every validation rule
   in Requirements 1 to 3, the store, the handlers and the CLI.
2. THE System SHALL have the property test "a valid spec survives a round
   trip": for any generated valid spec, marshal then parse gives an equal
   spec.
3. THE System SHALL keep line coverage at 80% or more for `services/internal`.
4. THE System SHALL pass `golangci-lint` with nesting of 4 or less and
   functions of 40 lines or less.
5. WHEN `make smoke STAGE=dev` runs, THE System SHALL create the catalog-fill
   program on the fixture dataset and fetch it back with the same hash.
6. THE System SHALL replace the LLM with a fake in unit tests and call it for
   real once in the smoke scenario.
