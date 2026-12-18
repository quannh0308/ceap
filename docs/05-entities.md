# CEAP: entities

**Status:** draft for review, 2026-12-09.

**Summary:** CEAP has 17 entities in three groups, plus the units, roles and owners of milestone 41a: Define (what the
customer brings and wants), Run (one pass of the flow) and Learn (what came
back and what it taught). Some entities are flows, such as a Run. Some are
computed and never stored, such as a Proposal or a Readout. Section 3 says
where each stored one lives. The shared names are fixed in
`.kiro/steering/structure.md`.

The diagram in section 4, Relationships, shows how the entities link.

## 1. Logic entities

A logic entity is a concept the code reasons about. It has a meaning and a
lifecycle, whether or not it has its own row.

### Define: what the customer brings and wants

| Entity | What it is | Key fields | Example (invented) |
|---|---|---|---|
| **Dataset** | one source of customer data, versioned on each load | id, version, source, row count | `orders` v3, 1,067,371 rows |
| **Column profile** | stats for one column, plus the role the customer confirmed | name, type, null rate, distinct count, role (`key`, `time`, `pii`, `value`), LLM note | `description`: string, 0.4% null, role `value` |
| **Subject** | the thing a gap is about, named by a key column | dataset, key column, key value | `stock_code` = 85123A |
| **Program** | one YAML spec: how to find gaps, which actions may close them, budgets, holdout, success | id, version, spec, main dataset, joins (name to dataset, up to 4), status (`draft`, `active`, `paused`) | `catalog-fill` v2, active |
| **Action option** | one action kind a program allows, with its settings | kind, method, threshold, channel, who | `auto_fill`, `lookup_same_key`, min confidence 0.9 |
| **Budget** | a daily cap that the arbiter enforces | scope (program or shared), key, cap, used | asks per owner per day: 20, used 7 |
| **Executor config** | how one action kind reaches the outside world for one program | kind, target, secret reference, status (`ok`, `failing`) | `ask` by webhook, status `ok` |
| **Role pack** | a versioned file of column meanings (pack roles), value words and outcome templates for one domain; a family reads general and the pack its data suggests until a person confirms another, never shop by default | id (`<name>@<version>`), pack roles (name, kind), tables, words, outcome templates | `bank@1.1.0`, suggested for `card_episodes` by `is_fraud` |
| **Outcome template** | a pack's ready label definition, in one state on the family's data: can learn, needs more data or cannot test fairly | name, label, entity, needed roles, label time, who learns it | fraud: "The transaction is fraud", learned by the Fraud check app |
| **Personal column** | a column that holds personal data; raw values stay in the personal store, the shared lake holds `<column>__h` | column, kind, reason, normaliser | `so_dien_thoai`, phone, `phone@1` |

### Know: what the data is and what is wrong with it

