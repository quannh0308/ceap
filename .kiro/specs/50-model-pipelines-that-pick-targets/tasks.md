# Implementation Plan: Model pipelines that pick targets

Effort is in focused days, estimated conservatively, with agent time
and owner time apart. **Total: 64-93 agent days and 12-19 owner
hours.** It counts no wait for review. Owner time is reading the
proposed recipe of each part, the Accept and Approve clicks of the
proofs, and the walk of the recipe page.

The risks that would double a part: the forecast finder cannot save and
reload its band models without a rewrite (50c, about 4-6 more days);
moving three champion writers to one pointer breaks the weekly relearn
or the remedy ladder in ways the fixtures miss (50a and 50c, about 4-6
more days); or the per-run input copy is too slow for daily app runs on
nyc_yellow and needs Lake Formation grants instead (50i, about 3-4 more
days).

| Part | Agent days | Owner hours |
|---|---|---|
| 50a Recipe object, versions, live pointer, moves and backup, arm secret, compile to five shapes | 6-8 | 1-1.5 |
| 50b Block runner: envelope, side inputs, contracts, chain check, retries, concurrency, pause, metrics | 7-10 | 0.5-1 |
| 50c Train flow for the four purposes, forecast recipe mode, champion through the pointer, remedy link | 8-12 | 0.5-1 |
| 50d Score flow: score, store, monitor, filter, select with `PickPeaks` and `MatchPairs`, arms, target list | 6-9 | 0.5-1 |
| 50e Send through the executors and the arbiter: approve mode, rate limit, delivered and failed lists, retry, opt-out drop | 3-5 | 0.5-1 |
| 50f Measure: real uplift and pair measure, practice pick quality on a past origin | 3-4 | 0.5 |
| 50g Experiment flow: running cost total, team caps, same-fold compare, promote | 4-6 | 0.5-1 |
| 50h Prompt to recipe | 3-4 | 1-1.5 |
| 50i Code apps for features, score, select, and send on lists with no person: install path, block job, role | 7-10 | 1-1.5 |
| 50j Migration of every model shape and finder | 4-6 | 1-1.5 |
| 50k Recipe page with blocks, moves and rollback, Pipeline tab kinds | 5-7 | 1.5-2 |
| 50l Brief keeps "not checked" and adds the measured forecast fact | 1 | 0.5 |
| 50m Reactive lane: online scorer from the pointer, event dedup, opt-out, arbiter | 4-6 | 0.5-1 |
| 50.P Proofs and docs | 3-5 | 2-3 |
| Total | 64-93 | 12-19 |

Calendar with the split below, if the lanes run at once: about 29-42
working days to the proofs (50a and 50b at 13-18, then lanes T and S at
12-18 side by side, about 1 day to finish the 50k walk, then 50.P at
3-5). The whole milestone ends at about 32-47 working days, because
lane M (50j, after 50c and 50e) and lane P (50i, after 50g) finish
after the proofs start. Lane R runs beside the proofs. Heavy builds and
deploys still run one at a time on the host.

## Parallel build split

- **Integrator, first:** 50a, 50b and every shared file:
  `api/openapi.yaml` and generated clients, `infra/lib/recipe-states.ts`,
  the contract JSON schemas with side inputs, `platform/app/manifest.go`,
  `infra/lib/lake-tables.ts`, and the interfaces the lanes build on: the
  live pointer move, the arm step (pairs, salted, program), side input
  resolution and the stub blocks. No lane starts before 50b's done
  check passes.
- **Lane T (train and experiment):** 50c, then 50g. Owns the brain and
  program champion code and the remedy ladder change.
- **Lane S (score and send):** 50d, 50e, 50f. Owns the exports from
  `understand/cube/guidance.go` and the `act/arbiter` change.
- **Lane P (prompt and apps):** 50h at once; 50i after 50g, because the
  holdout test runs in the experiment flow.
- **Lane W (web):** 50k, 50l. Owns `models/pipeline/flows_kinds.go`.
  50l starts after 50c's judge output. 50k builds on stub blocks, and
  its walk needs real runs from T and S.
- **Lane M (migration):** 50j, after 50c and 50e.
- **Lane R (reactive), last:** 50m, after 50e.
- **Proof:** 50.P, after T, S and W. The proofs use no code app and no
  migrated model, so P, M and R do not hold them.

## Tasks

- [ ] 50a. Recipe object, versions, live pointer, moves and backup,
  arm secret, compile
  - Typed recipe (Go) with schema version 1 and the save rules of the
    design: purposes, units from the family's keys, condition grammar,
    forecast settings schema, selection rules (`peak`, `segment_in`),
    destinations, arms kinds, approve mode, rate limit, schedules, fee
    check.
  - Store items `RECIPE#`/`LIVE`/`VERSION#`/`MODEL#`/`BLOCK#`/`MOVE#`/
    `RUN#`/`FAILS#`; put-if-absent on versions and models; the move
    writes the backup, then the conditional `LIVE` move, then `MOVE#`,
    then the read copies.
  - Arm secret per recipe in Secrets Manager; HMAC arm function; deny
    for block and app roles.
  - Compile to `brain.Spec` (column label), goal `Custom` and shop
    `Plan` (event label), program `Spec` with `Rank`, forecast settings
    and segment settings; round-trip tests from today's specs and plans.
  - Plain-words render of a recipe, one sentence per block.
  - Name the spec 38 record "how this version was made" on pages.
  - Done when: property tests for immutability, backup and one writer
    pass; compile round-trips every program, outcome and plan in
    `testdata`.
  - _Requirements: 1, 2, 6, 8.7_

