# Requirements Document

## Introduction

Milestone 50, **Model pipelines that pick targets**, turns every model
CEAP runs into one object, the **model recipe**, and runs each recipe
as three batch flows and one event lane:

1. **Experiment** (on demand): try a setup as capped Glue trials,
   compare it with the live setup on the same rows or folds, and
   promote the winner.
2. **Train** (weekly by default for model recipes): prepare, train,
   judge, accept.
3. **Score** (daily by default for model recipes): score, store,
   monitor, filter, select, arm, send, measure.
4. **Reactive** (on each event, last lane of the build): score one
   event with the Go online scorer, then filter and send it the same
   way.

The score flow writes a dated **target list**: the zone-hours,
customers or cards to act on, each in the treated or the holdout arm.
The measure block later compares the treated arm with the holdout arm.
Promotion and rollback move one stored pointer, with the old state kept
as a backup and the move recorded, never a hand edit.

The owner's intent (2026-12-21): a company, for example a city taxi
operator, loads its data into CEAP in its own AWS account. CEAP stores
it (built). CEAP then builds models for a purpose, picks targets on a
schedule and retrains on a schedule. The company can add its own logic
as a code app or as a prompt app. CEAP turns a prompt into a recipe:
typed settings for the training setup (target, features, filters) and
for the selection of targets. A prompt never becomes code.

The owner also asked to see and change the flows like building blocks.
Each recipe has one page that shows its blocks in chains. Each block
has one main input, the side inputs its contract declares, and one
output, written to one path per run and block
(`executions/{runId}/{block}/output.json`). So a block can be tested
alone and swapped for another source that keeps its contract. The
order of the blocks in a flow is fixed by their contracts; a person
swaps blocks, never reorders them. Each block shows its state, last
run, cost and output in plain words. A person can swap some blocks
with CEAP's default, a prompt or their own code. Train, judge, accept,
filter's safety steps and the leak, cost and later-window checks stay
CEAP's code.

Spec only. Milestone 50 depends on milestones 38 to 49 as built on
`develop` at 75304cbd (2026-12-21).

### What CEAP has today, checked in code on 2026-12-21

- **Model shapes.** CEAP trains more than two kinds of model today.
  - *Brain column outcomes*: `services/internal/models/brain/spec.go`
    `Spec` (label, entity, population, leakage, feature roles, rule
    baseline, horizon). `Spec.Check` accepts a column label only;
    `checkEvent` refuses every event label with "event outcomes are
    specified in 44 and built with record matching in 39b"
    (`spec.go:300-310`).
  - *Brain plan outcomes* for event labels: the shop outcomes
    `low-score-risk`, `review-writer` and `repurchase`
    (`models/brain/plan.go:15-22`, built in
    `jobs/src/ceap_jobs/brain/examples.py`), with `RepeatDays = 180`
    (`plan.go:24`, `REPURCHASE_DAYS` in `examples.py:13`). Every event
    label in code is order-grain: one example per order, labelled within
    the horizon after that order (`label_outcome`, `examples.py:289-296`;
    `label_goal`, `goal.py:122-138`). `WithGoals` adds goal outcomes only
    when the plan has an orders table (`plan.go:201-204`), and
    `repurchase` is refused on data shorter than `RepeatDays`
    (`plan.go:247`).
  - *Goal custom outcomes*: `plan.go` `Custom`, built by
    `jobs/src/ceap_jobs/brain/goal.py`.
  - *Pack outcomes*: `plan.go` `PackOutcome`, which the brain job skips
    because another path learns them.
  - *Program rank models*: `act/program/spec.go` `Rank`, trained by
    `jobs/src/ceap_jobs/train/job.py` into `trees.json`, read by the Go
    scorer (`services/cmd/scorer`) and the batch score job. Train runs
    `cron(0 3 ? * MON *)`, score `cron(0 2 * * ? *)`
    (`infra/lib/ml-schedules.ts`).
  - All brain shapes train in Glue with XGBoost, are judged by
    `trust/bins.py` against the rule, and relearn each Monday at 03:00
    UTC (`infra/lib/brain-schedule.ts`, `BRAIN_CRON`).
  - *The remedy ladder* (`models/remedy/ladder.go`) picks the cheapest
    repair for a model that got worse: recalibrate, retune, retrain on
    a recent window, fix features, new model.
- **Four finders** under `jobs/src/ceap_jobs/find/`: `forecast`,
  `segments`, `anomaly` and `changes`. Each runs on a new data version
  only and writes findings, not a target list.
- **The forecast finder** (spec 48b) forecasts rides and speed per
  zone-hour (`place_hour_day` grain) for the zones that hold 95% of
  rides (52 zones on nyc_yellow). It judges two XGBoost band models
  with an 8-fold rolling-origin backtest by WAPE. The baseline is "same
  hour, same weekday, 7 days earlier" for days 1-7 and "14 days
  earlier" for days 8-14 (`find/forecast/model.py:54-57`). The bands use
  different lags: (7, 14, 28) for days 1-7 and (14, 21, 28) for days
  8-14. Features are rebuilt per fold from history up to that fold's
  origin (`read_back`, `model.py:77-81`). On nyc_yellow version 2
  (103.7 weeks, run ended 2026-12-20 22:37Z) the gains are 23.2% and
  28.6% for rides and 21.3% and 28.4% for speed. The stored judge keeps
  only the lowest gain of the first measure (`model.py:295-301`).
  The origin is the last complete day; `--origin` sets a replay origin
  (`find/forecast/job.py:98-104`).
