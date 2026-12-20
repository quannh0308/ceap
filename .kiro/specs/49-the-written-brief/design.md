# Design: The written brief

## Overview

Milestone 49 puts a short written verdict at the top of the Summary.
Code picks the facts CEAP already stored, writes every number and every
direction, and asks Bedrock only for the words that link them. Two
snapshots, written by the hourly understanding Lambda, add what CEAP
built and what runs on its own; a cost ledger adds what it costs. A
domain step names what the data is in the world, and a cited playbook
brings in what businesses of that kind often do, checked against the
data before the brief says it.

```text
understanding run ends (checks machine, understand-with-models)
   -> Refresh state -> refreshHome(family)
        1. domain step: not recognised when meanings are empty; else
           Bedrock picks from the playbook list, code checks the cube
           plan fields and finds the place
        2. practice checks: 47 typed plans (with derived measures) and
           46b answers, per family state
        3. composer: pick facts -> slot phrases (code) -> Bedrock
           linking words -> checks on the rendered text
           -> store WRITEUP#<family> / STATE#<main version>.<hash>
        4. knowledge entries: kind practice (47)
hourly understanding Lambda
   -> BUILT#<family> / SNAPSHOT (once a day: sizes, tables, counts)
   -> RUNS#<family> / SNAPSHOT (every hour: flows, last and next run)
   -> COST#<family> / DAY#... storage line (once a day)
GET /families/{id}/written-brief
   -> stored Analysed, Learnt, Suggests
   +  Built, Runs from the snapshots; Cost from the ledger
   -> Summary: CEAP's brief, then the evidence
```

The trust rule does not change. Bedrock proposes and words. Code
counts. A number or a direction on screen comes from SQL, a stored
model output or an AWS read.

## What CEAP has today

### Checked in code (develop 133aae5b)

| Area | Where | What it does |
|---|---|---|
| Summary | `web/src/pages/data/Summary.tsx` | `PageHeader` with the home sentence as subtitle (line 153), headline tiles, Suggested actions, Data quality, `StoryCard hide=` (159), `FindingsCard`, `StandsOut`, `LoadTimes`, `UnderstoodPanel`, `CanAnswer`, `PackCard`, What CEAP learned |
| Word budget | `web/src/pages/data/summaryBudget.test.tsx` | Visible-text rules (`words`, line 28); `PRE_48_WORDS` 792; `LANE_GUI_WORDS` 475 (line 82) |
| Owner's brief | `web/src/pages/data/Brief.tsx`, `understand/brief` | The owner writes claims; CEAP checks them |
| Analyst | `understand/analyst/brief.go`, `check.go:23` | The text spec 48 gives Bedrock; system principal `ceap-analyst` |
| Table roles | `understand/home/family.go:17-23` | `orders, lines, products, customers, reviews, events, other` (table roles, not column roles) |
| Cube plan | `understand/cube/plan.go:55-80` | Column parts `Time, End, Place, Type, Amount, Distance, Level, Source, Template, Tenure, Outcome, Card` |
| Story | `understand/story`, `understand/cube/trip.go` | 46a statements with SQL, denominator and chart |
| Asked questions | `GET /datasets/{id}/asked` | 46b answers with `numbers`, `method`, `limits`, `slots`; `cannot` lines |
| Roles | `understand/cube/roles.go:35` | Three roles per shape with their levers |
| Number checks | `understand/cube/phrase.go` | `checkText`: `Grounded`, `CheckClaims` (`claims.go:26`), `CheckWording`, `overClaim`, `doubleSign` (line 101); `keepWords` (line 105) |
| 47 plan grammar | `understand/askceap/model.go:60-80`, `check.go:246-302` | Measures `rows, clean_rows, outcome, card, cash, sum:<m>, mean:<m>, share:<a>/<b>, quantile:<m>:<q>`; `causeWords` (`ask.go:46`); `MinScanBytes` 10 MB (`ask.go:19`) |
| Flows | `models/pipeline/flows.go:193`, `flows_read.go:244` | `FlowUnderstand` binds `cube-ready` and `catch-up-daily`; `liveReaders()` has no understand reader |
| Understand machine | `infra/lib/understand-models.ts:362` | State `Refresh` calls the API with `refreshHome` |
| Glue cost | `services/cmd/api/limits.go:116` | `limitedGlue.Settle` prices `DPUSeconds`, returns early with no reservation; reached for every `ceap-<stage>-*` run end via `ceap-<stage>-glue-job-state` |
| Gate cost | `platform/gate/gate.go:166` | `recordActual` writes `Actual{USD}` with no DPU-seconds |
| Bedrock | `platform/llm/bedrock.go:37` `Converser`; 12 callers | `freeask_deps.go` (`modelTries = 3`), `business/wording.go`, `platform/agent`, `appkit/ragenrich` (also `InvokeModel` embeddings), `prove/memo`, `askceap`, `analyst`, `cube/phrase.go`, `brief/read.go`, `llm/guard.go`, `llm/drafter.go`, `business/roles.go` |
| Prices | `platform/org/limits.go:16-17`, `platform/api/freeask_wire.go:29`, `appkit/ragenrich/ragenrich.go:40` | Three tables; `priceOf` falls back to the Sonnet price |
| Models | `infra/lib/understanding.ts:11-13` | `ASK_MODEL` Sonnet 4.6, `WORDS_MODEL` Haiku 4.5, `EMBEDDING_MODEL` |
| Actions | `act/program/values.go:4`, `rules.go:28` | Kinds `ask, auto_fill, enrich, fix, hold, route, hand_off, guidance`; `kindsWithExecutor` |
| Fee policy | `platform/api/policies.go` (48g.1) | `PUT /families/{id}/policies/peak-fee`; fee words refused without it |
| Tags | `infra/bin`, `infra/lib` | None (`Tags.of` is not used) |

### Checked on dev 945304529654 (2026-12-19, 20:45 to 21:40 UTC)

- S3 Tables (`ceap-dev-tables`, namespace `ceap`): 171 tables. One
  Athena query over the `$files` tables of 71 family tables: 25 s,
  0.002 GB scanned.

  | Family | Main table | Tables | Size now | Landing S3 | KB entries | Glue, 14 days |
  |---|---|---|---|---|---|---|
  | NYC Yellow | nyc_yellow (962,681,221 rides, v2) | 11 | 37.6 GB | 25.1 GB | 87 | 29.16 USD |
  | Card | card_history (24,937,300 payments, v8) | 11 | 3.22 GB | 0.87 GB | 22 | 2.56 USD |
  | PaySim Full | paysim_full (6,362,620, v7) | 10 | 1.44 GB | 0.86 GB | 33 | 1.63 USD |
  | Telco | telco_subscribers (5,000, v1) | 18 | 0.013 GB | 0.02 GB | 54 | 1.28 USD |
  | Fin | fin_account (4,500, v2), expected | 13 | 0.011 GB | 0.02 GB | 65 | 2.43 USD |
  | Hdfs 1b | hdfs_1b (1,005,806,610 lines, v1) | 8 | 12.87 GB | 75.4 GB | 24 | 30.39 USD |

  Glue is execution time times capacity at 0.44 USD a DPU-hour, so
  Flex runs are overstated by up to 34%: an estimate.
