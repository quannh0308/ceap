# Requirements Document

## Introduction

Milestone 49, **The written brief**, makes the Summary open with a
short text in plain words. The text says what CEAP analysed, what it
learnt, what it built, what runs on its own, what it costs a day and
what it suggests. A reader who stops after it knows the verdict.

The owner opened the NYC Yellow Summary on dev on 2026-12-19 and found
that it jumps to "Suggested actions" with no verdict. Two number tiles,
a top action, a data chore, a quality card, "What the data says", "What
the models found" and "What stands out" follow, and nothing ties them
together. The owner asked for a brief in this shape:

> CEAP analysed NYC Yellow. The data holds N tables: trips, zones,
> weather, ... From the data we learnt: 1. peak hour ... 2. cost and
> trends ... 3. ... CEAP built these data stores: ... CEAP runs these
> on its own: ... The daily cost is about $X. CEAP suggests: 1.
> feedback campaigns 2. rush-hour warning campaigns 3. dynamic
> pricing in rush hours.

The owner also asked: can CEAP see that NYC Yellow is a taxi system,
know from the world that cab systems often charge more in rush hours,
and propose that? This milestone answers yes, with a cited playbook of
industry practices that CEAP checks against the data before it says
anything about it. For NYC Yellow the check gives an honest answer: the
regulator sets the fare, a rush-hour extra is in force in all 72 months
of the data, and the 2012 fare rise came with no change in rides larger
than the noise band.

Spec only. Milestone 49 depends on milestones 44 to 48 as built on
`develop` at 4ad98232.

### What CEAP has today, checked on 2026-12-19

Read-only reads on dev 945304529654 (API, Athena, Glue, DynamoDB,
CloudFormation, EventBridge), about 20:45 to 21:15 UTC. Athena scanned
under 0.03 GB in total.

- **The Summary** (`web/src/pages/data/Summary.tsx`) renders, in this
  order: the page title and the first sentence of the home sentence,
  up to 4 headline tiles, Suggested actions with Data quality, the data
  story (`StoryCard`), What the models found with What stands out, Load
  times, What CEAP understood (the drawings app), What your data can
  answer, the pack card and What CEAP learned. The nyc_yellow Summary
  had 792 visible words before spec 48 (`summaryBudget.test.tsx`,
  `PRE_48_WORDS`).
- **A page named Brief exists.** It is the owner's own brief: text the
  owner writes and CEAP checks claim by claim (`web/src/pages/data/
  Brief.tsx`, `services/internal/understand/brief`). The spec 48
  analyst also builds a "brief" for Bedrock (`understand/analyst/
  brief.go`). This milestone does not add a third thing called brief in
  code. See Requirement 10.6.
- **Facts that exist for nyc_yellow, version 2:**
  - Story (46a, built 2026-12-19 17:29Z, 6 statements): rides fell
    25.9% from 176,887,259 (2011) to 131,131,805 (2016); weekday trips
    move at 10.5 mph at 9:00 against 25.0 mph at 5:00; the top 15 of
    265 zones hold 46.9% of weekday rides; card share 43.1% (2011) to
    65.7% (2016); fare per mile 3.60 USD (2011) to 4.34 USD (2016);
    19:00 is the busiest weekday hour with 44,594,522 rides.
  - Asked questions (46b, `GET /datasets/nyc_yellow/asked`, 17
    answers, role operator, shape trip, Bedrock cost 0.0017 USD). Among
    them: `peak_fee_extra` "Extra is above 0 on weekday rides 16:00 to
    19:59 and not at the same weekend hours. It is in force in 72 of 72
    months."; `change_fare_per_mile_2012-09` "Fare per mile went from
    3.50 USD in 2012-08 to 4.13 USD in 2012-09 (+18.1%) ... No change in
    rides larger than 10.2% found."; `holiday_rides` -22.9% rides on 59
    weekday holidays; `weather_rides` -10.6% rides on 37 snow weekdays.
  - Model findings (48, `GET /families/nyc_yellow/findings`, all 4
    judges passed): for-hire share of pickups 0.303 (2015) to 0.502
    (2016); the forecast beat its baseline by 23.2% (WAPE gain 0.2316,
    bar 0.10); 1 of 265 zones look unusual; rides fell 12.2% from Jun
    2015.
  - Knowledge entries (47, `KB#nyc_yellow` index): 87 entries (17
    column, 17 finding, 17 question, 17 answer, 7 story, 5 outside
    source, 3 not collected, 2 personal flag, 1 proposal, 1 model).
  - Business actions (46d and 48g, `GET /datasets/nyc_yellow/
    proposals`): warn riders before forecast peaks (replay of 10 peak
    zone-hours, about 6,034 rides expected, 6 zones held out); "busy
    here now" guidance; ask the regulator to test a peak-hour fee; a
    where-to-wait list for drivers.
