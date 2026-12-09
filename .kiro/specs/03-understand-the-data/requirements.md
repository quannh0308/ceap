# Requirements Document

## Introduction

After this milestone, a user can open a `READY` dataset and see a schema
proposal: the entity key, the time column, the PII columns and a short
meaning for each column. Rules in code find the candidates, and an LLM on
Bedrock picks and labels them from the profile and at most 20 masked
sample rows. The user confirms or corrects the proposal with
`PATCH /datasets/{id}/schema`, and the confirmed schema is kept per dataset
version. Out of scope: program specs and gaps (milestone 4 and 5), the MCP
tool `explain_dataset` (milestone 9) and the GUI form (milestone 13).

## Glossary

- **Entity key**: one or two columns that name the subject a gap is about,
  such as `stock_code`. Values may repeat across rows.
- **Time column**: the column that orders events for a subject, such as
  `invoice_date`.
- **PII column**: a column that holds personal data. Its values are masked
  before any LLM call and hidden in profile responses.
- **Categorical-safe column**: a `string` or `boolean` column with at most
  50 distinct values, no PII detector hit and not marked PII.
- **Masked value**: a value with each letter replaced by `a` or `A` and
  each digit by `9`, cut to 24 characters.
- **Schema proposal**: the entity key, time column, PII columns and
  meanings that CEAP suggests, with its source `llm`, `rules` or
  `previous`.
- **Schema status**: `NONE`, `PROPOSED`, `NEEDS_INPUT` or `CONFIRMED`.

## Requirements

### Requirement 1: Find key and time candidates with rules

**User Story:** As a data owner, I want CEAP to find likely key and time
columns, so that I start from a good guess.

#### Acceptance Criteria

1. WHEN a dataset version becomes `READY`, THE System SHALL start the
   schema proposal for that version within 1 minute.
2. THE System SHALL treat a column as an entity key candidate only if its
   type is `string` or `bigint`, at most 1% of its values are null, and its
   distinct ratio is at least 0.001.
3. THE System SHALL rank key candidates with a name part (split on `_`)
   of `id`, `code`, `key`, `number` or `no` first, non-PII columns before PII columns, then by
   distinct ratio.
4. THE System SHALL treat a column as a time candidate only if its type is
   `timestamp` or `date` and at most 1% of its values are null.
5. IF no column is a key candidate, THEN THE System SHALL set the schema
   status to `NEEDS_INPUT` and list the two columns with the highest
   distinct ratio as a suggested pair.

### Requirement 2: Detect PII columns

**User Story:** As a data owner, I want CEAP to spot personal data, so that
it is never sent to the LLM or shown in previews.

#### Acceptance Criteria

1. THE System SHALL mark a column PII if a name part (split on `_`) is
   `email`,
   `phone`, `name`, `address`, `zip`, `postcode`, `customer`, `user`,
   `account`, `birth` or `ip`.
2. THE System SHALL mark a column PII if any sampled value matches an
   email, a phone number of 9 or more digits, a 13-19 digit number that
   passes the Luhn check, or an IPv4 address.
3. THE System SHALL run PII detection on raw values inside the proposer
   Lambda only, and SHALL never write raw sample rows to any store or log.
4. THE System SHALL keep every detector hit in the PII list, even when the
   LLM does not label the column PII.

### Requirement 3: Mask before any LLM call

**User Story:** As a data owner, I want every value that could be personal
masked before the LLM sees it, so that my data stays private.

#### Acceptance Criteria

1. THE System SHALL send the LLM the profile and at most 20 sample rows,
   never a full table.
2. THE System SHALL pass a sample value or top value unmasked only if its
   column is categorical-safe, and SHALL mask all other values.
3. THE System SHALL drop min, max and mean of PII columns from the prompt,
   and SHALL mask min and max of every other `string` column that is not
   categorical-safe.
4. IF a built prompt has more than 20 sample rows or more than 24,000
   characters, THEN THE System SHALL refuse to send it and use the rules-only
   proposal.