- Tables that no `ds_` match catches: `brain_olist_orders_full_*` (6),
  `score_*` (6), `shadow_*` (4), `rollup_*` (5), `risk_*` (1),
  `status_olist_orders_full`, and stage tables (`actions`, `outcomes`,
  `gaps`, `profiles`, `results`, `personal_columns`, `features_*`,
  `grant_probe3`, `zgate*`). `ds_paysim` is a prefix of
  `ds_paysim_full` (both exist). `__sketch` is on 3 tables. The paysim
  features table has sub-tables `__features_sql`,
  `__fraud_check_features` and `__slotbase`.
- Retained snapshots: features `replace` added 9.00 GB and removed
  8.94 GB; scores keep 2 snapshots of 3.55 GB (Athena `$snapshots`).
- Weekday fare by hour on the nyc_yellow cube (grain `hour_day`,
  version 2, 0.012 GB): busiest hour by rides 19:00 (44,594,522 rides,
  4.24 USD a mile, 0.874 USD a minute, 12.4 mph); quietest 4:00
  (5,047,151 rides, 3.25 USD a mile, 1.268 USD a minute, 23.4 mph);
  9:00 4.63 USD a mile, 0.81 a minute, 10.5 mph; 5:00 3.22, 1.34, 25.0.
  The cube's `sums` hold `trip_distance`, `fare_amount`, `tip_amount`,
  `_duration` (seconds) and `_fpm`.
- `GET /families/nyc_yellow/flows` lists 7 flows and no "Understand
  with models", although `ceap-dev-understand-with-models` ran
  `fixB-nyc-1` from 20:05:35Z to 20:19:34Z.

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
| Checks on the data | 47 plans in the file, reviewed | Written by the model at run time | Same as B |
| Cost | 0; link test monthly | Crawl and index (about 1-3 USD a month per domain) and a vector store | Tokens only |
| Effort (days) | 5.5-8.25 for 6 domains | 9-13 | 2-3, but fails Requirement 7.1 |
| Coverage | Only domains someone wrote | Wider, as wide as the seeds | Any domain |

Verdict: A. It is the only design that meets "cited" and "checked
against the data" with a person in the loop, at no running cost. B can
come later as a helper that drafts a playbook change for a person to
review (Requirement 7.8); it never writes to the brief directly. C is
used only to pick the domain from a closed list, and only when the
columns have meanings.

### Where the daily cost comes from

| | A. CEAP's own ledger, priced (preferred) | B. Cost Explorer with tags | C. Both, ledger shown, Cost Explorer as a monthly check |
|---|---|---|---|
| Per family | Yes: each writer names the family | No: Glue jobs, the state table and the Lambdas are shared, and a Glue run cannot carry its own tag | Ledger per family; Cost Explorer per stage |
| Fresh | Same day | 24-48 hours late | Same day |
| Accuracy | Glue, Athena, Bedrock text: close (same formula as the bill, list prices); embeddings and storage: rough | Exact for the stage bill | As A, with the gap shown |
| Leaves out | Lambda, Step Functions, DynamoDB, CloudWatch, transfer | Nothing | Shown as the gap |
| Cost | 0 | 0.01 USD a request | 0.01 USD a month per stage |

Verdict: C, with A on the page. The Summary shows the ledger,
labelled an estimate with a "close" or "rough" word per part, and names
what it leaves out. The monthly Cost Explorer check tells how much of
the bill the ledger explains. It needs the tag `ceap:stage` on every
stack (task I0.4) and the account owner's one-time activation in
Billing; until then the check says it is off.

### Stored text, snapshots or live reads

| | A. Stored text, hourly snapshots (preferred) | B. Stored text, live reads with a 60 s cache | C. All live |
|---|---|---|---|
| Analysed, Learnt, Suggests | Stored per family state; Bedrock once per rebuild | Stored | Bedrock on each page load |
| Built, Runs, Cost | Code templates over snapshots the hourly Lambda writes, and the ledger | Live AWS and flows reads; a cold flows read took up to 14.7 s | Live |
| First view | One DynamoDB read | Up to 15 s | Bedrock plus 15 s |
| Freshness of Runs | Up to 1 hour | 60 s | Live |

Verdict: A. A one-hour lag on "next run" is fine; a 15 s first view is
not. The snapshot keeps its read time, so the page can say "read at
21:00 UTC" in the fold.

### Names

The page already has "Brief" for the owner's own text, and spec 48 has
an analyst brief. The new text is "CEAP's brief" on screen, `writeup`
in code and `written-brief` in the API. The owner's page becomes "Your
notes" in the menu (Requirement 10.6). A third code package named
`brief` would make every grep ambiguous.

## The composer

### Facts and slot phrases

A fact is one record the composer may cite:

```go
type Fact struct {
    ID       string          // "story.volume", "asked.peak_fee_extra", "finding.forecast"
    Kind     string          // story, answer, finding, model, practice, action
    Section  string          // learnt, suggests, analysed
    Metric   string          // rides, speed, fare_per_mile, fraud_rate, warn_share, ...
    Slots    map[string]Slot // named phrases, written by code
    Required []string        // slots the sentence must use
    Keep     []string        // keep-words found in the fact's stored text
    Strength string          // observed, model_checked, estimated_from_change, proven_by_test, industry_source
    Personal bool            // the entities are personal keys (cards, accounts, customers)
    Group    int64           // entities behind the value, when Personal
    ReadAs   string          // the 47 read-as line or the 46b formula
    Link     string          // evidence page
    Source   *Source         // playbook source, for industry_source words
    Score    float64
}
type Slot struct { Value float64; Unit, Noun, Phrase string }
```

Code writes every phrase, the direction included. A change slot holds
`{Value: -25.9, Phrase: "fell 25.9%, from 176,887,259 in 2011 to
131,131,805 in 2016"}`; a comparison slot holds "10.5 mph at 9:00
against 25.0 mph at 5:00". Hours, dates and counts are slot phrases
too. Bedrock never sees a bare number it could turn around.

Sources, per family state:

| Source | Becomes | Strength |
|---|---|---|
| 46a story statements (`STORY#`) | learnt facts, one per statement | observed |
| 46b answers (`ASKED#`), with `numbers` | learnt facts; `cannot` lines become honesty lines | as stored |
| 48 findings with `judge.passed` | learnt facts | model checked |
| 44c champion models | learnt facts, with "weak: ranking only" under AUC 0.65 and "too good to trust before a leak check" at AUC 0.99 or more | model checked |
| Practice checks | learnt and suggests facts | as checked, or industry source |
| 46d and 48g business actions | suggests facts | as stored |
| Family tables, outside sources, domain | analysed facts | observed |

