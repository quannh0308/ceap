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
anything about it. For NYC Yellow the check gives an honest answer: a
rush-hour extra charge is in force in all 72 months of the data, and
the NYC Taxi and Limousine Commission sets the fare, so the owner
cannot set it. The 2012 fare rise was a rise in the meter rate for
all hours, so it says nothing about peak pricing.

The brief replaces text on the Summary. It does not add to it: the
whole Summary stays at or under today's bar of 475 visible words.

Spec only. Milestone 49 depends on milestones 44 to 48 as built on
`develop` at 4ad98232. This revision follows the no-context review of
2026-12-19 and the owner's rulings on it.

### What CEAP has today, checked on 2026-12-19

Read-only reads on dev 945304529654 (API, Athena, Glue, DynamoDB,
S3, S3 Tables, CloudFormation, EventBridge), 20:45 to 21:40 UTC.
Athena scanned under 0.04 GB in total.

- **The Summary** (`web/src/pages/data/Summary.tsx`) renders, in this
  order: the page title with the first sentence of the home sentence
  as its subtitle (`Summary.tsx:153`), up to 4 headline tiles,
  Suggested actions with Data quality, the data story (`StoryCard`),
  What the models found with What stands out, Load times, What CEAP
  understood (the drawings app), What your data can answer, the pack
  card and What CEAP learned. The nyc_yellow Summary had 792 visible
  words before spec 48 (`PRE_48_WORDS`) and has at most 475 after the
  spec 48 GUI lane (`LANE_GUI_WORDS`, `summaryBudget.test.tsx:82`).
- **A page named Brief exists.** It is the owner's own brief: text the
  owner writes and CEAP checks claim by claim (`web/src/pages/data/
  Brief.tsx`, `services/internal/understand/brief`). The spec 48
  analyst also builds a "brief" for Bedrock (`understand/analyst/
  brief.go`). This milestone does not add a third thing called brief in
  code. See Requirement 10.6.
- **What CEAP knows about columns.** 44b gives each *table* a role
  (`orders, lines, products, customers, reviews, events, other`,
  `understand/home/family.go:17-23`). It does not give column roles.
  The column parts CEAP knows are the cube plan fields `Time, End,
  Place, Type, Amount, Distance, Level, Source, Template, Tenure,
  Outcome, Card` (`understand/cube/plan.go:55-80`). Column meanings
  (44b `meanings`) are filled for nyc_yellow (18) and fin_account (5),
  and empty for card_history, paysim_full, hdfs_1b and telco
  (`GET /datasets/{id}`).
- **Facts that exist for nyc_yellow, version 2:**
  - Story (46a, built 2026-12-19 17:29Z, 6 statements): rides fell
    25.9% from 176,887,259 (2011) to 131,131,805 (2016); weekday trips
    move at 10.5 mph at 9:00 against 25.0 mph at 5:00; the top 15 of
    265 zones hold 46.9% of weekday rides; card share 43.1% (2011) to
    65.7% (2016); fare per mile 3.60 USD (2011) to 4.34 USD (2016);
    19:00 is the busiest weekday hour with 44,594,522 rides.
  - Asked questions (46b, `GET /datasets/nyc_yellow/asked`, 17
    answers, role operator, shape trip). Among them: `peak_fee_extra`
    "Extra is above 0 on weekday rides 16:00 to 19:59 and not at the
    same weekend hours. It is in force in 72 of 72 months.";
    `change_fare_per_mile_2012-09` "Fare per mile went from 3.50 USD in
    2012-08 to 4.13 USD in 2012-09 (+18.1%) ... No change in rides
    larger than 10.2% found.", with the stored limit "ride counts that
    hold after a price rise can come from a capped number of cabs";
    `hour_speed`, whose answer keeps "This is taxi trip speed, not road
    speed".
  - Model findings (48, `GET /families/nyc_yellow/findings`, all 4
    judges passed): for-hire share of pickups 0.303 (2015) to 0.502
    (2016); the forecast beat its baseline by 23.2% (WAPE gain 0.2316,
    bar 0.10); 1 of 265 zones look unusual; rides fell 12.2% from Jun
    2015.
  - Knowledge entries (47, `KB#nyc_yellow` / `INDEX`): 87. Other
    families: card_history 22, paysim_full 33, telco_subscribers 54,
    hdfs_1b 24, fin_account 65.
  - Business actions (46d and 48g, `GET /datasets/nyc_yellow/
    proposals`): warn riders before forecast peaks (replay of 10 peak
    zone-hours, about 6,034 rides expected, 6 zones held out); "busy
    here now" guidance; ask the regulator to test a peak-hour fee; a
    where-to-wait list for drivers.
