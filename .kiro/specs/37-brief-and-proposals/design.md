# Design: Brief and proposals

## Overview

One pipeline for both inputs. The brief is an optional first step; every
later step runs in both modes.

| Step | Data only | With a brief | Code |
|---|---|---|---|
| Read | none | claims from the brief | `brief/read.go` |
| Check | none | each claim checked against the data | `brief/check.go` |
| Understand | roles, links, facts (33, 35) | plus confirmed definitions | existing |
| Goals | CEAP's own, at most 5 | brief goals first, then at most 2 of CEAP's | `brief/goals.go` |
| Outcomes | built-in outcomes (36) | plus a label query per goal | `brief/outcome.go` |
| Learn | brain (36) | same | existing |
| Propose | proposal per goal | plus limits applied | `brief/propose.go` |

## Data

- `BRIEF#<family>`/`V#<n>`: text, author, time.
- `CLAIMS#<family>`/`V#<n>`: claims with kind, source sentence, columns,
  check result (`confirmed|contradicted|cannot_test`), numbers, SQL.
- `GOALS#<family>`/`LATEST`: goals with source (`brief|data|both`),
  outcome name, feasibility, assumptions.
- `PROPOSAL#<family>#<goal>`/`V#<n>`: facts, actions, expected result,
  decider, risks, questions, state (`open|accepted|edited|rejected`),
  decision history.

## Reading claims

The stage model gets the brief, the family schema with roles and the
glossary, and returns claims as JSON. `brief.ValidateClaims` drops any
claim naming an unknown column or table and any claim without a source
sentence that appears in the brief. Kinds:

- Definition: "X is a person", "an order is done when delivered",
  "score 1-2 is bad". Each maps to a check template: entity identity
  (distinct counts vs a candidate key), status meaning (status values
  vs date columns), value range (profile).
- Goal: "more reviews on new products". It becomes an outcome and an
  entity, with a filter.
- Limit: "at most one ask a week", "budget 200", "never contact
  dormant buyers". Each maps to a program setting or an action filter;
  unmapped limits are shown as "cannot enforce yet".

## Checks

Check templates are deterministic SQL, version-pinned. The model never
writes a check, only picks a template and its columns. A contradicted
definition shows the numbers and keeps the data's reading.

## Goals and outcomes

Data-only goals come from the milestone 36 outcomes and the top mined
facts: each fact kind maps to a goal kind (relation of score and delay:
"cut bad reviews"; no-review products: "more reviews on products with
none"; low repeat: "more repeat buyers"). Ranked by expected value from
the brain, else by reach.

A brief goal that no built-in outcome covers gets a label query from
the stage model, in the shape of `jobs/glue/brain.py` examples (entity
key, label time, label). It runs through the milestone 27 read-only
validator, the version pin test and the leak test before the brain
trains it.

## Proposals

`brief/propose.go` assembles each proposal from stored facts, actions
(milestone 35), the brain decider and its expected value, the claim
checks, and the limits. Risks are rule-based: small sample (under 500
examples), rule decides, a contradicted claim the goal relies on, no
contact column. Questions: at most 3, only for claims that cannot be
tested and for limits that cannot be enforced. The stage model words
the summary under the number guard.

Accept starts the actions with the limits applied (cadence, holdout,
cooldown, filters) through the milestone 35 start path. Each decision
is stored as an outcome of the proposal for milestone 34.

## API

- `GET/PUT /datasets/{id}/brief`
- `GET /datasets/{id}/claims`
- `GET /datasets/{id}/proposals`, `POST /datasets/{id}/proposals/{goal}/decision`
- MCP read tools: `read_brief`, `list_claims`, `list_proposals`

Also fix the loop state on `GET /datasets/{id}/brain`: the act step is
computed server-side from actions, not only in the web app.

## Web

- Family menu: "Brief" (text box, versions, the claims with their check
  results) and "Proposals" above Summary.
- Proposals page: one card per goal: source badge, what CEAP saw, what
  it would do, expected result and who decides, risks, questions, and
  Accept, Edit, Reject.
- Summary: the top proposal first.

## Testing

- Go: claim validation, check templates, goal ranking in both modes,
  limit mapping, proposal assembly, decisions.
- Python: label query examples through the leak test.
- Web: brief editor, claims, proposals, decisions.
- Dev: the three datasets in both modes, one wrong claim each,
  numbers in `docs/12-real-data.md`.