- **What CEAP stores for nyc_yellow:** 11 tables in the S3 table bucket
  `ceap-dev-tables`, namespace `ceap`, with the prefix `ds_nyc_yellow`
  (the rides, a sample, the cube, the tip model's features and scores,
  profiles, 4 finder tables and the checked ideas). Their current
  snapshots hold 37.6 GB (Iceberg `$files`: rides 24.77 GB, features
  9.10 GB, scores 3.55 GB, cube 0.19 GB). The outside tables
  `ds_taxi_zones`, `ds_weather_central_park` and `ds_fhv_trips` sit in
  the same namespace. CEAP has **one** DynamoDB table for its own
  records, `ceap-dev-state` (10,441 items, 10.0 MB, on demand). 804 of
  its items name nyc_yellow: 267 asks, 215 answers, 215 answer plans,
  28 model runs, 28 check findings, 12 model pages and 39 others.
  Installed apps get their own key table (`ceap-dev-app-log-connector-
  keys`). The flows reader (spec 45) names the Step Functions machines
  and Glue jobs per flow.
- **What runs on its own:** EventBridge rules `ceap-dev-brain-weekly`
  (Monday 03:00 UTC), `ceap-dev-catch-up-daily` (04:00 UTC),
  `ceap-dev-understand-hourly` (every hour) and `ceap-dev-org-daily`
  (04:30 UTC); EventBridge Scheduler `ceap-dev-score-daily`,
  `ceap-dev-outcomes-daily` (02:00 UTC) and `ceap-dev-replay-daily`
  (01:30 UTC). The dev API's flows for nyc_yellow list "Every Monday:
  relearn" (last run 2026-12-18 05:19Z, next 2026-12-21 03:00Z, 3.27
  USD a run), "When new data lands" (2.59 USD a run), "Check again",
  "Imports", "Check models on each new version" and the peak push. They
  do **not** list "Understand with models", although its template is in
  `models/pipeline/flows.go:193` and the machine
  `ceap-dev-understand-with-models` ran nyc_yellow at 20:05Z.
- **Cost records:** the gate records Glue actuals per step (`platform/
  gate/gate.go:69`, `USD` and `DPUSeconds`); `athenarun.Run` returns
  bytes scanned; Bedrock callers compute `costUSD` from tokens
  (`platform/api/freeask_deps.go:228`). Nothing adds them up per
  dataset and day, and no resource carries a cost allocation tag. Glue
  job runs on dev that name nyc_yellow cost about 29.16 USD in the 14
  days to 2026-12-19 (execution time times capacity at 0.44 USD a
  DPU-hour, an estimate), mostly 9 cube runs (11.71 USD) and 9 brain
  runs (10.34 USD). 267 free asks on nyc_yellow on 2026-12-19 recorded
  1.46 USD of Bedrock.
- **Domains:** CEAP knows a shape (trip, transaction, snapshot, log)
  and three owner roles per shape (`understand/cube/roles.go`). For a
  trip it offers operator, regulator and fleet owner, and picks the
  operator by default. It does not know that the trips are New York
  taxi trips, who sets the fare, or what the industry does.

## Glossary