- **The peak rule** marks a zone-hour as a peak when its rides
  forecast is at or above the zone's 90th percentile hour of the last 7
  days AND its speed forecast is at or below the 25th
  (`model.py:234-248`). `PickPeaks`
  (`services/internal/understand/cube/guidance.go`) then keeps peaks in
  the first 7 days after the origin, only in zones that have a held
  pair, busiest first, at least 2 hours apart in one zone, at most 10
  in total (`PeakSlots = 10`, `PeakDays = 7`, `PeakGapHours = 2`).
  `MatchPairs` (`guidance.go:188`) pairs zones on volume and speed and
  never pairs touching zones.
- **The peak push** (spec 48g, `act/program/guidance.go`,
  `PeakPushPlan`) is a guidance program on matched zone pairs with a
  50% holdout and `Approve = "every_run"` (`guidance.go:104`): a person
  approves each run. It sends the plan JSON to the owner's route
  (webhook or the SNS topic `ceap-<stage>-push-plans`). CEAP holds no
  device token.
- **The arms.** `act/chooser/holdout.go` `AssignArm` is an unsalted
  SHA-256 of `"holdout|" + programID + "|" + subject`, with arms
  `treated` and `holdout`. `AssignLiveArm` adds a challenger arm for
  online scoring. Guidance pairs carry their own arm
  (`pair_treated`, `pair_held`).
- **Send safety.** Program sends pass the arbiter: at most one action
  per person per day across programs (`act/arbiter/budget.go`,
  `DefaultPersonCap = 1`), and `ArbitrateBatch` defers the rest with a
  reason. The shared person key applies only to the `email`, `sms` and
  `push` channels (`budget.go:46`, `budget.go:147-150`); route,
  handoff and guidance actions get no budget key at all
  (`budget.go:141-142`), so they are uncapped today. Opt-outs are stored per person and program
  (`platform/store/optouts.go`, `FindOptedOut`). App calls have a token
  bucket rate limit (`act/executor/appcall/ratelimit.go`,
  `app.RateLimit`). The route executor returns delivered and failed
  counts per action (`act/executor/route/execute.go`).
- **The online scorer** (`services/cmd/scorer/online.go`,
  `ScoreRecord`) scores one record of a program with its champion. It
  has no event dedup.
- **The brief's action text** appends "Industry practice, not checked
  on your data." when the practice's data state is `DataNotChecked`
  (`understand/writeup/pick.go:55-56`). The state comes from practice
  checks with results `in_force`, `against` or `agrees`
  (`understand/domain/state.go:44-57`). Forecast accuracy is not such a
  check.
- **Champion pointers.** The brain job keeps its own `CHAMPION` item
  and the previous pointer (`brain/job.py:646-673`,
  `settle_champion`). Program rank models keep theirs.
- **Stage slots** (spec 44d, `models/brain/slot.go`,
  `platform/app/manifest.go`). An app may replace the `features` or
  `model` stage of one accepted outcome. It runs in one Glue job under
  the slot role (`infra/lib/slot-role.ts`), with no internet access,
  reading and writing only the slot table bucket and `slot-models/`.
  That job has `maxConcurrentRuns: 1` (`slot-role.ts:148`). Slot apps
  are folders in `apps/`, built into CDK assets at deploy; there is no
  upload path. App hosts are checked only offline
  (`platform/appkit/contracttest/contracttest.go:176-181`) and on
  schedule URLs (`platform/app/schedule.go:140`); a Lambda app has no
  runtime egress allowlist.
- **The Accept gate.** Nothing scores or acts before a person accepts
  (`POST /families/{id}/actions/{planId}/accept`, the proposal routes).
  The capped first model (spec 44, `models/brain/first.go`) trains on
  its own for at most 0.50 USD, and only Accept makes it champion.
- **The budget gate** (`platform/gate/gate.go`) reserves each Glue
  step's largest cost before it starts and refuses one run whose
  largest cost is over its own `CapUSD`. It keeps no running total
  across runs.
- **The Ask box query plan** (spec 47, `understand/askceap/plan.go`).
  Bedrock fills a typed JSON plan. Code checks every field and renders
  the SQL. Free SQL from the model is never run.
- **The Pipeline tab** (spec 45, `models/pipeline/flows*.go`) shows the
  flows of a family. Each flow kind is wired by hand in
  `flows_kinds.go`.
- **Account limits.** The dev account has a Lambda concurrency limit of
  10 (seen 2026-12-21).
- **The name "recipe" is taken in code.** Spec 38 `trust/recipe.py` and
  `Recipe` records say how one model version was made. This milestone
  keeps that record and calls it the *version record* in words. The new
  object is the *model recipe* (code: `modelrecipe`). See
  Requirement 1.9.

### Glossary

- **Model recipe:** one model with its purpose, its flows and its live
  pointer. Every model CEAP runs, CEAP-made or customer-made, is one
  recipe.
- **Purpose:** `forecast`, `rank`, `classify` or `segment`.
- **Target unit:** what a target list names. It is only a thing the data
  has a key for: a zone-hour, a customer, a card, a subscriber.
- **Person unit:** a target unit that names a person: customer,
  subscriber, card or account.
- **Target list:** the dated output of one selection run. One row per
  unit in the treated or the holdout arm.
- **Treated and holdout:** the two arms, with the code's names. Treated
  rows may be sent; holdout rows never are.