- **What CEAP stores** (S3 Tables `ListTables` on `ceap-dev-tables`,
  namespace `ceap`, 171 tables; sizes of current snapshots from
  Iceberg `$files`):

  | Family | Tables (`ds_<id>` or `ds_<id>__*`) | Current size | Landing S3 |
  |---|---|---|---|
  | nyc_yellow | 11 | 37.6 GB | `imports/nyc_yellow/` 25.1 GB |
  | Card (card_history, card_episodes) | 11 | 3.22 GB | 0.27 GB imports, 0.60 GB uploads |
  | paysim_full | 10 | 1.44 GB | 0.41 GB imports, 0.45 GB uploads |
  | Telco (6 tables) | 18 | 0.013 GB | under 0.02 GB |
  | Fin (8 tables) | 13 | 0.011 GB | 0.02 GB |
  | hdfs_1b | 8 | 12.87 GB | `imports/` 14.0 GB, `logwork/` 61.4 GB |

  Retained snapshots add to the bill until they expire: the nyc_yellow
  features table has a `replace` snapshot that added 9.00 GB and
  removed 8.94 GB, and the score table keeps 2 snapshots of 3.55 GB
  each (Athena `$snapshots`). Other table buckets: `ceap-dev-personal`
  (personal columns), `ceap-dev-slot`; vector bucket
  `ceap-dev-understanding` (S3 Vectors). Tables without the `ds_`
  prefix also belong to a dataset: `brain_<id>_*`, `score_<id>_*`,
  `shadow_<id>_*`, `rollup_<id>_*`, `risk_<id>_*`, `status_<id>`.
  CEAP has **one** DynamoDB table for its own records,
  `ceap-dev-state` (10,441 items, 10.0 MB, on demand).
- **What runs on its own:** EventBridge rules `ceap-dev-brain-weekly`
  (Monday 03:00 UTC), `ceap-dev-catch-up-daily` (04:00 UTC),
  `ceap-dev-understand-hourly` (every hour) and `ceap-dev-org-daily`
  (04:30 UTC); EventBridge Scheduler `ceap-dev-score-daily`,
  `ceap-dev-outcomes-daily` (02:00 UTC) and `ceap-dev-replay-daily`
  (01:30 UTC). The flows reader for nyc_yellow lists 7 flows, among
  them "Every Monday: relearn" (3.27 USD a run, last 2026-12-18 05:19Z,
  next 2026-12-21 03:00Z). It does **not** list "Understand with
  models": the template `FlowUnderstand` binds `cube-ready` and
  `catch-up-daily` (`models/pipeline/flows.go:193`), but
  `liveReaders()` has no understand reader (`flows_read.go:244-245`).
  The machine `ceap-dev-understand-with-models` ran nyc_yellow at
  20:05Z. Cold flows reads took 3.1 to 14.7 s; warm reads 0.3 to 0.4 s.
- **Cost records:** every `ceap-dev-*` Glue run end reaches
  `limitedGlue.Settle` (`services/cmd/api/limits.go:116`, through the
  rule `ceap-dev-glue-job-state`), which reads `DPUSeconds` and prices
  them, but returns early for a run with no reservation. Athena callers
  price scanned bytes, and some apply the 10 MB minimum
  (`askceap.MinScanBytes`). Bedrock is called through `llm.Converser`
  from 12 places, among them `platform/api/freeask_deps.go` (3 tries,
  `modelTries`), `understand/business/wording.go`, `platform/agent`,
  `platform/appkit/ragenrich`, `prove/memo`, `understand/askceap` and
  `understand/analyst`. Prices sit in 3 places
  (`platform/org/limits.go:16-17`, `platform/api/freeask_wire.go:29`,
  `appkit/ragenrich/ragenrich.go:40`); `priceOf` prices an unknown
  model at Sonnet without an error. No resource in `infra/` carries a
  tag. Glue runs on dev in the 14 days to 2026-12-19, by the dataset
  they name (execution time times capacity at 0.44 USD a DPU-hour, an
  estimate that overstates Flex runs): nyc_yellow 29.16 USD, hdfs_1b
  30.39, Card 2.56, Fin 2.43, paysim_full 1.63, Telco 1.28.
- **Domains:** CEAP knows a shape (trip, transaction, snapshot, log)
  and three owner roles per shape (`understand/cube/roles.go:35`). It
  does not know that the trips are New York taxi trips, who sets the
  fare, or what the industry does.

## Glossary

- **Written brief**: the opening text of the Summary, in six sections:
  Analysed, Learnt, Built, Runs on its own, Cost, Suggests. On screen it
  is "CEAP's brief"; in code it is `writeup`.
- **Main table**: the one table of a family the brief counts first
  (Requirement 9.5).
- **Fact**: one stored, checked result that a section may cite: a story
  statement, an answered question, a judged model finding, a model
  record, a practice check, a built-store count, a flow, a cost day.
- **Slot**: a named number inside a fact, such as `rides_2011`. Code
  writes the phrase for a slot ("176,887,259 rides"), and for a change
  it writes the direction too ("fell 25.9%").
- **Linking words**: the words Bedrock may write between slot phrases.
  They hold no digit and no direction word.
- **Derived measure**: a named ratio of cube sums with a fixed unit,
  such as fare per minute or speed in mph, from a closed list in code.
- **Domain**: what the data is in the world, such as "city taxi trips".
  A domain has a playbook file. `other` means CEAP knows no playbook
  for it; *not recognised* means CEAP did not try, because the columns
  have no meanings.
- **Playbook**: the curated, cited file of industry practices for a
  domain, kept in the repo.
- **Practice**: one thing that businesses in a domain often do, such
  as charging more in the busiest hours, with its source.
- **Practice state**: a pair. The **data state** is *already in force*,
  *your data agrees*, *your data speaks against it* or *not checked on
  your data*. **Who sets it** is *you* or *not you*.
- **Price setter**: who sets the price in the domain and place, for
  example the NYC Taxi and Limousine Commission for yellow cabs.
