# Implementation Plan: See your pipelines

Effort is in focused days. Total: 12.5-16.5 days (estimate). The risk that
would double it: ingest, checks and health check executions carry no
dataset id. If recording the execution id (45.2) collides with other
milestones' edits to the same three workflows, or the console shows
other datasets' runs, the binding work spreads over five workflows and
their tests.

45.1 and 45.5 start in parallel. 45.4 waits for 44c to ship its
workflows; until then the spec 44 flow shows as proposed.

- [ ] 45.1 Flow catalog and binding check (Requirement 1, Live flows come
  from the real resources). 2.5-3 days.
  - 45.1a Templates for `campaign`, `new_data`, `health_check`,
    `status_columns`, `relearn`, `train_score`, `log_run` and `import`,
    with plain step names.
  - 45.1b `flows.Read(family)`: programs, family facts, the status
    columns setting.
  - 45.1c `testdata/bindings.json` written by a Go test, and
    `infra/test/flows.test.ts` against the synthesised stacks.
- [ ] 45.2 Live state readers (Requirement 5, Live state). 3-4 days.
  - 45.2a Read-only grants in `infra/lib/api-access.ts`.
  - 45.2b Readers for Scheduler, EventBridge rules, Step Functions and
    Glue job runs, with a 30-second cache.
  - 45.2c A first state in the ingest, checks and monitor workflows that
    writes the execution id on the dataset version record.
  - 45.2d The running state, failed reason and next action in plain
    words.
- [ ] 45.3 Cost per run and per month (Requirement 8, Cost and limits).
  1-1.5 days.
  - 45.3a `costs` on `Run`, read from the gate's run record.
  - 45.3b Per month from 30 days of runs, or the labelled estimate.
- [ ] 45.4 Proposed flows (Requirement 2, Proposed flows). 1.5-2 days.
  - 45.4a Templates from open goal proposals and suggested actions, by
    action kind.
  - 45.4b `first_model` and `outcome_score` templates for spec 44,
    proposed until 44c ships, then bound.
- [ ] 45.5 Customer view (Requirements 3, 6 and 7). 2.5-3 days.
  - 45.5a `GET /families/{id}/flows` in `api/openapi.yaml`, the handler
    and the demo fixture `web/src/demo/flows.ts`.
  - 45.5b `Flows.tsx`: rows, steps, state chips, polling, the live
    region, the 390 px layout, reduced motion.
  - 45.5c The Pipeline tab order, the menu count without double counts,
    links to Actions, Proposals and What CEAP learned.
- [ ] 45.6 Engineer view (Requirement 4, Engineer view). 1-1.5 days.
  - 45.6a The toggle and its stored choice.
  - 45.6b AWS Architecture Icons with the terms file; resource and state
    names; console links.
- [ ] 45.7 Proof and docs. 1-1.5 days.
  - 45.7a On dev: Fin, and one shop family with a weekly campaign, one
    run that waits for approval and one failed run.
  - 45.7b `docs/06-gui-guide.md`, `docs/02-hld.md`,
    `docs/12-real-data.md`; Playwright with axe at 1,200 px and 390 px.

Human time not counted: the owner's look at the dev page, about 0.5 day
with one fix round.
