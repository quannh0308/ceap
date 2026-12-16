# Implementation Plan: Clear and easy to use

Effort is in focused days. Total: 3-4 days (estimate). Fixes 1 and 3 start
first. Fixes 2, 4 and 5 change the same API and page files as the
milestone 41 fix round, so they start after it is on `develop`.

- [x] 42.1 README map of the flow (Requirement 1). 0.25 day.
  - Replace the status paragraph and the long roadmap paragraph with one
    map block. Link the lifecycle diagram and the implementation plan.
- [x] 42.3 One training path (Requirement 3). 1-1.5 days.
  - 42.3a Train program models in the Glue train job with the brain's
    XGBoost code; keep the label checks, the champion gate and `trees.json`.
  - 42.3b Parity on dev: both models on the data of the last SageMaker
    runs, AUC (and PR-AUC for `fraud-risk`) within 0.01, scorer smoke test
    on the new `trees.json`. Stop if parity fails.
  - 42.3c Remove the SageMaker states, role and permissions; update docs,
    tests and the tech stack; add the lifecycle diagram to
    `docs/13-how-ceap-learns.md`.
- [x] 42.2 Go packages by flow stage (Requirement 2). 0.75-1 day. Waits for
  the milestone 41 fix round.
- [x] 42.4 One meaning per lift term (Requirement 4). 0.5-0.75 day. Waits
  for the milestone 41 fix round.
- [x] 42.5 Short dataset page (Requirement 5). 0.5-0.75 day. Waits for the
  milestone 41 fix round.

Notes as built:

- 42.2: no helper was folded. Of the candidates, `bus`, `pin` and `need` have
  5 or 6 callers. `report` and `portfolio` have one caller, `api`, but hold
  domain logic that the depguard rule keeps out of the REST layer. The three
  one-binary apps under `platform/appkit` stay, so that Go coverage keeps
  counting their tests.
- 42.5: the dataset Summary page was already 965 px tall. The long page was
  Tables and links (2,773 px); it now shows the three largest findings and
  is 1,685 px. Columns and checks holds the column detail.