- **Written brief**: the opening text of the Summary, in six sections:
  Analysed, Learnt, Built, Runs on its own, Cost, Suggests. On screen it
  is "CEAP's brief"; in code it is `writeup`.
- **Fact**: one stored, checked result that a section may cite: a story
  statement, an answered question, a judged model finding, a model
  record, a practice check, a built-store count, a flow, a cost day.
- **Slot**: a named number inside a fact, such as `rides_2011`. Code
  writes the phrase for a slot ("176,887,259 rides").
- **Linking words**: the words Bedrock may write between slots. They
  hold no digit.
- **Domain**: what the data is in the world, such as "city taxi trips".
  A domain has a playbook file.
- **Playbook**: the curated, cited file of industry practices for a
  domain, kept in the repo.
- **Practice**: one thing that businesses in a domain often do, such
  as charging more in the busiest hours, with its source.
- **Practice state**: the result of checking a practice on the data:
  *industry practice, not from your data*, *your data agrees*, *already
  in force*, *your data does not support it*, *not yours to set*.
- **Price setter**: who sets the price in the domain and place, for
  example the NYC Taxi and Limousine Commission for yellow cabs.
- **Contact route**: a route the owner connected (spec 46d) through
  which CEAP may send a message, for example the owner's app push.
- **Quiet-day cost**: what CEAP spends on a dataset on a day when no new
  data loads and nobody asks: the scheduled flows plus storage.

## Requirement 1: The brief opens the Summary

**User story:** As a data owner, I want to read in one minute what CEAP
did with my data and what it suggests, so that I know the verdict
before I look at any card.

1. The Summary SHALL open with the written brief, directly under the
   page title. Nothing SHALL come between the title and the brief.
2. The brief SHALL have six sections in this order: Analysed, Learnt,
   Built, Runs on its own, Cost, Suggests. A section with nothing true
   to say SHALL say why in one line, for example "CEAP suggests
   nothing yet: no action passed its checks."
3. Analysed SHALL name the family, the main table's row noun and count,
   the time range, the other tables of the family and the outside tables
   the owner accepted, each by name in words, and the domain line of
   Requirement 6 ("CEAP reads this as city taxi trips in New York.").
4. Learnt SHALL hold at most 3 numbered items. Built, Runs on its own
   and Cost SHALL each be one sentence on screen, with a "More" fold
   for the full list. Suggests SHALL hold at most 3 numbered actions,
   each with who acts, its practice state when it comes from a
   practice, and a button to its plan.
5. The visible brief SHALL be at most 220 words at 1280 px with every
   fold closed, and at most 120 words above the fold at 390 px. A test
   SHALL count the words with the visible-text rules of
   `summaryBudget.test.tsx`.
6. At 390 px the sections SHALL stack, Learnt and Suggests SHALL show
   their first item with "2 more", and no line SHALL scroll sideways.
7. The brief SHALL name the data version and the time it was built,
   in one muted line, for example "Version 2, written 19 Dec 21:05 UTC."
8. While no brief exists for the newest version, the Summary SHALL show
   the brief of the version before it with "Written for version 1;
   version 2 is being read." or, with no brief at all, "CEAP is still
   reading this data." and the step it waits on.

## Requirement 2: Every number comes from code

**User story:** As a data owner, I want every number in the brief to be
one CEAP measured, so that a well-written sentence cannot carry a wrong
number.

1. A composer SHALL pick facts only from stored records for the brief's
   data version: the story (46a), the answered questions (46b), the
   judged model findings (48), the model records (44c), the knowledge
   index (47), the practice checks (Requirement 7), the built reader
   (Requirement 3), the flows reader (Requirement 4) and the cost
   ledger (Requirement 5). It SHALL NOT run new SQL for the brief.
2. Each fact SHALL carry its slots with values, units and nouns, its
   strength label (observed, model checked, estimated from a change,
   proven by test, industry practice) and a link to its evidence.