A fact whose stored text fails the checks below is dropped before
picking (Requirement 9.6), and the drop is stored with its reason.

### Picking

- **Analysed** always holds the family fact (main table by
  Requirement 9.5) and the domain fact.
- **Learnt** takes 3 facts. Score = 46b rank weight (1 for rank 1,
  falling by 0.1 a rank) + 0.5 for a judged model finding + 0.5 for a
  practice check that set the data state + 0.3 when the fact's metric
  is in the role's goal + effect size in [0, 0.5]. Rules: one source
  fact per item; at most one fact per metric; at most one fact per
  source record; a fact the evidence leads with is still allowed, and
  the evidence then hides it (Requirement 10.3); a skip line only when
  fewer than 3 facts exist.
- **Suggests** takes 3 actions, ranked by Requirement 8.6.
- **Honesty**: the first stored `cannot` line of the shape is kept in
  the Analysed fold.

### Linking words

The composer sends Bedrock (Claude Haiku 4.5, `WORDS_PROFILE` in
`infra/lib/understanding.ts`) one JSON request per rebuild:

```json
{
  "family": "NYC Yellow", "rowNoun": "taxi rides", "role": "operator",
  "sections": [
    {"id": "learnt", "maxWords": 63, "items": [
      {"id": "f1", "kind": "answer", "metric": "speed",
       "text": "weekday trips move at {f1.speeds}",
       "keep": ["This is taxi trip speed, not road speed."],
       "required": ["f1.speeds"]}
    ]}
  ],
  "rules": ["no digits", "no direction or comparison words outside placeholders",
            "use every required placeholder once", "keep every keep sentence word for word",
            "no cause words", "one item per fact", "plain words"]
}
```

The reply is `{"learnt": [{"facts": ["f1"], "text": "Weekday trips
move at {f1.speeds}. This is taxi trip speed, not road speed."}]}`.
`{f1.speeds}` renders as "10.5 mph at 9:00 against 25.0 mph at 5:00".

### Checks on the rendered text

The composer renders the reply with the slot phrases and runs, in
order (Requirement 2.4):

1. placeholders: unknown, repeated, required missing; digits outside
   placeholders (checked on the reply before rendering);
2. direction words outside slot phrases (closed list in
   `writeup/check.go`, checked on the reply before rendering);
3. `cube.CheckClaims` with the facts' numbers, `doubleSign`, and
   `Grounded`, on the rendered text;
4. keep-words: every `Keep` entry of a cited fact appears word for word;
5. ids (a word with `_`, a `ds_` prefix, a known column name);
6. cause words below *proven by test* (`askceap.causeWords`), except
   inside a quote that carries its playbook source;
7. fee words in rider-facing text without a fee policy;
8. one source fact per Learnt item; playbook words only in an item
   whose fact has `Source` set;
9. small personal groups: no value of a fact with `Personal` and
   `Group < 20`, except the group's count;
10. the section budget;
11. `personal.FindInText`.

The fold text ("CEAP read this as ...") and the practice text run the
same checks. One repair call names the failed checks. A second failure
uses the section's code template. The stored record keeps both texts
and every check result.

### Section templates

Each template is written to fit its budget with the longest real
values of the six proof families.

- Analysed: "CEAP analysed {family}: {main count} {row noun}, {range},
  with {n} more tables: {up to 3 nouns with counts}{ and k more}.
  {domain line}"
- Learnt item: the fact's stored text, if it passes the checks; else
  the item is dropped.
- Built: "Built {tables} tables in S3 Tables ({size}), {finders} model
  finders{, models} and {entries} knowledge entries."
- Runs: "Runs on its own {up to 3 triggers with services}. Next:
  {next}."
- Cost: "Costs about {quiet} a quiet day and {avg14} a day over 14
  days (estimates{; Glue only so far})."
- Suggests item: "{action title}. {who}. {chip}" plus the button.
- Version: "Written for {family} version {n}, {time}. Built, Runs and
  Cost: now."

### Word budgets, measured on the six mocks

Counted with the `words` rule of `summaryBudget.test.tsx` (a run of
non-space characters with a letter or digit), on the mocks below.

| Part | Budget | NYC Yellow | Card | PaySim Full | Telco | Fin | Hdfs 1b |
|---|---|---|---|---|---|---|---|
| Heading | 2 | 2 | 2 | 2 | 2 | 2 | 2 |
| Analysed | 46 | 46 | 35 | 35 | 41 | 42 | 38 |
| Learnt | 63 | 59 | 32 | 47 | 36 | 37 | 35 |
| Built | 20 | 19 | 19 | 19 | 16 | 16 | 16 |
| Runs on its own | 28 | 26 | 24 | 21 | 19 | 19 | 22 |
| Cost | 22 | 21 | 21 | 21 | 21 | 21 | 21 |
| Suggests | 64 | 62 | 55 | 58 | 53 | 30 | 52 |
| Version line | 15 | 15 | 15 | 15 | 15 | 15 | 15 |
| **Total** | **260** | **250** | **203** | **218** | **203** | **182** | **201** |

