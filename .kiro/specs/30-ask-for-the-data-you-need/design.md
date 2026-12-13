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