### Requirement 4: Let the LLM propose, let code decide

**User Story:** As a data owner, I want the LLM to add meaning, so that the
proposal reads well, while code keeps the choice safe.

#### Acceptance Criteria

1. THE System SHALL call Bedrock with the model in `CEAP_BEDROCK_MODEL_ID`,
   temperature 0, a 20 second timeout and one retry on throttling.
2. THE System SHALL accept the LLM's entity key and time column only if
   they pass the rules in Requirement 1, and SHALL use the top rule
   candidate otherwise.
3. THE System SHALL set the PII list to the union of detector hits and LLM
   labels.
4. THE System SHALL keep each meaning as plain text of at most 60
   characters, and drop meanings for unknown columns.
5. IF Bedrock fails or returns output that does not match the tool schema,
   THEN THE System SHALL store the rules-only proposal with source `rules`.

### Requirement 5: Confirm or correct the schema

**User Story:** As a data owner, I want to confirm or fix the proposal, so
that later programs use the right key, time and PII columns.

#### Acceptance Criteria

1. WHEN a user calls `PATCH /datasets/{id}/schema` with a valid body, THE
   System SHALL store the schema on that version with status `CONFIRMED`,
   the user's token subject and the time, and return 200.
2. IF a named column does not exist, the entity key has 0 or more than 2
   columns, or the time column is not `timestamp`, `date` or `bigint`, THEN
   THE System SHALL return 400 with the field name.
3. IF the body's `version` is not the latest version or that version is not
   `READY`, THEN THE System SHALL return 409.
4. WHEN a user runs `ceap dataset confirm <id>`, THE System SHALL show the
   proposal, let the user accept or edit each field, and send the PATCH.

### Requirement 6: Read the schema and a masked profile

**User Story:** As a data owner, I want to see the proposal and a profile
that hides personal data, so that I can review it safely.

#### Acceptance Criteria

1. WHEN a user calls `GET /datasets/{id}`, THE System SHALL include the
   schema block with status, source, entity key, time column, PII columns,
   meanings and reasons.
2. WHEN a user calls `GET /datasets/{id}/profile`, THE System SHALL return
   `min`, `max` and `topValues` as null with `"masked": true` for every PII
   column in the proposal or the confirmed schema.

### Requirement 7: Keep corrections across versions

**User Story:** As a data owner, I want my corrections kept when I upload a
new version, so that I do not confirm the same thing twice.

#### Acceptance Criteria

1. WHEN a new version becomes `READY` and the previous version has a
   confirmed schema whose columns all exist with the same types, THE System
   SHALL propose that schema with source `previous` and skip the LLM call.
2. IF any confirmed column is missing or changed type, THEN THE System
   SHALL run the full proposal and list the changed columns in the reasons.

### Requirement 8: Tests and quality gates

**User Story:** As a developer, I want the proposal and masking code tested
and linted, so that the LLM never sees personal data.

#### Acceptance Criteria

1. THE System SHALL ship Go table tests for key and time detection, PII
   detection, masking, prompt building, the merge of LLM and rules, schema
   validation and the PATCH handler.
2. THE System SHALL ship a `rapid` property test: for any table and any PII
   value planted in a PII or non-categorical-safe `string` column, the built prompt
   does not contain that value.
3. THE System SHALL replace Bedrock with a fake in all unit tests.
4. THE System SHALL ship CDK assertion tests for the proposer Lambda, its
   IAM scope (one Bedrock model, the state table, the Athena workgroup) and
   the new state machine step, and pass `cdk-nag`.
5. THE System SHALL keep line coverage at or above 80% for
   `services/internal` and `jobs/src`, and nesting at 4 levels or less.
6. WHEN an operator runs `make smoke STAGE=dev`, THE System SHALL make one
   real Bedrock call on a new dataset `smoke_schema_<yyyymmddhhmm>` built
   from `fixtures/online_retail.csv`, expect source `llm`, entity key
   `stock_code`, time column `invoice_date` and `customer_id` in the PII
   list, then confirm the schema.