NYC Yellow is the tightest at 250 of 260. Fix round D moved 2 words
from Analysed (48 to 46) to Suggests (62 to 64): on dev the owner's two
guidance actions carry chips and a source, so the price test needs them. At 390 px the full sentences of Built, Runs and Cost would
give 2 + 46 + 23 (first Learnt item and "2 more") + 19 + 26 + 21 = 137
words before Suggests, over the 120 bar. So at 390 px Built, Runs and
Cost show their run-in title and one key value with "More" ("Built 11
tables, 37.6 GB. More", "Runs on its own: next 21 Dec. More", "Costs
about 0.52 USD a quiet day. More"), about 20 words, giving an
estimated 91 words above an 844 px fold. The e2e test measures it.

### Store

`WRITEUP#<family>` / `STATE#<main version>.<hash>`, where the hash is
the first 8 hex characters of SHA-256 over the sorted `table:version`
pairs of the family. Each item holds the sections with text, facts
with slots and links, the model id, tokens, cost, check results, the
table versions and `writtenAt`. At most 40 KB. The newest item also
sits at `WRITEUP#<family>` / `LATEST`. A brief never cites a fact of
another family state (correctness property 5).

### API

`GET /families/{id}/written-brief` returns:

```json
{
  "id": "nyc_yellow", "main": {"table": "nyc_yellow", "version": 2}, "state": "2.3f9a1c07",
  "writtenAt": "2026-12-19T21:05:00Z", "stale": false,
  "analysed": {"text": "...", "domain": {"id": "city_taxi", "state": "picked", "place": "New York", "from": ["zone names", "fare columns"], "changeable": true}, "honesty": "No rider id: CEAP cannot follow a rider across trips.", "tables": [{"noun": "zones", "rows": 265}]},
  "learnt": [{"text": "...", "strength": "observed", "readAs": "...", "link": "#story", "source": null}],
  "built": {"text": "...", "readAt": "2026-12-19T21:00:00Z", "items": [{"purpose": "summary cube", "store": "S3 Tables", "size": "0.19 GB", "engineer": "ds_nyc_yellow__cube"}]},
  "runs": {"text": "...", "readAt": "2026-12-19T21:00:00Z", "items": [{"trigger": "Every Monday 03:00 UTC", "services": ["Glue"], "last": "...", "next": "...", "perRunUsd": 3.27}]},
  "cost": {"text": "...", "quietDayUsd": 0.52, "avg14Usd": 2.08, "byService": {}, "accuracy": {"glue": "close", "storage": "rough"}, "notCounted": ["Lambda", "Step Functions", "DynamoDB", "CloudWatch", "data transfer"], "source": "glue_job_runs"},
  "suggests": [{"text": "...", "actionId": "pp-ab3bfbb2b9e5a8e7", "kind": "guidance", "who": "you, through your app's push route", "state": null, "source": null}]
}
```

`domain.state` is `picked`, `owner`, `other` or `not_recognised`.
`PUT /families/{id}/domain` with `{"domain": "city_taxi" | "other"}`
sets the owner's choice and starts a rebuild.

## The built reader

`understand/built` runs inside the hourly understanding Lambda, once a
day per family, and writes `BUILT#<family>` / `SNAPSHOT`:

1. S3 Tables `ListTables` on the stage's table bucket, namespace
   `ceap`, and on the personal table bucket (personal tables are named
   by count and size only).
2. Ownership: `ds_<id>` exactly or the prefix `ds_<id>__`; for the kind
   prefixes (`brain_`, `score_`, `shadow_`, `rollup_`, `risk_`,
   `status_`) the longest known dataset id after the prefix that ends
   at `_` or at the end. Stage tables (`actions`, `outcomes`, ...) are
   the stage's, not a family's, and go to the stage line.
3. Sizes: one Athena query over the family's `"<table>$files"` (current
   files) and `"<table>$snapshots"` (summaries of retained snapshots),
   a `UNION ALL` of counts and byte sums; at least 10 MB billed. Landing
   S3: `ListObjectsV2` with `--summarize` semantics on
   `imports/<id>/`, `uploads/<id>/` and `logwork/<id>/`. S3 Vectors:
   entry count times the vector size (1,024 floats) plus metadata, from
   the knowledge index.
4. Purposes from the suffix and prefix maps in Go (Requirement 3.4),
   with a test over the 171 dev table names (a fixture in
   `services/internal/understand/built/testdata/tables.txt`) that
   fails on an unknown suffix or prefix.
5. State records: counts from the readers that own each record kind
   (model runs from `MODELRUN#<dataset>`, checks from
   `FINDING#<dataset>`, model pages, programs; Ask CEAP questions and
   answers from the 47 ask index, as history). No scan of the whole
   table.
6. Knowledge entries from `KB#<dataset>` / `INDEX`.
7. Models and finders from the registry and the findings reader.
8. Jobs, machines and schedules from the flows reader's engineer names.

The same pass writes the storage line of the cost ledger (below).

## What runs on its own

`understand/writeup/runs.go` reads `pipeline.ReadFlows` in the hourly
Lambda and writes `RUNS#<family>` / `SNAPSHOT` with the flows whose
triggers include a schedule, an event or a new version. The service
words map from the engineer service (`stepfunctions` to "Step
Functions", `glue` to "Glue", `lambda` to "Lambda", `bedrock` to
"Bedrock", `s3vectors` to "S3 Vectors"). The understand flow gets
"Bedrock" from its Analyst step.

Fix in the flows reader (integrator, I0.5): `liveReaders()` in
`models/pipeline/flows_read.go` gains an understand reader that lists
the executions of `ceap-<stage>-understand-with-models` and keeps those
whose input names a dataset of the family; `flows_kinds.go` gains the
kind. A test fails when a family with a cube has no understand flow.

## The cost ledger

```text
COST#<family> / DAY#2026-12-19
  glueDpuSeconds, glueUsd, athenaBytes, athenaUsd,
  bedrock: {<model>: {in, out, usd, tries}}, embedTokens, embedUsd,
  storage: {s3tables: {gb, usd}, landing: {gb, usd}, personal: {gb, usd}, vectors: {gb, usd}},
  writers: {glue: n, athena: n, bedrock: n, sizes: 1}
COST#_stage / DAY#...   spend that names no family
```

- **Writers** add with one `UpdateItem ADD`, the same pattern as
  `store.Spend.AddSpend`. TTL 400 days. `platform/store/costledger.go`
  holds the record and `Add`.
  - Glue: `limitedGlue.Settle` (`services/cmd/api/limits.go`) adds the
    run's DPU-seconds and USD before the reservation check, so ungated
    runs count too. Every `ceap-<stage>-*` run end reaches it through
    the `ceap-<stage>-glue-job-state` rule. The family comes from the
    run's `--dataset` argument; a run with none goes to `_stage`.
  - Athena: `athenarun.Run` is the only code that reads
    `DataScannedInBytes` (grep on 133aae5b). It adds each query's bytes,
    at least 10 MB, to the ledger. Callers change nothing.
  - Bedrock: `llm.Metered` (integrator, I0.8) wraps the `Converser`
    once at wiring time in each command (`cmd/api`, `cmd/mcp`, `cmd/proposer`,
    `cmd/app-rag-enrich`); every try adds its returned tokens, failed
    tries included. The family comes from a context value
    (`store.WithFamily`, in `platform/store/costfamily.go`) that the API router sets for
    `/families/{id}` and `/datasets/{id}` routes and the event handlers
    set for the family they work on (I0.8); a call with none goes to
    `_stage`. `ragenrich`'s `InvokeModel`
    embeddings use `llm.Metered.Embed`. The knowledge base's own
    embeddings (ingest and retrieve) return no token count, so they are
    estimated from the text length (4 characters a token) and marked
    rough.
  - Storage: the built reader's daily pass.
- **Prices**: one Go table, `platform/prices/prices.go`: Glue standard
  0.44 and Flex 0.29 USD a DPU-hour, Athena 5 USD a TB, S3 Tables
  0.0265 and S3 standard 0.023 USD a GB-month, S3 Vectors storage 0.06
  USD a GB-month, Bedrock per model id and token kind. It replaces
  `org/limits.go:16-17`, `freeask_wire.go:29`, `ragenrich.go:40` and
  the prices given to `platform/agent` (`Prices`). A
  test reads every model id in `infra/lib/*.ts` and in the Go code and
  fails on one with no price; `Price(model)` returns an error for an
  unknown model.
