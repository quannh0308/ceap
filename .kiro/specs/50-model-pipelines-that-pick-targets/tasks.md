# Implementation Plan: Model pipelines that pick targets

Effort is in focused days, estimated conservatively, with agent time
and owner time apart. **Total: 41-61.5 agent days and 9-15 owner
hours.** It counts no wait for review. Owner time is reading the
proposed recipe of each part, the Accept clicks of the proofs, and the
walk of the recipe page.

The risks that would double a part: the forecast finder cannot save and
reload its band models without a rewrite (50c, about 3-5 more days), or
the block role needs a per-run copy that is too slow for daily runs on
nyc_yellow and needs Lake Formation grants instead (50h, about 3-4 more
days).

| Part | Agent days | Owner hours |
|---|---|---|
| 50a Recipe object, versions, pointer and backup, compile | 4-6 | 1-1.5 |
| 50b Block runner, envelope, contracts, chain check | 5-7 | 0.5-1 |
| 50c Train flow for the four purposes, forecast recipe mode | 5-8 | 0.5-1 |
| 50d Score flow: score, store, select, target list, send, monitor | 5-7 | 0.5-1 |
| 50e Measure against the control group | 2-3 | 0.5 |
| 50f Experiment flow and promote | 3-5 | 0.5-1 |
| 50g Prompt to recipe | 3-4 | 1-1.5 |
| 50h Code apps for features, score, select and send | 4-6 | 0.5-1 |
| 50i Migration of today's models | 2-3 | 0.5-1 |
| 50j Recipe page with blocks | 4-6 | 1.5-2 |
| 50k Brief action reads the measured forecast | 1-1.5 | 0.5 |
| 50.P Proofs and docs | 3-5 | 1.5-2.5 |
| Total | 41-61.5 | 9-15 |

Calendar with the split below: 20-29 working days on the critical path
(50a, 50b, then lane T (50c, 50f), then 50.P), if the lanes run at once.
Heavy builds and deploys still run one at a time on the host.

## Parallel build split

- **Integrator:** 50a, 50b and every shared file: `api/openapi.yaml` and
  generated clients, `infra/lib/recipe-states.ts`, the contract JSON
  schemas, `platform/app/manifest.go`, `infra/lib/lake-tables.ts`.
- **Lane T (train):** 50c, 50f.
- **Lane S (score):** 50d, 50e.
- **Lane P (prompt and apps):** 50g, 50h.
- **Lane W (web):** 50j, 50k.
- **Lane M (migration):** 50i, after 50c and 50d.
- **Proof:** 50.P, after all lanes.

## Tasks

- [ ] 50a. Recipe object, versions, pointer and backup, compile
  - Typed recipe (Go) with schema version 1 and the save rules of the
    design: purposes, units from the family's keys, condition grammar,
    selection rules, destinations, holdout, schedules, fee check.
  - Store items `RECIPE#`/`VERSION#`/`BLOCK#`/`MOVE#`/`LIVE`;
    put-if-absent on versions; move writes the backup to
    `recipes/<id>/backup/<v>.json` before the conditional pointer move.
  - Compile to `brain.Spec`, program `Spec`, forecast settings and
    segment settings; round-trip tests from today's specs.
  - Plain-words render of a recipe, one sentence per block.
  - Name the spec 38 record "how this version was made" on pages.
  - Done when: property tests for immutability and backup pass; compile
    round-trips every program and outcome spec in `testdata`.
  - _Requirements: 1, 2, 6_

- [ ] 50b. Block runner, envelope, contracts, chain check
  - JSON schemas for every block output (design, "Block contracts"),
    shared by Go and Python (`blocks/contract.py`).
  - Three state machines (experiment, train, score) built from one block
    state template: resolve version, gate reserve, run, validate, write
    `executions/{runId}/{block}/output.json`, settle.
  - Chain check before the first block; `single` mode from a saved
    input; `practice` mode skips send.
  - 90-day lifecycle on `executions/`.
  - Done when: a fixture flow runs end to end on dev with stub blocks; a
    reordered chain that does not fit is refused before any spend.
  - _Requirements: 3, 4, 15_

- [ ] 50c. Train flow for the four purposes, forecast recipe mode
  - Wire data, features, target, train, judge and accept to the brain,
    program train, forecast and segment jobs through compile.
  - Forecast recipe mode: save the two band models under
    `models/<recipeId>/<version>/`, load them at score time; the finder
    keeps writing findings for the brief.
  - Weekly default schedule; auto-promote only for an unchanged,
    accepted version; Accept otherwise.
  - Done when: each purpose has a dev train run whose judge output holds
    the measured bar numbers; a failed check keeps the champion.
  - _Requirements: 7, 10_