- **Contact route**: a route the owner connected (spec 46d) through
  which CEAP may send a message, for example the owner's app push.
- **Quiet-day cost**: what CEAP spends on a family on a day when no new
  data loads and nobody asks: each scheduled flow's typical cost per
  run times its runs per day, plus storage.

## Requirement 1: The brief opens the Summary

**User story:** As a data owner, I want to read in one minute what CEAP
did with my data and what it suggests, so that I know the verdict
before I look at any card.

1. The Summary SHALL open with the written brief, directly under the
   page title. The title's subtitle (today the first sentence of the
   home sentence) SHALL go: its facts are in Analysed.
2. The brief SHALL have six sections in this order: Analysed, Learnt,
   Built, Runs on its own, Cost, Suggests. A section with nothing true
   to say SHALL say why in one line, for example "CEAP suggests
   nothing yet: no action passed its checks." When Suggests shows
   fewer than 3 actions because the others passed their checks but do
   not fit its budget, the line SHALL say that cause: "1 more action
   did not fit here: see Actions."
3. Analysed SHALL name the family, the main table's row noun and count,
   the time range (the first and last date of each table's time column
   over all its rows, not the trimmed edges of the home numbers), the
   other tables of the family (up to 3 by noun with
   their row counts, then "and N more", with the full list in the
   fold), the outside tables the owner accepted (up to 5 by noun), and
   the domain line of Requirement 6.
4. Learnt SHALL hold at most 3 numbered items. Built, Runs on its own
   and Cost SHALL each be one sentence on screen, with a "More" fold
   for the full list. Suggests SHALL hold at most 3 numbered actions,
   each with who acts, its practice state chip and source link when it
   comes from a practice, and a "See the plan" button.
5. Each section SHALL keep to its word budget, counted with the
   visible-text rules of `summaryBudget.test.tsx` at 1280 px with every
   fold closed:

   | Part | Budget |
   |---|---|
   | Heading "CEAP's brief" | 2 |
   | Analysed (with the domain line and its control) | 46 |
   | Learnt (heading, 3 items, chips and source links) | 63 |
   | Built | 20 |
   | Runs on its own | 28 |
   | Cost | 22 |
   | Suggests (heading, 3 actions, chips and buttons) | 64 |
   | Version line | 15 |
   | **Brief total** | **260** |

   A section over its budget SHALL use its code template, which is
   written to fit. A test SHALL check every budget for the six proof
   families (Requirement 9.4).
6. At a 390 x 844 px viewport the sections SHALL stack, Learnt and
   Suggests SHALL show their first item with "2 more", Built, Runs on
   its own and Cost SHALL show their title and one key value with
   "More" (for example "Built 11 tables, 37.6 GB. More"), at most 120
   brief words SHALL show above the fold, and no line SHALL scroll
   sideways. A Playwright e2e test SHALL check this; jsdom has no
   layout.
7. The brief SHALL end with one muted line that names the main table's
   version and the time the stored sections were written, and says the
   live sections are read now, for example "Written for NYC Yellow
   version 2, 19 Dec 21:05 UTC. Built, Runs and Cost: now."
8. While no brief exists for the newest family state (Requirement
   2.6), the Summary SHALL show the brief of the state before it, with
   Analysed, Learnt and Suggests labelled "written for version 1;
   version 2 is being read" and Built, Runs and Cost labelled "now". With
   no brief at all it SHALL say "CEAP is still reading this data." and
   the step it waits on.

## Requirement 2: Every number and every direction comes from code

**User story:** As a data owner, I want every number in the brief to be
one CEAP measured, so that a well-written sentence cannot carry a wrong
number or a wrong direction.

1. The composer SHALL pick facts only from stored records for the
   brief's family state: the story (46a), the answered questions
   (46b), the judged model findings (48), the model records (44c), the
   knowledge index (47), the practice checks (Requirement 7), the built
   snapshot (Requirement 3), the runs snapshot (Requirement 4) and the
   cost ledger (Requirement 5). The composer itself SHALL run no SQL.
   The only new queries are the practice checks (Requirement 7.2) and
   the daily size read (Requirement 3.6), each under the cost check.
2. Each fact SHALL carry its slots with values, units and nouns, its
   strength label (observed, model checked, estimated from a change,
   proven by test, industry source) and a link to its evidence.
