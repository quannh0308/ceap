# Requirements Document

## Introduction

Milestone 46, **Insight a data owner can act on**, turns a dataset's
Summary and Actions pages from counts and data requests into a short
data story, a ranked list of questions CEAP can answer honestly, and
business actions with a measured effect.

The owner opened the NYC Yellow family on dev (962,681,221 taxi rides,
Jan 2011 to Dec 2016) and found nothing to act on. Checks on dev on
2026-12-18 (40 Athena queries, 23.7 GB scanned, 0.12 USD) confirm why:

- The Summary shows two numbers and three "stand out" facts. Two of the
  three facts are data errors, and the third is a computing bug.
- The two data requests ask the owner to fill fields that the source
  never recorded for those rows.
- The Actions page offers no business action. The data has a clear
  story that CEAP never tells: rides fell 25.9% from 2011 to 2016,
  weekday daytime traffic moves at 10.5-11.6 mph against 19-25 mph at
  night, and rides did not fall measurably after an 18% rise in fare per mile
  in September 2012.

Milestone 46 must work for every family shape CEAP holds: trips and
events (taxi), customers and accounts (telco, Fin, card), transactions
(PaySim) and logs (HDFS). The design shows one worked example for taxi
and one for telco.

Spec only. Milestone 46 depends on 44a (true numbers), 44b (meaning
from the data) and 44c (learn any outcome). The build starts after 44d
and before 45.

A separate fix round, not this milestone, owns five defects from the
same screenshots. Milestone 46 lists them so that nobody builds them
twice (Requirement 10, Defects fixed in the fix round).

## Glossary

- **Data story**: at most six numbered statements about volume over
  time, time of day, place, money and mix, each with its number, its
  denominator and its SQL.
- **Cube**: one aggregate table per dataset version, grouped by month,
  hour, day type and, when the data has one, place. CEAP reads stories
  and answers from the cube, not from the raw rows.
- **Clean view**: a view of the table without impossible rows, with the
  rule for each excluded group named.
- **Field start**: the first month a column holds values, overall or
  for one value of a low-cardinality column such as a vendor.
- **Question**: a goal-linked question CEAP generates from the data's
  shape, with a metric, needed columns, needed enrichment, a method,
  a cost and a readiness state.
- **Method ladder**: aggregate, natural experiment, model, holdout
  test, in that order of rising cost and strength.
- **Answer strength**: one of three labels on every answer:
  *observed* (an aggregate), *estimated from a change* (a natural
  experiment), *proven by test* (a holdout CEAP ran).
- **Owner role**: the reader the questions serve, for example operator,
  regulator or fleet owner for taxi data, retention lead for telco.
- **Shape**: what the data is, read from its columns: trip or event,
  customer snapshot, transaction, log.

## Requirement 1: A data story first

**User story:** As a data owner, I want the Summary to tell me what my
data says about my business, so that I know in one minute what matters.

1. WHEN a dataset version finishes its profile, THEN CEAP SHALL build
   its cube from the full clean view, not a sample.
2. The Summary SHALL open with the data story: at most six statements,
   most important first, each with one number, its denominator and a
   small chart (a line over months or a bar over hours or places).
3. Each statement SHALL use medians and the 99th percentile for money,
   distance and duration. Averages SHALL appear only beside a median.
4. Each statement SHALL link to its SQL and its cube rows.
5. For a trip or event shape, the story SHALL cover, when the columns
   exist: volume by month, volume and speed by hour and day type, the
   busiest and slowest places, price per unit (for taxi, fare per
   mile) over time, and the payment mix over time.
6. For a customer snapshot shape, the story SHALL cover the outcome
   rate by its strongest segment, by tenure band and the money at risk.
7. The cube build SHALL cost at most 0.05 USD per billion rows on
   Athena, or the Glue equivalent, and SHALL run inside the per-query
   scan cap of the workgroup.
8. The story SHALL NOT state a cause. Words such as "because" and
   "leads to" SHALL be refused by the wording check unless the answer
   strength is *proven by test*.

## Requirement 2: Errors are quality, not insight

**User story:** As a data owner, I want impossible values kept apart
from findings, so that I do not read a meter error as a business fact.

1. CEAP SHALL test every numeric column against plain bounds before it
   mines facts: no negative distance, duration or fare; no duration
   over 24 hours; no speed over 80 mph; domain caps from the pack when
   one applies.
