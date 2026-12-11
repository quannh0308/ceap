# CEAP: implementation plan

**Status:** draft for review, 2026-12-11.

**Summary:** CEAP is built in 18 milestones. Each one is a feature a user
can see, with its own Kiro spec in `.kiro/specs/`. Milestones 1-8 build the
core loop for Auto-fill and Ask and end at Gate A. Milestones 9-13 add
agents, models, Hold, Fix and Route, and the full GUI. Milestones 14-17 add
the App Store (`docs/08-app-store.md`). Milestone 18 redesigns the GUI
for people with no engineering background. Total effort: about 47-62 focused
days, tests included.

![Implementation plan](figures/fig5_timeline.png)

## 1. How we build

- **One milestone = one spec folder** with `requirements.md`, `design.md`
  and `tasks.md`. Tasks cite requirement numbers.
- **Every task ships with tests** in the same commit, and `make check` must
  be green before it is pushed. Rules are in
  `.kiro/steering/code-standards.md`.
- **Tools enforce quality,** not long reviews: lint fails at more than 4
  levels of nesting, long functions and wrong import direction. CI fails
  below 80% line coverage.
- **Each milestone ends with a checkpoint:** `make check` green, a
  `make smoke` scenario when the milestone touches AWS, and one short
  self-review against the code standards.
- **Gates stop the plan.** If a gate fails, we fix the cause before the next
  milestone starts.

## 2. Milestones

| # | Milestone | A user can now... | Effort (days) | Depends on |
|---|---|---|---|---|
| 1 | Deploy an empty CEAP | deploy CEAP to an AWS account and sign in | 2-3 | |
| 2 | Bring your data | upload a file and see it as a profiled table | 2-3 | 1 |
| 3 | Understand the data | confirm keys, time and PII columns, with LLM help | 2 | 2 |
| 4 | Describe a goal | write or draft a program spec and have it validated | 2 | 3 |
| 5 | See the gaps | run a dry run from the CLI or API and see the gaps and proposed actions | 3 | 4 |
| 6 | Fill gaps automatically | fill gaps from existing data, with a measured accuracy | 2-3 | 5 |
| 7 | Ask the right person | send asks within budgets and capture the answers | 3-4 | 5 |
| 8 | Prove it worked | read a holdout readout per program | 2-3 | 6, 7 |
| | **Gate A** | catalog fill shows its masked accuracy, and review request shows a holdout readout | | 8 |
| 9 | Let agents help | ask an AI agent about data, gaps and results | 1-2 | 8 |
| 10 | Learn from results | train, compare and promote a model per program | 3-4 | 8 |
| | **Gate B** | the response model beats the rule at the same ask budget | | 10 |
| 11 | Stop fraud while checking | hold risky payments and ask the account holder | 3 | 10 |
| 12 | Fix broken data | rerun a broken job, or route the gap to its owner | 2-3 | 8 |
| 13 | Run it from the GUI | do every step in the GUI, and approve from an agent with a token | 3-4 | 9, 11, 12 |
| 14 | Apps as packages | list apps from a catalog, install declarative apps, and draft from app templates | 3-4 | 13 |
| 15 | Apps that act | Ask by Slack and Route to GitHub through app channels with their own stacks | 4-5 | 14 |
| 16 | Apps that bring data | pull a CSV from an HTTPS URL on a schedule into the normal ingest | 2-3 | 15 |
| 17 | The App Store page | browse, install, configure, enable and uninstall apps in the GUI | 3-4 | 16 |
| 18 | A GUI people understand | one navigation, a home that answers "is it working?", one page per program, a guided setup flow, Material 3 look | 5-7 | 17 |

Milestone 6 owns live runs and approval; milestone 7 adds approvers and
reject. Milestones 9 and 12 do not wait for Gate B. Linking an existing S3
prefix and streaming ingest are not in any milestone yet; they come after
Gate A.

## 3. What each milestone proves

- **1-2:** the account setup works from a clean clone, and data lands in
  Iceberg with a profile.
- **3-4:** the LLM helps without seeing raw data, and a program is plain
  YAML that the platform validates.
- **5:** the preview shows the real size of a gap before anything runs.
  This is the first moment of value for a customer.
- **6-8:** the core claim: CEAP picks between filling and asking, respects
  budgets, and measures the result against a holdout.
- **9-13:** the design holds for new action kinds and faces without new
  core code.

## 4. Test plan per milestone

| # | Unit tests | Property tests | Integration or smoke |
|---|---|---|---|
| 1 | config loading, health handler | | stacks pass `cdk-nag`; `make smoke` calls `/health` with a token |
| 2 | upload URL, ingest mapping, profile stats | profile counts add up to row count | upload the fixture and read its profile |
| 3 | key and time detection, masking, prompt building | masking never leaks a PII value | LLM call replaced by a fake; one real call in smoke |
| 4 | YAML parsing, validation errors | a valid spec survives a round trip | create and fetch a program |
| 5 | gap SQL runner, eligibility, preview totals | the same day gives the same gaps | dry run on the catalog fixture |
| 6 | lookup fill, confidence, fall-through | a fill below the threshold is never written | masked accuracy on the fixture |
| 7 | chooser, arbiter, Ask executor, result capture | budgets never exceed caps | send to the SES mailbox simulator |
| 8 | holdout assignment, outcome join, readout | holdout share stays within 1 point of target | readout for both programs |
| 9 | each MCP tool maps to one API handler | | an MCP client lists tools and calls them |
| 10 | features, evaluation, promotion rule | no feature uses data after the action time | one training job on the fixture |
| 11 | Hold executor, scorer, priority rules | a held item is never released without a result | fraud program on PaySim fixture |
| 12 | Fix and Route executors, MCP client | a rerun is idempotent | rerun a failed fixture job; route to a test webhook |
| 13 | GUI components, approval flow | | GUI end to end on the dev stage |
| 14 | manifest rules, catalog, registry, app routes | a manifest survives a round trip | list and read apps on dev |
| 15 | signing, dispatch, app stack | a retried action gives one result | Ask by Slack, Route to GitHub on test accounts |
| 16 | connector trigger, lock, schedule | one connector run per dataset at a time | a fixture CSV from a URL reaches READY |
| 17 | App Store pages, enable routes, MCP tools | | install, enable and uninstall on dev |
| 18 | M3 design system, app shell, program page, setup flow, data pages | axe checks, Playwright at 1280 and 390 px | the UX review walk on dev |

## 5. Risks

- **The plan runs long.** Milestones 9-13 can ship one by one after Gate A;
  each is useful alone.
- **Fast building lowers quality.** The lint rules, the coverage floor and
  the per-milestone review are the guard. If a milestone ends below the bar,
  the next one does not start.
- **AWS cost during development.** Every stack scales to zero, the Budgets
  alarm is in milestone 1, and `make destroy` removes a stage.