3. Code SHALL write each slot's phrase. Bedrock SHALL write only the
   linking words for Analysed, Learnt and Suggests, with placeholders
   such as `{f2.rides_2011}`. Built, Runs on its own and Cost SHALL be
   code templates with no model.
4. The composer SHALL refuse a Bedrock text that holds a digit outside
   a placeholder, an unknown placeholder, a placeholder twice, a
   picked fact's required slot missing, a table or column id (a word
   with `_` or a `ds_` prefix), a cause word below *proven by test*
   (the spec 47 `causeWords` list), a fee word in a rider-facing
   suggestion (the spec 48 Requirement 7.5 list) or more words than its
   section budget. It SHALL ask Bedrock for one repair and then use the
   code template for that section.
5. Each Learnt item and each Suggests action SHALL show "CEAP read this
   as: ..." in its fold, rendered from the fact's plan or formula, as
   spec 47 does for answers.
6. The written brief SHALL be stored per family and data version, with
   the facts, the model id, the tokens and the result of every check.
   CEAP SHALL write it again after each understanding run (the
   `RefreshHome` step of the checks machine and of
   `understand-with-models`), when the owner changes the role or the
   domain, and when a practice check or an action changes state. Built,
   Runs on its own and Cost SHALL be read live, cached at most 60
   seconds.
7. A brief SHALL never hold a value from one row, a personal value or a
   number from a group under 20 rows. The composer SHALL run
   `personal.FindInText` on the final text.

## Requirement 3: What CEAP built

**User story:** As a data owner, I want to see the stores and resources
CEAP made for my data, so that I know what exists and what it is for.

1. A built reader SHALL list, per family: the tables in the S3 table
   bucket with the family's dataset prefixes and the accepted outside
   tables, each with its purpose in words, row count where known and
   size; the DynamoDB tables that hold the family's records, with
   record counts by purpose; the knowledge entries and their kinds; the
   models and finders with their judge state; the Glue jobs, Step
   Functions machines and schedules that the flows reader binds to the
   family.
2. The reader SHALL read these from AWS and from CEAP's own records:
   S3 Tables `ListTables`, the Iceberg `$files` metadata for sizes, the
   state table, the knowledge index, the model registry and the flows
   reader. It SHALL NOT read a hand-written list of resources.
3. Each table suffix SHALL map to a purpose in words: no suffix "your
   <row noun>, as loaded", `__sample` "a sample for quick reads",
   `__cube` "summary cube", `__feat_<m>` "features for the <m> model",
   `__score_<m>` "scores of the <m> model", `__profiles` "one row per
   <entity>", `__find_forecast` "forecast", `__find_segments` "groups",
   `__find_anomalies` "unusual days and <entities>", `__find_changes`
   "what changed", `__hypotheses` "ideas CEAP checked". A table with an
   unknown suffix SHALL fail a test, so a new table kind cannot ship
   without a name.
4. DynamoDB SHALL be described as it is: one shared state table, with
   the family's records counted by purpose (questions asked, answers,
   model runs, checks, model pages, programs). The brief SHALL NOT say
   "N DynamoDB tables" when the records share one table.
5. The Built sentence SHALL read like "CEAP built 11 tables in S3 Tables
   (37.6 GB), 4 model finders, 1 tip model and 87 knowledge entries,
   and keeps 804 records in its state table." The fold SHALL list each
   item with its purpose; the engineer view SHALL add the AWS names.
6. Sizes SHALL be refreshed at most once a day per family, in the
   hourly understanding Lambda, with one Athena query over the `$files`
   tables. A size older than 2 days SHALL say "size from <date>".

## Requirement 4: What runs on its own

**User story:** As a data owner, I want to know what CEAP does without
me, when it last did it and when it does it next.

1. The Runs on its own section SHALL read the flows reader of spec 45
   for the family and keep the flows with a trigger that is not a
   person's press: schedules, events and new versions.
2. Each item SHALL say the trigger in words, the AWS service in words
   (Glue, Step Functions, Bedrock, Lambda, S3 Vectors), the last run
   with its result and the next run. A flow that only runs on new data
   SHALL say "next: when you load a new version".