2. Rows that fail a bound SHALL go to the Quality tab as one issue per
   rule, with the count, the share, the months they fall in and five
   example rows.
3. CEAP SHALL propose a clean view that excludes them, and SHALL
   compute the story, the questions and the answers on that view.
4. The "What stands out" card SHALL NOT show an outlier fact. An
   outlier SHALL appear only on the Quality tab.
5. A relation fact SHALL compare like with like: the group mean and the
   overall mean SHALL use the same denominator, and a column with no
   values (not collected) SHALL NOT be mined.

## Requirement 3: Fields that start later

**User story:** As a data owner, I want CEAP to know when a field was
added, so that it does not ask me to fill what the source never
recorded.

1. CEAP SHALL count empty values by month for every column with any
   empty value, from the cube build, over the full table.
2. CEAP SHALL also count them by month for each value of a column with
   at most 10 values (a vendor, a source system).
3. A column that is empty for all rows of a value of that column up to
   a month, and at least 50% filled after it, SHALL read as "not
   recorded by <value> before <month>".
4. A column empty in an inner window of months and filled on both sides
   SHALL read as "missing from the source files for <months>".
5. A column that holds only zero before a month and positive values
   after it SHALL read as "a charge that starts <month>".
6. CEAP SHALL NOT propose a data request for rows that a field start
   explains. A data request MAY remain for the empty rows a field start
   does not explain, with that count.
7. The Columns page SHALL show each field start with its month and the
   rows it covers.

## Requirement 4: Shape from the data, not a pack guess

**User story:** As a data owner, I want CEAP to say what kind of data
this is, so that the questions fit it.

1. CEAP SHALL read the shape from column roles: a trip or event has a
   start time, an optional end time, a place and an amount; a customer
   snapshot has one row per key and a label; a transaction has a key,
   a time and an amount; a log has a time, a level and a message.
2. The Summary SHALL name the shape in one line, for example "Trip
   data: one row per taxi ride, with pickup time, zone and fare".
3. When no pack fits, CEAP SHALL use the shape and SHALL NOT offer a
   pack whose share of matched columns is under 50%.

## Requirement 5: A question engine

**User story:** As a data owner, I want CEAP to find the questions that
matter for my goal and answer them as far as the data allows, so that
I can decide.

1. The owner SHALL state a goal and a role once per family. Until then,
   CEAP SHALL offer three roles that fit the shape and use the first.
2. CEAP SHALL generate questions from the shape: time by place by
   money for trips, segment by tenure by outcome for customers, key by
   time by amount for transactions, level by component by time for
   logs.
3. Each question SHALL carry: the metric and its formula, the needed
   columns, the needed enrichment, the method on the ladder, the cost
   in USD and the readiness (ready, needs enrichment, needs a test,
   cannot answer).
4. CEAP SHALL rank questions by value times confidence times
   actionability, each a number from 0 to 1 with its reason shown.
5. Every number in a question or an answer SHALL come from SQL that
   CEAP ran. The language model SHALL phrase questions and answers
   only, SHALL see aggregates only (never raw rows), and its text SHALL
   pass the grounding check (every number in the text appears in the
   SQL result).
6. Every answer SHALL carry its strength label. A correlation SHALL be
   labelled *observed* and SHALL say "goes with", never "causes".
7. WHEN the data holds a dated change of price or rule, THEN CEAP SHALL
   test it as a natural experiment: compare the change in the metric
   against the same months one year earlier, and state the confounders
   it cannot rule out (season, trend, events). The label SHALL be
   *estimated from a change*.
8. WHEN no change in the data answers a question of effect, THEN CEAP
   SHALL propose a holdout test with its unit (zones, hours,
   customers), its size and its duration, and SHALL label the question
   "needs a test".
9. CEAP SHALL say plainly when a question cannot be answered from this
   data and why, for example "no rider id: CEAP cannot follow a rider".

## Requirement 6: Peak hours and fees

**User story:** As a taxi operator or regulator, I want to know which
hours are congested and whether fees change demand, so that I can set
fees for the right hours.

1. CEAP SHALL measure congestion by speed (distance over duration) by
   zone, hour and day type on the clean view.
2. CEAP SHALL measure demand as rides by zone, hour and day type.
3. CEAP SHALL find the dated price changes in the data before it uses
   any of them, by testing the price columns by month and by hour. For
   the taxi data the candidates are the 2012-09 fare change, the 2015-01
   improvement surcharge and the weekday 4-8 pm surcharge in `extra`.