3. Code SHALL write each slot's phrase. A phrase for a change SHALL
   hold its direction ("fell 25.9%", "rose 364.7%", "slower", "up
   from"), so Bedrock never picks a direction. Bedrock SHALL write only
   the linking words for Analysed, Learnt and Suggests, with
   placeholders such as `{f2.change}`. Built, Runs on its own and Cost
   SHALL be code templates with no model.
4. The composer SHALL render each Bedrock text with its slot phrases
   and run these checks on the **rendered** text. It SHALL refuse a
   text that:
   - holds a digit outside a placeholder, an unknown placeholder, a
     placeholder twice, a brace outside a placeholder, or misses a
     picked fact's required slot;
   - holds a direction or comparison word outside a slot phrase (a
     closed list: rose, fell, grew, dropped, up, down, more, less,
     faster, slower, higher, lower and their forms);
   - fails `cube.CheckClaims` on the facts' numbers, or matches
     `doubleSign`;
   - drops a keep-word that the source fact's stored text holds (the
     `keepWords` list of `cube/phrase.go:105`, for example "not road
     speed", "needs a test", "effect unknown");
   - names a table or column id (a word with `_` or a `ds_` prefix);
   - holds a cause word below *proven by test* (the spec 47
     `causeWords` list), unless the words are a quote from a playbook
     source shown with that source;
   - holds a fee word in a rider-facing suggestion without a fee
     policy (the spec 48 Requirement 7.5 list);
   - goes over its section budget;
   - fails `personal.FindInText`.
   It SHALL ask Bedrock for one repair that names the failed checks,
   and then use the code template for that section.
5. Each Learnt item SHALL cite exactly one source fact, so that two
   facts never sit side by side as if one caused the other.
6. Words that come from a playbook SHALL keep the practice's strength
   ("industry source") and show its source link in the same item.
7. Each Learnt item and each Suggests action SHALL show "CEAP read this
   as: ..." in its fold, rendered from the fact's plan or formula, as
   spec 47 does for answers. The fold text SHALL pass the same checks
   as the visible text.
8. The written brief SHALL be stored per family state: the main
   table's version plus a hash of every family table's version (for
   Card, card_history version 8 and card_episodes version 2), with the
   facts, the model id, the tokens and the result of every check.
   CEAP SHALL write it again after each understanding run (the
   `refreshHome` call of the `Refresh` state of
   `understand-with-models` and of the checks machine), when the owner
   changes the role or the domain, and when a practice check or an
   action changes state.
9. A brief SHALL never hold a value from one row or a personal value.
   It SHALL never hold a value about a group of fewer than 20
   personal-key entities (cards, accounts, customers, subscribers); the
   count of such a group may be shown ("7 of 6,139 cards look
   unusual"), but nothing about its members. Counts of non-personal
   things (hours, zones, templates) have no lower limit.

## Requirement 3: What CEAP built

**User story:** As a data owner, I want to see the stores and resources
CEAP made for my data, so that I know what exists and what it is for.

1. A built reader SHALL list, per family: the tables in the S3 table
   bucket that belong to the family's datasets and the accepted
   outside tables, each with its purpose in words, row count where
   known and size; the personal tables in the personal table bucket,
   by count and size only; the knowledge entries and their kinds; the
   models and finders with their judge state; the Glue jobs, Step
   Functions machines and schedules that the flows reader binds to the
   family; and the family's records in the state table, counted by
   purpose.
2. The reader SHALL read these from AWS and from CEAP's own records:
   S3 Tables `ListTables`, the Iceberg `$files` and `$snapshots`
   metadata for sizes, S3 `ListObjectsV2` for the landing prefixes, the
   state table, the knowledge index, the model registry and the flows
   reader. It SHALL NOT read a hand-written list of resources.
3. A table SHALL belong to dataset `<id>` when its name is `ds_<id>`
   exactly or starts with `ds_<id>__`. A table with a kind prefix
   (`brain_`, `score_`, `shadow_`, `rollup_`, `risk_`, `status_`)
   SHALL belong to the longest known dataset id that follows the
   prefix and ends at `_` or at the end of the name. `ds_paysim` SHALL
   therefore not count `ds_paysim_full` tables.
4. Each table suffix SHALL map to a purpose in words: no suffix "your
   <row noun>, as loaded", `__sample` "a sample for quick reads",
   `__sketch` "a small summary for quick counts", `__cube` "summary
   cube", `__feat_<m>` "features for the <m> model" (and its
   sub-tables `__features_sql`, `__fraud_check_features`, `__slotbase`
   "working tables of the <m> model"), `__score_<m>` "scores of the
   <m> model", `__profiles` "one row per <entity>", `__find_forecast`
   "forecast", `__find_segments` "groups", `__find_anomalies` "unusual
   days and <entities>", `__find_changes` "what changed",
   `__hypotheses` "ideas CEAP checked". The kind prefixes map to
   "model run", "scores", "shadow scores", "roll-up", "risk list" and
   "status". A table with an unknown suffix or prefix SHALL fail a test
   over the 171 table names of dev (stored as a fixture), so a new
   table kind cannot ship without a name.
5. DynamoDB SHALL be described as it is: one shared state table. The
   counts SHALL come from named readers only, each saying what it
   counts: model runs, checks, model pages, programs and knowledge
   entries are "built"; Ask CEAP questions and answers are "history"
   and SHALL be named apart ("and keeps 215 answers you asked for"). The
   brief SHALL NOT say "N DynamoDB tables" when the records share one
   table.
6. The Built sentence SHALL read like "Built 11 tables in S3 Tables
   (37.6 GB), 4 model finders, 1 tip model and 87 knowledge entries."
   The fold SHALL list each item with its purpose and the landing
   files; the engineer view SHALL add the AWS names.
7. The hourly understanding Lambda SHALL write a built snapshot per
   family at most once a day, with one Athena query over the family's
   `$files` and `$snapshots` tables and one S3 list per landing prefix.
   The Summary SHALL read the snapshot, never AWS at page time. A
   snapshot older than 2 days SHALL say "size from <date>".

## Requirement 4: What runs on its own

**User story:** As a data owner, I want to know what CEAP does without
me, when it last did it and when it does it next.

1. The Runs on its own section SHALL read the flows reader of spec 45
   for the family and keep the flows with a trigger that is not a
   person's press: schedules, events and new versions.
2. The visible sentence SHALL say each kept trigger in words with the
   AWS services in words (Glue, Step Functions, Bedrock, Lambda, S3
   Vectors) and the next run. The fold SHALL give each flow's last run
   with its result, its next run and its cost per run. A flow that
   only runs on new data SHALL say "next: when you load a new version".
3. The flows reader SHALL list "Understand with models" for every
   family whose newest version has a cube: `liveReaders()` in
   `models/pipeline/flows_read.go` SHALL gain an understand reader that
   reads the executions of `ceap-<stage>-understand-with-models` whose
   input names the family. A test SHALL fail when a family with a cube
   has no such flow.
4. The visible sentence SHALL name at most 3 triggers, the next run
   last, for example "Runs on its own after each new version (Glue,
   Step Functions, Bedrock), daily at 04:00 UTC and Mondays at 03:00
   UTC (Glue). Next: 21 Dec." The longer text ("every Monday at 03:00
   UTC it relearns the tip model, last 18 Dec, next 21 Dec") SHALL sit
   in the fold. When the sentence and its "More" go over the Runs
   budget, it SHALL name fewer triggers, the last first out, down to
   one; the fold keeps every trigger.
