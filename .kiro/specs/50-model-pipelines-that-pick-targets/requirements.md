# Requirements Document

## Introduction

Milestone 50, **Model pipelines that pick targets**, turns every model
CEAP runs into one object, the **model recipe**, and runs each recipe
as three flows:

1. **Experiment** (on demand): try a setup as capped Glue trials,
   compare it with the live recipe on the same later time window, and
   promote the winner.
2. **Train** (weekly by default): prepare, train, evaluate, promote.
3. **Score** (daily by default): score, store, select, send, watch
   drift, measure.

The score flow writes a dated **target list**: the zone-hours,
customers or cards to act on, with a control group. The measure step
later compares targets with the control group. Promotion is always a
stored recipe version with the old version kept as a backup, never a
hand edit.

The owner's intent (2026-12-21): a company, for example a city taxi
operator, loads its data into CEAP in its own AWS account. CEAP stores
it (built). CEAP then builds models for a purpose, picks targets on a
schedule and retrains on a schedule. The company can add its own logic
as a code app or as a prompt app. CEAP turns a prompt into a recipe:
a training setup (target, features, filters) and a selection of
targets.

The owner also asked to see and edit the flows like building blocks.
Each recipe has one page that shows the blocks in a chain: data and
filters, features, target, train, judge, accept (the train flow), then
score, store, select, send, monitor, measure (the score flow), with
the experiment flow beside them. Each block has one input and one
output, written to one path per run and block
(`executions/{runId}/{block}/output.json`), so a block can be tested
alone, reordered and swapped. Each block shows its state, last run,
cost and output in plain words. A person can swap some blocks with CEAP's
default, a prompt or their own code. Train, judge and the safety checks
stay CEAP's code.

Spec only. Milestone 50 depends on milestones 38 to 49 as built on
`develop` at 75304cbd (2026-12-21).

### What CEAP has today, checked in code on 2026-12-21

- **Two model kinds with two specs.**
  - The *brain* outcome spec (`services/internal/models/brain/spec.go`,
    `Spec`): label, entity, history key, population, leakage, feature
    roles, rule baseline, horizon. Trained by
    `jobs/src/ceap_jobs/brain/job.py` in Glue with XGBoost, judged by
    `trust/bins.py` against the rule, retrained by `relearn` each Monday
    at 03:00 UTC (`infra/lib/brain-schedule.ts`, `BRAIN_CRON`).
  - The *program* spec (`services/internal/act/program/spec.go`,
    `Spec`): dataset, gaps SQL, subject, eligibility, actions,
    holdout, success, `Rank` (model, label, features, budget per day,
    serving), schedule, outcome SQL. Its rank model trains in
    `jobs/src/ceap_jobs/train/job.py` and writes `trees.json`, which the
    Go scorer (`services/cmd/scorer`) and the batch score job read.
    Train runs `cron(0 3 ? * MON *)`, score `cron(0 2 * * ? *)`
    (`infra/lib/ml-schedules.ts`).
- **The forecast finder** (`jobs/src/ceap_jobs/find/forecast/`, spec
  48b) forecasts rides and speed per zone-hour (`place_hour_day`
  grain) for the zones that hold 95% of rides. It judges two XGBoost
  band models with an 8-fold rolling-origin backtest by WAPE against
  "same hour, same weekday, last week". On nyc_yellow version 2 the
  WAPE gain is 23.2% (days 1-7) and 28.6% (days 8-14) for rides, and
  21.3% and 28.4% for speed (walk-through 7 and the 48 build report,
  2026-12-21). It marks peak zone-hours. It is a finder: it writes
  findings, not a target list, and nothing retrains it on a schedule
  except a new data version.
- **The peak push** (spec 48g, `act/program/guidance.go`,
  `PeakPushPlan`) is a guidance program on matched zone pairs with a
  50% holdout. It sends the plan JSON to the owner's route (webhook or
  the SNS topic `ceap-<stage>-push-plans`). CEAP holds no device token.
- **The brief's action text** appends "Industry practice, not checked
  on your data." when the playbook practice has `DataNotChecked`
  (`understand/writeup/pick.go:56`, `understand/domain/entry.go:20`).
  The busy-zone action uses it today, even though the forecast was
  measured on the data.
