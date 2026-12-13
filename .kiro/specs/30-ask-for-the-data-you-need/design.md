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
- **Owner channel.** `PUT /datasets/{id}/owner` (approvers) stores the
  channel as `NEED#<dataset>` / `OWNER`: `copy` (the default), `webhook`
  (an https url; the signing secret goes to
  `ceap/<stage>/dataset/<id>/owner` and is never returned) or `hand_off`.
  The Route channel is a signed webhook from the dataset owner channel, not
  a program's Route executor config, because a data request has no
  program. The Ask channel (email or Slack) is not built. The channel is
  set with its own route, not at schema confirm, and the GUI has no form
  for it yet (Requirement 3.5 partly done).
- **Request payload.** Webhook and hand-off send one JSON line (dataset,
  need id, what, why, rows, unlocks, suggested column and type, link,
  text, `receiptToken`, `expiresAt`), the milestone 29 row shape. The hand-off
  file is `handoff/needs/<dataset>/<need id with : as ->.jsonl`, written
  once (an ask again keeps the first file). It does not end in
  `.receipts.jsonl`, so the receipts rule does not read it.
- **Owner status through `POST /results`.** The receipt token is the answer
  token signed for run `NEED#<dataset>` and action `<needId>`, valid 30
  days. Kind `data_request` with answer `accepted` or `declined` sets the
  request status with `updatedBy` `owner`; `delivered` stays automatic. A
  run token, an unknown need or a need with no request is refused. An
  approver can still set the status with `POST
  /datasets/{id}/needs/{needId}/request` and a `status`; the channel is
  kept.
- **Webhook failure.** A webhook that answers non-2xx fails the ask with
  `502 owner_unreachable` and no request is stored, so the person can ask
  again. There are no retries, unlike the hand-off executor.
- **Gain on delivery.** A request keeps the need's text, rows and unlocks
  when it is made. When the need is no longer raised, the delivered need
  says "N rows are now actionable. Now available: <templates>." with a
  "Set it up" link. Home shows one attention item when open requests have
  waited more than 30 days, computed in the GUI from each dataset's needs.
- **Not built.** Model feature effects (Requirement 2.2, second half) and
  the new offline score on delivery (4.1, model half: no model is trained
  on a comparable dataset with and without the column, so there is no
  score to show), the Ask channel, an owner channel named in the confirm
  GUI (3.5), and `explain_dataset` carrying the top 3 needs.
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

## Dev check of the owner channel, 2026-12-13

On dev, `online_retail_full`, after deploying the control and web stacks:
`PUT /datasets/online_retail_full/owner` with `hand_off` returned
`{"channel":"hand_off","signed":false}`. Asking for `template:contact`
returned channel `hand_off` and wrote
`handoff/needs/online_retail_full/template-contact.jsonl` with the need,
1,067,371 rows, unlocks `review-request` and `ask`, suggested column
`customer_email`, the link and a receipt token expiring 2027-01-12. `POST
/results` with that token, kind `data_request`, answer `accepted`, and no
sign-in returned 201 with result id `REQUEST#template:contact`; the need's
request then read status `accepted`, updated by `owner`, channel kept.
Answer `delivered` returned 400 `invalid_result`. An unsigned webhook owner
pointed at the stage's test webhook made the ask for `measured:customer_id`
fail with 502 `owner_unreachable` (the receiver refuses unsigned posts),
and an `http://` url was refused with 400. The owner item and the test
request were deleted afterwards. The hand-off test file is still in the
artifacts bucket: the agent's policy refuses S3 deletes.