3. The flows reader SHALL list "Understand with models" for every
   family whose newest version has a cube, bound to
   `ceap-dev-understand-with-models`, `ceap-dev-catch-up-daily` and the
   cube-ready rule. A test SHALL fail when a family with a cube has no
   such flow. (On dev at 20:50Z on 2026-12-19 the flow was missing.)
4. The sentence SHALL name at most 3 flows, the next run first, for
   example "After each new version CEAP checks, summarises and runs
   its models (Glue, Step Functions, Bedrock); every day at 04:00 UTC
   it catches up versions it has not read; every Monday at 03:00 UTC
   it relearns the tip model (last 18 Dec, next 21 Dec)."

## Requirement 5: What it costs

**User story:** As a data owner, I want to know what my data costs CEAP
a day, so that I can judge if it is worth it.

1. CEAP SHALL keep a cost ledger per family and UTC day with Glue
   DPU-seconds and USD, Athena bytes scanned and USD, Bedrock input and
   output tokens and USD, and S3 Tables storage in GB and USD.
2. The writers SHALL be the code that spends: the gate's
   `RecordActual` for Glue, `athenarun` for Athena, every Bedrock
   caller for tokens, and the daily size read of Requirement 3.6 for
   storage. Each writer SHALL name the family. A spend that names no
   family SHALL go to the stage's shared line.
3. The Cost section SHALL show two numbers, both labelled estimates:
   the quiet-day cost (scheduled flows' typical cost per run times runs
   per day, plus storage) and the average over the last 14 days. For
   nyc_yellow on dev this reads about 0.37 USD a quiet day and about
   2.08 USD a day over the last 14 days (Glue only, before the ledger).
4. The fold SHALL split the cost by service and say what is not
   counted: Lambda, Step Functions, DynamoDB, CloudWatch and data
   transfer, which are shared by every dataset of the stage.
5. Prices SHALL come from one price table in the stage config, with
   the Glue rate per execution class (standard and Flex), the Athena
   rate per TB, the Bedrock rate per model and token kind, and the S3
   Tables rate per GB-month. A test SHALL fail when a model id in use
   has no price.
6. Once a month CEAP SHALL compare its ledger total for the stage with
   Cost Explorer for the stage's cost allocation tag `ceap:stage`, when
   that tag is active, and show the gap on the cost fold of the Pipeline
   page, in the form "CEAP's own records cover <n>% of this stage's AWS
   bill last month." With
   the tag not active, it SHALL say so and how to turn it on.
7. Before the ledger has 14 days, the 14-day figure SHALL come from the
   Glue job runs that name the family's datasets, and SHALL say "Glue
   only, from job runs".

## Requirement 6: CEAP names the domain

**User story:** As a data owner, I want CEAP to say what my data is in
the world, so that its suggestions fit my business.

1. After each understanding run, a domain step SHALL pick one domain
   from the playbook's domain list, or `other`, from the shape, the
   column roles and meanings (44b), the story's shape line, the
   accepted outside tables and their values (for example the boroughs
   in the zone lookup), and the pack.
2. Bedrock SHALL choose from the closed list and name the columns it
   used. Code SHALL check the domain's required signals (for example a
   trip with a pickup time, a pickup place, a fare and a distance) and
   SHALL refuse a domain whose signals are missing.
3. The place SHALL come from code, not from the model: from the
   outside lookup the family joins (borough names give "New York"),
   else from a currency or country column, else none.
4. The Analysed section SHALL say the domain in one line with its
   strength: "CEAP reads this as city taxi trips in New York (from the
   zone names and the fare columns)." The owner SHALL be able to change
   it or set `other` from that line. A change SHALL rebuild the brief.
5. With `other`, CEAP SHALL use no practice and SHALL say "CEAP does
   not know this kind of data yet, so it suggests only what your data
   shows."

## Requirement 7: Industry practices, checked on the data

**User story:** As a data owner, I want CEAP to tell me what businesses
like mine often do, and whether my own data supports it, so that I
learn from the world without being misled.