- [ ] 50d. Score flow: score, store, select, target list, send, monitor
  - Target list tables (`__targets_<recipeId>`), people units in the
    personal bucket, counts only on pages.
  - Select rules (top N, top N per group, score at least, at most) and
    the 48g peak rule; arms assigned by CEAP after select (`AssignArm`,
    pairs).
  - Send through route, handoff or push-plans; target rows only;
    practice sends nothing.
  - Monitor block writes the 40b drift record; a flag starts an
    experiment with the unchanged recipe.
  - Done when: nyc_yellow forecast recipe writes a dated list on dev in
    practice mode with targets and controls; property test: no control
    row has `sent_at`.
  - _Requirements: 2, 8_

- [ ] 50e. Measure against the control group
  - People: success rate of targets against controls with
    `UpliftInterval` after the window; zone-hours: the 48g pair measure.
  - "measuring, N of M days" before the window ends; practice measure on
    replay data, labelled.
  - Done when: a fixture list with a known effect gives that effect
    inside its interval.
  - _Requirements: 8_

- [ ] 50f. Experiment flow and promote
  - Setup writes the trial plan (at most 8 settings); trials run on the
    sample in Glue Flex, cap 2.00 USD per experiment, team setting.
  - Compare on the live champion's later-window rows; promote writes a
    version with backup and starts the train flow.
  - Done when: one experiment on retail changes a feature setting, runs
    its trials under the cap and promotes or says why not.
  - _Requirements: 5, 6, 10_

- [ ] 50g. Prompt to recipe
  - Bedrock fill of a whole recipe or one block's settings with the
    recipe schema, temperature 0, one retry, refusal reasons.
  - Unit mapping ("no rider id" to zone-hours), fee refusal, the list of
    fields left empty, plain-words view rendered by code.
  - Trap set of at least 40 prompts (chosen size): units the data cannot
    name, fees, leakage columns, free SQL in the words, empty asks.
  - Done when: zero trap prompts produce a recipe that breaks a save
    rule.
  - _Requirements: 12, 2_

- [ ] 50h. Code apps for features, score, select and send
  - Manifest `provides.blocks` with contract 2; `stages` still read.
  - Block role from the slot role: per-run copy of the input tables into
    the slot bucket, output only to `run_<id>_out` and
    `block-out/<runId>/`, hashed people keys, no internet; send apps as
    Lambda apps with approved hosts.
  - Contract check and holdout test in the experiment flow; stop at twice
    the estimate.
  - A probe app that tries each forbidden read and write (as
    `slot-probe`), refused on every try.
  - Done when: a sample select app passes the contract check and is
    judged against the default on dev; the probe is refused on all tries.
  - _Requirements: 11, 13_

- [ ] 50i. Migration of today's models
  - Write recipe version 1 for every brain outcome, program rank model,
    forecast and segment finder; keep champions and schedules.
  - Remove the old schedules only after two green recipe runs.
  - Done when: every model on dev has a recipe, and compile gives back
    its spec.
  - _Requirements: 1.6_

- [ ] 50j. Recipe page with blocks
  - Recipe list and recipe page: three chains, block cards with source,
    state, last and next run, cost, output sentence; block detail with
    settings in words, versions, roll back, diff, run this block.
  - Links both ways with the Pipeline tab; 1280 px and 390 px with no
    sideways scroll; no API paths or engine names in words.
  - Done when: a Playwright walk at both widths passes on the three
    proof recipes.
  - _Requirements: 9, 11_

- [ ] 50k. Brief action reads the measured forecast
  - The busy-zone action takes the recipe's judge output; the playbook
    state for that practice becomes checked on the data; the text shows
    the WAPE and the gain over last week's pattern.
  - Done when: the nyc_yellow Summary action has no "not checked on your
    data" and its numbers equal the judge output.
  - _Requirements: 14.1_

- [ ] 50.P Proofs and docs
  - Run the three proofs on dev: TLC yellow demand, slow zone-hours,
    retail (or Olist) repeat buyers; one train run, one score run and a
    practice measure each; record cost, run time and list size.
  - Update `docs/13-how-ceap-learns.md` (recipes, flows, blocks) and
    `docs/08-app-store.md` (block apps).
  - Report at `ceap-m50/50-proof-report.md` in the workspace.
  - Done when: all three proofs have a dated target list, a measured
    judge and a practice measure, and the owner accepted each recipe.
  - _Requirements: 14, 15_
