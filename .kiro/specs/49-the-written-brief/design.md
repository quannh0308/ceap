# Design: The written brief

## Overview

Milestone 49 puts a short written verdict at the top of the Summary.
Code picks the facts CEAP already stored, writes every number, and asks
Bedrock only for the words that link the numbers. Three live readers
add what CEAP built, what runs on its own and what it costs. A domain
step names what the data is in the world, and a cited playbook brings
in what businesses of that kind often do, checked against the data
before the brief says it.

```text
understanding run ends (checks, cube, understand-with-models)
   -> RefreshHome
        1. domain step: Bedrock picks a domain from the playbook list,
           code checks its signals and finds the place
        2. practice checks: typed plans (47) and 46b answers, per version
        3. composer: pick facts -> slots -> Bedrock linking words
           -> checks -> store WRITEUP#<family> VERSION#<n>
        4. knowledge entries: practice and brief kinds (47)
GET /families/{id}/written-brief
   -> stored Analysed, Learnt, Suggests
   +  live Built (built reader), Runs (flows reader), Cost (ledger)
   -> Summary: CEAP's brief, then the evidence
```

The trust rule does not change. Bedrock proposes and words. Code
counts. A number on screen comes from SQL, a stored model output or an
AWS read.

## What CEAP has today

### Checked in code (develop 4ad98232)

| Area | Where | What it does |
|---|---|---|
| Summary | `web/src/pages/data/Summary.tsx` | Title, home sentence, headline tiles, Suggested actions, Data quality, `StoryCard`, `FindingsCard`, `StandsOut`, `LoadTimes`, `UnderstoodPanel`, `CanAnswer`, `PackCard`, What CEAP learned |
| Word budget | `web/src/pages/data/summaryBudget.test.tsx` | Visible-text rules; `PRE_48_WORDS` 792 for nyc_yellow |
| Owner's brief | `web/src/pages/data/Brief.tsx`, `understand/brief` | The owner writes claims; CEAP checks them |
| Analyst brief | `understand/analyst/brief.go` | The text spec 48 gives Bedrock to propose ideas |
| Story | `understand/story`, `understand/cube/trip.go` | 46a statements with SQL, denominator and chart |
| Asked questions | `GET /datasets/{id}/asked` | 46b answers with `numbers`, `method`, `limits`, `slots`; `cannot` lines; `role`, `shape` |
| Roles | `understand/cube/roles.go:35` | Three roles per shape with their levers (`set_price`, `move`, `place`, `keep`, `offer`, `block`, `review`, `fix`, `watch`, `forecast`) |
| Findings | `GET /families/{id}/findings`, `understand/findings` | 48 finder outputs with judge, bar and chip |
| Knowledge | `platform/kb`, `understand/askceap` | 47 entries on S3 Vectors; index item `KB#<dataset>` |
| Number phrases | `understand/cube/phrase.go` `CheckPhrase`; 47 placeholders | Refuses a number outside the answer's numbers |
| Flows | `models/pipeline/flows.go`, `flows_read.go` | Spec 45 flows with triggers, last and next run, cost per run and month; `FlowUnderstand` template at `flows.go:193` |
| Picture | `models/pipeline/understood.go` | Lanes with engineer names and run lines |
| Costs | `platform/gate/gate.go:69` `Actual{USD, DPUSeconds}`; `platform/athenarun/run.go:40` `Scanned`; `platform/api/freeask_deps.go:228` | Each spender knows its cost; nobody sums it per dataset and day |
| Spend | `platform/store/spend.go` | Per-program API spend per day, TTL 8 days |
| Actions | `act/program/values.go:4` | Kinds `ask`, `auto_fill`, `enrich`, `fix`, `hold`, `route`, `hand_off`, `guidance` |
| Fee policy | `platform/api/policies.go` (48g.1) | `PUT /families/{id}/policies/peak-fee`; fee words refused without it |

### Checked on dev 945304529654 (2026-12-19, 20:45 to 21:15 UTC)

- The nyc_yellow family has one table (`nyc_yellow`, role events,
  962,681,221 rows, version 2). The picture joins 5 outside tables:
  `fhv_trips`, `taxi_zone_neighbours`, `taxi_zones`, `us_holidays`,
  `weather_central_park`.