| Entity | What it is | Key fields | Example (invented) |
|---|---|---|---|
| **Story** | what one row is, what the data is good for, and what it needs; the language model words it, the counts come from the findings | about, good for, needs, source (`llm`, `rules`) | "Each row is one product line of an invoice" |
| **Check** | a named rule over one dataset; built in, proposed by the language model, or learned | id (`<kind>:<column>`), kind, column, rule, source (`built_in`, `proposed`, `learned`), status | `not_empty:description`, built in |
| **Finding** | the result of one check on one dataset version; a `relation` finding comes from a combined program's run and counts rows with no match in a joined dataset | check, failing rows, share, up to 5 masked examples, previous count, fillable share, fit, joined dataset | 4,382 rows have no description, 92% fillable |
| **Data need** | data the dataset does not have, or a role column empty on more than 5% of rows; required by a template, measured, or proposed by the language model | id (`template:`, `measured:` or `proposed:<column>`), what, why, unlocks, reach rows, effect, suggested column, status | "customer_id is empty on 243,007 rows (22.8%)", measured |
| **Data request** | a data need sent to the dataset's owner, with the owner's answer | need, channel (`copy`), status (`open`, `accepted`, `declined`, `delivered`), sent at, rows and unlocks at the time of asking | open since 2026-12-13 |
| **Fit** | the cheapest action kind that can close a finding, with a reason; computed when read | kind, `label` (display text), reason, template, goal | Auto-fill with `catalog-fill` |
| **Clean rule** | a plain bound on a column role, stored as data and inlined as a `WHERE` predicate in every query CEAP writes (46a) | name, kind (`error`, `reversal`, `drop`, `refund`: a negative transaction amount with no code, a likely refund or reversal), column, op, value, unless column and codes | "negative fare amount with no reversal code": `fare_amount < 0`, unless `payment_type` is 3 or 4 |
| **Cube** | one aggregate row per cell of the shape's grain for one dataset version, written by the cube step (46a) | shape (`trip`, `transaction`, `snapshot`, `log`), grain, keys, rows, clean rows, sums, empty and rule counts, digests | trip cell: 2016-01, 19:00, weekday, zone 237 |
| **Data story** | at most 6 statements told from the cube, each with one number, its denominator, its SQL and a chart; with the rule counts and the field starts (46a) | statements, clean drop per year, rules, starts, repeats, cube time | "Rides fell 25.9% from 2011 (176,887,259) to 2016 (131,131,805)" |
| **Field start** | empty rows the source explains: not recorded before a month, missing for a run of months, a charge that starts, or not set while another column holds one value (46a) | dataset, column, kind, month, value, rows | "Not set while tenure is 0: all 11 empty rows have tenure 0" |
| **Owner role** | the role an owner holds for a family, one of three the shape offers (46b) | id (`operator`, `regulator`, `fleet_owner`; `retention_lead`, `pricing_lead`, `finance`; `risk_lead`, `finance`, `product`; `service_owner`, `oncall`, `capacity`), the levers it holds, the goal it serves when the brief names none |
| **Asked question** | one question the engine asked for a goal and role, from a template with filled slots, and its answer from the cube (46b) | template, slots, metric and formula, columns, method (`aggregate`, `natural_experiment`, `model`, `holdout_test`), readiness (`ready`, `needs_enrichment`, `needs_test`, `cannot_answer`), cost in USD, value, confidence and actionability with a reason each, rank; answer strength (`observed`, `estimated_from_change`, `proven_by_test`), SQL, every number in `numbers`, the noise band of a change, its limits and a proposed test |
| **Enrichment source** | an outside table CEAP may join to a family's cube, with the terms it is used under (46c) | id, title, license (a named license, `public domain` or an https terms link; never empty), terms page, join key, date range, refresh rule, size, load (`import` through the S3 or URL import, `table` read at once), load cost estimate, what it unlocks | `weather_central_park`: GHCN-Daily `USW00094728`, 2011-01-01 to 2016-12-31, public domain, joins on date |
| **Enrichment proposal** | a source a ranked question needs, when it raises that question's readiness (46c) | source, status (`proposed`, `loading`, `loaded`, `failed`), questions it unlocks with the readiness before and after, months it overlaps the data, dataset and version of the load | "Daily weather, Central Park: 72 months overlap; question 6 from needs enrichment to ready" |
| **Business action** | one thing the owner can do, made from the ranked answers of one lever under one goal (46d) | goal, lever, kind (`guidance`, `route`, `ask`, `review`, `plan`), what, where, expected effect and strength or "Effect unknown, needs a test.", who, next rung, the lead question and its evidence, "weak: use for ranking only" when its model is weak | "Send busy here now guidance by zone and hour to your dispatch system: weekdays 7:00 to 18:59, 15 treated zones, 15 held out" |
| **Ask check** | who CEAP can ask in a family's data (46d) | mode (`ask`, `route`, `none`), person key, contact column, what is possible and what is not | "This data has no rider id. CEAP cannot message or follow one rider." |
| **Guidance plan** | the guidance program CEAP proposes for trip data (46d) | message, schedule, hours, 50% share, seed, matched pairs (treated, held, rides, speed), A/A power check (pairs, weeks, minimum detectable effect, target, weeks needed), goal conflict, replay, data end | 15 pairs; the test can see 4.2% in 4 weeks; the target is 5% |
| **Guidance test** | a started guidance test (46d) | plan, window start and end, goal metric, program spec and gaps SQL, the version it started on, who started it | starts 2017-01-01, ends 2017-01-28, waiting for new data |
| **Need check** | whether a family's data needs one known source, with the evidence (46c) | source, needed, reason | "pu_location_id holds a zone id in 72 of 72 months, so no point-to-zone join is needed" |