- **Stage slots** (spec 44d, `models/brain/slot.go`,
  `platform/app/manifest.go`). An app may replace the `features` or
  `model` stage of one accepted outcome. It runs in Glue under the slot
  role (`infra/lib/slot-role.ts`), which has no internet access and
  reads and writes only the slot table bucket and `slot-models/`. The
  leak check runs it on three cut inputs. The default stage learns on
  the same rows, and the app wins only when the lower bound of its gap
  is above 0.
- **The Accept gate.** Nothing scores or acts before a person accepts
  (`POST /families/{id}/actions/{planId}/accept`, the proposal routes).
  The capped first model (spec 44, `models/brain/first.go`) trains on
  its own for at most 0.50 USD, and only Accept makes it champion.
- **The budget gate** (`platform/gate/gate.go`) reserves each Glue
  step's largest cost before it starts.
- **The holdout.** `act/chooser/holdout.go` `AssignArm` hashes program
  and subject into a fixed arm. Guidance pairs carry their own arm.
- **The Ask box query plan** (spec 47, `understand/askceap/plan.go`).
  Bedrock fills a typed JSON plan. Code checks every field and renders
  the SQL. Free SQL from the model is never run.
- **The Pipeline tab** (spec 45, `models/pipeline/flows*.go`) shows the
  flows of a family with step runs, times and failure words.
- **The name "recipe" is taken in code.** Spec 38 `trust/recipe.py` and
  `Recipe` records say how one model version was made. This milestone
  keeps that record and calls it the *version record* in words. The new
  object is the *model recipe* (code: `modelrecipe`). See
  Requirement 1.9.

### Glossary

- **Model recipe:** one model with its purpose and its three flows.
  Every model CEAP runs, CEAP-made or customer-made, is one recipe.
- **Purpose:** `forecast`, `rank`, `classify` or `segment`.
- **Target unit:** what a target list names. It is only a thing the data
  has a key for: a zone-hour, a customer, a card, a subscriber.
- **Target list:** the dated output of one selection run. One row per
  target or control unit.
- **Flow:** one of the three chains of blocks of a recipe: experiment,
  train or score. One flow run has one run id.
- **Block:** one step of a flow with a fixed input and output
  contract.
- **Block output:** the JSON a block run writes to
  `executions/{runId}/{block}/output.json`; the next block's input.
- **Promote:** move a recipe's live pointer to a new stored version,
  with a backup of the old one.
