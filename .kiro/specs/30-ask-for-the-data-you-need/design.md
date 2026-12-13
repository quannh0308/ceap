# Design Document: Ask for the data you need

## Overview

Three sources of data needs feed one list on the dataset page: template
requirements (deterministic), role coverage (measured) and domain needs
(proposed by the language model, accepted by a person). A need can become
a data request sent through an existing channel, and it closes when a new
dataset version brings the column.

## Architecture

```mermaid
flowchart LR
  CONF[schema confirmed] --> REQ[template requirements<br/>from app manifests]
  CONF --> COV[role coverage<br/>from profile]
  CONF --> LLM[proposed needs<br/>person accepts]
  REQ --> NEEDS[(data needs)]
  COV --> NEEDS
  LLM --> NEEDS
  NEEDS --> RANK[rank by reach and<br/>measured effect]
  RANK --> PAGE[dataset page:<br/>What your data is missing]
  PAGE -->|Ask the owner| CH[Route / Ask / hand-off]
  CH --> OWNER[data owner]
  OWNER -->|status| RES[POST /results]
  NEWV[new dataset version] --> CLOSE[close delivered needs,<br/>offer unlocked templates]
```

## Components and Interfaces

### Manifest `requires`

Every template declares what it needs, so the comparison is data, not
code:

```yaml
templates:
  - id: review-request
    requires:
      roles: [customer]
      columns:
        - {role: contact, kinds: [email, phone], why: "to ask the customer"}
        - {kind: delivered_at, why: "to ask after delivery"}
```

Action kinds carry the same: Ask requires a contact for its `who`.

### Need item

```json
{
  "needId": "template:review-request:contact",
  "source": "template",
  "what": "a customer email or phone number",
  "why": "CEAP cannot ask any customer anything without a way to reach them",
  "unlocks": ["review-request", "slack-ask (customers)"],
  "reach": {"subjects": 5974, "rows": 824364},
  "effect": {"measured": false},
  "suggested": {"column": "customer_email", "type": "string", "personal": true},
  "status": "open",
  "request": null
}
```

### Measured effect

- Empty role column: rows no program can act on = the empty count.
- Model feature: when a model exists for a program on a comparable
  dataset, the evaluation harness (milestone 23) scores the model with and
  without the feature; the difference is the effect. Until milestone 23 is
  built, model effects are "not measured".

### API

```text
GET  /datasets/{id}/needs                    -> needs, ranked
PUT  /datasets/{id}/needs/{needId}           -> accept | reject (proposed only, approvers)
POST /datasets/{id}/needs/{needId}/request   -> create a data request via the owner channel
```

MCP read tool `list_data_needs`; `explain_dataset` includes the top 3.

### GUI

Dataset Overview gains "What your data is missing" under Data health: one
card per need with what, why, unlocks (template chips), reach, effect
("measured" or "not measured"), status, and "Ask the owner" or "Copy
request". A delivered need shows "Now available" with the unlocked
templates and "Set it up". The story's "needs" gains one sentence for the
top data need.

## Data Models

| Item | pk | sk | Fields |
|---|---|---|---|
| Data need | `NEED#<dataset>` | `<needId>` | source, what, why, unlocks, reach, effect, suggested, status |
| Data request | `NEED#<dataset>` | `REQUEST#<needId>` | channel, sentAt, status, updatedBy |

## Correctness Properties

1. No need is raised for a column present with less than 5% empty.
   (Requirement 5.1)
2. A need whose column appears in a new version closes as delivered.
   (Requirement 3.4)
3. No suggested column text or request contains a personal-data value.
   (Requirement 3.2)

## Testing Strategy

- Go tests for requirement matching, coverage needs, ranking and the
  routes; property tests for the three properties; web tests with axe;
  Playwright for "Ask the owner" with a fake Route channel.
- Dev check on `online_retail_full` (Requirement 5.2).

## Built vs this design

What was built on 2026-12-13 differs from the design above in these ways:

- **Requirement shape.** A manifest requirement is
  `{id, what, why, anyOf, column, type, personal}`. `anyOf` lists column
  name parts (for example `email`, `phone`); a column matches when its
  name contains one of them. There is no separate `roles` list: a role is a
  requirement whose column exists, and it raises a coverage need when it is
  empty on more than 5% of rows. `review-request`, `catalog-fill` and
  `fraud-check` declare requirements; the Ask action kind declares a
  contact. Requirements come from every catalog template, installed or not.
- **Need ids.** A template need is `template:<requirement id>`, shared by
  every template that needs it, with all of them in `unlocks`. A coverage
  need is `measured:<column>`, a proposed need `proposed:<column>`.
- **Computed on read.** Template and coverage needs are not stored; `GET
  /datasets/{id}/needs` computes them from the profile. Only proposed needs
  (`NEED#<dataset>` / `proposed:<column>`) and requests
  (`NEED#<dataset>` / `REQUEST#<needId>`) are stored. A request whose need
  is no longer raised shows as delivered, so a new version that brings the
  column closes it without a job.
- **Proposed needs ride on the schema proposal.** The proposer's one
  Bedrock call returns up to 5 `needs` next to the story and checks, so no
  extra model call is made. They are written when the proposal is made, not
  after confirm, and shown after confirm.
- **One channel: copy.** "Ask the owner for this data" records a request
  with channel `copy` and status `open`, and "Copy request" copies the text.
  Sending through Route, Ask or the milestone 29 hand-off file is not
  built. The owner's status (accepted, declined) is set with `POST
  /datasets/{id}/needs/{needId}/request` and a `status`, not through `POST
  /results`.
- **Gain on delivery.** A request keeps the need's text, rows and unlocks
  when it is made. When the need is no longer raised, the delivered need
  says "N rows are now actionable. Now available: <templates>." with a
  "Set it up" link. Home shows one attention item when open requests have
  waited more than 30 days, computed in the GUI from each dataset's needs.
- **Not built.** Model feature effects (Requirement 2.2, second half) and
  the new offline score on delivery (4.1, model half), an owner channel
  named at confirm (3.5), and `explain_dataset` carrying the top 3 needs.
- **Docs.** The owner asked for docs 02, 04, 06 and 09 and the README
  status; docs 05, 08 and 11 named in the tasks were not changed.

## Dev check, 2026-12-13

`GET /datasets/online_retail_full/needs` on dev (1,067,371 rows) after one
proposer refresh returned, in this order: "customer_id is empty on
243,007 rows (22.8%)" (measured, unlocks review-request); "No customer
email or phone number" (required, unlocks review-request and ask); "No
delivery date" (required by review-request); then 5 proposed needs, among
them "product category" and "reason code on cancellations". "Ask the
owner" recorded a request with status open, the owner status moved it to
accepted, and the story ended with "Data to ask for first: customer_id is
empty on 243,007 rows (22.8%)." The test request and the accepted test need
were reset afterwards.