- **Quiet day** = sum over scheduled flows of typical cost per run
  times runs per day, plus storage per day. NYC Yellow: relearn 3.27
  USD times 1/7 = 0.47; storage 37.6 GB times 0.0265 / 30.4 = 0.033
  and landing 25.1 GB times 0.023 / 30.4 = 0.019, about 0.05; total
  about 0.52 USD.
- **14-day average** = ledger days / 14; before 14 ledger days, Glue
  job runs that name the family's datasets at the standard rate,
  labelled "Glue only, from job runs; Flex runs counted at the standard
  rate". That fallback is not "close".
- **Monthly check**: a Lambda on the 2nd of each month calls Cost
  Explorer `GetCostAndUsage` for the tag `ceap:stage` and stores the
  ratio at `COST#_stage` / `MONTH#<yyyy-mm>`. Task I0.4 adds
  `Tags.of(app).add('ceap:stage', stage)` in `infra/bin`; whether S3
  table buckets take the tag is checked in I0.4 and named in the fold
  if not.

## The domain step

1. Inputs: shape, the cube plan fields that are set, column meanings,
   the story's shape line, the accepted outside sources and up to 20
   values of their name columns (zone and borough names are public
   lookup values, not personal), the pack.
2. Empty meanings: no Bedrock call. The domain is `not_recognised`,
   stored with the reason "the columns have no meanings".
3. Bedrock (Sonnet 4.6, `ASK_PROFILE`) gets the playbook's domain list
   with each domain's one-line description and returns
   `{"domain": "city_taxi", "columns": ["tpep_pickup_datetime",
   "pu_location_id", "fare_amount", "trip_distance"], "why": "..."}`.
4. Code checks the domain's `signals` against the cube plan: shape and
   the plan fields that must be set. A domain whose signals fail
   becomes `other`, with the reason stored. The named columns must be
   the plan's columns for those fields.
5. Place: from the outside lookup's place column (a borough set that
   matches the New York list gives "New York"), else a currency or
   country column, else none. The place picks the price setter entry.
6. The owner's choice (`PUT /families/{id}/domain`) wins over the
   model and is kept across versions.
7. Trap tests: fin gives `other`; paysim_full (synthetic) is not read
   as a real business without the owner's pick; empty meanings give
   `not_recognised`; a for-hire trip table without `Distance` fails the
   `city_taxi` signals.

## The playbook

Files: `playbook/<domain>.yaml`, embedded with `go:embed`. Domains for
this milestone: `city_taxi`, `card_payments`, `mobile_money`,
`telecom_subscribers`, `system_logs`, `online_shop`. A schema test
checks every field and that every `lever` and `action` id exists in
the shared ids of I0.3.

```yaml
domain: city_taxi
title: city taxi trips
describe: Trips of licensed cabs in a city, with pickup time, place and a metered fare.
signals:
  shape: trip
  fields: [Time, End, Place, Amount, Distance]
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
    says: Ride-hailing apps charge more when more people ask for rides than there are cars, by area and in real time.
    lever: set_price
    action: price_test
    sources:
      - url: https://www.uber.com/us/en/drive/driver-app/how-surge-works/
        read: 2026-12-19
        quote: "prices may increase to help ensure that those who need a ride can get one"
    checks:
      - id: price_by_hour
        plan:
          grain: hour_day
          filters: [{column: day_type, op: "=", value: weekday}]
          groups: [hour]
          measures:
            - {name: rides, measure: rows}
            - {name: fare_per_mile, measure: "derived:fare_per_mile"}
            - {name: fare_per_minute, measure: "derived:fare_per_minute"}
            - {name: speed, measure: "derived:speed_mph"}
        rule: peak_minute_price      # agrees when fare per minute at the busiest hour by rides
                                     # is above the quietest hour by more than the noise band; else says nothing
      - id: peak_charge
        question: peak_fee_extra
        rule: in_force_all_months    # in force when in-force months equal months
      - id: past_price_change
        question: change_fare_per_mile_*
        rule: change_is_peak_only    # says nothing unless the change applies only in peak hours
  - id: rider_alerts
    title: Tell riders when and where rides are slow
    says: Cities and apps warn riders of slow streets and hours before they travel.
    lever: move
    action: guidance
    sources: []   # 49d.2 finds and quotes a source; the link test fails until then
    checks:
      - id: slow_hours
        question: hour_speed
        rule: answer_exists          # agrees when the answer passed its checks
  - id: rate_your_ride
    title: Ask riders to rate the trip
    says: Ride services ask each rider to rate the trip after it ends.
    lever: ask
    action: ask
    mode: place_hour
    sources: []
    checks: []
```

The comments above are design notes; the files carry no comments, and
`rule` names a Go function in `understand/domain/rules.go` with a test.
Rules are never free text that code parses.

### Derived measures (integrator, I0.6)

`understand/askceap/derived.go` holds the closed list, shared by Ask
CEAP and the practice checks:

| Id | Formula over cube sums | Unit | Needs |
|---|---|---|---|
| `fare_per_mile` | `sum:<Amount> / sum:<Distance>` | USD a mile | Amount, Distance |
| `fare_per_minute` | `sum:<Amount> / (sum:_duration / 60)` | USD a minute | Amount, Time and End |
| `speed_mph` | `sum:<Distance> / (sum:_duration / 3600)` | mph | Distance, Time and End |

The plan grammar gains `"measure": "derived:<id>"` on cube tables;
`check.go` refuses an id outside the list or one whose sums the cube
lacks, and the 47 prompt lists the ids. A group with zero distance or
duration gives no value, not infinity. Trap tests: an unknown id, a
derived measure on a cube without `_duration`, a share written to fake
a ratio, zero rows, and a mph value checked against the story's 10.5
and 25.0.

### State rules

`understand/domain/state.go` sets the pair:

| # | Check results | Data state | Test |
|---|---|---|---|
| 1 | any *in force* | already in force | NYC peak pricing (in force + says nothing + says nothing) |
| 2 | at least one *against* | your data speaks against it | one against, one agrees |
| 3 | at least one *agrees* | your data agrees | one agrees, one says nothing |
| 4 | only *says nothing*, a failed check, or none | not checked on your data | telco retention offer (no check) |

Who sets it: *not you* when the playbook names a price setter for the
place and the practice pulls `set_price`, or when the role lacks the
lever; else *you*. Tests: NYC peak pricing (not you), card step-up with
a risk lead (you), a role without `ask` (not you).

The other files hold, for example:

- `card_payments`: step-up checks for online payments (3-D Secure,
  source EMVCo); velocity limits per card. Check: fraud rate by chip
  use (46b answer `rate_type`).
- `mobile_money`: hold transfers that are emptied at once by a cash-out.
  Check: fraud rate by type (46b answer `rate_type`).
- `telecom_subscribers`: a retention offer before the contract ends.
  No check (Requirement 7.11).
- `system_logs`: alert on the error budget of a service level, not on
  single lines (Google SRE workbook, "Alerting on SLOs"). Check: WARN
  share by template (46b answer `level_template`).