4. A surcharge in force for the whole time range SHALL NOT be used as
   a natural experiment. CEAP SHALL say so and propose a test.
5. A proposed fee change SHALL name the hours and zones, the expected
   effect with its strength label, and who can make it (for NYC yellow
   taxis, the regulator sets fares; an operator cannot).

## Requirement 7: Enrichment

**User story:** As a data owner, I want CEAP to tell me which outside
data would answer more of my questions, so that I add only what helps.

1. CEAP SHALL propose an enrichment only when a ranked question needs
   it and the enrichment raises its readiness.
2. Each proposal SHALL name the source, its license and terms, its
   size, its join key, the questions it unlocks and its cost.
3. CEAP SHALL check that the license allows the use before the join,
   and SHALL refuse a source with no stated license.
4. Joins SHALL run on the cube or on a small dimension table (at most
   10 million rows), never row by row against the raw table.
5. For taxi data the candidates are weather by date, public holidays
   and events by date, zone names and boroughs, a point-to-zone lookup
   for copies with latitude and longitude, and public for-hire trips by
   zone and hour. CEAP SHALL test whether each is needed: the dev copy
   already holds zone ids for every year.

## Requirement 8: Ask customers and users

**User story:** As a data owner, I want to know what I can ask riders,
drivers or customers, so that I improve their experience.

1. CEAP SHALL check whether the data holds a person key and a contact
   column before it proposes an ask.
2. With no person key, CEAP SHALL say what is not possible (follow one
   person, send a personal message, measure one person's change) and
   SHALL offer the actions that need no key: published guidance by zone
   and hour, operator app messages by zone and hour, and driver-side
   where-to-wait lists.
3. With a person key, CEAP SHALL offer a personal ask through the
   existing Ask action, with a holdout.

## Requirement 9: Guidance as a pipeline action

**User story:** As an operator, I want CEAP to run a "busy here now"
guidance action and measure it, so that I know whether it helps.

1. Guidance SHALL be a program with a schedule, a target (zones and
   hours), a message, a held-out share of zones and a metric (rides,
   wait proxy, speed).
2. The held-out zones SHALL be chosen at random within matched pairs
   by volume, and SHALL stay fixed for the whole test.
3. CEAP SHALL report the effect against the held-out zones with a 95%
   interval after the stated duration, labelled *proven by test*.
4. CEAP SHALL warn before the start when the goal makes guidance a bad
   idea: "avoid these hours" moves rides away, so revenue falls when
   the goal is revenue and the shifted rides do not return.
5. The program SHALL stop itself when the effect on the goal metric is
   below zero at the 95% bound at the half-way read.

## Requirement 10: Defects on the owner's screenshots

**User story:** As a data owner, I want the pages to stop contradicting
themselves, so that I trust them.

1. Milestone 46 SHALL fix these defects: the counts-only Summary, data
   errors as insights, the congestion surcharge fact, field starts
   flagged as fills, data requests as the only actions, and a model
   that scores 2,632,534 alerts with no action.
2. Milestone 46 SHALL show "No owner set" in place of the seeded
   organization name when the family has no owner unit.
3. The fix round fixes these, and milestone 46 SHALL NOT build them:
   the 0% label count, the learning strip contradiction, drivers that
   follow from the label definition (`fare_amount`), the Bank and Shop
   pack offer on taxi, and the unexplained "1 need you" badge.

## Requirement 11: Every model ends in an action

**User story:** As a data owner, I want a scored model to drive an
action or to say why it does not, so that a score is never a dead end.

1. A champion model SHALL link to at least one action that uses its
   scores, or SHALL say "no action uses these scores" with the reason.
2. An alert count SHALL show the alert budget it came from and the
   action it feeds.
3. A model whose AUC is under 0.65 SHALL be labelled "weak: use for
   ranking only" on its card and in its action.

## Requirement 12: Limits

1. Milestone 46 SHALL NOT claim a cause from correlation anywhere.
2. Milestone 46 SHALL NOT send raw rows to a language model.
3. Milestone 46 SHALL NOT add a domain pack for taxi data. Taxi works
   through the trip shape.
4. The cube and the story SHALL cost at most 0.50 USD per family
   version, and the question engine at most 1 USD per run, both gated.
