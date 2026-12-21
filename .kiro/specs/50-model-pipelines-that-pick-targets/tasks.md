# Implementation Plan: Model pipelines that pick targets

Effort is in focused days, estimated conservatively, with agent time
and owner time apart. **Total: 72.5-107.5 agent days and 12-18.5 owner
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
| 50a Recipe object, versions, live pointer, moves (with retire) and backup, arm secret, pair item, compile to five shapes with the repurchase horizon | 7.5-10.5 | 1-1.5 |
| 50b Block runner: envelope, side inputs, contracts, chain check, retries, concurrency, waits that end the execution and resume, pause, metrics, every API route | 9-13.5 | 0.5-1 |
| 50c Train flow for the four purposes, forecast recipe mode, per-measure judge, champion through the pointer, remedy modes, repurchase horizon in the job | 9.5-14.5 | 0.5-1 |
| 50d Score flow: score with its data, store, monitor per purpose, filter, select with `PickPeaks`, pair step, arm block, target list | 8-12 | 0.5-1 |
| 50e Send through the executors and the arbiter with recipe person and zone keys: approve modes, rate limit, delivered and failed lists, retry, opt-out drop | 4-6.5 | 0.5-1 |
| 50f Measure: real uplift and pair measure from declared outcome rows, practice pick quality on a past origin | 3-4.5 | 0.5 |
| 50g Experiment flow: running cost total, team caps, same-fold compare, promote | 4-6 | 0.5-1 |
| 50h Prompt to recipe | 3-4.5 | 1-1.5 |
| 50i Code apps for features, score, select, and send on lists with no person: install path, block job, role | 7-10 | 1-1.5 |
| 50j Migration of every model shape and finder, with the arbiter dry-run count | 4.5-6.5 | 1.5-2 |
| 50k Recipe page with blocks, moves and rollback, Pipeline tab kinds | 5-7 | 1.5-2 |
| 50l Brief keeps "not checked" and adds the measured forecast fact | 1 | 0.5 |
| 50m Reactive lane: online scorer from the pointer, event dedup, opt-out, arbiter | 4-6 | 0.5-1 |
| 50.P Proofs and docs | 3-5 | 2-3 |
| Total | 72.5-107.5 | 12-18.5 |

Against the 3b1bd9aa plan (64-93 agent days) this adds 8.5-14.5 days:
waits that end the execution and resume (50b, 1.5-2.5), routes and
manifest in the first pass (50b, 0.5-1), the repurchase horizon and
latest-order pick (50a and 50c, 2-3), the arbiter person and zone keys
(50e, 1-1.5), the arm block, pair step and score columns (50d, 1-1.5),
monitor for forecast and segment (50d, 1-1.5), the remedy modes and
retire (50a and 50c, 1-2), and smaller contract, done-check and
dry-run work (0.5-1.5). These are estimates, not measurements.

Calendar with the split below, if the lanes run at once: about 35.5-53
working days to the end of the proofs (50a and 50b at 16.5-24, then
lane T at 13.5-20.5 and lane S at 15-23 side by side, about 1 day to
finish the 50k walk, then 50.P at 3-5). The whole milestone ends at
about 37-55 working days, because lane M (50j, after 50c and 50e, ends
at 33-49) and lane P (50i, after 50g, ends at 37-54.5) finish after the
proofs start. Lane R runs beside the proofs. Heavy builds and
deploys still run one at a time on the host.

## Parallel build split

- **Integrator, first:** 50a, 50b and every shared file:
  `api/openapi.yaml` with every route of design "API" and the generated
  clients and handler stubs, `infra/lib/recipe-states.ts`, the contract
  JSON schemas with side inputs, `platform/app/manifest.go`
  (`provides.blocks`), `infra/lib/lake-tables.ts`,
  `models/brain/plan.go` (the horizon field), `services/cmd/blockrun`'s
  `main.go` and `dispatch.go`, and the interfaces the lanes build on: the
  live pointer move, the arm function (salted HMAC and program),
  the `PAIRS#` item, side input resolution, park and resume, and the
  stub blocks. Lanes fill handler bodies in their own files and never
  edit these. No lane starts before 50b's done check passes.