- `online_shop`: ask for a review after delivery. No check until a 47
  plan exists for the review-writer model.

## Actions

The lever `ask` and the action kinds `ask` mode `place_hour` and
`price_test` are added as ids in the integrator's contract commit
(I0.3), so lanes D and E share them from the start.

### Ask by place and hour

`act/program/askplace.go` adds mode `place_hour` to the `ask` kind:
arguments `zones`, `hours`, `message`; audience sized from the 48
forecast as expected rides; matched held-out zone-hours with the 46d
pair code; delivery by the route executor; result read from the
route's callback as answers per message delivered. The arbiter rule at
`act/arbiter/budget.go:205` gains `ask` with mode `place_hour` among
the kinds that need no person key. The message must pass the fee-word
check.

### Rush-hour warning

The 48g peak push, unchanged. The brief reads its replay numbers.

### Price test

`act/program/pricetest.go`: kind `price_test`, with arguments `zones`,
`hours`, `change`, `pairs`, `power`, `evidence`. Two modes:

| Mode | When | Needs | What CEAP does |
|---|---|---|---|
| `route` | the owner's role holds `set_price` | a `set_price` practice, pairs and power check, evidence, Accept, a fee policy and a pricing route | sends the test plan to the route after Accept; reads rides per zone-hour in treated and held-out pairs from new versions |
| `letter` | the price setter is a regulator or another party | a `set_price` practice, pairs and power check, evidence, Accept | writes a letter with the plan, the pairs, the power check and the evidence; the owner sends it; CEAP runs nothing |

Its card shows the past evidence with strength labels and "Effect
unknown until the test reads it." For NYC Yellow the mode is `letter`
to the NYC Taxi and Limousine Commission. The existing `set_price`
route action "Ask the regulator to test a peak-hour fee" (built in
`understand/cube/actions.go`) becomes this action, keeping its
evidence ids. `kindsWithExecutor` (`act/program/rules.go:28`) gains
`price_test`; the executor for `letter` only renders the letter, and
`act/chooser/chooser.go` learns the kind.

## The Summary

