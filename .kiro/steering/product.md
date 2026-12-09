# Product

CEAP (Customer Engagement and Action Platform) finds gaps in a customer's
data and closes each gap with the cheapest action that works.

- **Gap:** one thing that is missing or wrong, on one subject. A subject is a
  value of the dataset's entity key (1-2 columns); the value may repeat
  across rows.
- **Action kinds:** Ask, Auto-fill, Enrich, Fix, Hold, Route.
- **Program:** one YAML spec that defines how gaps are found, which actions
  may close them, the budgets, the holdout and the success metric.
- **Flow:** Find gaps, Eligibility, Choose action, Arbitrate, Execute,
  Capture, Measure.
- **Faces:** Web GUI, REST API (the contract), CLI, MCP server.
- **First programs:** catalog fill (UCI Online Retail II), review request
  (Olist), fraud check (PaySim), data fix (NYC taxi trips).

Rules that shape every feature:

- A person approves the first run of a program. Agents cannot deploy,
  connect data, connect actions or approve.
- An LLM proposes; code decides. The LLM sees profiles and at most 20 masked
  sample rows, never full tables.
- Every program has a holdout. A model replaces a rule only after it beats
  the rule at the same budget.
- Public content only: no company terms, no personal data, no credentials.

Design docs: `docs/01-vision.md`, `docs/02-hld.md`,
`docs/03-customer-journey.md`, `docs/04-implementation-plan.md`.