- **Lane T (train and experiment):** 50c, then 50g. Owns the brain and
  program champion code, the remedy ladder change and the repurchase
  horizon in `brain/examples.py`.
- **Lane S (score and send):** 50d, 50e, 50f. Owns
  `services/cmd/blockrun/{filter,select,arm,pairs,send}.go`, the exports
  from `understand/cube/guidance.go` and the `act/arbiter/budget.go`
  change.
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
    business rules on declared columns only, forecast settings schema,
    main measure, selection rules (`top_n`, `top_n_per_group`,
    `bottom_n`, `bottom_n_per_group`, score bounds, `peak`,
    `segment_in`), event label shapes (`repurchase` with `horizonDays`,
    `custom`), destinations, arms kinds, approve mode (`first_run`,
    `every_run`, `accepted_version`), remedy mode, rate limit,
    schedules, fee check.
  - Store items `RECIPE#`/`LIVE`/`VERSION#`/`MODEL#`/`BLOCK#`/`MOVE#`/
    `PAIRS#`/`RUN#`/`FAILS#` and the `FLOWS` slots; move kinds
    `accept`, `auto_promote`, `retire`, `rollback`; put-if-absent on
    versions, models and pairs; the move writes the backup, then the
    conditional `LIVE` move, then `MOVE#`, then the read copies.
  - Arm secret per recipe in Secrets Manager; HMAC arm function; deny
    for block and app roles.
  - Compile to `brain.Spec` (column label), shop `repurchase` with the
    recipe's horizon and goal `Custom` (event label), program `Spec`
    with `Rank`, forecast settings and segment settings; round-trip
    tests from today's specs and plans. Add `HorizonDays` to the plan
    outcome (default `RepeatDays = 180`) and use it in the span check
    (`plan.go:247`).
  - Plain-words render of a recipe, one sentence per block.
  - Name the spec 38 record "how this version was made" on pages.
  - Done when: property tests for immutability, backup and one writer
    pass; compile round-trips every program, outcome and plan in
    `testdata`; a retire and its rollback round-trip; the proof 3 recipe
    compiles to a `repurchase` outcome with horizon 90 on the dev retail
    plan, with the orders table and buyer column found (or the check
    names what the retail plan lacks); a label that fits neither shape is
    refused with its message.
  - _Requirements: 1, 2, 6, 8.8, 16.5_