1. CEAP SHALL keep one playbook file per domain in the repo, with the
   domain's signals, its price setters by place, and its practices.
   Each practice SHALL have a title, one plain sentence, at least one
   public source (URL, the date it was read and the quoted line), the
   lever it pulls (the 46b lever ids), the action kind it becomes and
   its checks.
2. A practice's checks SHALL be spec 47 typed query plans or spec 46b
   question ids, never SQL text. Code SHALL run them under the cost
   check and store the result per version.
3. Code SHALL set the practice state from the checks: *already in
   force* when the data shows the practice running; *your data agrees*
   when a check supports it; *your data does not support it* when a
   check speaks against it; *not yours to set* when the price setter
   for the place is not the owner's role; else *industry practice, not
   from your data*.
4. Every practice in the brief SHALL show its state chip and its source
   link. A practice in state *industry practice, not from your data*
   SHALL say so in the same sentence.
5. A link check in `make check` SHALL fail when a source URL does not
   answer, when its quoted line is missing from the page, or when the
   read date is older than 12 months. (Network-free mode in CI reads a
   stored copy and is refreshed by a monthly job.)
6. For NYC Yellow, the peak pricing practice SHALL be checked with
   three checks, and the brief SHALL state their results plainly:
   - fare per mile by weekday hour against fare per minute and speed:
     4.63 USD per mile at 9:00 and 3.22 USD at 5:00, but 0.81 USD per
     minute at 9:00 and 1.34 USD at 5:00, as the metered fare charges
     by the minute in slow traffic;
   - the rush-hour extra: above 0 on weekday rides 16:00 to 19:59 in
     72 of 72 months (`peak_fee_extra`);
   - the 2012 fare change: fare per mile +18.1% in 2012-09, rides -3.7%
     against a year earlier, inside the -10.2% to +8.4% noise band
     (`change_fare_per_mile_2012-09`).
   The state SHALL be *already in force* and *not yours to set*: the
   NYC Taxi and Limousine Commission sets the fare, and CEAP read the
   owner as the operator.
7. Practices SHALL become knowledge entries of a new kind `practice`
   (spec 47), with the state and the source, so Ask CEAP can answer
   "do cab systems charge more in rush hour?" with the practice and the
   check result.
8. Bedrock SHALL NOT add a practice. A proposal to add one (from a
   person or a later agent) SHALL go to the repo as a change to the
   playbook file, reviewed by a person.

## Requirement 8: New and changed actions

**User story:** As a data owner, I want the actions the brief suggests
to be ones I can start, measure and stop.

1. **Ask by place and hour** (asking for feedback): a new mode of the `ask`
   kind for data with no person key. It SHALL send through a contact
   route to app users in chosen zones and hours, for example "How was
   your ride from Midtown Center?", with matched zone-hours held out,
   and SHALL count the audience as "rides expected, not people
   reached". It SHALL measure answers per 1,000 expected rides from
   what the route sends back. With no contact route, the action SHALL
   say "Needs a contact route: connect your app's push route." Data with
   a person key SHALL keep the existing person-level `ask`.
2. **Rush-hour warning**: the spec 48 peak push, unchanged. The brief
   SHALL name its holdout and say "Effect unknown until the test reads
   it."
3. **Price test** (dynamic pricing): a new action kind `price_test`. It
   SHALL need (a) a practice that pulls `set_price`, (b) a price setter
   for the place, (c) matched held-out zone-hours and a power check as
   in 46d, and (d) a person's Accept. When the owner is the price setter
   and has a fee policy (spec 48 Requirement 7.5) and a pricing route,
   the action SHALL send the test plan to that route. When the price
   setter is a regulator or another party, the action SHALL be a letter
   to that party with the plan and the evidence, sent by the owner, and
   CEAP SHALL run nothing.
4. A price test SHALL never claim an effect before the test reads, and
   SHALL quote the past evidence with its strength, for example "The
   2012 fare rise came with no change in rides larger than 10.2%
   (estimated from a change)."