- S3 Tables (`ceap-dev-tables`, namespace `ceap`): 171 tables, 11 with
  the prefix `ds_nyc_yellow`. Sizes of current snapshots from `$files`:
  rides 24.77 GB in 144 files, features 9.10 GB, scores 3.55 GB, cube
  0.19 GB, profiles 0.1 MB; one Athena query, 3.3 s, 0.0 GB scanned.
- DynamoDB: `ceap-dev-state` (10,441 items, 10.0 MB, on demand) and
  `ceap-dev-state-m41acopy` (a copy left by milestone 41, 2,329 items);
  `ceap-dev-app-log-connector-keys` (one app). 804 state items name
  nyc_yellow.
- Weekday fare by hour on the cube (`grain = 'hour_day'`, version 2,
  0.012 GB): fare per mile 4.63 USD at 9:00 and 3.22 USD at 5:00, fare
  per minute 0.81 USD and 1.34 USD, speed 10.5 and 25.0 mph. The cube's
  `sums` hold `trip_distance`, `fare_amount`, `tip_amount`, `_duration`
  and `_fpm`; the `extra` amount is not summed.
- Schedules: `ceap-dev-brain-weekly` `cron(0 3 ? * MON *)`,
  `ceap-dev-catch-up-daily` `cron(0 4 * * ? *)`,
  `ceap-dev-understand-hourly` `rate(1 hour)`, all ENABLED.
- `ceap-dev-understand-with-models` ran `fixB-nyc-1` from 20:05:35Z to
  20:19:34Z, SUCCEEDED. The flows reader did not list it.
- Glue runs that name nyc_yellow, 14 days: 29.16 USD (cube 11.71, brain
  10.34, ingest 2.13, profiles 1.14, anomaly 0.89, profile 0.89, checks
  0.63, the four finders 1.34, hypotheses 0.08). Computed as execution
  seconds times capacity at 0.44 USD a DPU-hour, so Flex runs are
  overstated by up to 34%. This is an estimate.

### The world, read on 2026-12-19

