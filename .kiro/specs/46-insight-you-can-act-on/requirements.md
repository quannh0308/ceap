# Requirements Document

## Introduction

Milestone 46, **Insight a data owner can act on**, turns a dataset's
Summary and Actions pages from counts and data requests into a short
data story, a ranked list of questions CEAP can answer honestly, and
business actions with a measured effect.

The owner opened the NYC Yellow family on dev (962,681,221 taxi rides,
Jan 2011 to Dec 2016) and found nothing to act on. Checks on dev on
2026-12-18 (40 Athena queries, 23.7 GB scanned, 0.12 USD, plus about
20 review queries, about 5 GB) confirm why:

- The Summary shows two numbers and three "stand out" facts. Two of the
  three facts are data errors, and the third is a computing bug.
- The two data requests ask the owner to fill fields that the source
  never recorded for those rows.
- The Actions page offers no business action. The data has a clear
  story that CEAP never tells: rides fell 25.9% from 2011 to 2016, and
  weekday daytime taxi trips move at 10.5-11.6 mph against 19-25 mph
  at night.

Milestone 46 must work for every family shape CEAP holds: trips and
events (taxi), customer snapshots (telco), transactions (PaySim, card,
Fin) and logs (HDFS). Each shape has its own cube grain. The design
shows one worked example for taxi and one for telco.