5. No rider-facing text of any action SHALL name a price, fee or
   surcharge unless the owner set a fee policy (spec 48 Requirement
   7.5).
6. The Suggests section SHALL rank actions by (a) who can act: the
   owner's role first, (b) evidence strength, (c) expected reach, and
   SHALL show at most 3. A practice in state *industry practice, not
   from your data* SHALL rank below every action backed by the data.

## Requirement 9: The same brief for every kind of data

**User story:** As a data owner of any kind of data, I want the same
six-section brief, so that I can read any dataset the same way.

1. The composer SHALL work for every shape: trip, transaction,
   snapshot and log, and for families of several tables. The section
   names SHALL not change by shape; the nouns SHALL come from 44b.
2. Each shape SHALL have one honesty line that the brief keeps when it
   applies, taken from the stored `cannot` lines of 46b, for example
   "No rider id: CEAP cannot follow a rider across trips." for taxi and
   "Personal and key columns are not dimensions: CEAP cannot rank
   single customers, cards or accounts here." for card data.
3. A finder skip (48) SHALL show in Learnt only when nothing else fills
   it, as one line with its reason.
4. The proof SHALL write a brief for nyc_yellow, card_history,
   paysim_full, the telco family and hdfs_1b, and each SHALL pass the
   checks of Requirement 2 and the budget of Requirement 1.5.
5. For the telco family the Analysed section SHALL name the subscribers
   as the main table (role customer snapshot), not the network log.
   (On dev on 2026-12-19 the telco story reads "One row per network".)

## Requirement 10: The Summary under the brief

**User story:** As a data owner, I want the rest of the Summary to back
the brief, not repeat it.

1. The headline tiles SHALL go: their numbers are in Analysed.
2. Suggested actions SHALL go: the brief's Suggests section carries
   the actions and their buttons. The data chores SHALL move to the
   Data quality card as "CEAP can fix this: <chore>" with its button.
3. The data story, What the models found and What stands out SHALL
   stay as the evidence under the brief, under one heading "The
   evidence", and SHALL hide any item the brief already shows.
4. Load times SHALL move into the Cost fold. What CEAP learned SHALL
   go: its model lines are facts for Learnt and Built.
5. What CEAP understood, What your data can answer and the pack card
   SHALL stay, in that order, below the evidence.
6. The left menu item "Brief" SHALL be renamed "Your notes", so that
   "CEAP's brief" on the Summary and the owner's own text do not share
   a name. The route `/data/{id}/brief` SHALL keep its address.
7. The nyc_yellow Summary SHALL show at most 600 visible words at 1280
   px with every fold closed (792 before spec 48), and its height SHALL
   not grow above the spec 48 bar of 1,900 px.

## Requirement 11: Trust, privacy and cost safety

1. The brief composer, the domain step and the practice checks SHALL
   run as the system principal `ceap-writer` with read rights on the
   family's unit only.
2. Bedrock SHALL see facts with placeholders, column meanings and the
   playbook text, never rows, personal values or keys.
3. One brief costs at most 0.05 USD of Bedrock and 0.05 USD of Athena;
   the gate SHALL refuse more under the budget kind `writeup`.
4. A Bedrock failure SHALL leave the template brief, never an empty
   Summary.

## Requirement 12: Proof

1. On dev, CEAP SHALL write the brief for the five families of
   Requirement 9.4, and the report SHALL show each brief's text, word
   count, facts used, checks passed and refused, repairs and template
   fallbacks, Bedrock tokens and cost.
2. A trap set SHALL feed the composer 40 bad Bedrock texts (a wrong
   digit, a swapped placeholder, a column id, a cause word, a fee word
   to riders, an extra practice, an over-long section) and SHALL get 0
   accepted.
3. The report SHALL show the NYC Yellow peak pricing practice with its
   three checks and their states, and the cost section's two numbers
   next to the ledger and the Glue job runs they came from.
4. Screenshots SHALL show the Summary at 1280 and 390 px for each of the
   five families.