- **Flow:** one chain of blocks of a recipe: experiment, train, score
  or reactive. One flow run has one run id.
- **Block:** one step of a flow with a fixed input and output
  contract.
- **Main input:** the output of the block before.
- **Side input:** a declared, versioned extra input of a block, such as
  the live champion, the units to score, the stored matched pairs,
  outcome rows or earlier target lists.
- **Block output:** the JSON a block run writes to
  `executions/{runId}/{block}/output.json`.
- **Live pointer:** the one item that says which recipe version and
  which champion model version run now.
- **Move:** a change of the live pointer, by a person, a rule or an
  auto-promotion, always recorded and always undoable.
- **Block source:** who fills a block: `default` (CEAP code with
  CEAP settings), `prompt` (CEAP code with settings Bedrock filled from
  a person's words) or `code` (a customer app).
- **Block version:** one saved setting of one block. Every change makes
  a new version.
- **Recipe version:** the set of block versions a person accepted.
- **Main measure:** the first measure a recipe names. It decides the
  judge's `passed` and orders the top and lowest selection rules.
- **Wait and resume run:** a run that needs a person's Approve or
  Accept ends its execution and frees its slot; the click starts a
  resume run of the same run id from the saved block outputs.
- **Champion and challenger:** the live model and a new one that must
  beat it.
- **Later time window:** test rows dated after every train row. For
  `forecast`, the rolling-origin folds of the backtest.
- **Replay:** a run with a past origin, on data that already holds
  what happened after it. It is labelled "practice" and never sends.
- **Arm secret:** a random value per recipe, kept where block roles
  cannot read it, that salts the person arm hash.

## Requirements

### Requirement 1: One object, the model recipe

**User Story:** As a data owner, I want every model described the same
way, so that I can read, compare and change any of them.

#### Acceptance Criteria

1. THE recipe SHALL hold: purpose, family and main table, target unit,
   target (what is predicted), features, filters, train schedule,
   score schedule, selection rule, destination, approve mode, holdout,
   delivery rate limit and measure.
2. THE purpose SHALL be one of `forecast`, `rank`, `classify`,
   `segment`. A `segment` recipe SHALL have no target and SHALL be
   judged by its stability check (spec 48c), not by a later window
   error.
3. THE selection rule SHALL be one of: top N per run, top N per group
   (for example per hour), lowest N per run, lowest N per group, score
   at or above X, score at or below X, the peak rule (Requirement 8.5)
   or, for `segment`, named segments. Top and lowest order by the main
   measure (the first measure the recipe names).
   N SHALL be at most 100,000 per run (a chosen cap).
4. THE destination SHALL be one of the kinds that exist today: the
   owner's route (webhook or the push-plans SNS topic), the handoff to
   a campaign tool, or "list only" (the target list is written and
   nothing is sent).
5. THE recipe SHALL compile to the shapes that exist, and no second
   training path SHALL be added:
   - `classify` with a column label to a brain column outcome
     (`brain.Spec`) plus a program spec;
   - `classify` with an event label to a brain plan or goal custom
     outcome plus a program spec. Both are order-grain: one example per
     order. "The same buyer orders again within H days" SHALL compile
     to the shop `repurchase` outcome with the horizon H as a setting
     (default 180, today's constant). A label "a row of a table matches
     a condition within H days of the order" SHALL compile to a goal
     `Custom` outcome. A recipe on a customer unit SHALL score each
     customer by their latest order on or before the as-of day. A label
     that fits neither shape SHALL be refused with "CEAP learns this
     label per order; say what happens after an order";
   - `rank` to a program spec with its `Rank`;
   - `forecast` to the forecast job settings plus a program spec;
   - `segment` to the segment job settings plus a program spec.
6. EVERY model CEAP runs today SHALL get a recipe by migration: brain
   column, plan and custom outcomes, program rank models, and the
   forecast, segments, anomaly and changes finders per dataset. Pack
   outcomes keep the path that learns them, and their recipe SHALL say
   which. A migrated recipe SHALL keep its champion, its history and,
   for a program, its arms (Requirement 8.8).
7. A recipe SHALL be stored as typed JSON with a schema version, and
   checked on every save. A recipe that fails a check SHALL not be
   saved; the reply SHALL name the field and the reason.
8. THE recipe page SHALL show the recipe in plain words, one sentence
   per block, as the person accepts it.
9. CODE and pages SHALL not call the new object only "recipe" where the
   spec 38 record is meant. The spec 38 record SHALL read "how this
   version was made" on pages.

### Requirement 2: Targets are what the data has

**User Story:** As a data owner, I want CEAP to pick only units my data
can name, so that it never claims to reach people it cannot.

#### Acceptance Criteria

1. THE target unit SHALL be a key the family's tables hold: for trip
   data the zone-hour (zone id and hour), for shop, retail, telco and
   card data the customer, subscriber or card key.
2. A recipe on trip data SHALL not name riders, drivers or devices as
   targets, because the data has no rider id. Its target list SHALL go
   only to the owner's route or stay list only.
3. THE page and the target list SHALL say "rides expected, not people
   reached" for zone-hour targets, as spec 48g does.
4. A target list that names people SHALL be written to the personal
   table bucket, read in the personal scope, and shown on pages as a
   count only. Ids SHALL go only to the destination.
5. A recipe whose target unit has no key in the family SHALL be
   refused with "This data has no <unit> key".

### Requirement 3: Flows per recipe

**User Story:** As a data owner, I want each model to have a way to try
changes, a way to retrain and a way to pick targets, so that I can
improve it without breaking what runs.

#### Acceptance Criteria

1. EACH recipe SHALL have the experiment, train and score flows. A
   recipe whose champion can score one record online MAY also have the
   reactive lane (Requirement 17).
2. THE experiment flow SHALL be the blocks setup, trial, compare and
   promote. It SHALL run only when a person starts it, a prompt
   proposes a change, or a drift flag starts it.
3. THE train flow SHALL be the blocks data and filters, features,
   target, train, judge and accept, in this order. Data and filters,
   features and target together are the prepare step.
4. THE score flow SHALL be the blocks score, store, monitor, filter,
   select, arm, send and measure, in this order. Monitor runs before
   send, so a failed send never skips the drift check. Arm is CEAP code
   only (Requirement 8.7-8.8).
5. A flow SHALL run as one Step Functions execution with one run id. No
   flow SHALL use a SageMaker endpoint, Studio or notebook; training
   and batch scoring run in Glue, and online scoring in the Go scorer,
   as today.

### Requirement 4: Block inputs, outputs and run rules

**User Story:** As a data engineer, I want each block to read declared
inputs and write one output at a known path, so that I can test a block
alone and swap one.

#### Acceptance Criteria

1. EACH block run SHALL write one JSON output to
   `executions/{runId}/{block}/output.json` in the artifacts bucket.
2. THE first block of a flow SHALL read the flow input (recipe version,
   champion model version, run day, origin and mode). The flow input
   SHALL name its recipe version. A scheduled run SHALL take the
   version from the live pointer; a run started by promote, Accept or a
   person SHALL name the version it runs. A non-live version MAY train
   but SHALL never score. EVERY other block
   SHALL read the output of the block before it, plus the side inputs
   its contract declares, and nothing else.
3. A side input SHALL be declared in the block's contract by name and
   contract version, and resolved by the runner from the live pointer,
   from the outputs of earlier blocks in the same run (the envelope
   carries their pointers forward) or from stored tables the contract
   names. An undeclared read SHALL fail the block.
4. A block output SHALL hold small values and pointers only: table names
   with their snapshot ids, S3 keys of files, counts, measured numbers,
   cost and a plain sentence. Rows SHALL live in the tables it points
   to.
5. EVERY block output SHALL carry `counts` (in, out, rejected) and, on
   failure, `error` with a kind (`permanent` or `transient`) and plain
   words.
6. EVERY block output SHALL match its JSON schema (design, "Block
   contracts"). The next block SHALL refuse an output that does not.
7. A block SHALL be runnable alone from a saved input file, on dev, with
   one command, for tests.
8. THE flow SHALL check before it starts that each block's input
   contract and side inputs are met by the chain, so a swapped block
   that does not fit is refused before any spend.
9. A transient error (Glue start limits such as
   `ConcurrentRunsExceeded`, throttling, 5xx) SHALL be retried by the
   runner with backoff, up to 3 times (a chosen count). A permanent
   error (contract failure, missing table, refused read) SHALL fail the
   block at once.
10. Run outputs SHALL be kept 90 days, and the target lists, moves and
    recipe versions without end.
11. A wait for a person (Approve before send, Accept after judge)
    SHALL end the flow execution and free its concurrency slot
    (Requirement 15.6). The run SHALL keep its run id, its flow input
    and its saved block outputs. Approve or Accept SHALL start a resume
    run of the same run id, which reads the saved outputs, runs again
    no block that passed, and starts at the block that waited. A resume
    SHALL be refused when the live pointer moved since the run started
    ("The live model changed since this list was made; run it again").
    A wait SHALL expire after 7 days (a chosen limit) and read
    "expired: no one approved in 7 days". A wait or an expiry SHALL
    not count as a failed run (Requirement 15.5).

### Requirement 5: The experiment flow

**User Story:** As a data owner, I want to try a different setup and see
whether it beats the live one before it changes anything, so that I can
improve a model safely.

#### Acceptance Criteria

1. THE setup block SHALL take a proposed recipe version: changed block
   settings from a person, a prompt or a code app, or the drift
   challenger (the same recipe on fresh data).
2. THE trial block SHALL run the proposed setup as capped Glue trials:
   at most 8 trials and 2.00 USD per experiment by default (chosen
   caps). Both caps SHALL be team settings in Settings.
3. THE experiment SHALL keep a running cost total. Before each trial
   the budget gate SHALL be asked with the experiment's remaining cap,
   so the trials together never pass it.
4. THE compare block SHALL judge the live setup and every trial on the
   same rows with the purpose's bar (Requirement 10). For `forecast`
   the live setting SHALL be re-run on the same sample and the same
   folds as the trials, so neither side is judged on a longer window.
   Plain accuracy SHALL never be a bar.
5. THE promote block SHALL offer the best trial that passes the bar.
   Promote SHALL write a new recipe version, record who promoted it and
   why, and start the train flow with a flow input that names the new
   version, whose full judge decides again.
6. A promoted version SHALL need a person's Accept before its champion
   scores (Requirement 7.4).

### Requirement 6: One live pointer

**User Story:** As a data owner, I want every change to a live model to
be a saved, undoable move, so that no one changes it by hand and a bad
retrain can be undone in one click.

#### Acceptance Criteria

1. EACH recipe SHALL have one live pointer: {recipe version, champion
   model version}. The recipe store SHALL own it.
2. THE brain, program train and forecast jobs SHALL set their champion
   only through the live pointer. Their own champion items SHALL become
   read copies written by the recipe store, so there is one writer.
3. EVERY move SHALL be one of: accept (new recipe version), auto-promote
   (new champion model version under the same recipe version), retire
   (the champion is cleared and the recipe falls back to its rule or
   baseline, as `settle_champion` does when the rule baseline changes,
   `brain/job.py:665-676`), roll back (an earlier recipe version or an
   earlier champion model version), and SHALL write a `MOVE#` item with time, from, to, who
   (person, rule or auto-promotion) and reason.
4. BEFORE the pointer moves, the old pointer and, for a recipe version
   change, the old version SHALL be written as a backup to
   `recipes/{recipeId}/backup/`.
5. EACH auto-promotion SHALL show a line on the recipe page, for
   example "Retrained Mon 22 Dec, now model 8. Roll back to 7", and the
   rollback SHALL be one click on a route that moves the pointer back.
6. NO page, API or job SHALL change a stored recipe version in place.
   A change SHALL make a new version.
7. THE select threshold, the selection rule, the approve mode and the
   rate limit SHALL be part of the recipe version, so changing them is a
   new version too.

### Requirement 7: The train flow

**User Story:** As a data owner, I want each model to retrain on a
schedule and replace the live model only when it is better, so that it
stays right as my data changes.

#### Acceptance Criteria

1. THE train schedule SHALL be weekly by default for a new model recipe
   (Monday 03:00 UTC, as `BRAIN_CRON`), and MAY be monthly, on each new
   data version or none. Migrated finder recipes SHALL default to
   `on_new_version`. A recipe whose data is replay only (practice) SHALL
   have no schedule and SHALL run on demand.
2. EACH train run SHALL produce a challenger. THE challenger SHALL
   replace the champion only when it beats it on the later time window
   by the purpose's bar (Requirement 10).
3. THE first champion of a recipe, and any recipe version with a changed
   block, SHALL need a person's Accept. A challenger of an unchanged,
   accepted recipe version that passes the bar SHALL become champion on
   its own, as the weekly relearn does today, as an auto-promotion move
   (Requirement 6.3, 6.5). FOR `forecast` and `segment`, such a
   retrain SHALL become champion when it passes the purpose's bar on
   its own, not by beating the champion, because an unchanged setting
   on the same folds gives the same numbers. It SHALL be recorded as an
   `auto_promote` move, so the saved models refresh from new data.
4. NOTHING SHALL score or act before a person accepts the recipe
   version, except the capped first model (at most 0.50 USD), which
   only trains.
5. THE leak check, the cost check (budget gate) and the later time
   window test SHALL run on every train run of every recipe, whatever
   fills its blocks.
6. A train run that fails a check SHALL keep the champion and record
   the reason in plain words on the block that failed.
7. FOR `forecast`, the champion SHALL be the accepted setting plus the
   band models it saved at the last train run. It SHALL be judged by the
   backtest folds, which refit the setting per fold, and the saved band
   models SHALL be what the score flow loads.
8. THE remedy ladder SHALL stay the health-driven repair, with its
   modes `off`, `propose` (today's default, `platform/api/remedy.go:36`)
   and `auto` (`models/remedy/ladder.go:23-25`):
   - `off`: no remedy runs.
   - `propose`: every remedy writes a proposal that waits for Accept:
     a new model version for recalibrate, a new recipe version for
     retune, a train run on the named version for retrain.
   - `auto`: recalibrate moves a new model version as `auto_promote`;
     retune makes a new recipe version (the threshold is part of the
     version, Requirement 6.7) that the rule accepts, recorded as an
     `accept` move with `by = rule`; retrain starts the train flow and
     follows 7.3.
   - A rule-baseline change retires the champion as a `retire` move.

### Requirement 8: The score flow

**User Story:** As a data owner, I want CEAP to pick targets each day or
week, so that my team or my systems can act on them.

#### Acceptance Criteria

1. THE score flow SHALL run only for a recipe whose champion a person
   accepted, and only on the live recipe version (Requirement 4.2).
2. THE score schedule SHALL be daily by default for a new model recipe
   (02:00 UTC, as `SCORE_CRON`), and MAY be weekly or none. Migrated
   finder recipes and practice recipes SHALL default to none.
3. THE score block SHALL read the units to score as a declared side
   input (`scoreData`: today's feature rows for classify and rank, the
   cube cells up to the origin for forecast). For `forecast` its output
   rows SHALL carry, per unit, `measure`, `band`, `origin`, `value`,
   `low`, `high` and `peak`, as the forecast finder rows do; one unit
   is one zone-hour, whatever its count of measure and band rows, and
   filter counts units, not rows. THE store block SHALL write the
   scores of the run to the recipe's score table, as the outcome score
   tables are today.
4. THE monitor block SHALL write the drift record from the store
   block's score table, the champion's reference and the current
   feature values (declared side inputs `championReference` and
   `currentFeatures`):
   - `classify` and `rank`: spec 40b PSI of the score and the top 20
     features.
   - `forecast`: the champion's WAPE gain over the seasonal baseline on
     the forecast days that have passed, from the cube's actuals; a
     gain under the 10% bar flags.
   - `segment`: PSI of the segment shares against the reference.
   A drift flag SHALL start one experiment with the unchanged recipe
   and fresh data, not a change to the live model.
5. THE select block SHALL apply the recipe's selection rule to the
   filter block's kept units and write the picked units. For the peak
   rule it SHALL read band `1-7` of the kept rows, whose `peak` mark the
   score block carried from the forecast code's one copy of the rule
   (`peaks()`, `model.py:234-248`), and call the Go `PickPeaks` with the
   held map of the stored pairs (side input `pairs`), so it picks at
   most 10 zone-hours in total in the 7 days after the origin, at least
   2 hours apart in one zone, only peaks (rides at or above the zone's
   90th percentile hour and speed at or below its 25th), only in zones
   with a held pair. No second copy of the rule SHALL exist.
6. THE matched pairs SHALL be made once per recipe version, by a CEAP
   pair step at Accept that calls `MatchPairs` with the seed
   `<recipeId>/<recipeVersion>`, and stored as `PAIRS#<recipeVersion>`.
   A new data version SHALL not re-pair, so a running measure keeps its
   pairs. A pair whose zone leaves the zone set SHALL be dropped from
   select and named in its output; re-pairing needs a new recipe
   version.
7. THE arm block SHALL run between select and send, as CEAP code under
   its own role, and SHALL write the dated target list. FOR zone-hours,
   the arms SHALL be fixed by the stored pairs: select gets only the
   treated zones, and arm adds the held twin rows as the holdout arm.
8. FOR person units, the arm SHALL be a hash of the unit key salted with
   the recipe's arm secret, which no block role can read. Its share
   SHALL be the recipe's holdout (20% default). A migrated program SHALL
   keep its program id as the arm salt, so its running arms do not
   change. A code score or select app SHALL not be accepted on a recipe
   whose arms are unsalted.
9. THE arm names SHALL be `treated` and `holdout` everywhere.
10. A run on replay data SHALL be labelled "practice", SHALL write its
   target list, and SHALL not send.

### Requirement 9: The recipe page with blocks

**User Story:** As a data owner, I want to see the flows as chains of
blocks, so that I know what runs, when and for how much.

#### Acceptance Criteria

1. EACH recipe SHALL have one page showing its chains: train, score,
   experiment and, when present, reactive, with the live pointer
   (recipe version, model version) and its accept state at the top.
2. EACH block SHALL show: its source (CEAP default, your prompt, your
   code), its state, its last run, its next run, its cost of the last
   run, its counts and its output in one plain sentence.
3. THE block states SHALL be: `ready`, `running`, `passed`, `failed`,
   `waiting for accept`, `waiting for approval`, `expired`, `paused`,
   `off`. Each
   failure SHALL be in plain words.
4. THE page SHALL list the moves of the live pointer, newest first,
   with the auto-promotion line and rollback of Requirement 6.5.
5. THE page SHALL link each block to its run on the Pipeline tab, and
   the Pipeline tab SHALL show the recipe flows as their own flow kinds.
6. THE page SHALL work at 1280 px and 390 px with no sideways scroll.
7. THE recipe list SHALL show each recipe with its purpose, target
   unit, champion error and last target list size.

### Requirement 10: Judge bars per purpose

**User Story:** As a data owner, I want each model judged by a fixed
bar, so that a weak model never picks my targets.

#### Acceptance Criteria

1. `forecast` SHALL pass when its WAPE gain over the seasonal baseline
   (7 days earlier for days 1-7, 14 days earlier for days 8-14) is at
   least 10% in both bands on the 8-fold rolling-origin backtest (as
   48b). Each measure SHALL pass or fall back on its own, as today
   (`forecast_measure`, `model.py`): a measure that fails uses the
   seasonal baseline as its forecast, and the method (`model` or
   `baseline`) SHALL be shown per measure. The judge's `passed` SHALL
   mean the main measure (the first the recipe names) passed in both
   bands.
2. `classify` SHALL use the brain gate (spec 44c): rare outcomes on the
   PR-AUC and recall gap lower bounds, others on the AUC gap and the
   top-10% gain, both with the calibration bar.
3. `rank` SHALL use the program gate: value at budget above the
   champion or rule by at least `min_gain_at_budget` (0.02 default).
4. `segment` SHALL pass the 48c stability check (ARI at least 0.8).
5. A challenger SHALL beat the champion with the same bar on the same
   later window rows or folds.
6. THE judge block SHALL store every measured number per measure and
   band (for `forecast`, the WAPE and the gain of each measure in each
   band), not only the lowest.
7. THE judge block SHALL show the numbers in words (for example, with
   invented numbers: "Off by 18% on rides a zone-hour; the same hour a
   week earlier is off by 24%").

### Requirement 11: Swapping a block

**User Story:** As a data owner, I want to put my own logic into some
blocks, so that CEAP uses what I know about my business.

#### Acceptance Criteria

1. THE swappable blocks and their sources SHALL be:

   | Block | `forecast` | `classify`, `rank` | `segment` |
   |---|---|---|---|
   | data and filters | default, prompt (settings) | default, prompt | default, prompt |
   | features | default, prompt (settings) | default, prompt, code | default, prompt (settings) |
   | target | default, prompt | default, prompt | none |
   | score | default | default, code | default |
   | filter (business rule step) | default, prompt | default, prompt | default, prompt |
   | select | default, prompt | default, prompt, code | default, prompt |
   | send | default, prompt; code only for a list that names no person | default, prompt | default, prompt |
   | measure | default, prompt | default, prompt | default |

2. FOR `forecast`, data and features SHALL be settings only: zone
   share, lags per band, calendar and holiday switches. No code and no
   prompt-written code SHALL fill them, because the backtest rebuilds
   features per fold from history up to the fold's origin.
3. THE train, judge, accept, store, monitor and arm blocks, the pair
   step, the experiment
   flow's blocks, the filter block's eligibility, opt-out, quality and
   trust steps, the leak check, the cost check and the later time
   window test SHALL be CEAP's code only.
4. EACH block SHALL have a fixed input and output contract (design,
   "Block contracts").
5. A swapped block SHALL enter through the experiment flow: it SHALL
   pass its contract check and the holdout test before the recipe can
   be accepted again. Until then the recipe SHALL keep running its
   accepted version.
6. EVERY block version SHALL be kept. A person SHALL be able to roll a
   block back to any earlier version, which makes a new recipe version
   that needs Accept only when the earlier version was never accepted.
7. THE page SHALL show the diff between the live and the proposed
   block version in plain words.

### Requirement 12: Prompt apps become a recipe

**User Story:** As a data owner, I want to describe what I want in my
own words, so that I do not have to write code.

#### Acceptance Criteria

1. A prompt SHALL be turned into typed block settings by Bedrock, as
   the spec 47 query plan is: a JSON schema, temperature 0, one retry,
   then "CEAP could not turn this into a recipe" with the reason.
2. A prompt SHALL never become free-form code or free SQL. Every filter,
   feature and business rule SHALL be an expression of the condition
   grammar the brain spec checks today. For `forecast`, a prompt SHALL
   fill only the forecast settings of Requirement 11.2.
3. A whole-recipe prompt SHALL fill purpose, target unit, target,
   features, filters, schedules, selection rule and destination. A
   block prompt SHALL fill that block's settings only.
4. THE page SHALL show the filled recipe in plain words and the
   fields Bedrock could not fill. Nothing SHALL run before a person
   accepts it, except the capped first model (at most 0.50 USD, team
   switch in Settings).
5. A prompt that names a unit the data cannot name SHALL be answered
   with the nearest unit it has (Requirement 2).
6. A prompt that names a price, fee or charge SHALL be refused unless
   an owner fee policy covers it (spec 48g fee check).

### Requirement 13: Code apps for some blocks

**User Story:** As a data engineer, I want to plug my own code into the
features, score or select block, so that I can reuse logic I already
have.

#### Acceptance Criteria

1. A code app SHALL declare in its manifest the block it fills
   (`features`, `score`, `select`, or `send` under 13.6), its runtime
   (`glue`) and its cost rate, as spec 44d stage apps do.
2. A code app SHALL run as a Glue job under a block role that reads
   only a per-run copy of the tables its contract names and writes only
   its own output prefix. It SHALL have no internet access.
3. A person SHALL be able to install a code app in their own account
   without a CEAP deploy: upload an app bundle, CEAP checks the
   manifest and runs the contract test, stores the bundle under its
   SHA-256, and the block job runs only that pinned bundle.
4. A code app's output SHALL match the block's output schema. Extra
   columns SHALL be dropped; a missing or wrongly typed column SHALL
   fail the contract check.
5. A score or select app SHALL pass the same holdout test as the
   default before Accept: its picks against the default's on the same
   later window.
6. A recipe whose unit is a person SHALL have no code send app. Its
   send SHALL be CEAP's route, handoff or list-only executor. A code
   send app SHALL be allowed only on a target list that names no person
   (zone-hours), SHALL read only the written list, and SHALL send
   through the approve mode and rate limit of the recipe.
7. App block runs SHALL wait in a queue when the block job is at its
   concurrency limit, as a transient wait (Requirement 4.9), not fail.
8. What a code app reports about itself SHALL be shown beside CEAP's
   numbers and never used.

### Requirement 14: First proofs

**User Story:** As the owner, I want three working recipes on real
data, so that I can see the idea end to end.

#### Acceptance Criteria

1. **NYC yellow zone-hour demand.** THE forecast finder SHALL be
   promoted to a `forecast` recipe on nyc_yellow with two measures,
   rides and speed. Its select block SHALL pick zone-hours by the peak
   rule (Requirement 8.5). THE brief's busy-zone action SHALL keep
   "not checked on your data", and SHALL add the forecast's measured
   error and gain as a separate fact. The practice SHALL read "checked
   on your data" only after a real, non-practice pair measure of sent
   peak pushes (Requirement 18.1) gives a result.
2. **Trip time in slow zone-hours.** A second `forecast` recipe with
   measures speed (main) and rides SHALL select the 10 slowest
   zone-hours a day by the lowest-N-per-group rule (group = day), after
   a business rule that keeps zone-hours with a rides forecast of at
   least 50, with its measured error.
3. **Repeat buyers.** A `classify` recipe on online_retail_full with
   the event label "the same customer orders again within 90 days",
   compiled to the shop `repurchase` outcome on order grain with
   horizon 90, SHALL score each customer by their latest order on or
   before the as-of day 2011-08-01, so the horizon ends on 2011-10-30,
   before the data ends in Dec 2011. It SHALL select customers likely
   to buy again, with a 20% holdout and a "list only" destination.
4. EACH proof SHALL run one train run, one selection run and one
   practice measure (Requirement 18) on a past origin, labelled
   "practice". Proofs SHALL have no schedule.
5. EACH proof SHALL record its cost, its run time and its target list
   size in the proof report.

### Requirement 15: Cost, capacity and failure limits

**User Story:** As the owner, I want recipes to stay within known costs
and to stop when they keep failing, so that a mistake does not run up a
bill.

#### Acceptance Criteria

1. EVERY Glue step of a recipe SHALL pass the budget gate before it
   starts.
2. EACH recipe SHALL show its estimated monthly cost from its schedules
   and its last measured run costs.
3. A block app that runs past twice its estimate SHALL be stopped, and
   the block SHALL read "stopped: ran past twice its estimate".
4. NO run SHALL send to a real destination from dev without a person's
   Accept on that recipe version.
5. A recipe whose scheduled flow fails 3 times in a row (a chosen count)
   SHALL pause that schedule and read "paused after 3 failed runs".
6. AT most 4 recipe flows (a chosen cap) SHALL run at once per account,
   so the shared block job and the Lambda limit are not exhausted. More
   SHALL wait. A run that waits for a person SHALL hold no slot
   (Requirement 4.11).
7. EVERY block run SHALL publish metrics in one namespace: runs, failures,
   duration, rows in and out, and rejections by reason. Each recipe
   SHALL have one alarm on failed flow runs.

### Requirement 16: Filter before select, and safe delivery

**User Story:** As a data owner, I want every target checked against
eligibility, opt-outs and my business rules before it is picked, and
every send counted, so that no one is reached who should not be.

#### Acceptance Criteria

1. THE filter block SHALL run between monitor and select, on every
   scored unit, in this order: eligibility (the program `Eligibility`:
   exclude list and cool-down days), opt-out (`FindOptedOut`), quality
   (units with missing or out-of-range scores), trust (units the
   anomaly finder flagged as unusual entities on the current data
   version) and business rule (condition-grammar expressions the recipe
   holds).
2. EACH rejected unit SHALL carry one reason code (`ineligible`,
   `cooldown`, `opted_out`, `bad_score`, `trust_hold`, `rule:<name>`),
   and each run SHALL count rejections by reason in its output.
3. FOR zone-hours, only quality and business rule steps apply.
4. EVERY send SHALL go through the program executors (route, handoff,
   list only) and the arbiter. THE arbiter SHALL give a recipe's route
   and handoff actions the shared person key when the recipe's unit is
   a person unit, so the cap of one action a person a day holds across
   programs and recipes, and a per-zone key (one key per zone a day,
   cap 10 by default, a chosen team setting equal to `PeakSlots`) when
   the unit is a zone-hour. Route and handoff programs that are not
   recipes SHALL stay uncapped until migration; a migrated route or
   handoff program on a person unit SHALL gain the person key, and the
   migration SHALL report how many of its last 14 days of actions
   would have been deferred.
5. THE approve mode SHALL be one of `first_run` (the first score run
   after each Accept waits for approval), `every_run` (each run waits;
   peak pushes) or `accepted_version` (sends once the version is
   accepted). A migrated program SHALL keep its approve mode, including
   `first_run` (`act/program/values.go:19`).
6. EACH recipe SHALL have a delivery rate limit (per second and burst),
   applied with the app-call token bucket.
7. THE send block SHALL write a delivered list and a failed list. Failed
   sends with a transient reason SHALL be retried up to 3 times with
   backoff; the rest SHALL stay in the failed list with their reason.
8. WHEN a person opts out, CEAP SHALL drop that person from every open,
   unsent target list row, with reason `opted_out`.

### Requirement 17: The reactive lane

**User Story:** As a data owner, I want CEAP to score one event when it
happens, so that a timely action is not a day late.

#### Acceptance Criteria

1. A `rank` or `classify` recipe on a person unit whose champion the Go
   online scorer can read MAY turn on the reactive lane.
2. EACH event SHALL be scored by the Go online scorer with the champion
   model version of the recipe's live pointer.
3. EACH event SHALL carry an event id. An event id seen in the last 24
   hours (a chosen window) SHALL be dropped as a duplicate.
4. THE event SHALL pass the filter block's steps, the arm assignment of
   Requirement 8.8, the arbiter, the approve mode and the rate limit
   before any send.
5. AN opted-out person SHALL be refused at once, and the refusal
   counted.
6. THE reactive lane SHALL write one row per event to the recipe's
   target list, with `trigger = event`.

### Requirement 18: Measure

**User Story:** As a data owner, I want to know whether acting on the
targets helped, and, on past data, whether the model picks well, without
mixing the two.

#### Acceptance Criteria

1. FOR a real (not practice) target list, the measure block SHALL
   compare treated rows with holdout rows on the recipe's measure after
   its window (for example 28 days), and write the effect with its 95%
   interval: `UpliftInterval` for person units and the 48g matched-pair
   measure for zone-hours. Before the window ends it SHALL read
   "measuring, N of M days".
2. FOR practice, the measure block SHALL measure pick quality: the
   outcome of the picked units against the default's picks (or, for the
   default itself, the baseline's picks or a random pick of the same
   size) on rows after the past origin. The run day SHALL map to the
   replay origin (`--origin` for forecast, the as-of day for classify
   and rank).
3. A practice measure SHALL say "practice: how well it picks on past
   rows, nothing was sent" and SHALL never show an uplift interval.
4. A practice's arms SHALL not be compared, because with no send their
   gap is zero by design.

### Requirement 19: Public repo rules

1. THE spec, code and pages SHALL carry no employer terms and no
   personal links, and commits SHALL use the personal git identity.