Spec only. Milestone 46 depends on 44a (true numbers), 44b (meaning
from the data) and 44c (learn any outcome). The build starts after 44d
and before 45. A separate fix round owns five defects from the same
screenshots (Requirement 10, Defects on the owner's screenshots).
Milestone 46 reads the fix round's results as given and edits the
shared files after it (Requirement 13, Order and hand-offs).

## Glossary

- **Data story**: at most six numbered statements about volume over
  time, time of day, place, money and mix, each with its number, its
  denominator and its SQL.
- **Cube**: one Iceberg table per dataset version, `ds_<id>__cube`,
  written by a Glue step in the ingest workflow. Its grain depends on
  the shape (Requirement 1, A data story first). CEAP reads stories and
  answers from the cube, not from the raw rows.
- **Clean rules**: rules stored as data that name each group of
  impossible rows. CEAP inlines them as `WHERE` predicates in every
  query it generates. There is no view.
- **Field start**: the first month a column holds values, overall or
  for one value of a low-cardinality column such as a vendor.
- **Question**: a goal-linked question CEAP generates from the data's
  shape, with a metric, needed columns, needed enrichment, a method,
  a cost and a readiness state.
- **Method ladder**: aggregate, natural experiment, model, holdout
  test, in that order of rising cost and strength.
- **Answer strength**: one of three labels on every answer:
  *observed* (an aggregate), *estimated from a change* (a natural
  experiment), *proven by test* (a holdout CEAP ran on new data).
- **Replay**: a past window of the data read as if a test had run on
  it. A replay is labelled "replay, not a test" and is never *proven by
  test*.
- **Noise band**: the range of the metric's month-on-same-month
  differences in the period before a change. A change smaller than the
  band cannot be told apart from noise.
- **Owner role**: the reader the questions serve, for example operator,
  regulator or fleet owner for taxi data, retention lead for telco.
- **Shape**: what the data is, read from its columns: trip or event,
  customer snapshot, transaction, log.
- **Minimum cell size**: the fewest rows a cube cell needs before any
  number from it is sent to the language model: 20 rows.

## Requirement 1: A data story first

**User story:** As a data owner, I want the Summary to tell me what my
data says about my business, so that I know in one minute what matters.

1. WHEN a dataset version finishes its checks, THEN the ingest workflow
   SHALL run the cube Glue step on the full table, filtered by the clean
   rules, pinned to that version. A new version that arrives during the
   build SHALL NOT change the cube being built.
2. The cube grain SHALL follow the shape:
   - Trip or event: month, hour, day type and place.
   - Customer snapshot: segment columns and tenure band, with no time.
   - Transaction: a time bucket from the time role, plus type and
     amount band. A time role that counts hours from an unknown start
     (PaySim `step`) SHALL give an hour index and a day index, and no
     calendar month or day type.
   - Log: hour, level, source and template.
3. WHEN the cube step fails or is skipped, THEN the Summary SHALL show
   "Story not built: <reason>" with a "Build again" button that reruns
   the step once for the same version.
4. WHEN the cube's row totals do not equal the version's row count (all
   rows, clean and not clean), THEN CEAP SHALL NOT show the story and
   SHALL show "Story not built: counts do not match".
5. For an append dataset, a new version SHALL add cube rows for its new
   partitions only. Existing cube rows SHALL stay.
6. WHEN the data repeats itself (two or more append partitions with the
   same row count and the same counts by level and template), THEN the
   story SHALL say "The data repeats: N copies of one <D>-day window"
   and SHALL NOT report a trend over those partitions.
7. The Summary SHALL open with the data story: at most six statements,
   most important first, each with one number, its denominator and a
   small chart (a line over months or a bar over hours or places).
8. Each statement SHALL use medians and the 99th percentile for money,
   distance and duration, read from t-digests merged at read time.
   Averages SHALL appear only beside a median. A rate such as fare per
   mile SHALL be a ratio of sums, and the statement SHALL say so.
9. Each statement SHALL link to its SQL and its cube rows.
10. For a trip or event shape, the story SHALL cover, when the columns
    exist: volume by month, volume and trip speed by hour and day type,
    the busiest and slowest places, price per unit (for taxi, fare per
    mile) over time, and the payment mix over time.
11. For a customer snapshot shape, the story SHALL cover the outcome
    rate by its strongest segment, by tenure band and the money at risk.
12. The cube build SHALL target at most 0.40 USD per billion rows
    (estimate, measured in task 46a.2). The gate is Requirement 12.4.
13. The story SHALL NOT state a cause about the metric. The wording
    check SHALL refuse "because", "leads to", "causes" and "drives" in
    a claim about the metric, unless the answer strength is *proven by
    test*. A sentence that explains why CEAP cannot answer (for example
    "CEAP cannot answer because there is no rider id") SHALL pass.

## Requirement 2: Errors are quality, not insight

**User story:** As a data owner, I want impossible values kept apart
from findings, so that I do not read a meter error as a business fact.

1. CEAP SHALL test every numeric column against plain bounds per role
   before it mines facts: no negative distance or duration; no duration
   over 24 hours; no speed over 80 mph; domain caps from the pack when
   one applies.
2. A negative amount SHALL be an error only when the row has no void,
   refund or dispute code. With such a code (for taxi, `payment_type`
   3 "no charge" or 4 "dispute"), the row SHALL read as a reversal. A
   balance role SHALL allow signed values.
3. Rows that fail a bound SHALL go to the Quality tab as one issue per
   rule, with the count, the share and the months they fall in.
4. Each Quality issue SHALL show five example rows, taken from the
   version's sample table (`ds_<id>__sample`) or, when the sample holds
   none, from the months the counts found. The rows SHALL be masked by
   the column grants of milestone 39a.
5. The clean rules SHALL be stored as data. CEAP SHALL compute the
   story, the questions and the answers with the rules inlined as
   `WHERE` predicates.
6. The story SHALL state, per year, how many rows the clean rules drop.
7. The "What stands out" card SHALL NOT show an outlier fact. An
   outlier SHALL appear only on the Quality tab.
8. A relation fact SHALL compare like with like: the group mean and the
   overall mean SHALL use the same denominator, and a column with no
   values (not collected) SHALL NOT be mined.

## Requirement 3: Fields that start later

**User story:** As a data owner, I want CEAP to know when a field was
added, so that it does not ask me to fill what the source never
recorded.

1. CEAP SHALL count empty values by month for every column with any
   empty value, in the cube step, over the full table.
2. CEAP SHALL also count them by month for each value of a column with
   at most 10 values (a vendor, a source system). Each such column SHALL
   get its own rollup (month, value, empty counts), not a wider cube
   grain.
3. A column that is empty for all rows of a value of that column up to
   a month, and at least 50% filled after it, SHALL read as "not
   recorded by <value> before <month>".
4. A column empty in an inner window of months and filled on both sides
   SHALL read as "missing from the source files for <months>".
5. A column that holds only zero before a month and positive values
   after it SHALL read as "a charge that starts <month>".
6. CEAP SHALL NOT propose a data request for rows that a field start or
   the rule in 3.8 explains. A data request MAY remain for the empty
   rows they do not explain, with that count.
7. The Columns page SHALL show each field start with its month and the
   rows it covers.
8. A column empty only where another column holds one value SHALL read
   as "not set while <column> is <value>". Test case: in telco, all 11
   empty `total_charges` rows have `tenure = 0`, so they read as "not
   set while tenure is 0".

## Requirement 4: Shape from the data

**User story:** As a data owner, I want CEAP to say what kind of data
this is, so that the questions fit it.

1. CEAP SHALL read the shape from column roles: a trip or event has a
   start time, an optional end time, a place and an amount; a customer
   snapshot has one row per key and a label; a transaction has a key,
   a time and an amount; a log has a time, a level and a message.
2. The Summary SHALL name the shape in one line, for example "Trip
   data: one row per taxi ride, with pickup time, zone and fare".
3. Milestone 46 SHALL NOT change the pack offer. It reads the fix
   round's pack rule as given.

## Requirement 5: A question engine

**User story:** As a data owner, I want CEAP to find the questions that
matter for my goal and answer them as far as the data allows, so that
I can decide.

1. CEAP SHALL read the goals from the existing brief
   (`/datasets/{id}/brief`) and SHALL add only an owner role per family.
   Until the owner picks a role, CEAP SHALL offer three roles that fit
   the shape and use the first.
2. CEAP SHALL generate questions from the shape's grammar: time by
   place by money for trips, segment by tenure by outcome for
   customers, time by type by amount for transactions, level by source
   by time for logs.
3. Each question SHALL carry: the metric and its formula, the needed
   columns, the needed enrichment, the method on the ladder, the cost
   in USD and the readiness (ready, needs enrichment, needs a test,
   cannot answer).
4. CEAP SHALL rank questions by value times confidence times
   actionability, each a number from 0 to 1 with its reason shown.
5. Every question and answer SQL SHALL come from a template with filled
   slots. The language model SHALL NOT write SQL, filters or groups.
   Spec 47 makes one scoped exception: for a free ask, the model picks a
   typed query plan, which code checks and renders (spec 47,
   Requirement 4.12).
6. Every number in an answer, including derived numbers such as a
   percentage change, SHALL be stored in `Answer.Numbers`. The model
   text SHALL pass the grounding check against those numbers.
7. The language model SHALL phrase questions and answers only, and SHALL
   see cube aggregates only, never raw rows. No key or personal column
   SHALL be a dimension the model sees. A cell under the minimum cell
   size SHALL NOT be sent to the model.
8. Every answer SHALL carry its strength label. A correlation SHALL be
   labelled *observed* and SHALL say "goes with", never "causes".
9. WHEN the data holds a dated change of price or rule, THEN CEAP SHALL
   test it as a natural experiment: compare the metric against the same
   months one year earlier, compute the noise band from the pre-period,
   and state the confounders it cannot rule out. A change inside the
   band SHALL read "no change larger than X% found", with X from the
   band. The label SHALL be *estimated from a change*.
10. WHEN no change in the data answers a question of effect, THEN CEAP
    SHALL propose a holdout test with its unit, size and duration, and
    SHALL label the question "needs a test".
11. CEAP SHALL say plainly when a question cannot be answered from this
    data and why, for example "no rider id: CEAP cannot follow a rider".

## Requirement 6: Peak hours and fees

**User story:** As a taxi operator or regulator, I want to know which
hours are congested and whether fees change ride counts, so that I can
set fees for the right hours.

1. CEAP SHALL measure congestion by trip speed (sum of distance over
   sum of duration) by zone, hour and day type, with the clean rules.
   The story SHALL label it "taxi trip speed, not road speed".
2. CEAP SHALL count rides by zone, hour and day type. The story SHALL
   label them "matched rides, not demand": the data holds no unmet
   requests.
3. CEAP SHALL find the dated price changes in the data before it uses
   any of them, by testing the price columns by month and by hour. For
   the taxi data the candidates are the 2012-09 fare change, the 2015-01
   improvement surcharge and the weekday 4-8 pm surcharge in `extra`.
4. A surcharge in force for the whole time range SHALL NOT be used as
   a natural experiment. CEAP SHALL say so and propose a test.
5. A proposed fee change SHALL name the hours and zones, who can make it
   (for NYC yellow taxis, the regulator sets fares; an operator cannot)
   and its expected effect. The expected effect SHALL come only from a
   rung that tested the same lever (same fee, same hours). Otherwise it
   SHALL read "effect unknown, needs a test".
6. For taxi, the confounders SHALL include fixed medallion supply: flat
   ride counts after a fare rise can come from a capped number of cabs,
   not from riders who do not care about price.

## Requirement 7: Enrichment

**User story:** As a data owner, I want CEAP to tell me which outside
data would answer more of my questions, so that I add only what helps.

1. CEAP SHALL propose an enrichment only when a ranked question needs
   it and the enrichment raises its readiness.
2. Each proposal SHALL name the source, its license and terms, its
   size, its join key, the questions it unlocks, the months it overlaps
   the dataset, and its cost.
3. CEAP SHALL check that the license allows the use before the join.
   The license field SHALL hold a named license, "public domain" or a
   terms page link. CEAP SHALL refuse a source with an empty license
   field.
4. Joins SHALL run on the cube or on a small dimension table (at most
   10 million rows), never row by row against the raw table.
5. For taxi data the candidates are daily weather for Central Park
   (GHCN-Daily station `USW00094728`, 2011-01-01 to 2016-12-31), public
   holidays and events by date, the TLC zone lookup and zone polygons,
   a point-to-zone lookup for copies with latitude and longitude, and
   public for-hire trips by zone and hour. CEAP SHALL test whether each
   is needed: the dev copy already holds zone ids for every year.
6. CEAP SHALL load the Central Park weather for 2011-2016 as a source.
   The weather tables CEAP holds today do not cover it.

## Requirement 8: Ask customers and users

**User story:** As a data owner, I want to know what I can ask riders,
drivers or customers, so that I improve their experience.

1. CEAP SHALL check whether the data holds a person key and a contact
   column before it proposes an ask.
2. With no person key, CEAP SHALL say what is not possible (follow one
   person, send a personal message, measure one person's change) and
   SHALL offer the actions that need no key: guidance by zone and hour
   sent to the owner's system, and driver-side where-to-wait lists.
3. With a person key and a contact column, CEAP SHALL offer a personal
   ask through the existing Ask action, with a holdout. With a person
   key and no contact column, CEAP SHALL offer the Route action to the
   owner's system.

## Requirement 9: Guidance as a measured action

**User story:** As an operator, I want CEAP to run a "busy here now"
guidance action and measure it, so that I know whether it helps.

1. Guidance SHALL be a program with a schedule, a target (zones and
   hours), a message, held-out zones and a metric (rides or trip speed).
   It SHALL publish its zone and hour list through the existing `route`
   action kind to the owner's system. CEAP sends no rider message.
2. The test SHALL use matched pairs at a 50% share. CEAP SHALL pair
   zones by pre-period volume and speed, SHALL pair only zones that do
   not touch, and SHALL hold out one zone of each pair at random. The
   pairs SHALL stay fixed for the whole test.
3. Before the start, CEAP SHALL compute the minimum detectable effect
   from past weeks (an A/A read with the same pairs). It SHALL refuse a
   test whose target effect is below that minimum in the stated
   duration, and SHALL say how long the test would need.
4. The outcome SHALL be the metric read from each new version of the
   dataset, by zone and hour. Only rows whose data dates fall inside
   the test window SHALL count, whatever the ingest date.
5. CEAP SHALL report the effect as the mean of the per-pair differences
   with a 95% interval over pairs, after the stated duration, labelled
   *proven by test*.
6. The UI SHALL say that a test needs new data. A dataset that gets no
   new versions SHALL show "This test cannot report: no new data".
7. A replay of a past window SHALL be labelled "replay, not a test" and
   SHALL NOT be labelled *proven by test*.
8. CEAP SHALL warn before the start when the goal makes guidance a bad
   idea: "avoid these hours" moves rides away, so revenue falls when
   the goal is revenue and the shifted rides do not return.
9. The program SHALL stop itself when the 95% upper bound of the effect
   on the goal metric is below zero at the half-way read.

## Requirement 10: Defects on the owner's screenshots

**User story:** As a data owner, I want the pages to stop contradicting
themselves, so that I trust them.

1. Milestone 46 SHALL fix these defects: the counts-only Summary, data
   errors as insights, the congestion surcharge fact, field starts
   flagged as fills, data requests as the only actions, and a model
   that scores 2,632,534 alerts with no action.
2. The owner API SHALL return `found = false` when an object has no
   owner unit, and the web SHALL show "No owner set" in that case in
   place of the root unit's name.
3. The fix round fixes these, and milestone 46 SHALL NOT build them:
   the 0% label count, the learning strip contradiction, drivers that
   follow from the label definition, the pack offer on taxi, and the
   unexplained "N need you" badge.

## Requirement 11: Every model ends in an action

**User story:** As a data owner, I want a scored model to drive an
action or to say why it does not, so that a score is never a dead end.

1. A champion model SHALL link to at least one action that uses its
   scores, or SHALL say "no action uses these scores" with the reason.
2. An alert count SHALL show the alert budget it came from and the
   action it feeds.
3. A model whose AUC is under 0.65 SHALL be labelled "weak: use for
   ranking only" on its card and in its action.
4. Milestone 46 SHALL read the champion after the fix round has fixed
   label leakage, and SHALL name no model in the spec.

## Requirement 12: Limits

1. Milestone 46 SHALL NOT claim a cause from correlation anywhere.
2. Milestone 46 SHALL NOT send raw rows to a language model.
3. Milestone 46 SHALL NOT add a domain pack for taxi data. Taxi works
   through the trip shape.
4. The cube and the story SHALL cost at most 0.50 USD per family
   version, and the question engine at most 1 USD per run, both gated.

## Requirement 13: Order and hand-offs

1. Milestone 46 SHALL edit `api/brain_cards.go`, the pack card and the
   learning strip only after the fix round has merged its edits there.
2. Milestone 46 SHALL add nothing to the "N need you" count.
3. Business actions SHALL be proposals under the brief's goals
   (`/datasets/{id}/proposals`), shown on the Actions page as cards.
   CEAP SHALL NOT show the same action in two places.
4. Spec 45 SHALL get two lines: the new ingest states of the cube step
   need a binding or a place on the hidden list, and the `guidance`
   action kind needs a template, not the title-only fallback.