| **Source** | a place imports copy from: an S3 bucket and prefix, or one https URL; owned by one unit | id, kind (`s3`, `url`), target (`ingest`), bucket, prefix, include, access (`open`, `bucket-policy`), owner account, URL, last check | `noaa`, `noaa-ghcn-pds/csv/by_year/`, `180?.csv`, open |
| **Import** | one copy of a source into one dataset version, with its estimate | source, version, estimate (files, bytes, USD, inputs), started by | 10 files, 703 KB, under 0.01 USD |

### Run: one pass of the flow

| Entity | What it is | Key fields | Example (invented) |
|---|---|---|---|
| **Run** | a flow: one execution of a program through the 7 stages | id, program version, mode (`preview`, `live`), stage, status, datasets read (name, dataset, version) | run r-0412, live, stage `execute` |
| **Approval** | a person's yes for a run before anything executes | run, approver, time, scope (`run` or `policy`) | approved by the admin user |
| **Gap** | one thing missing or wrong on one subject, found in one run | run, subject, gap type, evidence | 85123A has no description in 38 rows |
| **Proposal** | one action option scored for one gap: value, cost, confidence | gap, kind, value, cost, confidence | auto_fill: confidence 0.97, cost 0 |
| **Action** | the chosen proposal for a gap, or a holdout (control group) marker; it is what executes | id, gap, kind, arm (`treated`, `holdout`), status, alternatives | auto_fill, treated, `done` |

### Learn: what came back and what it taught

| Entity | What it is | Key fields | Example (invented) |
|---|---|---|---|
| **Result** | what an executed action returned | action, type (`answer`, `filled_value`, `job_status`, `receipt` with `sent`, `skipped` or `failed`), value, time | filled "WHITE HANGING HEART T-LIGHT HOLDER" |
| **Outcome** | the program's success metric for one gap, treated or held out | gap, arm, success, measured at | success: yes, after 2 days |
| **Readout** | a flow output: the program's result over a window, treated vs holdout | program, window, rates, uplift (treated minus holdout), 95% interval | answers per 1,000 asks: 212 vs 31 |
| **Model** | a trained scorer for one program decision | name, target, features | `response-propensity` |
| **Model version** | one trained copy with its metrics: the champion model or a challenger | version, metrics, status (`candidate`, `champion`, `rejected`, `retired`, `failed_checks`, `no_labels`), reason, recipe, trust (milestone 38) | v5, champion |

### Organize: who owns what and who may do what (milestones 41a to 41e)