- NYC TLC, [Taxi fare](https://www.nyc.gov/site/tlc/passengers/taxi-fare.page):
  "Plus 70 cents per 1/5 mile when traveling above 12mph or per 60
  seconds in slow traffic or when the vehicle is stopped." and "Plus
  $2.50 rush hour surcharge from 4pm to 8pm on weekdays, excluding
  holidays." Today's rate, not the 2011-2016 one: the data's `extra`
  holds 1.0 on 140,999,527 rides and 0.5 on 329,888,937.
- Uber, [How surge pricing works](https://www.uber.com/us/en/drive/driver-app/how-surge-works/):
  "Bad weather, rush hour, and special events, for instance, may cause
  unusually large numbers of people to want to request a ride" and
  "prices may increase to help ensure that those who need a ride can
  get one."

## Designs compared

### Where the practices come from

| | A. Curated files in the repo (preferred) | B. Bedrock knowledge base with web sources | C. Bedrock alone |
|---|---|---|---|
| What it is | One YAML file per domain under `playbook/`, each practice with URL, read date, quoted line, lever, checks | A Bedrock knowledge base with the web crawler data source over seed URLs; Bedrock writes practices from passages | Bedrock names practices from its own training |
| Citation | Exact quote, checked by a link test | Passage link, no fixed quote; pages change | None |
| Wrong practice risk | Low: a person reviews each file change | Medium: retrieval can return an unrelated page | High: confident and uncited |
| Checks on the data | Typed plans in the file, reviewed | Must be written by the model at run time | Same as B |
| Cost | 0; link test monthly | Crawl and index (about 1-3 USD a month per domain) and a vector store | Tokens only |
| Effort (days) | 5.5-8 for 6 domains | 9-13 | 2-3, but fails Requirement 7.1 |
| Coverage | Only domains someone wrote | Wider, as wide as the seeds | Any domain |

Verdict: A. It is the only design that meets "cited" and "checked
against the data" with a person in the loop, at no running cost. B can
come later as a helper that drafts a playbook change for a person to
review (Requirement 7.8); it never writes to the brief directly. C is
used only to pick the domain from a closed list.

### Where the daily cost comes from

| | A. CEAP's own ledger, priced (preferred) | B. Cost Explorer with tags | C. Both, ledger shown, Cost Explorer as a monthly check |
|---|---|---|---|
| Per dataset | Yes: each writer names the family | No: Glue jobs, the state table and the Lambda are shared, and a Glue job run cannot carry its own tag | Ledger per dataset; Cost Explorer per stage |
| Fresh | Same day | 24-48 hours late | Same day |
| Accuracy | Glue within 5% (DPU-seconds at the run's class rate), Athena within 1% (bytes), Bedrock within 10% (list price), storage within 10% (current snapshot only) | Exact for the stage bill | As A, with the gap shown |
| Leaves out | Lambda, Step Functions, DynamoDB, CloudWatch, transfer | Nothing | Shown as the gap |
| Cost | 0 | 0.01 USD a request | 0.01 USD a month per stage |

Verdict: C, with A on the page. The Summary shows the ledger,
labelled an estimate, and names what it leaves out. The monthly Cost
Explorer check tells how much of the bill the ledger explains. It needs
the cost allocation tag `ceap:stage`, which the account owner turns on
once in Billing; until then the check says it is off.

### Stored text or live text

| | A. Stored for the slow sections, live for the fast ones (preferred) | B. All stored | C. All live |
|---|---|---|---|
| Analysed, Learnt, Suggests | Stored per version; Bedrock once per rebuild | Stored | Bedrock on each page load |
| Built, Runs, Cost | Code templates on live reads, 60 s cache | Stale between rebuilds (next run, today's cost) | Live |
| Bedrock calls | 1-2 per rebuild | 1-2 per rebuild | 1 per page view |

Verdict: A. The sections that change by the hour need no model, and
the sections that need words change only with the data.

### Names

The page already has "Brief" for the owner's own text, and spec 48 has
an analyst brief. The new text is "CEAP's brief" on screen, `writeup`
in code and `written-brief` in the API. The owner's page becomes "Your
notes" in the menu (Requirement 10.6). A third code package named
`brief` would make every grep ambiguous.

## The composer

### Facts

A fact is one record the composer may cite:

```go
type Fact struct {
    ID       string            // "story.volume", "asked.peak_fee_extra", "finding.forecast"
    Kind     string            // story, answer, finding, model, practice, action
    Section  string            // learnt, suggests, analysed
    Metric   string            // rides, speed, fare_per_mile, fraud_rate, warn_share, ...
    Slots    map[string]Slot   // named numbers with unit and noun
    Required []string          // slots the sentence must use
    Strength string            // observed, model_checked, estimated_from_change, proven_by_test, industry_practice
    ReadAs   string            // the 47 read-as line or the 46b formula
    Link     string            // evidence page
    Score    float64
}
type Slot struct { Value float64; Unit, Noun, Phrase string } // Phrase written by code
```

Sources, per family and version:

| Source | Becomes | Strength |
|---|---|---|
| 46a story statements (`STORY#`) | learnt facts, one per statement | observed |
| 46b answers (`ASKED#`), with `numbers` | learnt facts; `cannot` lines become honesty lines | as stored |
| 48 findings with `judge.passed` | learnt facts | model checked |
| 44c champion models | learnt facts, with "weak: ranking only" under AUC 0.65 | model checked |
| Practice checks (below) | learnt and suggests facts | as checked, or industry practice |
| 46d and 48g business actions | suggests facts | as stored |
| Family tables, outside sources, domain | analysed facts | observed |

### Picking

- **Analysed** always holds the family fact and the domain fact.
- **Learnt** takes 3 facts. Score = 46b rank weight (1 for rank 1,
  falling by 0.1 a rank) + 0.5 for a judged model finding + 0.5 for a
  practice check that changed the practice state + 0.3 when the fact's
  metric is in the role's goal + effect size in [0, 0.5]. Rules: at
  most one fact per metric; at most one fact per source record;
  a fact the Summary's evidence already leads with is still allowed,
  and the evidence then hides it (Requirement 10.3); a skip line only
  when fewer than 3 facts exist.
- **Suggests** takes 3 actions, ranked by Requirement 8.6.
- **Honesty**: the first stored `cannot` line of the shape is kept in
  the Analysed fold.

### Linking words

The composer sends Bedrock (Claude Haiku 4.5 inference profile, wired
in spec 47) one JSON request per rebuild:

```json
{
  "family": "NYC Yellow", "rowNoun": "taxi rides", "role": "operator",
  "sections": [
    {"id": "learnt", "maxWords": 26, "facts": [
      {"id": "f1", "kind": "answer", "metric": "speed",
       "text": "weekday trip speed {f1.speed_9} at 9:00 against {f1.speed_5} at 5:00",
       "required": ["f1.speed_9", "f1.speed_5"]}
    ]}
  ],
  "rules": ["no digits", "use every required placeholder once", "no cause words", "plain words, one sentence per fact"]
}
```

The reply is `{"learnt": [{"facts": ["f1"], "text": "Rush hours are
slow: weekday trips move at {f1.speed_9} at 9:00 against {f1.speed_5}
at 5:00."}]}`. Hours such as 9:00 are slot phrases too; the digits in
the example above are rendered from slots `f1.hour_slow` and
`f1.hour_fast`.

Checks, in order (Requirement 2.4): digits outside placeholders;
unknown or repeated placeholders; required slots; ids (a word with `_`,
a `ds_` prefix, a known column name); cause words below *proven by
test*; fee words in rider-facing text without a fee policy; section
word budget; `personal.FindInText`. One repair call names the failed
checks. A second failure uses the section's code template, which
writes the fact's stored text as it is. The stored record keeps both
texts and the check results.

### Section templates (no model)

- Built: "CEAP built {tables} tables in S3 Tables ({gb} GB),
  {finders} model finders, {models} {model noun} and {entries}
  knowledge entries."
- Runs: "Runs on its own {trigger words, at most 3, next first}
  ({next run})."
- Cost: "Costs about {quiet} a quiet day; {avg14} a day over the last
  14 days (estimates)."

### Store

`WRITEUP#<family>` / `VERSION#<n>` in the state table: sections with
text, facts with slots and links, the model id, tokens, cost, the check
results and `writtenAt`. At most 40 KB. The newest item also sits at
`WRITEUP#<family>` / `LATEST`.

### API

`GET /families/{id}/written-brief?version=<n>` returns:

```json
{
  "id": "nyc_yellow", "version": 2, "writtenAt": "2026-12-19T21:05:00Z",
  "analysed": {"text": "...", "domain": {"id": "city_taxi", "place": "New York", "strength": "model_checked", "changeable": true}, "honesty": "No rider id: CEAP cannot follow a rider across trips."},
  "learnt": [{"text": "...", "strength": "observed", "readAs": "...", "link": "#story"}],
  "built": {"text": "...", "items": [{"purpose": "summary cube", "store": "S3 Tables", "size": "0.19 GB", "engineer": "ds_nyc_yellow__cube"}]},
  "runs": {"text": "...", "items": [{"trigger": "Every Monday 03:00 UTC", "services": ["Glue", "Step Functions"], "last": "...", "next": "..."}]},
  "cost": {"text": "...", "quietDayUsd": 0.37, "avg14Usd": 2.08, "byService": {}, "notCounted": ["Lambda", "Step Functions", "DynamoDB", "CloudWatch", "data transfer"], "source": "glue_job_runs"},
  "suggests": [{"text": "...", "actionId": "pp-ab3bfbb2b9e5a8e7", "kind": "guidance", "who": "you, through your app's push route", "state": null, "source": null}],
  "stale": false
}
```

`PUT /families/{id}/domain` with `{"domain": "city_taxi" | "other"}`
sets the owner's choice and starts a rebuild.

## The built reader

`understand/built` reads, for each dataset of the family and each
accepted outside source:

1. S3 Tables `ListTables` on the stage's table bucket, namespace
   `ceap`, prefix `ds_<dataset>`; the personal catalog for personal
   tables, named only by count.
2. Sizes: once a day, from the hourly understanding Lambda, one Athena
   query over `"<table>$files"` for the family's tables, a `UNION ALL`
   of `count(*)` and `sum(file_size_in_bytes)`. Stored at
   `BUILT#<family>` / `SIZES`. Measured on dev: 5 tables, 3.3 s, 0.0
   GB.
3. Purposes from a suffix map in Go (Requirement 3.3), with a test that
   walks the table names the jobs write (`infra/lib/lake-tables.ts`,
   `jobs/src/ceap_jobs/*`) and fails on an unknown suffix.
4. State records: the counts by purpose come from the readers that
   own each record kind (answers and asks from the 47 ask index, model
   runs from `MODELRUN#<dataset>`, checks from `FINDING#<dataset>`,
   model pages, programs). No scan of the whole table at page time.
5. Knowledge entries from `KB#<dataset>` / `INDEX`.
6. Models and finders from the registry and `GET /families/{id}/
   findings`.
7. Jobs, machines and schedules from the flows reader's engineer
   names.

The DynamoDB line names one table and its purpose: "CEAP's state
table (DynamoDB) holds 804 records for this data: questions, answers,
model runs, checks and pages."

## What runs on its own

`understand/writeup/runs.go` reads `pipeline.ReadFlows` and keeps flows
whose triggers include a schedule, an event or a new version. The
service words map from the engineer service (`stepfunctions` to "Step
Functions", `glue` to "Glue", `lambda` to "Lambda", `bedrock` to
"Bedrock", `s3vectors` to "S3 Vectors"). The understand flow gets
"Bedrock" from its Analyst step.

Fix in the flows reader: bind `FlowUnderstand` for every family with a
cube in its newest version, with the rules `cube-ready` and
`catch-up-daily`, and read its last run from the executions of
`ceap-dev-understand-with-models` whose name or input names the
family. A test fails when a family with a cube has no understand flow.

## The cost ledger

```text
COST#<family> / DAY#2026-12-19
  glueDpuSeconds, glueUsd, athenaBytes, athenaUsd,
  bedrockIn, bedrockOut, bedrockUsd, storageGb, storageUsd,
  writers: {gate: n, athena: n, bedrock: n, sizes: 1}
COST#_stage / DAY#...   spend that names no family
```

- Writers add with one `UpdateItem ADD`, the same pattern as
  `store.Spend.AddSpend`. TTL 400 days.
- Prices: `stage-config.ts` gains `prices` (Glue standard 0.44 and Flex
  0.29 USD a DPU-hour, Athena 5 USD a TB, S3 Tables 0.0265 USD a
  GB-month, Bedrock per model id and token kind). The Go side reads
  them from the environment. A test lists every model id in
  `stage-config.ts` and fails on one with no price.
- Quiet day = sum over scheduled flows of `cost.perMonthUsd / 30.4` +
  storage per day. For nyc_yellow: relearn 10.34 / 30.4 = 0.34 USD,
  storage 37.6 GB times 0.0265 / 30.4 = 0.03 USD, total 0.37 USD.
- 14-day average = ledger days / 14; before 14 ledger days, Glue job
  runs that name the family (the method of the check above), labelled
  "Glue only, from job runs".
- Monthly check: a Lambda on the 2nd of each month calls Cost Explorer
  `GetCostAndUsage` for the stage tag and stores the ratio at
  `COST#_stage` / `MONTH#<yyyy-mm>`.

## The domain step

1. Inputs: shape, roles, column meanings, the story's shape line, the
   accepted outside sources and up to 20 top values of their name
   columns (zone and borough names are public lookup values, not
   personal), the pack.
2. Bedrock (Sonnet 4.6, spec 47 profile) gets the playbook's domain
   list with each domain's one-line description and returns
   `{"domain": "city_taxi", "columns": ["tpep_pickup_datetime",
   "pu_location_id", "fare_amount", "trip_distance"], "why": "..."}`.
3. Code checks the domain's `signals` against the 44b roles. A domain
   whose signals fail becomes `other`, with the reason stored.
4. Place: from the outside lookup's place column (a borough set that
   matches the New York list gives "New York"), else none. The place
   picks the price setter entry in the playbook.
5. The owner's choice (`PUT /families/{id}/domain`) wins over the
   model and is kept across versions.

## The playbook

Files: `playbook/<domain>.yaml`, embedded with `go:embed`. Domains for
this milestone: `city_taxi`, `card_payments`, `mobile_money`,
`telecom_subscribers`, `system_logs`, `online_shop`. Each file is
small; a schema test checks every field.

```yaml
domain: city_taxi
title: city taxi trips
describe: Trips of licensed cabs in a city, with pickup time, place and a metered fare.
signals:
  shape: trip
  roles: [event_time, pickup_place, fare, distance]
price_setters:
  - place: New York
    who: regulator
    name: NYC Taxi and Limousine Commission
    source:
      url: https://www.nyc.gov/site/tlc/passengers/taxi-fare.page
      read: 2026-12-19
      quote: "Plus $2.50 rush hour surcharge from 4pm to 8pm on weekdays, excluding holidays."
practices:
  - id: peak_pricing
    title: Charge more in the busiest hours
    says: Ride-hailing apps raise prices when more people ask for rides than there are cars, by area and in real time.
    lever: set_price
    action: price_test
    sources:
      - url: https://www.uber.com/us/en/drive/driver-app/how-surge-works/
        read: 2026-12-19
        quote: "prices may increase to help ensure that those who need a ride can get one"
    checks:
      - id: price_by_hour
        plan: {grain: hour_day, filters: [{column: day_type, op: "=", value: weekday}],
               groups: [hour], measures: [fare_per_mile, fare_per_minute, speed]}
        agrees_when: fare_per_minute rises at the busiest hours
        in_force_when: never
      - id: peak_charge
        question: peak_fee_extra
        in_force_when: in_force months equal months
      - id: past_price_change
        question: change_fare_per_mile_*
        against_when: no ride change outside the noise band
  - id: rider_alerts
    title: Tell riders when and where rides are slow
    says: Cities and apps warn riders of slow streets and hours before they travel.
    lever: move
    action: guidance
    sources: []   # 49d.2 finds and quotes a source; the link test fails until then
    checks:
      - id: slow_hours
        question: hour_speed
  - id: rate_your_ride
    title: Ask riders to rate the trip
    says: Ride services ask each rider to rate the trip after it ends.
    lever: ask
    action: ask_by_place
    sources: []
    checks: []
```

`fare_per_minute` and `speed` are measures of the 47 plan grammar for
trip cubes (`_duration`, `fare_amount`, `trip_distance` sums exist on
every grain). The state rules are code, in `understand/domain/
state.go`, keyed by the check fields (`agrees_when`, `in_force_when`,
`against_when`), each a small named rule with a test, never free text
that code parses.

The other files hold, for example:

- `card_payments`: step-up checks for online payments (3-D Secure,
  source EMVCo); velocity limits per card. Check: fraud rate by chip
  use (46b answer).
- `mobile_money`: hold transfers that are emptied at once by a cash-out.
  Check: fraud rate by type (46b answer).
- `telecom_subscribers`: a retention offer before the contract end.
  Check: complaints per subscriber before churn, when a churn label
  exists.
- `system_logs`: alert on the error budget of a service level, not on
  single lines (Google SRE workbook, "Alerting on SLOs"). Check: WARN
  share by template (46b answer).
- `online_shop`: ask for a review after delivery. Check: the 44c
  review-writer model.

## Actions

### Ask by place and hour

`act/program/ask_place.go` adds mode `place_hour` to the `ask` kind:
arguments `zones`, `hours`, `message`; audience counted from the 48
forecast as expected rides; matched held-out zone-hours with the 46d
pair code; delivery by the route executor; result read from the route's
callback as answers per 1,000 expected rides. `understand/cube/
roles.go` gains the lever `ask` (`ActAsk`), held by the trip operator,
the snapshot retention lead and the transaction product owner, so a
practice that asks customers ranks for the role that can send it. The
arbiter rule at
`act/arbiter/budget.go:205` gains `ask` with mode `place_hour` among
the kinds that need no person key. The message must pass the fee-word
check.

### Rush-hour warning

The 48g peak push, unchanged. The brief reads its replay numbers.

### Price test

`act/program/price_test.go`: kind `price_test`, with arguments `zones`,
`hours`, `change` (a fee policy id), `pairs`, `power`. Two modes:

| Mode | When | What CEAP does |
|---|---|---|
| `route` | the owner's role holds `set_price`, a fee policy exists and a pricing route is connected | sends the test plan to the route after Accept; reads rides per zone-hour in treated and held-out pairs from new versions |
| `letter` | the price setter is a regulator or another party | writes a letter with the plan, the pairs, the power check and the evidence; the owner sends it; CEAP runs nothing |

A price test with no fee policy cannot be accepted. Its card shows the
past evidence with strength labels and "Effect unknown until the test
reads it." For NYC Yellow the mode is `letter` to the NYC Taxi and
Limousine Commission. The existing `set_price` route action "Ask the
regulator to test a peak-hour fee" becomes this action.

## The Summary

```text
NYC Yellow
CEAP's brief            (Analysed, Learnt 3, Built, Runs, Cost, Suggests 3)
Data quality            (issues, and "CEAP can fix this" chores)
The evidence            (data story, what the models found, what stands out)
What CEAP understood    (drawings app picture)
What your data can answer
Pack card
```

Kept: Data quality, the story, the findings, what stands out, the
picture, can answer, the pack card. Changed: Suggested actions becomes
the Suggests section; chores move to Data quality; Load times move to
the Cost fold. Dropped: headline tiles and What CEAP learned.

At 390 px the brief is one column; each section title is a bold run-in
word ("Built", "Runs on its own", "Costs") so the section needs no
heading line.

## Examples, from dev on 2026-12-19

Numbers are real reads of dev data, version noted. The text is what
the templates and linking words would write; the model may word it
differently within the checks.

### nyc_yellow (version 2, 215 visible words)

> **CEAP's brief**
>
> CEAP analysed NYC Yellow: 962,681,221 taxi rides, 2011 to 2016,
> joined with zones, weather, holidays and for-hire trips. It reads
> this as New York city taxi trips, and you as the operator.
>
> **CEAP learnt**
> 1. Rush hours are slow: weekday trips move at 10.5 mph at 9:00
>    against 25.0 mph at 5:00.
> 2. Rides fell 25.9% from 2011 to 2016. For-hire cars took 50.2% of
>    pickups in 2016, up from 30.3% in 2015.
> 3. Rush hour already costs riders more: the regulator's extra charge
>    applies on weekdays 16:00 to 19:59 in all 72 months.
>
> **Built** 11 tables in S3 Tables (37.6 GB), 4 model finders, 1 tip
> model and 87 knowledge entries. *More*
>
> **Runs on its own** after each new version, daily at 04:00 UTC and
> Mondays at 03:00 UTC (next 21 Dec). *More*
>
> **Costs** about 0.37 USD a quiet day; 2.08 USD a day over the last
> 14 days (estimates). *More*
>
> **CEAP suggests**
> 1. Warn riders before forecast peaks through your app, with 6 zones
>    held out. *See the plan*
> 2. Ask riders in the busiest zones and hours to rate their ride.
>    Needs a contact route.
> 3. Send the regulator a priced rush-hour test: the fare is not yours
>    to set. `Already in force`
>
> Version 2, written 19 Dec 21:05 UTC.

Folds:

- Learnt 3, read as: "Peak pricing (industry practice: ride-hailing
  apps raise prices when demand outruns cars, source Uber). Your data:
  fare per mile is 4.63 USD at 9:00 and 3.22 USD at 5:00, but fare per
  minute is 0.81 USD and 1.34 USD, because the meter charges by the
  minute in slow traffic (source NYC TLC). The extra is above 0 on
  weekday rides 16:00 to 19:59 in 72 of 72 months. The 2012 fare rise
  (fare per mile +18.1% in 2012-09) came with rides -3.7% against a
  year earlier, inside the -10.2% to +8.4% noise band, so no change in
  rides larger than 10.2% was found (estimated from a change)."
- Built: the rides as loaded 24.77 GB; tip model features 9.10 GB and
  scores 3.55 GB; summary cube 0.19 GB; profiles; a sample; forecast,
  groups, unusual zones, what changed; ideas checked. The forecast beat
  its baseline by 23.2% in backtests; the tip model scores AUC 0.58
  (weak: ranking only). 87 knowledge entries for Ask CEAP. CEAP's state
  table (DynamoDB) holds 804 records for this data.
- Runs: "After each new version: load, check, cube, model finders and
  the Bedrock analyst (Glue, Step Functions, Bedrock), last 19 Dec
  20:19 UTC. Every day 04:00 UTC: catch-up of versions not read yet.
  Every Monday 03:00 UTC: relearn the tip model, 3.27 USD a run, last
  18 Dec, next 21 Dec."
- Cost: quiet day 0.34 USD relearn and 0.03 USD storage; 14 days of
  Glue 29.16 USD (cube 11.71, brain 10.34, other 7.11), from job runs.
  Not counted: Lambda, Step Functions, DynamoDB, CloudWatch, transfer.
- Honesty: "No rider id: CEAP cannot follow a rider across trips. No
  request data: CEAP cannot see wait times or rides nobody took."

### card_history (version 8, family Card)

> CEAP analysed Card: 24,937,300 card payments and 15,500 card
> episodes, 1994 to 2020. It reads this as card payments, and you as
> the risk lead. **Learnt** 1. Online payments are fraud 2.31% of the
> time, against 0.18% for swipes. 2. 7 of 6,139 cards look unusual; 4
> of them hold fraud rows. 3. Payments rose 364.7% from Dec 1999.
> **Suggests** 1. Add a step-up check for online payments, with 50% of
> cards held out. `Your data agrees`

### paysim_full (version 7)

> CEAP analysed PaySim Full: 6,362,620 mobile money transactions over
> 31 days, 8,213 marked fraud (0.1%). **Learnt** 1. Transfers are fraud
> 0.77% of the time and cash-outs 0.18%; the other types never. 2. The
> fraud model scores AUC 1.00 on held-out rows: too good to trust
> before a leak check. 3. No forecast: 4 weeks of data, a forecast
> needs 8. **Suggests** 1. Hold transfers that a cash-out empties at
> once. `Your data agrees`

The AUC line uses the model's stored limits; a new composer rule adds
"too good to trust before a leak check" at AUC 0.99 or more, and the
proof checks that the leak check exists on the model page.

### telco family (Telco)

> CEAP analysed Telco: 5,000 subscribers with 200,000 sessions, 1,273
> complaints and 59,572 network log lines, Jul 2022 to Dec 2025.
> **Learnt** 1. 55 unusual hours in the network log; the largest: WARN
> at 00:00 on 1 Jan 2025, 13 against 2.5 expected. 2. WARN lines are
> 33.1% of network lines, and template t1 holds 98.1% of them.
> **Suggests** 1. A retention offer before the contract ends.
> `Industry practice, not from your data`

The main table is the subscribers (Requirement 9.5).

### hdfs_1b (version 1)

> CEAP analysed Hdfs 1b: 1,005,806,610 log lines, Nov 2008 to Feb
> 2009, 9 copies of one 10.6-day window. **Learnt** 1. Template t15
> holds 98.2% of WARN lines. 2. WARN lines peak at 13:00, 70.4% of that
> hour's lines. **Suggests** 1. Alert on a service level's error budget,
> not on single lines. `Industry practice, not from your data`

## Correctness properties

1. Every digit in a stored brief comes from a slot phrase (checked by
   re-rendering the text from its slots and comparing).
2. A brief never names a table or column id outside the engineer view.
3. A practice in the brief always has a state chip and a source.
4. A suggestion that pulls `set_price` always names the price setter,
   and never reaches riders.
5. The brief for version n never cites a fact of version n+1 or n-1.
6. The visible word count stays under the budget for the five proof
   families at 1280 and 390 px.

## Risks

- **The linking words fail often.** Then most sections fall back to
  stored text, which reads as a list. Measure the fallback rate in the
  proof; if above 30%, add one example per section to the prompt.
- **Playbook sources move or vanish.** The monthly link check finds it;
  the practice then shows "source not found on <date>" and drops to
  the bottom of Suggests.
- **A domain looks right and is wrong** (for example for-hire data read
  as city taxi). The signals check and the owner's change line limit
  it; the domain fact carries its strength.
- **Cost looks too exact.** Every figure says "estimate" and the fold
  names what it leaves out.
- **Fix round B changes the flows reader and the Summary** at the same
  time. The integrator rebases lane F on develop before it starts.

## Files

| Area | New or changed files |
|---|---|
| Composer | new `services/internal/understand/writeup/*` (facts.go, pick.go, words.go, check.go, templates.go, store.go, runs.go, cost.go) |
| Built | new `services/internal/understand/built/*` |
| Cost ledger | new `platform/store/costledger.go`; writers in `platform/gate/gate.go`, `platform/athenarun/run.go`, `platform/llm/bedrock.go`, `understand/askceap`, `understand/analyst` |
| Domain and playbook | new `playbook/*.yaml`, `playbook/embed.go`; new `services/internal/understand/domain/*` |
| Knowledge | `platform/kb` builder: kinds `practice` and `brief` |
| Actions | new `act/program/ask_place.go`, `act/program/price_test.go`; `understand/cube/roles.go` (lever `ask`); `act/program/values.go`, `act/arbiter/budget.go`, `platform/api/model_actions.go` |
| Flows | `models/pipeline/flows.go` binding for `FlowUnderstand`, `testdata/bindings.json` |
| API | `api/openapi.yaml`: `GET /families/{id}/written-brief`, `PUT /families/{id}/domain`; generated server, client and web schema |
| Infra | `infra/lib/stage-config.ts` prices; `infra/lib/control-stack.ts` env, IAM for `s3tables:ListTables`, `ce:GetCostAndUsage`, the monthly rule |
| Web | new `web/src/pages/data/WrittenBrief.tsx`; `Summary.tsx`, `DataHomeLayout.tsx` (menu name), `summaryBudget.test.tsx` |