- **Block source:** who fills a block: `default` (CEAP code with
  CEAP settings), `prompt` (CEAP code with settings Bedrock filled from
  a person's words) or `code` (a customer app).
- **Block version:** one saved setting of one block. Every change makes
  a new version.
- **Recipe version:** the set of block versions a person accepted.
- **Champion and challenger:** as today; the live model and a new one
  that must beat it.
- **Later time window:** test rows dated after every train row.
- **Replay:** a run on data whose last day is in the past, so its
  targets cannot be acted on. It is labelled "practice".

## Requirements

### Requirement 1: One object, the model recipe

**User Story:** As a data owner, I want every model described the same
way, so that I can read, compare and change any of them.

#### Acceptance Criteria

1. THE recipe SHALL hold: purpose, family and main table, target unit,
   target (what is predicted), features, filters, train schedule,
   score schedule, selection rule, destination and measure.
2. THE purpose SHALL be one of `forecast`, `rank`, `classify`,
   `segment`. A `segment` recipe SHALL have no target and SHALL be
   judged by its stability check (spec 48c), not by a later window
   error.
3. THE selection rule SHALL be one of: top N per run, top N per group
   (for example per hour), score at or above X, or score at or below X.
   N SHALL be at most 100,000 per run (a chosen cap).
4. THE destination SHALL be one of the kinds that exist today: the
   owner's route (webhook or the push-plans SNS topic), the handoff to
   a campaign tool, or "list only" (the target list is written and
   nothing is sent).
5. THE recipe SHALL compile to the specs that exist: a `classify` or
   `rank` recipe to a brain outcome spec plus a program spec; a
   `forecast` recipe to the forecast job settings plus a program spec;
   a `segment` recipe to the segment job settings plus a program spec.
   No second training path SHALL be added.
6. EVERY model CEAP runs today SHALL get a recipe by migration: brain
   outcomes, program rank models, the forecast finder per dataset and
   the segment finder per dataset. A migrated recipe SHALL keep its
   champion and history.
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
   only to the owner's route.
3. THE page and the target list SHALL say "rides expected, not people
   reached" for zone-hour targets, as spec 48g does.
4. A target list that names people SHALL be written to the personal
   table bucket, read in the personal scope, and shown on pages as a
   count only. Ids SHALL go only to the destination.
5. A recipe whose target unit has no key in the family SHALL be
   refused with "This data has no <unit> key".

### Requirement 3: Three flows per recipe

**User Story:** As a data owner, I want each model to have a way to try
changes, a way to retrain and a way to pick targets, so that I can
improve it without breaking what runs.

#### Acceptance Criteria

1. EACH recipe SHALL have three flows: experiment, train and score.
2. THE experiment flow SHALL be the blocks setup, trial, compare and
   promote. It SHALL run only when a person starts it or a prompt
   proposes a change.
3. THE train flow SHALL be the blocks data and filters, features,
   target, train, judge and accept, in this order. Data and filters,
   features and target together are the prepare step.
4. THE score flow SHALL be the blocks score, store, select, send,
   monitor and measure, in this order.
5. A flow SHALL run as one Step Functions execution with one run id. No
   flow SHALL use a SageMaker endpoint, Studio or notebook; training
   and batch scoring run in Glue, and online scoring in the Go scorer,
   as today.

### Requirement 4: One input and one output per block

**User Story:** As a data engineer, I want each block to read one input
and write one output at a known path, so that I can test a block alone,
reorder blocks and swap one.

#### Acceptance Criteria

1. EACH block run SHALL write one JSON output to
   `executions/{runId}/{block}/output.json` in the artifacts bucket.
2. THE first block of a flow SHALL read the flow input (the recipe
   version and run day). EVERY other block SHALL read the output of the
   block before it, and only that.
3. A block output SHALL hold small values and pointers only: table names
   with their snapshot ids, S3 keys of files, counts, measured numbers,
   cost and a plain sentence. Rows SHALL live in the tables it points
   to.
4. EVERY block output SHALL match its JSON schema (design, "Block
   contracts"). The next block SHALL refuse an output that does not.
5. A block SHALL be runnable alone from a saved input file, on dev, with
   one command, for tests.
6. THE flow SHALL check before it starts that each block's input
   contract matches the output contract of the block before it, so a
   reordered or swapped chain that does not fit is refused before any
   spend.
7. Run outputs SHALL be kept 90 days, and the target lists and recipe
   versions without end.

### Requirement 5: The experiment flow

**User Story:** As a data owner, I want to try a different setup and see
whether it beats the live one before it changes anything, so that I can
improve a model safely.

#### Acceptance Criteria

1. THE setup block SHALL take a proposed recipe version: changed block
   settings from a person, a prompt or a code app.
2. THE trial block SHALL run the proposed setup as capped Glue trials
   through the budget gate: at most 8 trials and 2.00 USD per experiment
   by default (chosen caps), set per team in Settings.
3. THE compare block SHALL score the live champion and every trial on
   the same later time window rows with the purpose's bar
   (Requirement 10). Plain accuracy SHALL never be a bar.
4. THE promote block SHALL offer the best trial that passes the bar.
   Promote SHALL write a new recipe version, keep the old version as a
   backup copy, record who promoted it and why, and start the train
   flow on the new version.
5. A promoted version SHALL need a person's Accept before its champion
   scores (Requirement 7.4).

### Requirement 6: Promotion is a stored recipe version

**User Story:** As a data owner, I want every change to a live model to
be a saved version I can see and undo, so that no one changes it by
hand.

#### Acceptance Criteria

1. THE live recipe SHALL be a pointer to one stored recipe version.
   Promote and roll back SHALL only move the pointer.
2. BEFORE a pointer moves, the old version SHALL be written as a backup
   copy to `recipes/{recipeId}/backup/{version}.json`, and the move
   SHALL be recorded with time, person or rule, and reason.
3. NO page, API or job SHALL change a stored recipe version in place.
   A change SHALL make a new version.
4. THE select threshold and the selection rule SHALL be part of the
   recipe version, so changing them is a promotion too.

### Requirement 7: The train flow

**User Story:** As a data owner, I want each model to retrain on a
schedule and replace the live model only when it is better, so that it
stays right as my data changes.

#### Acceptance Criteria

1. THE train schedule SHALL be weekly by default (Monday 03:00 UTC, as
   `BRAIN_CRON`), and MAY be set to monthly or on each new data version.
2. EACH train run SHALL produce a challenger. THE challenger SHALL
   replace the champion only when it beats it on a later time window by
   the purpose's bar (Requirement 10).
3. THE first champion of a recipe, and any recipe version with a changed
   block, SHALL need a person's Accept. A challenger of an unchanged,
   accepted recipe version that passes the bar SHALL become champion on
   its own, as the weekly relearn does today.
4. NOTHING SHALL score or act before a person accepts the recipe
   version, except the capped first model (at most 0.50 USD), which
   only trains.
5. THE leak check, the cost check (budget gate) and the later time
   window test SHALL run on every train run of every recipe, whatever
   fills its blocks.
6. A train run that fails a check SHALL keep the champion and record
   the reason in plain words on the block that failed.

### Requirement 8: The score flow

**User Story:** As a data owner, I want CEAP to pick targets each day or
week, so that my team or my systems can act on them.

#### Acceptance Criteria

1. THE score flow SHALL run only for a recipe whose champion a person
   accepted.
2. THE score schedule SHALL be daily by default (02:00 UTC, as
   `SCORE_CRON`), and MAY be weekly.
3. THE store block SHALL write the scores of the run to the recipe's
   score table, as the outcome score tables are today.
4. THE select block SHALL apply the recipe's selection rule and write
   one dated target list to S3 Tables, one row per unit, with its arm
   (`target` or `control`), score, rank and the recipe version.
5. THE control group SHALL be fixed per recipe and unit by `AssignArm`,
   or by matched pairs for zone-hours. Its share SHALL be the recipe's
   holdout (20% default for people, 50% pairs for zones).
6. THE send block SHALL send only target rows, never control rows.
7. THE monitor block SHALL write the drift record (spec 40b PSI of the
   score and the top 20 features). A drift flag SHALL start one
   experiment with the unchanged recipe and fresh data (the drift
   challenger of today), not a change to the live model.
8. THE measure block SHALL compare targets with controls on the
   recipe's measure after its window (for example 28 days), and write
   the effect with its 95% interval. Before the window ends it SHALL
   read "measuring, N of M days".
9. A run on replay data SHALL be labelled "practice", SHALL write its
   target list, and SHALL not send.

### Requirement 9: The recipe page with blocks

**User Story:** As a data owner, I want to see the flows as chains of
blocks, so that I know what runs, when and for how much.

#### Acceptance Criteria

1. EACH recipe SHALL have one page showing three chains: the train
   flow, the score flow and the experiment flow, with the live recipe
   version and its accept state at the top.
2. EACH block SHALL show: its source (CEAP default, your prompt, your
   code), its state, its last run, its next run, its cost of the last
   run and its output in one plain sentence.
3. THE block states SHALL be: `ready`, `running`, `passed`, `failed`,
   `waiting for accept`, `off`. Each failure SHALL be in plain words.
4. THE page SHALL link each block to its run on the Pipeline tab.
5. THE page SHALL work at 1280 px and 390 px with no sideways scroll.
6. THE recipe list SHALL show each recipe with its purpose, target
   unit, champion error and last target list size.

### Requirement 10: Judge bars per purpose

**User Story:** As a data owner, I want each model judged by a fixed
bar, so that a weak model never picks my targets.

#### Acceptance Criteria

1. `forecast` SHALL pass when its WAPE gain over the seasonal baseline
   is at least 10% in both bands on the rolling-origin backtest (as
   48b). Else the baseline SHALL be the model, named so.
2. `classify` SHALL use the brain gate (spec 44c): rare outcomes on the
   PR-AUC and recall gap lower bounds, others on the AUC gap and the
   top-10% gain, both with the calibration bar.
3. `rank` SHALL use the program gate: value at budget above the
   champion or rule by at least `min_gain_at_budget` (0.02 default).
4. `segment` SHALL pass the 48c stability check (ARI at least 0.8).
5. A challenger SHALL beat the champion with the same bar on the same
   later window rows.
6. THE judge block SHALL show the measured numbers in words (for
   example, with invented numbers: "Off by 18% on rides a zone-hour;
   last week's pattern is off by 24%").

### Requirement 11: Swapping a block

**User Story:** As a data owner, I want to put my own logic into some
blocks, so that CEAP uses what I know about my business.

#### Acceptance Criteria

1. THE swappable blocks SHALL be: data and filters (default or prompt),
   features (default, prompt or code), target (default or prompt),
   score (default or code), select (default, prompt or code), send
   (default, prompt or code) and measure (default or prompt). Code
   apps SHALL fill only features, score, select and send.
2. THE train, judge, accept, store and monitor blocks, the experiment
   flow's trial, compare and promote blocks, the leak check, the cost
   check and the later time window test SHALL be CEAP's code only.
3. EACH block SHALL have a fixed input and output contract (design,
   "Block contracts").
4. A swapped block SHALL enter through the experiment flow: it SHALL
   pass its contract check and the holdout test before the recipe can
   be accepted again. Until then the recipe SHALL
   keep running its accepted version.
5. EVERY block version SHALL be kept. A person SHALL be able to roll a
   block back to any earlier version, which makes a new recipe version
   that needs Accept only when the earlier version was never accepted.
6. THE page SHALL show the diff between the live and the proposed
   block version in plain words.

### Requirement 12: Prompt apps become a recipe

**User Story:** As a data owner, I want to describe what I want in my
own words, so that I do not have to write code.

#### Acceptance Criteria

1. A prompt SHALL be turned into typed block settings by Bedrock, as
   the spec 47 query plan is: a JSON schema, temperature 0, one retry,
   then "CEAP could not turn this into a recipe" with the reason.
2. A prompt SHALL never become free-form code or free SQL. Every filter
   and feature SHALL be an expression of the condition grammar the
   brain spec checks today.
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
score, select, features or send block, so that I can reuse logic I
already have.

#### Acceptance Criteria

1. A code app SHALL declare in its manifest the block it fills
   (`features`, `score`, `select` or `send`), its runtime (`glue`) and
   its cost rate, as spec 44d stage apps do.
2. A code app SHALL run as a Glue job under a block role that reads
   only the family's tables (read access) and the block's input table,
   and writes only its own output prefix. It SHALL have no internet
   access, except a send app, which reaches only the hosts its
   manifest names and the person approved.
3. A code app's output SHALL match the block's output schema. Extra
   columns SHALL be dropped; a missing or wrongly typed column SHALL
   fail the contract check.
4. A score or select app SHALL pass the same holdout test as the
   default before Accept: its targets against the default's on the same
   later window.
5. What a code app reports about itself SHALL be shown beside CEAP's
   numbers and never used.

### Requirement 14: First proofs

**User Story:** As the owner, I want three working recipes on real
data, so that I can see the idea end to end.

#### Acceptance Criteria

1. **TLC yellow zone-hour demand.** THE forecast finder SHALL be
   promoted to a `forecast` recipe on nyc_yellow. Its select block
   SHALL pick the "busy here now" zone-hours (the 48g peak rule). THE
   brief's busy-zone action SHALL stop saying "not checked on your
   data" and SHALL show the forecast's measured error and gain.
2. **Trip time in slow zone-hours.** A second `forecast` recipe on
   speed (or minutes per mile) SHALL select the slowest zone-hours, with
   its measured error.
3. **Repeat buyers.** A `classify` recipe on online_retail_full (or
   Olist when retail's customer view is not ready) SHALL select
   customers likely to buy again in 90 days for a campaign, with a 20%
   control group and a "list only" or handoff destination.
4. EACH proof SHALL run one train run, one selection run and, on replay
   data, the measure step on rows already in the data, labelled
   "practice".
5. EACH proof SHALL record its cost, its run time and its target list
   size in the proof report.

### Requirement 15: Cost and safety limits

**User Story:** As the owner, I want recipes to stay within known costs,
so that a mistake does not run up a bill.

#### Acceptance Criteria

1. EVERY Glue step of a recipe SHALL pass the budget gate before it
   starts.
2. EACH recipe SHALL show its estimated monthly cost from its schedules
   and the last run costs.
3. A block app that runs past twice its estimate SHALL be stopped, and
   the block SHALL read "stopped: ran past twice its estimate".
4. NO run SHALL send to a real destination from dev without a person's
   Accept on that recipe version.

### Requirement 16: Public repo rules

1. THE spec, code and pages SHALL carry no employer terms and no
   personal links, and commits SHALL use the personal git identity.