| Entity | What it is | Key fields | Example (invented) |
|---|---|---|---|
| **Organization** | the root unit of the one tree; milestone 41 has one per deployment | id (`default`), name, root unit | Example Group |
| **Org unit (unit)** | one node of the tree, of any depth up to 8 levels | id, name, kind, parent, unit path | Customer care, team |
| **Kind** | a free label on a unit, 1 to 40 characters; CEAP decides nothing by it | text | `business unit`, `team`, `region`, `branch` |
| **Unit path** | the unit ids from the root to a unit; only unit records store it | ids | `/u_root/u_retail/u_care` |
| **Owning unit** | the one unit that owns a dataset, program, model, memo or report | unit id on the owner item | `u_root` for every object after the move |
| **Member** | a person with a role on a unit, known by the `sub` of their sign-in token | sub, unit, role, who gave it, when | tuan@example.com, scientist on Customer care |
| **Role** | one of five fixed roles; each holds the rights of the roles before it; a role on a unit holds on its whole subtree | `viewer`, `analyst`, `scientist`, `approver`, `admin` | approver |
| **Right** | what a role allows | `read`, `analyse`, `build`, `approve`, `administer` | `approve` needs approver or admin |
| **Reach** | the objects a person may see: those owned by a unit in the subtree of a unit where the person has a role, plus objects granted to such a unit or a unit above it | computed | a Customer care admin reaches Customer care only |
| **Run approver list** | the `ApproverIDs` of a program's executor config; people on it approve that program's runs and get no wider role | person subs | the review request program's approvers |
| **Declaration** | the right an API operation needs and the object it acts on, written on the operation in `api/openapi.yaml` (`x-ceap-right`, `x-ceap-object`, `x-ceap-also`); milestone 41b1 | right, object form, second object | `getDataBrain`: `read` on `dataset:path.id` |
| **Guard** | the code generated from the declarations that every caller acting for a person goes through: the web app, the MCP tools and the ops agent; it answers 404 outside reach, 403 inside reach without the right | operation, person (`sub`), objects | `services/internal/platform/access/guard_gen.go` |
| **Shadow refusal** | a refusal the guard logs in mode `log` without refusing, so an admin sees what `on` would refuse | operation, person, object, right, status | `access_denied_shadow`, `GetDataBrain`, `dataset:paysim`, 404 |
| **Run approval rule** | who may approve a program's live run: `approve` on its owning unit, or a place on its run approver list together with `build` there; checked again at each use of an approval token | program, person | a listed scientist of Fraud approves; a listed viewer does not |
| **Unit filter** | the `unit` query parameter of a list; it keeps the objects owned in that unit's subtree, and a unit outside reach answers 404; milestone 41b2 | unit id | `GET /datasets?unit=u_fraud` |
| **Unit reach** | the reach of the unit that owns an object, used when the system works for that object: question mining, link discovery, the data home and the brain of a family use the reach of the family's owning unit | unit, as a scientist of it | mining `olist_orders` uses Orders and delivery's reach |
| **Link grant rule** | a family takes a dataset of another unit only through a `use` grant, and joins on a hashed personal key (`__h`) only when that grant has `joinHashed` | grant level, `joinHashed` | `paysim` joins Olist only with a `use` grant to Orders and delivery |
| **Hidden personal fields** | a person who holds a dataset only through a grant gets its responses without the personal column findings (`schema.personal`, `roles.personalData`) and with `personalHidden: true` | `personalHidden` | a Payments analyst reading Customer care's reviews |
| **Personal read role** | the IAM role `ceap-<stage>-personal-read`: a session of it reads only the personal table `ds_<tag>`, where the tag `dataset` is set by trusted code; the executor and the probe job may assume it; milestone 41c | tag `dataset`, at most 1 h | the executor reads `ds_bank_clients` to send an ask |
| **Run secret** | the session credentials of the personal read role for one Glue run, in `ceap/<stage>/personal-run/<id>`; the job deletes it at its end, and each start deletes those older than 2 h | access key, secret key, session token, dataset | `ceap/dev/personal-run/1f3a...` |
| **Program read rule** | a program that reads a dataset of another unit needs a `use` grant, and a join on a `__h` column also needs `joinHashed`; checked at save and at each run start | program, dataset, grant | `olist-review-request` joining `paysim` is refused without a grant |
| **Job unit** | the `--unit` argument of every job start: the unit that owns the job's object, or the root unit when the object has no owner item | unit id | `--unit u_fraud` on a run of `fraud-check` |
| **Steward** | the one person who answers for a dataset's meaning and quality; a person with a role on the owning unit; milestone 41d | `steward` on the owner item | `tuan` for `olist_order_reviews` |
| **Grant** | lets one other unit and its subtree read an object (`read`) or also use it as a job input (`use`); never build, approve or administer; it ends after 90 days unless renewed | object, unit, level, `joinHashed`, expiry | `paysim` to Orders and delivery, `read`, until 2027-03-16 |
| **Grant notice** | the message the daily sweep writes for the admins of both units 7 days before a grant ends | unit, text, time | "The read grant of Orders and delivery on the dataset paysim expires on 2027-03-16" |
| **Data request inbox** | the open data requests of one dataset; it sits under the dataset, so it follows the dataset when it moves; approvers of the owning unit or a unit above it, and the steward, answer them in Programs > Requests | dataset, need, status, who answered | a request for `customer email` on `olist_order_reviews` |
| **Unit channel** | how a unit's data requests are also delivered, by copy, a signed webhook or a hand-off file; it holds on the subtree unless a lower unit sets its own | channel, url, secret name | a webhook on Retail |
| **Channel set before units** | the channel a dataset kept from before milestone 41, when it differs from the root unit's; it wins over unit channels for that dataset | channel | `webhook` on `paysim` |
| **Limit** | a unit setting that caps its subtree: the AI budget and the Data jobs budget (Glue jobs, copies and large queries) in US dollars per month, and the contact rules; no value means the value of the unit above holds; a child is never above its parent | `aiUsdMonth`, `glueUsdMonth`, `asksPerPerson30d`, `quietHours` | Retail: 20 USD Glue a month, 4 asks per person in 30 days |
| **Unit spend** | what a unit and its subtree spent this month on model calls or Glue jobs, and what running Glue jobs hold | spent, reserved | Retail Glue: 4.10 USD spent, 0.44 USD held |
| **Glue reservation** | the largest cost of one heavy step (the run's own workers times its timeout times 0.44 USD, or a copy's or query's estimate), held on every unit of its path from the start to the end of the step; with no Glue limit on the path the stage limit `limits.dataJobsUsd` holds on the root unit (milestone 43b) | units, amount, until | 0.44 USD for a 2 DPU, 30 minute job |
| **Contact rule** | the most asks per person in 30 days and the quiet UTC hours; the strictest value on the program's path holds, and asks by every unit count toward one person by the person's hash | asks, quiet hours | 4 asks, quiet from 21 to 7 UTC |
| **Unit picker** | the button in the top bar that sets the unit you work in; it lists only units in your reach, and "All of <unit>" picks a unit with every unit below it; the pick stays in the URL as `?unit=`; milestone 41e | unit id | "Example Group › Retail › Customer care" |
| **Rollup** | a number of a unit's whole subtree: the unit's own part plus the rollup of each child unit; each rollup number is a `derived` pin over the pins of the child units | members, datasets, rows, models, models in attention, memos waiting, spend this month | Retail rows: Orders and delivery 245,042 + Customer care 198,665 = 443,707 |
| **Audit index item** | one item per audit entry under the unit that owned the entry's object at the time, written in the same transaction as the entry, so the trail of one subtree reads without a scan; it never changes the entry | unit, entry key (`ref`), unit path | `AUDITIDX#u_care` for "Accepted the proposal ..." |
| **Fixed principal** | a caller that is not a person and whose role is set in code: the ops agent is a viewer of the root unit, so it reads every object and changes none | name, role | `agent`, viewer of `u_root` |

## 2. Lifecycles

| Entity | States, in order | Who moves it |
|---|---|---|
| Program | `draft` -> `active` -> `paused` -> `active` | the customer; a failed readout pauses nothing on its own |
| Run | `started` -> `gaps_found` -> `actions_chosen` -> `arbitrated` -> `awaiting_approval` -> `executing` -> `capturing` -> `completed`, or `failed` | Step Functions; `awaiting_approval` waits for a person or a policy |
| Action | `chosen` -> `held_out` or `queued` -> `executed` -> `result_captured`, or `failed` | arbiter, executor, result API |
| Executor config | `unchecked` -> `ok` or `failing` | a test call when saved, and every failure |
| Model version | `candidate` -> `champion` or `rejected`; `champion` -> `retired`; a version whose labels fail a check is written as `failed_checks` and one with too few labels as `no_labels`, and neither is trained; the brain path writes `champion`, `rejected`, `failed_checks` or `no_labels` directly | the training workflow or the brain job, by the promotion rule |
| Check (proposed) | `proposed` -> `accepted`, `edited` or `rejected` | the language model proposes; a person decides |
| Finding | written -> replaced on the next run of its check -> read with the previous version's count | the checks and anomaly jobs; a rerun gives the same items |

A **preview** run stops after `arbitrated`. Nothing executes and no budget is
used.

## 3. Data-store entities

Every stored entity has one home. Iceberg tables live in namespace `ceap`.

| Store | Entity | Location and key |
|---|---|---|
| S3 landing bucket | raw upload | `landing/<dataset>/<upload-id>/<file>` |
| Iceberg | Dataset rows | `ds_<dataset>`, partitioned by version and a time grain (tables from before milestone 43: by ingest day) |
| Iceberg | Sample of each version | `ds_<dataset>__sample`, with `_sample_weight` (milestone 43c) |
| Iceberg | Cube of each version | `ds_<dataset>__cube`, partitioned by version and append partition, one row per cell with its `grain` (milestone 46a) |
| DynamoDB | Cube state: built, building, failed or skipped, with totals, rule counts and repeats | `CUBE#<dataset>` / `VERSION#<n>` |
| DynamoDB | Data story told from the cube | `STORY#<dataset>` / `VERSION#<n>` |
| DynamoDB | Owner role of a family | `ROLE#<family>` / `LATEST` |
| DynamoDB | Questions asked of a family version for one role | `ASKED#<dataset>` / `VERSION#<n>#<role>` |
| DynamoDB | A family's enrichment source, its load state and, for the zone polygons, the pairs of zones that touch | `ENRICH#<family>` / `SOURCE#<id>` |
| DynamoDB | A family's started guidance test | `GUIDANCE#<family>` / `TEST` |
| Iceberg | A loaded enrichment source (weather, zone lookup, for-hire trips) | `ds_<source>`, loaded by the import and ingest steps like any dataset |
| Iceberg | Column profile | `profiles` (dataset, version, column) |
| DynamoDB `ceap-<stage>-state` | Dataset record, confirmed roles | `DATASET#<id>` / `VERSION#<n>` |
| DynamoDB | Program, with its action options | `PROGRAM#<id>` / `VERSION#<n>` |
| DynamoDB | Confirmed role packs of a family | `PACKS#<family>` / `LATEST` |
| Iceberg, personal table bucket | Raw personal values | `ceap-<stage>-personal`, `ceap.ds_<dataset>` (column, kind, normaliser, hash, value) |
| DynamoDB | Executor config | `PROGRAM#<id>` / `EXECUTOR#<kind>` |
| DynamoDB | Budget use | `BUDGET#<scope>#<key>` / `DAY#<yyyy-mm-dd>` |
| DynamoDB | Run and its Approval | `PROGRAM#<id>` / `RUN#<runId>` |
| DynamoDB | Action, with the losing proposals in `alternatives` | `RUN#<runId>` / `ACTION#<actionId>` |
| DynamoDB | Model version record | `MODEL#<name>` / `VERSION#<n>` |
| DynamoDB | Story, with the schema | on the Dataset record |
| DynamoDB | Check (proposed and accepted) | `CHECK#<dataset>` / `<checkId>` |
| DynamoDB | Finding | `FINDING#<dataset>#<version>` / `<checkId>` |
| DynamoDB | Proposed data need | `NEED#<dataset>` / `proposed:<column>` |
| DynamoDB | Data request | `NEED#<dataset>` / `REQUEST#<needId>` |
| DynamoDB | Organization | `ORG#default` / `META` |
| DynamoDB | Unit, with its path and rev | `UNIT#<unit>` / `META`; `gsi1` `ORGUNITS#<org>` |
| DynamoDB | Member (a role on a unit) | `MEMBER#<sub>` / `UNIT#<unit>`; `gsi1` `UNITMEMBERS#<unit>` |
| DynamoDB | Person seen at sign-in or by the move | `PERSON#<sub>` / `META`; `gsi1` `PEOPLE#<org>` |
| DynamoDB | Owner of an object | `<KIND>#<id>` / `OWNER`; `gsi2` `UNITOBJ#<unit>` |
| DynamoDB | Stage access switch (`off`, `log`, `on`) | `ORGCONFIG` / `ENFORCE` |
| DynamoDB | Grant | `GRANT#<KIND>#<id>` / `UNIT#<unit>`; `gsi1` `UNITGRANTS#<unit>` |
| DynamoDB | Steward index | `gsi1` `STEWARD#<sub>` on the owner item |
| DynamoDB | Data request in the inbox | `INBOX#<dataset>` / `T#<time>#<needId>` |
| DynamoDB | Grant notice | `NOTICE#<unit>` / `T#<time>#<kind>#<id>`, kept 30 days |
| DynamoDB | Unit spend | `BUDGET#UNIT#<unit>#<ai or glue>` / `MONTH#<yyyy-mm>` |
| DynamoDB | Glue reservation | `RESERVE#<id>` / `META`; `gsi1` `RESERVATIONS` while open |
| DynamoDB | Audit index item | `AUDITIDX#<unit>` / `T#<time>#<id>` (the entry's own sort key), with `ref` and `path` |
| DynamoDB | Asks to one person in a 30-day window | `BUDGET#shared#person30:<hash>` / `WINDOW#<n>` |
| Iceberg | Gap | `gaps` (run, subject, gap type) |
| Iceberg | Action, copied for analytics | `actions` |
| Iceberg | Result | `results`, written by Firehose |
| Iceberg | Outcome | `outcomes` |
| Iceberg | Features and batch scores | `features_<program>`, `scores_<program>` |
| S3 artifacts bucket | model file | `models/<name>/<version>/model.json` |
| S3 proof bucket (stages with `proofBucket` only) | repeated public logs for a scale proof, kept 7 days | `ceap-<stage>-proof-<account>`, `hdfs-1b/logs/batch=<b>/copy=<k>/part-<p>.gz`, `telco/network/` |
| Iceberg | Per-run distinct sketches of an append dataset, read by the profile (39c2) | `ds_<dataset>__sketch` (`_run`, column, HLL sketch) |
| Secrets Manager | webhook and tool secrets | `ceap/<stage>/<program>/<kind>` |
| Step Functions | Run execution history | one execution per run, named by run id |
| EventBridge | stage changes | events on bus `ceap-<stage>`, see structure.md |

**Not stored:**

- **Proposal** is computed by the chooser and kept only as `alternatives` on
  the chosen Action, so any choice can be explained.
- **Readout** is computed from `outcomes` by an Athena query when it is asked
  for, and cached for 1 hour.
- **Subject** is a key value inside the dataset, not a row of its own.
- **Fit** is computed from a Finding and the installed apps each time the
  dataset is read, so installing a template changes it at once. The
  "what it needs" points of the Story are built the same way.
- **Template and measured data needs** are computed from the app manifests'
  `requires` and the column profile each time they are read. A request
  whose need is no longer raised shows as delivered, with the rows now
  actionable and the templates now available.

## 4. Relationships

```mermaid
erDiagram
  DATASET ||--o{ COLUMN_PROFILE : has
  DATASET ||--o| STORY : described_by
  DATASET ||--o{ CHECK : checked_by
  CHECK ||--o{ FINDING : finds
  FINDING ||--o| FIT : proposes
  PROGRAM }o--|| DATASET : reads
  PROGRAM ||--|{ ACTION_OPTION : allows
  PROGRAM ||--o{ BUDGET : uses
  PROGRAM ||--o{ EXECUTOR_CONFIG : has
  PROGRAM ||--o{ RUN : starts
  RUN ||--o| APPROVAL : needs
  RUN ||--o{ GAP : finds
  GAP ||--|{ PROPOSAL : scored_as
  GAP ||--o| ACTION : closed_by
  ACTION ||--o| RESULT : returns
  GAP ||--o| OUTCOME : measured_by
  PROGRAM ||--o{ MODEL : trains
  MODEL ||--|{ MODEL_VERSION : has
```

## 5. Rules the entities keep

- A Gap has at most one Action per Run. A held-out Gap still gets an Action
  row with arm `holdout`, so the Outcome join is complete.
- An Action never executes in a Run that has no Approval.
- A Budget's `used` never exceeds its `cap`. The arbiter writes it with a
  conditional update.
- A Run always points to one Program version, so a readout can be traced to
  the exact spec that produced it. It also records the version of every
  dataset it read, so a replay of a combined program reads the same rows.
- On the program model path, a Model version becomes the champion model
  only by beating the current champion model (or the rule baseline when
  there is none) at the same budget. On the
  brain path, it becomes the champion model only by beating the rule
  baseline on the test set; a rule change retires the champion model.
  On both paths it also needs passed label checks and a calibration
  error of at most 0.05 after calibration.
- A Finding's examples never show a personal-data value.
- A proposed Check runs only after a person accepts it, and only if its rule
  reads this dataset's columns and nothing else.