5. The hourly understanding Lambda SHALL write a runs snapshot per
   family, and the Summary SHALL read it. A cold flows read takes up to
   14.7 s on dev, so the page SHALL never wait on it.

## Requirement 5: What it costs

**User story:** As a data owner, I want to know what my data costs CEAP
a day, so that I can judge if it is worth it.

1. CEAP SHALL keep a cost ledger per family and UTC day with Glue
   DPU-seconds and USD, Athena bytes billed and USD, Bedrock input and
   output tokens and USD per model, and storage GB and USD per store.
2. The writers SHALL be:
   - **Glue:** `limitedGlue.Settle` in `services/cmd/api/limits.go`,
     for every run that ends, before its early return for runs with no
     reservation. The family comes from the run's dataset argument.
   - **Athena:** `athenarun.Run`, the only code that reads scanned
     bytes, billing at least 10 MB per query.
   - **Bedrock:** one metered `llm.Converser` wrapper in
     `platform/llm` that every caller receives at wiring time: free
     asks, the 46b wording, the agent, `ragenrich`, the memo, the
     analyst, Ask CEAP, the domain step and the composer. It SHALL
     record every try, failed tries included. Embeddings
     (`InvokeModel` in `ragenrich`, and the knowledge base's own
     embedding of entries and queries) SHALL go through the same
     wrapper where CEAP makes the call, and be estimated from the text
     length where Bedrock makes it.
   - **Storage:** the daily built snapshot (Requirement 3.7): S3
     Tables current files and files of retained snapshots, the
     family's landing S3 prefixes, its personal tables, and its S3
     Vectors entries.
   A spend that names no family SHALL go to the stage's shared line.
3. Each part SHALL state the accuracy the design can defend, in the
   fold:

   | Part | How it is measured | Accuracy shown |
   |---|---|---|
   | Glue | the run's own `DPUSeconds` (else execution time times capacity), 1-minute minimum, the run's class rate | "close": the same formula Glue bills by |
   | Athena | bytes scanned, at least 10 MB a query, 5 USD a TB | "close" |
   | Bedrock text models | tokens the API returns, every try, list price per model | "close", while prices match the price table |
   | Bedrock embeddings | tokens returned, or text length where the knowledge base embeds | "rough" |
   | S3 Tables | current files plus retained snapshots from Iceberg metadata; files waiting for cleanup are not seen | "rough" |
   | Landing S3, S3 Vectors | object and vector sizes once a day, standard rate | "rough" |

   The brief SHALL never print a percentage of accuracy.
4. The Cost section SHALL show two numbers, both labelled estimates:
   the quiet-day cost (each scheduled flow's typical cost per run
   times its runs per day, plus storage per day) and the average over
   the last 14 days. For nyc_yellow on dev: relearn 3.27 USD a run
   times 1/7 a day = 0.47 USD, storage about 0.05 USD a day, so about
   0.52 USD a quiet day; and about 2.08 USD a day over the last 14
   days (Glue only, from job runs, before the ledger).
5. The fold SHALL split the cost by service and say what is not
   counted: Lambda, Step Functions, DynamoDB, CloudWatch and data
   transfer, which are shared by every dataset of the stage. Load times
   (Requirement 10.4) SHALL sit in the same fold.
6. Prices SHALL come from one Go price table in `platform/prices`,
   replacing the three tables of today: Glue per execution class
   (standard and Flex), Athena per TB, Bedrock per model and token
   kind, S3 Tables, S3 standard and S3 Vectors per GB-month. A test
   SHALL list every model id in `infra/lib/*.ts` and in the Go code and
   fail on one with no price. An unknown model SHALL be an error, not a
   Sonnet price.
7. Once a month CEAP SHALL compare its ledger total for the stage with
   Cost Explorer for the cost allocation tag `ceap:stage`, and show the
   gap on the cost fold of the Pipeline page: "CEAP's own records cover
   <n>% of this stage's AWS bill last month." Every stack SHALL carry
   the tag (`Tags.of(app).add('ceap:stage', stage)`). While the account
   owner has not turned the tag on in Billing, the check SHALL say so
   and how to turn it on.