```text
NYC Yellow                (no subtitle)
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
the Cost fold. Dropped: the subtitle, headline tiles and What CEAP
learned. The evidence hides items the brief shows through props set in
`Summary.tsx` (`StoryCard hide=` exists; `FindingsCard`, `StandsOut`
and `Quality` get the same prop in I0.7), so lane F edits only
`Summary.tsx`, `WrittenBrief.tsx` and the tests.

The 475-word bar of `summaryBudget.test.tsx` stays. The brief takes at
most 260 words; the rest takes at most 215. If the rest is over 215,
the evidence cards close to their title and first item with "N more".
49f.4 measures the split on the fixture and records it in the test.

At 390 px the brief is one column; each section title is a bold run-in
word ("Built", "Runs on its own", "Costs") so the section needs no
heading line.

## Examples, from dev on 2026-12-19

Numbers are real reads of dev data; the version is the main table's.
The text is what the templates and linking words would write; the
model may word it differently within the checks. "More", "Change",
"Pick a kind", "Source" and "See the plan" are controls and count as
words. The fixtures of I0.2 hold these values.

### NYC Yellow (version 2, 250 words)

> **CEAP's brief**
>
> CEAP analysed NYC Yellow: 962,681,221 taxi rides, 2011 to 2016, with
> 5 outside tables: zones, zone neighbours, weather, holidays and
> for-hire trips. It reads this as city taxi trips in New York (from
> the zone names and the fare columns), and you as the operator.
> *Change*
>
> **CEAP learnt**
> 1. Weekday trips move at 10.5 mph at 9:00 against 25.0 mph at 5:00.
>    This is taxi trip speed, not road speed.
> 2. Rides fell 25.9%, from 176,887,259 in 2011 to 131,131,805 in 2016.
> 3. An extra charge is above 0 on weekday rides 16:00 to 19:59 in 72
>    of 72 months. Effect unknown, needs a test.
>
> **Built** 11 tables in S3 Tables (37.6 GB), 4 model finders, 1 tip
> model and 87 knowledge entries. *More*
>
> **Runs on its own** after each new version (Glue, Step Functions,
> Bedrock), daily at 04:00 UTC and Mondays at 03:00 UTC (Glue). Next:
> 21 Dec. *More*
>
> **Costs** about 0.52 USD a quiet day and 2.08 USD a day over 14 days
> (estimates; Glue only so far). *More*
>
> **CEAP suggests**
> 1. Warn riders before forecast peaks through your app, 6 zones held
>    out. Effect unknown. *See the plan*
> 2. Ask riders in busy zones and hours to rate the ride. Needs a
>    contact route. *See the plan*
> 3. Send the NYC Taxi and Limousine Commission a rush-hour price test.
>    `In force · Not yours` *Source* *See the plan*
>
> Written for NYC Yellow version 2, 19 Dec 21:05 UTC. Built, Runs and
> Cost: now.

Folds:

- Learnt 3, read as: "Peak pricing (industry source: Uber, 'prices may
  increase to help ensure that those who need a ride can get one').
  Your data, three checks: (1) at the busiest weekday hour by rides,
  19:00, the fare is 4.24 USD a mile and 0.87 USD a minute; at the
  quietest, 4:00, it is 3.25 USD a mile and 1.27 USD a minute. The
  meter charges by the minute in slow traffic (industry source: NYC
  TLC), so this says nothing about a peak price. (2) The extra is above
  0 on weekday rides 16:00 to 19:59 in 72 of 72 months: in force. (3)
  The 2012-09 fare rise (+18.1% a mile) applied to all hours; no change
  in rides larger than 10.2% found (estimated from a change; says
  nothing about peak pricing)."
- Built: the rides as loaded 24.77 GB; tip model features 9.10 GB and
  scores 3.55 GB, plus about 12.5 GB of retained snapshots until they
  expire (rough); summary cube 0.19 GB; profiles; a sample; forecast,
  groups, unusual zones, what changed; ideas checked; landing files
  25.1 GB. The forecast beat its baseline by 23.2% in backtests; the
  tip model scores AUC 0.58 (weak: ranking only). 87 knowledge entries
  for Ask CEAP. In CEAP's state table (DynamoDB): 28 model runs, 28
  checks and 12 model pages; and 215 answers you asked for (history).
- Runs: "After each new version: load, check, cube, model finders and
  the Bedrock analyst (Glue, Step Functions, Bedrock), last 19 Dec
  20:19 UTC. Every day 04:00 UTC: catch-up of versions not read yet.
  Every Monday 03:00 UTC: relearn the tip model, 3.27 USD a run, last
  18 Dec, next 21 Dec. Read at 21:00 UTC."
- Cost: quiet day 0.47 USD relearn (3.27 USD a run, once a week) and
  about 0.05 USD storage (rough); 14 days of Glue 29.16 USD (cube
  11.71, brain 10.34, other 7.11), from job runs, Flex at the standard
  rate. Not counted: Lambda, Step Functions, DynamoDB, CloudWatch,
  transfer. Load times.
- Analysed honesty: "No rider id: CEAP cannot follow a rider across
  trips."

### Card (card_history version 8, 203 words)

> **CEAP's brief**
>
> CEAP analysed Card: 24,937,300 card payments, Sep 1994 to Feb 2020,
> with 1 more table: card episodes (15,500). CEAP does not recognise
> this kind of data yet: its columns have no meanings. *Pick a kind*
>
> **CEAP learnt**
> 1. Online payments are fraud 2.31% of the time (66,983 of 2,897,650),
>    against 0.18% for swipes.
> 2. 7 of 6,139 cards look unusual.
> 3. Payments rose 364.7% from Dec 1999.
>
> **Built** 11 tables in S3 Tables (3.2 GB), 4 model finders, 1 fraud
> model and 22 knowledge entries. *More*
>
> **Runs on its own** after each new version and when the data settles
> (Glue, Step Functions). Next: when you load a new version. *More*
>
> **Costs** under 0.01 USD a quiet day and 0.18 USD a day over 14 days
> (estimates; Glue only so far). *More*
>
> **CEAP suggests**
> 1. Review the riskiest payments first, within a daily alert budget.
>    You, the risk lead. *See the plan*
> 2. Warn cardholders who paid at book, magazine and newspaper sellers.
>    The issuer's system. *See the plan*
> 3. Staff reviews for the months with the highest fraud rate. You, the
>    risk lead. *See the plan*
>
> Written for Card history version 8, 19 Dec 21:05 UTC. Built, Runs
> and Cost: now.

The finding "4 of them hold is fraud rows" is not shown: it is a value
about a group of 7 cards (Requirement 2.9). After the owner picks
"card payments", Suggests gains the step-up practice with its state.

### PaySim Full (version 7, 218 words)

> **CEAP's brief**
>
> CEAP analysed PaySim Full: 6,362,620 mobile money transactions over
> 31 days, 8,213 marked fraud (0.1%). No other tables. CEAP does not
> recognise this kind of data yet: its columns have no meanings. *Pick
> a kind*
>
> **CEAP learnt**
> 1. Transfers are fraud 0.77% of the time and cash-outs 0.18%; the
>    other types never.
> 2. The fraud model scores AUC 1.00 on held-out rows: too good to
>    trust before a leak check.
> 3. No forecast: 31 days of data, a forecast needs 8 weeks.
>
> **Built** 10 tables in S3 Tables (1.4 GB), 1 model finder, 1 fraud
> model and 33 knowledge entries. *More*
>
> **Runs on its own** after each new version (Glue, Step Functions)
> and Mondays at 03:00 UTC (Glue). Next: 21 Dec. *More*
>
> **Costs** about 0.04 USD a quiet day and 0.12 USD a day over 14 days
> (estimates; Glue only so far). *More*
>
> **CEAP suggests**
> 1. Review the transactions the fraud model ranks highest, within the
>    daily alert budget. You, the risk lead. *See the plan*
> 2. Staff reviews for the days with the highest fraud rate. You, the
>    risk lead. *See the plan*
> 3. Plan cash by the type that moves the most money. Your finance
>    team. *See the plan*
>
> Written for PaySim Full version 7, 19 Dec 21:05 UTC. Built, Runs and
> Cost: now.

Quiet day: relearn 0.26 USD a run once a week (0.04) plus storage
under 0.01. The proof checks that the leak check exists on the model
page.

### Telco (telco_subscribers version 1, 203 words)

> **CEAP's brief**
>
> CEAP analysed Telco: 5,000 subscribers, Jul 2022 to Dec 2025, with 5
> more tables: sessions (200,000), network log (59,572), complaints
> (1,273), cells and plans. CEAP does not recognise this kind of data
> yet: its columns have no meanings. *Pick a kind*
>
> **CEAP learnt**
> 1. WARN lines are 33.1% of network log lines, and template t1 holds
>    98.1% of them.
> 2. 55 hours in the network log look unusual.
> 3. ERROR lines are 1.3% of network log lines.
>
> **Built** 18 tables in S3 Tables (13 MB), 3 model finders and 54
> knowledge entries. *More*
>
> **Runs on its own** after each new version (Glue, Step Functions).
> Next: when you load a new version. *More*
>
> **Costs** under 0.01 USD a quiet day and 0.09 USD a day over 14 days
> (estimates; Glue only so far). *More*
>
> **CEAP suggests**
> 1. Open a fix for the WARN lines that gather at one template. You,
>    the service owner. *See the plan*
> 2. Watch the share of each log level and alert when the rarest
>    grows. You, the service owner. *See the plan*
>
> CEAP suggests nothing more: no other action passed its checks.
>
> Written for Telco subscribers version 1, 19 Dec 21:05 UTC. Built,
> Runs and Cost: now.

The main table is the subscribers (Requirement 9.5); the Learnt facts
come from the network log because the family's story and findings are
built on it. The finding text "WARN at 0 on 1 Jan 2025 at 00:00" fails
the checks and is replaced by its count until the finder text is fixed
(Requirement 9.6).

### Fin (fin_account version 2, 182 words)

> **CEAP's brief**
>
> CEAP analysed Fin: 4,500 accounts, Jan 1993 to Dec 1998, with 7 more
> tables: transactions (1,056,320), orders (6,471), clients (5,369) and
> 4 more. CEAP reads this as other data (from the account and amount
> columns), so it uses no industry practice. *Change*
>
> **CEAP learnt**
> 1. Transactions grew 11.4 times, from 28,205 in 1993 to 322,277 in
>    1998.
> 2. The amount band 10,000 to 100,000 holds 70.6% of the amount.
> 3. The busiest month is January 1998, with 42,940 transactions.
>
> **Built** 13 tables in S3 Tables (11 MB), 3 model finders and 65
> knowledge entries. *More*
>
> **Runs on its own** after each new version (Glue, Step Functions).
> Next: when you load a new version. *More*
>
> **Costs** under 0.01 USD a quiet day and 0.17 USD a day over 14 days
> (estimates; Glue only so far). *More*
>
> **CEAP suggests**
> 1. Plan cash by the amount band that moves the most money. Your
>    finance team. *See the plan*
>
> CEAP suggests nothing more: no other action passed its checks.
>
> Written for Fin accounts version 2, 19 Dec 21:05 UTC. Built, Runs and
> Cost: now.

Fin is the largest family (8 tables); the fold lists all 8 with row
counts. The findings "8 of 7,665 cards look unusual" and "VYDAJ holds
65.2% of the change" fail Requirement 9.6 today and are left out.

### Hdfs 1b (version 1, 201 words)

> **CEAP's brief**
>
> CEAP analysed Hdfs 1b: 1,005,806,610 log lines, Nov 2008 to Feb
> 2009, 9 copies of one 10.6-day window. No other tables. CEAP does
> not recognise this kind of data yet: its columns have no meanings.
> *Pick a kind*
>
> **CEAP learnt**
> 1. Template t15 holds 98.2% of WARN lines.
> 2. WARN lines peak at 13:00, at 70.4% of that hour's lines.
> 3. WARN lines are 3.2% of all lines. The copies show no trend.
>
> **Built** 8 tables in S3 Tables (12.9 GB), 2 model finders and 24
> knowledge entries. *More*
>
> **Runs on its own** after each new version and each log run (Glue,
> Step Functions). Next: when a log run lands. *More*
>
> **Costs** about 0.07 USD a quiet day and 2.17 USD a day over 14 days
> (estimates; Glue only so far). *More*
>
> **CEAP suggests**
> 1. Open a fix for the WARN lines that gather at template t15. You,
>    the service owner. *See the plan*
> 2. Watch the share of each log level and alert when WARN grows. You,
>    the service owner. *See the plan*
>
> CEAP suggests nothing more: no other action passed its checks.
>
> Written for Hdfs 1b version 1, 19 Dec 21:05 UTC. Built, Runs and Cost:
> now.

Quiet day: storage only (12.9 GB in S3 Tables, 75.4 GB landing and log
work files, rough).

## Correctness properties

1. Every digit and every direction word in a stored brief comes from a
   slot phrase (checked by re-rendering the text from its slots and
   comparing).
2. A brief never names a table or column id outside the engineer view.
3. A practice in the brief always has both parts of its state chip and
   a source.
4. A suggestion that pulls `set_price` always names the price setter,
   and never reaches riders.
5. The brief for one family state never cites a fact of another.
6. The visible word count stays within every section budget for the
   six proof families at 1280 px, and within 120 words above the fold
   at 390 x 844 px.
7. No value about a group of fewer than 20 personal-key entities.

## Risks

- **The linking words fail often.** Then most sections fall back to
  templates, which read as a list. Measure the fallback rate in the
  proof; if above 30%, add one example per section to the prompt.
- **Most families show "not recognised"** until their meanings are
  filled (4 of 6 on dev). That is honest; the "Pick a kind" control and
  the 44b meaning step fix it. The proof picks a kind for Card by hand
  to show a practice on a second domain.
- **Playbook sources move or vanish.** The monthly link check finds it;
  the practice then shows "source not found on <date>" and drops to
  the bottom of Suggests.
- **A domain looks right and is wrong** (for example for-hire data read
  as city taxi). The signals check, the trap tests and the owner's
  change line limit it.
- **Cost looks too exact.** Every figure says "estimate" and "close" or
  "rough", and the fold names what it leaves out.
- **The 475-word bar is tight.** NYC Yellow's brief uses 250 of its
  260, so the rest of the Summary must fit 215. 49f.4 measures it
  first; the evidence cards close further if needed.
- **Spec 48 page work is still landing.** Lane F rebases on develop
  after the current page fixes merge, and touches no evidence
  component (their props come in I0.7).

## Files and owners

Shared files belong to the integrator. No two lanes write one file.

| Area | Files | Owner |
|---|---|---|
| API | `api/openapi.yaml` (written-brief, domain, `price_test` kind enum); generated `server.gen.go`, `client.gen.go`, `web/src/api/schema.ts`; handler stubs in `platform/api/writtenbrief.go` and `platform/api/domain.go` | Integrator (I0.1) |
| Shared ids | `understand/cube/roles.go` (lever `ask`), `act/program/values.go` (kind `price_test`, mode `place_hour`), `act/program/rules.go` (`kindsWithExecutor`) | Integrator (I0.3) |
| Prices and tags | new `platform/prices/*`; `org/limits.go`, `api/freeask_wire.go`, `appkit/ragenrich/ragenrich.go` switched to it; `infra/bin` tag | Integrator (I0.4) |
| Flows | `models/pipeline/flows_read.go`, `flows_kinds.go`, `flows.go`, `testdata/bindings.json` | Integrator (I0.5) |
| Derived measures | new `understand/askceap/derived.go`; `askceap/check.go`, `model.go` | Integrator (I0.6) |
| Evidence props | `FindingsCard.tsx`, `StandsOut`, `Quality` (a `hide` prop) | Integrator (I0.7) |
| Metering seam | new `platform/llm/metered.go` (the wrapper and its `Recorder` interface, no-op by default) and its wiring in `cmd/api/main.go`, `cmd/mcp/*`, `cmd/proposer/main.go`, `cmd/app-rag-enrich/main.go` | Integrator (I0.8) |
| Metering writers | the `Recorder` in `platform/store/costledger.go`; `appkit/ragenrich/aws.go` (embed call through the wrapper); `platform/athenarun/run.go`; `services/cmd/api/limits.go` `Settle` | Lane C |
| Family context | new `platform/store/costfamily.go` (`WithFamily`, `FamilyOf`), set in the API router and the event handlers | Integrator (I0.8) |
| Infra | `infra/lib/control-stack.ts` (env, IAM for `s3tables:ListTables`, `s3:ListBucket` on landing, `ce:GetCostAndUsage`, the monthly rule), `infra/lib/understanding.ts` | Integrator (I0.8, I1) |
| Hourly Lambda | the `understandingRefresh` handler in `services/cmd/api` that calls the snapshot writers | Integrator (I0.8) |
| Knowledge | `platform/kb` builder: kind `practice` | Integrator (I1) |
| Composer | new `understand/writeup/*` (facts, pick, words, check, templates, store, handler body) | Lane A |
| Built | new `understand/built/*` | Lane B |
| Runs and cost | new `understand/writeup/runs.go`, `cost.go`; new `platform/store/costledger.go`; new `services/cmd/costcheck/*` | Lane C |
| Domain and playbook | new `playbook/*.yaml`, `playbook/embed.go`; new `understand/domain/*` | Lane D |
| Finder texts | `understand/findings` text builders (Requirement 9.6) | Lane D |
| Actions | new `act/program/askplace.go`, `act/program/pricetest.go`; `act/arbiter/budget.go`, `act/chooser/chooser.go`, `cmd/executor`, `understand/cube/actions.go`, `platform/api/model_actions.go` | Lane E |
| Web | new `web/src/pages/data/WrittenBrief.tsx`; `Summary.tsx`, `DataHomeLayout.tsx`, `Brief.tsx`, `Proposals.tsx`, `Proposals.test.tsx`, `summaryBudget.test.tsx`, e2e tests | Lane F |
| Fixtures | `web/src/test/fixtures/written-brief/*.json`, `services/internal/understand/writeup/testdata/*.json`, `understand/built/testdata/tables.txt` (account id replaced) | Integrator (I0.2) |
| Docs | README, `docs/*` | Integrator (49.P) |