- [ ] 50b. Block runner: envelope, side inputs, contracts, chain check,
  retries, concurrency, pause, metrics
  - JSON schemas for every block output with `counts`, `error` and
    `carry`, and the side inputs per contract (design, "Block
    contracts"), shared by Go and Python (`blocks/contract.py`).
  - Contracts include the `arm` block between select and send, select's
    `picked` output, and the side inputs `scoreData`,
    `currentFeatures`, `outcomeRows`, `pairs` and `armSecret`.
  - Three state machines built from one block state template: resolve
    version and side inputs, gate reserve, run, validate, write
    `executions/{runId}/{block}/output.json`, settle, publish metrics.
  - Chain check before the first block; `run`, `practice`, `trial` and
    `single` modes; the flow input names its version (from `LIVE` for
    scheduled runs); a score flow on a non-live version is refused.
  - Waits end the execution: a waiting block parks the run (`RUN#`
    `waiting`, 7-day expiry), frees its `FLOWS` slot and ends in
    `Parked`; Approve and Accept start a resume run from the saved
    outputs; a moved pointer refuses the resume.
  - Retry policy per error kind; at most 4 recipe flows at once; pause
    after 3 failed scheduled runs (a wait or expiry is not a failure);
    one alarm per recipe.
  - 90-day lifecycle on `executions/`.
  - Every route of design "API" in `api/openapi.yaml`, the generated
    clients and handler stubs; `provides.blocks` in the manifest;
    `blockrun` dispatch with stub handlers for every block.
  - Done when, on dev with stub blocks: a fixture flow runs end to end;
    an undeclared read fails the block; a swapped block that does not
    fit is refused before any spend; a stubbed `ConcurrentRunsExceeded`
    retries and passes; four score flows parked at approval leave all 4
    slots free and a fifth flow starts at once; a fifth running flow
    waits while four run; approving one parked run resumes it at send
    with the earlier block outputs unchanged and no second gate charge;
    a resume after a rollback is refused; three forced failures of a
    scheduled flow pause it and a parked run does not count; each block
    publishes `Runs`, `DurationSeconds`, `RowsIn` and `RowsOut`, and the
    recipe alarm goes to ALARM on a forced failed run; the
    `executions/` 90-day lifecycle rule is on the deployed bucket; a
    score flow on a non-live version is refused by the chain check.
  - _Requirements: 3, 4, 15_

- [ ] 50c. Train flow for the four purposes, forecast recipe mode,
  champion through the pointer, remedy link
  - Split brain learn into the target, train, judge and accept blocks;
    wire the program train, forecast and segment jobs through compile.
  - Forecast recipe mode: settings only for data and features, lags per
    band, every measure the recipe names; save the band models of each
    measure under `models/<recipeId>/<modelVersion>/` and load them at
    score time; the finder keeps writing findings for the brief.
  - Judge output keeps every gain per measure and band; each forecast
    measure falls back to the baseline on its own, with its method;
    `passed` is the main measure's result.
  - Repurchase horizon read from the plan outcome in `examples.py`
    (`REPURCHASE_DAYS` becomes the default); in practice the training
    labels end by the as-of day.
  - `settle_champion` (including its retire) and the program champion
    write become moves through the recipe store; the remedy ladder maps
    `off`, `propose` and `auto` as design "Storage and the live
    pointer" says.
  - Default schedules per kind (model recipes weekly, finders
    `on_new_version`, practice none); auto-promote only for an
    unchanged, accepted version, as an `auto_promote` move; for
    `forecast` and `segment` it passes on the bar alone.
  - Done when: each purpose has a dev train run whose judge output holds
    every measured bar number; a failed check keeps the champion; an
    auto-promotion rolls back to the model it replaced; a weekly retrain
    of an unchanged forecast version that passes the bar becomes
    champion; a forecast fixture where speed fails shows speed as
    `baseline` and `passed` from rides; a remedy retune in `propose`
    waits for Accept and in `auto` writes an `accept` move by `rule`.
  - _Requirements: 6, 7, 10, 11.2_

- [ ] 50d. Score flow: score, store, monitor, filter, select, arms,
  target list
  - Target list and rejects tables (`__targets_<recipeId>`,
    `__rejects_<recipeId>`), person units in the personal bucket,
    counts only on pages.
  - Score reads `scoreData`; forecast output rows carry `measure`,
    `band`, `origin`, `at`, `value`, `low`, `high`, `method` and `peak`;
    person units with an event label are scored on their latest order
    up to the as-of day.
  - Monitor after store, on the score table, the champion reference and
    `currentFeatures`: PSI for classify and rank, live WAPE gain for
    forecast, segment-share PSI for segment.
  - Filter block: eligibility, cool-down, opt-out, quality, trust
    (anomaly entities), business rules; one reason code per rejection;
    counts by reason.
  - Select in Go: top N, top N per group, lowest N, lowest N per group,
    score at least and at most, `segment_in`, and `peak` calling
    `PickPeaks` on band `1-7` with the held map of `PAIRS#`.
  - Pair step at Accept of a zone-hour version: `MatchPairs` with seed
    `<recipeId>/<recipeVersion>`, stored as `PAIRS#<recipeVersion>`;
    a zone that left the zone set drops its pair.
  - Arm block: held twins for zone-hours, salted hash for person units,
    `AssignArm(programID, …)` for migrated programs; writes the target
    list.
  - Done when: the nyc_yellow forecast recipe writes a dated practice
    list on dev with at most 10 treated zone-hours over 7 days and their
    held twins, and its treated slots equal the slots of today's
    `ProposePeakPush` (`understand/cube`) on the same forecast run and
    the same pairs; a second data version keeps the same `PAIRS#`;
    proof 2's list holds 10 zone-hours a day, each with a rides forecast
    of at least 50; property tests: no holdout row has `sent_at`, kept
    plus rejected equals scored, counted in units.
  - _Requirements: 2, 8, 16.1-16.3_

- [ ] 50e. Send through the executors and the arbiter
  - Send hands treated rows to the program executors through
    `ArbitrateBatch`; deferred rows keep the arbiter reason.
  - Arbiter (`budget.go` `budgetKeys`): a recipe route or handoff action
    on a person unit gets the shared person key; on a zone-hour, the
    `BUDGET#zone:<zone>` key with `DefaultZoneCap = 10`; non-recipe
    route and handoff actions are unchanged.
  - Approve modes: `every_run` parks each run at send, `first_run` the
    first run after each Accept, `accepted_version` none.
  - Per-recipe token bucket from the app-call rate limit.
  - Delivered and failed lists; 3 retries with backoff on transient
    failures.
  - Opt-out drops the person from every open, unsent list row.
  - Practice sends nothing.
  - Done when: on dev a fixture person recipe with a `route` destination
    and an email program on the same person send one action that day,
    and the second is deferred with the arbiter reason; a zone-hour
    recipe's eleventh route action on one zone that day is deferred; a
    non-recipe route program is not deferred; an `every_run` recipe does
    not send before approval and sends after it through the resume run;
    a forced transient failure is retried and lands in the delivered
    list.
  - _Requirements: 16.4-16.8, 8.10_

- [ ] 50f. Measure
  - Real: treated against holdout with `UpliftInterval` for person
    units, the 48g pair measure for zone-hours, after the window, on the
    declared `outcomeRows`; "measuring, N of M days" before.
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
    rule, and at least 8 of a set of 10 valid prompts (chosen size; for
    example the three proof recipes in words) give a saved recipe, the
    rest naming the fields CEAP could not fill.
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
  - Keep champions, schedules, approve modes (`first_run` and
    `every_run`) and program arm salts; finders default to
    `on_new_version` with no score schedule.
  - Dry run of the arbiter person key on migrated route and handoff
    programs on person units: count the last 14 days of actions it would
    have deferred, in the migration report, before the switch.
  - Remove the old schedules only after two green recipe runs.
  - Done when: every model on dev has a recipe, compile gives back its
    spec or plan, and a running program's arms are unchanged.
  - _Requirements: 1.6, 7.1, 8.2, 8.8, 16.4, 16.5_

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
  - Filter steps, arm block code, arbiter, approve mode, rate limit; one
    target list row per event; opted-out units refused before scoring.
  - Done when: on dev the same event sent twice is scored once; an
    opted-out person is refused and counted; a rollback changes the
    model the next event uses.
  - _Requirements: 17_

- [ ] 50.P Proofs and docs
  - Run the three proofs on dev in practice mode: NYC yellow demand
    (origin 2016-06-02), slow zone-hours, online_retail_full repeat
    buyers (`repurchase`, horizon 90, as-of 2011-08-01); one train run, one score run and a
    practice measure each; record cost, run time and list size.
  - Update `docs/13-how-ceap-learns.md` (recipes, flows, blocks,
    pointer, filter, measure) and `docs/08-app-store.md` (block apps,
    upload).
  - Report at `ceap-m50/50-proof-report.md` in the workspace.
  - Done when: all three proofs have a dated target list, a measured
    judge and a practice measure, and the owner accepted each recipe.
  - _Requirements: 14, 15_