- [ ] 50b. Block runner: envelope, side inputs, contracts, chain check,
  retries, concurrency, pause, metrics
  - JSON schemas for every block output with `counts`, `error` and
    `carry`, and the side inputs per contract (design, "Block
    contracts"), shared by Go and Python (`blocks/contract.py`).
  - Three state machines built from one block state template: resolve
    version and side inputs, gate reserve, run, validate, write
    `executions/{runId}/{block}/output.json`, settle, publish metrics.
  - Chain check before the first block; `single` and `practice` modes;
    flow input read from `LIVE` at start.
  - Retry policy per error kind; at most 4 recipe flows at once; pause
    after 3 failed scheduled runs; one alarm per recipe.
  - 90-day lifecycle on `executions/`.
  - Done when: a fixture flow runs end to end on dev with stub blocks;
    an undeclared read fails the block; a swapped block that does not
    fit is refused before any spend; a stubbed `ConcurrentRunsExceeded`
    retries and passes.
  - _Requirements: 3, 4, 15_

- [ ] 50c. Train flow for the four purposes, forecast recipe mode,
  champion through the pointer, remedy link
  - Split brain learn into the target, train, judge and accept blocks;
    wire the program train, forecast and segment jobs through compile.
  - Forecast recipe mode: settings only for data and features, lags per
    band, every measure the recipe names; save the band models of each
    measure under `models/<recipeId>/<modelVersion>/` and load them at
    score time; the finder keeps writing findings for the brief.
  - Judge output keeps every gain per measure and band.
  - `settle_champion` and the program champion write become a move
    through the recipe store; the remedy ladder starts the train flow
    on retrain and moves the pointer on recalibrate and retune.
  - Default schedules per kind (model recipes weekly, finders
    `on_new_version`, practice none); auto-promote only for an
    unchanged, accepted version, as an `auto_promote` move.
  - Done when: each purpose has a dev train run whose judge output holds
    every measured bar number; a failed check keeps the champion; an
    auto-promotion rolls back to the model it replaced.
  - _Requirements: 6, 7, 10, 11.2_

- [ ] 50d. Score flow: score, store, monitor, filter, select, arms,
  target list
  - Target list and rejects tables (`__targets_<recipeId>`,
    `__rejects_<recipeId>`), person units in the personal bucket,
    counts only on pages.
  - Monitor after store, on the score table and the champion reference.
  - Filter block: eligibility, cool-down, opt-out, quality, trust
    (anomaly entities), business rules; one reason code per rejection;
    counts by reason.
  - Select in Go: top N, top N per group, score at least and at most,
    `segment_in`, and `peak` calling `PickPeaks` and `MatchPairs` with
    the pairs, zone map and both measures as side inputs.
  - Arm step: held twins for zone-hours, salted hash for person units,
    `AssignArm(programID, …)` for migrated programs.
  - Done when: the nyc_yellow forecast recipe writes a dated practice
    list on dev with at most 10 treated zone-hours over 7 days and their
    held twins, equal to `PickPeaks` on the same forecast; property
    tests: no holdout row has `sent_at`, kept plus rejected equals
    scored.
  - _Requirements: 2, 8, 16.1-16.3_

- [ ] 50e. Send through the executors and the arbiter
  - Send hands treated rows to the program executors through
    `ArbitrateBatch`; deferred rows keep the arbiter reason.
  - Approve mode `every_run` waits for the run's approval;
    `accepted_version` sends once accepted.
  - Per-recipe token bucket from the app-call rate limit.
  - Delivered and failed lists; 3 retries with backoff on transient
    failures.
  - Opt-out drops the person from every open, unsent list row.
  - Practice sends nothing.
  - Done when: on dev a fixture person recipe and a program on the same
    person send at most one action that day; an `every_run` recipe does
    not send before approval; a forced transient failure is retried and
    lands in the delivered list.
  - _Requirements: 16.4-16.8, 8.9_

- [ ] 50f. Measure
  - Real: treated against holdout with `UpliftInterval` for person
    units, the 48g pair measure for zone-hours, after the window;
    "measuring, N of M days" before.
  - Practice: pick quality of the recipe's picks against the default's
    (or the baseline's) on rows after the past origin; run day mapped to
    `--origin` or the as-of day; no interval.
  - Done when: a fixture list with a known effect gives that effect
    inside its interval; a practice list with picks better than the
    baseline shows that gain and no interval.
  - _Requirements: 18_

- [ ] 50g. Experiment flow
  - Setup writes the trial plan (at most 8 settings); trials run on the
    sample in Glue Flex; the gate gets the remaining cap from the
    experiment's running total; team settings for both caps.
  - Compare re-runs the live setting on the same sample and folds;
    promote writes a version and starts the train flow.
  - Done when: one experiment on retail changes a feature setting, runs
    its trials under the cap and promotes or says why not; a forced
    overspend refuses the next trial.
  - _Requirements: 5_

- [ ] 50h. Prompt to recipe
  - Bedrock fill of a whole recipe or one block's settings with the
    recipe schema, temperature 0, one retry, refusal reasons; forecast
    settings only for forecast.
  - Unit mapping ("no rider id" to zone-hours), fee refusal, the list of
    fields left empty, plain-words view rendered by code.
  - Trap set of at least 40 prompts (chosen size): units the data cannot
    name, fees, leakage columns, free SQL in the words, code in the
    words, empty asks.
  - Done when: zero trap prompts produce a recipe that breaks a save
    rule.
  - _Requirements: 12, 2_

- [ ] 50i. Code apps for features, score, select, and send on lists
  with no person
  - Manifest `provides.blocks` with contract 2; `stages` still read.
  - Upload route: manifest check, contract test, bundle stored by
    SHA-256; block versions pin the hash.
  - Block app Glue job with a fixed loader, `maxConcurrentRuns: 3`,
    queued starts.
  - Block role from the slot role: per-run copy of the input tables,
    output only to `run_<id>_out` and `block-out/<runId>/`, hashed
    person keys, deny on arm secrets, no internet.
  - Send apps only on zone-hour lists, through a CEAP route Lambda with
    approve mode and rate limit.
  - Contract check and holdout test in the experiment flow; stop at
    twice the estimate.
  - A probe app that tries each forbidden read and write (as
    `slot-probe`), refused on every try, including the arm secret.
  - Done when: an uploaded sample select app passes the contract check
    and is judged against the default on dev with no deploy; the probe
    is refused on all tries; a person recipe refuses a code send.
  - _Requirements: 11, 13_

- [ ] 50j. Migration of every model shape and finder
  - Write recipe version 1 and model version 1 for every brain column,
    plan and custom outcome, program rank model, guidance program, and
    the forecast, segments, anomaly and changes finders; pack outcomes
    point at their path.
  - Keep champions, schedules, approve modes and program arm salts;
    finders default to `on_new_version` with no score schedule.
  - Remove the old schedules only after two green recipe runs.
  - Done when: every model on dev has a recipe, compile gives back its
    spec or plan, and a running program's arms are unchanged.
  - _Requirements: 1.6, 7.1, 8.2, 8.7, 16.5_

- [ ] 50k. Recipe page with blocks, moves and rollback, Pipeline tab
  kinds
  - Recipe list and recipe page: chains, block cards with source,
    state, last and next run, cost, counts, output sentence; filter
    rejections in words; Approve on `every_run` sends; block detail with
    settings in words, versions, roll back, diff, run this block.
  - Changes list with the auto-promotion line and one-click rollback.
  - Pipeline tab flow kinds `recipe-train`, `recipe-score`,
    `recipe-experiment`, `recipe-events`; links both ways.
  - 1280 px and 390 px with no sideways scroll; no API paths or engine
    names in words.
  - Done when: a Playwright walk at both widths passes on the three
    proof recipes, including one rollback.
  - _Requirements: 9, 11, 6.5_

- [ ] 50l. Brief keeps "not checked" and adds the measured forecast
  fact
  - The busy-zone action keeps "Industry practice, not checked on your
    data."; a separate fact shows the WAPE and the gain per band from
    the recipe's judge output.
  - The practice becomes checked only from a real pair measure.
  - Done when: the nyc_yellow Summary action still says "not checked on
    your data" and the new fact's numbers equal the judge output.
  - _Requirements: 14.1_

- [ ] 50m. Reactive lane
  - Events route and queue; `EVENT#` dedup with a 24-hour TTL.
  - Online scorer reads the champion from the recipe's `LIVE`.
  - Filter steps, arm step, arbiter, approve mode, rate limit; one
    target list row per event; opted-out units refused before scoring.
  - Done when: on dev the same event sent twice is scored once; an
    opted-out person is refused and counted; a rollback changes the
    model the next event uses.
  - _Requirements: 17_

- [ ] 50.P Proofs and docs
  - Run the three proofs on dev in practice mode: NYC yellow demand
    (origin 2016-06-02), slow zone-hours, online_retail_full repeat
    buyers (as-of 2011-09-01); one train run, one score run and a
    practice measure each; record cost, run time and list size.
  - Update `docs/13-how-ceap-learns.md` (recipes, flows, blocks,
    pointer, filter, measure) and `docs/08-app-store.md` (block apps,
    upload).
  - Report at `ceap-m50/50-proof-report.md` in the workspace.
  - Done when: all three proofs have a dated target list, a measured
    judge and a practice measure, and the owner accepted each recipe.
  - _Requirements: 14, 15_