8. Before the ledger has 14 days, the 14-day figure SHALL come from the
   Glue job runs that name the family's datasets, priced at the
   standard rate, and SHALL say "Glue only, from job runs; Flex runs
   counted at the standard rate".

## Requirement 6: CEAP names the domain

**User story:** As a data owner, I want CEAP to say what my data is in
the world, so that its suggestions fit my business.

1. After each understanding run, a domain step SHALL pick one domain
   from the playbook's domain list, or `other`. Its inputs are the
   shape, the cube plan fields that are set (`Time`, `End`, `Place`,
   `Amount`, `Distance`, `Outcome`, `Card`, `Level`, `Template`, ...),
   the column meanings (44b), the story's shape line, the accepted
   outside tables and the name values of their lookups (for example the
   boroughs in the zone lookup), and the pack. The step SHALL read the
   main table (Requirement 9.5) first: its plan comes first, the prompt
   names it, and each meaning is keyed by table and column, so for Card
   the card payments decide the domain, not the episode table.
2. The column meanings come from CEAP's column-meaning step (44b, the
   proposer); refreshing a confirmed version's story SHALL also give the
   columns with no meaning the proposed one, and keep every meaning the
   owner wrote. A schema confirmation that sends no meanings SHALL keep
   the proposed ones. When the family's column meanings are still
   empty, the domain step SHALL NOT call Bedrock and SHALL NOT guess. The domain is *not
   recognised*, and the Analysed line SHALL say "CEAP does not
   recognise this kind of data yet: its columns have no meanings." with
   a "Pick a kind" control that offers the playbook domains and
   `other`.
3. With meanings present, Bedrock SHALL choose from the closed list and
   name the columns it used. Code SHALL check the domain's required
   signals, written as cube plan fields (for `city_taxi`: shape trip
   with `Time`, `End`, `Place`, `Amount` and `Distance` set), and
   SHALL refuse a domain whose signals are missing; the domain is then
   `other` with the reason stored.
4. The place SHALL come from code, not from the model: from the
   outside lookup the family joins (a borough set that matches the New
   York list gives "New York"), else from a currency or country
   column, else none.
5. The Analysed section SHALL say the domain in one line with what it
   came from: "It reads this as city taxi trips in New York (from the
   zone names and the fare columns), and you as the operator." with a
   "Change" control. The owner's choice SHALL win over the model, be
   kept across versions and rebuild the brief.
6. With `other`, CEAP SHALL use no practice and SHALL say so in the
   Analysed line ("CEAP reads this as other data, so it uses no
   industry practice.").
7. The domain tests SHALL include trap cases: fin (Czech bank data
   from the 1990s, transaction shape) SHALL come out as `other`, not
   `card_payments`; paysim_full (synthetic mobile money) SHALL not be
   read as a real payments business without the owner's pick; a family
   with empty meanings SHALL come out *not recognised*.

## Requirement 7: Industry practices, checked on the data

**User story:** As a data owner, I want CEAP to tell me what businesses
like mine often do, and whether my own data supports it, so that I
learn from the world without being misled.

1. CEAP SHALL keep one playbook file per domain in the repo, with the
   domain's signals, its price setters by place, and its practices.
   Each practice SHALL have a title, one plain sentence, at least one
   public source (URL, the date it was read and the quoted line), the
   lever it pulls (lever ids shared with `understand/cube/roles.go`),
   the action kind it becomes and its checks.
2. A practice's checks SHALL be spec 47 typed query plans in the 47
   shape (`measures` as `{"name", "measure"}` objects) or spec 46b
   question ids, never SQL text. A plan MAY use a derived measure
   (Requirement 7.9). Code SHALL run them under the cost check and
   store each result per family state.
3. Each check SHALL give one result: *in force*, *agrees*, *against*
   or *says nothing*, from a named rule in code. A check whose strength
   is *estimated from a change* SHALL give *says nothing* unless the
   change it reads is the practice itself (for peak pricing: a change
   that applies only in peak hours).
4. Code SHALL set the data state from the check results by this table,
   first matching row wins, one test per row:

   | # | Check results | Data state |
   |---|---|---|
   | 1 | any check *in force* | already in force |
   | 2 | at least one *against* | your data speaks against it |
   | 3 | at least one *agrees* | your data agrees |
   | 4 | only *says nothing*, a check failed to run, or no checks | not checked on your data |

   *Who sets it* SHALL be *not you* when the playbook names a price
   setter for the place and the practice pulls `set_price`, or when
   the owner's role does not hold the practice's lever; else *you*.
5. Every practice in the brief SHALL show its state chip (both parts
   in short plain words, for example "In force · Not your call", with the full
   words "Already in force · Not yours to set" in its tooltip) and its
   source link. Within Suggests, a source that an earlier action
   already links SHALL show once. A practice *not checked on your data* SHALL say "industry
   practice, not checked on your data" in the same item.
6. For NYC Yellow, the peak pricing practice SHALL be checked with
   three checks, and the brief's fold SHALL state their results
   plainly:
   - `price_by_hour` (47 plan on the cube, grain `hour_day`, weekday):
     at the busiest weekday hour by rides (19:00, 44,594,522 rides) the
     fare is 4.24 USD per mile and 0.87 USD per minute; at the quietest
     hour by rides (4:00, 5,047,151 rides) it is 3.25 USD per mile and
     1.27 USD per minute. Fare per mile is higher in busy hours because
     traffic is slower (12.4 against 23.4 mph) and the meter charges by
     the minute in slow traffic; fare per minute is lower. Result:
     *says nothing* (no peak price in the meter).
   - `peak_charge` (`peak_fee_extra`): the extra is above 0 on weekday
     rides 16:00 to 19:59 in 72 of 72 months. Result: *in force*.
   - `past_price_change` (`change_fare_per_mile_2012-09`): fare per
     mile +18.1% in 2012-09, a rise for all hours; no change in rides
     larger than 10.2% found. Result: *says nothing*, shown as
     "estimated from a change; says nothing about peak pricing".
   The state SHALL be *already in force* (row 1) and *not yours to
   set*: the NYC Taxi and Limousine Commission sets the fare.
7. Practices SHALL become knowledge entries of a new kind `practice`
   (spec 47), with the state and the source, so Ask CEAP can answer
   "do cab systems charge more in rush hour?" with the practice and the
   check result.
8. Bedrock SHALL NOT add a practice. A proposal to add one (from a
   person or a later agent) SHALL go to the repo as a change to the
   playbook file, reviewed by a person.
9. The spec 47 plan grammar SHALL gain derived measures:
   `{"name": "...", "measure": "derived:<id>"}`, where `<id>` comes
   from a closed list in code (`fare_per_mile`, `fare_per_minute`,
   `speed_mph` for trip cubes), each defined over cube sums with its
   unit and scale (`_duration` is in seconds). Code SHALL refuse a
   derived measure whose sums the cube lacks. Trap tests SHALL cover an
   unknown id, a derived measure on a cube without its sums, a share
   written to fake a ratio (`share:sum:trip_distance/sum:_duration`),
   and zero rows in a group.
10. A link check in `make check` SHALL fail when a source URL does not
    answer, when its quoted line is missing from the page, or when the
    read date is older than 12 months. (Network-free mode in CI reads a
    stored copy and is refreshed by a monthly job.)
11. A practice whose check needs a join of two tables (47 plans are
    single-table), or a column the data lacks, SHALL ship with no
    check and show *not checked on your data*. On dev this holds for
    the telco retention offer (complaints before churn needs a join; no
    contract-end column) and the online shop review request until a
    check exists.

## Requirement 8: New and changed actions

**User story:** As a data owner, I want the actions the brief suggests
to be ones I can start, measure and stop.

1. **Ask by place and hour** (asking for feedback): a new mode
   `place_hour` of the `ask` kind for data with no person key. It SHALL
   send through a contact route to app users in chosen zones and hours,
   for example "How was your ride from Midtown Center?", with matched
   zone-hours held out. Expected rides SHALL size the audience only
   ("rides expected, not people reached"). The result SHALL be answers
   per message delivered, from the route's own sent and answered
   counts. With no contact route, the action SHALL say "Needs a contact
   route: connect your app's push route." Data with a person key SHALL
   keep the existing person-level `ask`.
2. **Rush-hour warning**: the spec 48 peak push, unchanged. The brief
   SHALL name its holdout and say "Effect unknown until the test reads
   it."
3. **Price test** (dynamic pricing): a new action kind `price_test`.
   Every price test SHALL need (a) a practice that pulls `set_price`,
   (b) matched held-out zone-hours and a power check as in 46d, (c) the
   evidence with strength labels, and (d) a person's Accept. It has two
   modes:
   - `route`, when the owner's role holds `set_price`: it SHALL also
     need a fee policy (spec 48 Requirement 7.5) and a pricing route,
     and SHALL send the test plan to that route after Accept.
   - `letter`, when the price setter is a regulator or another party:
     it SHALL need no fee policy. CEAP writes a letter with the plan,
     the pairs, the power check and the evidence; the owner sends it;
     CEAP runs nothing.
4. A price test SHALL never claim an effect before the test reads, and
   SHALL quote the past evidence with its strength, for example "The
   2012 fare rise came with no change in rides larger than 10.2%
   (estimated from a change; says nothing about peak pricing)."
5. No rider-facing text of any action SHALL name a price, fee or
   surcharge unless the owner set a fee policy (spec 48 Requirement
   7.5). A letter to a price setter is not rider-facing.
6. The Suggests section SHALL rank actions by (a) who can act: the
   owner's role first, (b) evidence strength, (c) expected reach, and
   SHALL show at most 3. A practice *not checked on your data* SHALL
   rank below every action backed by the data.

## Requirement 9: The same brief for every kind of data

**User story:** As a data owner of any kind of data, I want the same
six-section brief, so that I can read any dataset the same way.

1. The composer SHALL work for every shape: trip, transaction,
   snapshot and log, and for families of several tables. The section
   names SHALL not change by shape; the nouns SHALL come from 44b.
2. Each shape SHALL have one honesty line that the brief keeps in the
   Analysed fold, taken from the stored `cannot` lines of 46b, for
   example "No rider id: CEAP cannot follow a rider across trips." for
   taxi and "Personal and key columns are not dimensions: CEAP cannot
   rank single customers, cards or accounts here." for card data.
3. A finder skip (48) SHALL show in Learnt only when nothing else fills
   it, as one line with its reason. Learnt SHALL lead with the fact
   that changes what the owner should do: a story line that says the
   data repeats (with "Every count here is N times one copy.") and a
   warned group at 10 or more times the overall rate (for Card, the
   book, magazine and newspaper sellers at 39.73% fraud) rank above the
   practice checks. Repeated data SHALL also put "Remove the N extra
   copies before you read any count." first in Suggests, linked to the
   data's Quality page. A weekly change that starts in a week holding a
   holiday (New Year, Memorial Day, 4 July, Labor Day, Thanksgiving,
   Christmas) is a one-week dip and SHALL not be learnt. A fold that
   says under 3 words, or what its item already says, SHALL not show.
   The brief SHALL use plain names: the playbook's `terms` replace raw
   column words (for city taxi, "Extra" reads "The surcharge"), and the
   domain line names the plan fields it read ("the time, the place,
   the amount and the distance"), never column ids.
4. The proof SHALL write a brief for nyc_yellow, Card (card_history),
   paysim_full, Telco, Fin and hdfs_1b, and each SHALL pass the checks
   of Requirement 2 and the budgets of Requirement 1.5.
5. The main table SHALL be, in this order: the table whose entity key
   is unique (its row count equals its distinct keys, from the 44b
   profile), when exactly one table has that; else the table the
   family's story is built on; else the table with the most rows. For
   Telco this gives the subscribers (5,000 rows, `subscriber_id`), not
   the network log. For Fin it is expected to give the accounts (4,500
   rows), not the transactions; task I0.2 confirms it on the dev
   profiles before the fixture is written. A test SHALL cover both.
6. A stored fact text that fails the checks of Requirement 2.4 SHALL
   be left out, not printed. The finder texts that fail today SHALL be
   fixed before 49.P: "4 of them hold is fraud rows" (card), "WARN at 0
   on 1 Jan 2025 at 00:00" (telco), "8 of 7,665 cards look unusual"
   (fin has 892 cards), and raw code values such as "VYDAJ" without the
   column's meaning (fin).

## Requirement 10: The Summary under the brief

**User story:** As a data owner, I want the rest of the Summary to back
the brief, not repeat it.

1. The headline tiles SHALL go: their numbers are in Analysed.
2. Suggested actions SHALL go: the brief's Suggests section carries
   the actions and their buttons. The data chores SHALL move to the
   Data quality card as "CEAP can fix this: <chore>" with its button.
3. The data story, What the models found and What stands out SHALL
   stay as the evidence under the brief, under one heading "The
   evidence", and SHALL hide any item the brief already shows. The
   hiding SHALL be done in `Summary.tsx` through props, as
   `StoryCard hide=` does today (`Summary.tsx:159`), so the evidence
   components are not edited.
4. Load times SHALL move into the Cost fold. What CEAP learned SHALL
   go: its model lines are facts for Learnt and Built.
5. What CEAP understood, What your data can answer and the pack card
   SHALL stay, in that order, below the evidence.
6. The left menu item "Brief" SHALL be renamed "Your notes", in
   `DataHomeLayout.tsx`, `Brief.tsx`, `Proposals.tsx:208` and
   `Proposals.test.tsx:33-34`, so that "CEAP's brief" on the Summary
   and the owner's own text do not share a name. The route
   `/data/{id}/brief` SHALL keep its address.
7. The nyc_yellow Summary SHALL keep the bar of `LANE_GUI_WORDS = 475`
   visible words at 1280 px with every fold closed: at most 260 for
   the brief and at most 215 for everything under it. When the rest is
   over 215, the evidence cards SHALL show their title and first item
   with "N more". The height SHALL not grow above the spec 48 bar of
   1,900 px.

## Requirement 11: Trust, privacy and cost safety

1. The brief composer, the domain step and the practice checks SHALL
   run as the existing system principal `ceap-analyst`
   (`understand/analyst/check.go:23`), with read rights on the family's
   unit only. No new principal is added.
2. Bedrock SHALL see facts with placeholders, column meanings and the
   playbook text, never rows, personal values or keys.
3. One brief rebuild costs at most 0.05 USD of Bedrock, and the
   practice checks of one family state at most 0.05 USD of Athena; the
   gate SHALL refuse more under the budget kind `writeup`.
4. A Bedrock failure SHALL leave the template brief, never an empty
   Summary.

## Requirement 12: Proof

1. On dev, CEAP SHALL write the brief for the six families of
   Requirement 9.4, and the report SHALL show each brief's text, word
   count per section, facts used, checks passed and refused, repairs
   and template fallbacks, Bedrock tokens and cost.
2. A trap set SHALL feed the composer at least 48 bad Bedrock texts (a
   wrong digit, a swapped placeholder, a swapped direction word, a
   dropped keep-word, two facts in one item, a column id, a cause
   word, a fee word to riders, an extra practice, a playbook claim
   with no source, a small personal group, an over-long section) and
   SHALL get 0 accepted. The derived-measure trap tests of
   Requirement 7.9 run apart.
3. The report SHALL show the NYC Yellow peak pricing practice with its
   three checks, their results and the state pair, and the cost
   section's two numbers next to the ledger and the Glue job runs they
   came from.
4. Screenshots SHALL show the Summary at 1280 x 900 and 390 x 844 px
   for each of the six families.
