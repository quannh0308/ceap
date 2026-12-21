<img src="web/public/logo.svg" width="72" height="72" alt="CEAP logo: a loop around a data point that leaves as an arrow forward">

# CEAP

<!-- story:start -->
**CEAP reads your data, learns what drives it, picks where to act next, and checks whether it worked. In your own AWS account.**

1. **Understand your data:** A plain story of every table, a chart per column, built-in checks, a demand forecast and a scan for unusual rows.
2. **Pick targets:** Programs already pick customers to act on within daily budgets. Next, a model picks busy zone-hours. *(coming, [task 50d](.kiro/specs/50-model-pipelines-that-pick-targets/tasks.md))*
3. **Measure the result:** A control group that CEAP leaves alone on purpose shows what the actions changed. Next, the same for model picks. *(coming, [task 50f](.kiro/specs/50-model-pipelines-that-pick-targets/tasks.md))*

### Example: a taxi company

The taxi company imports its trip data into CEAP, in its own AWS account. CEAP stores the data. It then builds models that forecast demand by zone and hour, and flag zones that act unusually. Another model predicts trip time. *(coming, [task 50c](.kiro/specs/50-model-pipelines-that-pick-targets/tasks.md))* A daily scoring run picks the zone-hours where demand will be high or trips will be slow. *(coming, [task 50d](.kiro/specs/50-model-pipelines-that-pick-targets/tasks.md))* It filters them, so no zone gets the same alert twice in an hour and no driver who opted out gets a message. *(coming, [task 50d](.kiro/specs/50-model-pipelines-that-pick-targets/tasks.md))* It sends them to the company's own dispatch system or driver app. *(coming, [task 50e](.kiro/specs/50-model-pipelines-that-pick-targets/tasks.md))* Afterwards, a measure step compares them with control zone-hours. *(coming, [task 50f](.kiro/specs/50-model-pipelines-that-pick-targets/tasks.md))* Each model retrains when new data arrives. A weekly training run puts a new model live only if it predicts a later time window better than the old one. *(coming, [task 50c](.kiro/specs/50-model-pipelines-that-pick-targets/tasks.md))*

Trip data names no driver, so the driver opt-out needs the company's own driver list.

### Three pipelines per model *(coming, [task 50b](.kiro/specs/50-model-pipelines-that-pick-targets/tasks.md))*

Each model runs as three pipelines. Each pipeline is a chain of blocks, and you can swap any block for another that fits.

- **Experiment:** Tries a few settings on a sample, under a cost cap, and keeps the best one. *(coming, [task 50g](.kiro/specs/50-model-pipelines-that-pick-targets/tasks.md))*
- **Weekly training:** Retrains the model, and keeps the new one only if it does better on a later time window. *(coming, [task 50c](.kiro/specs/50-model-pipelines-that-pick-targets/tasks.md))*
- **Daily scoring:** Scores, filters and picks the targets, sends them, and measures them afterwards. *(coming, [task 50d](.kiro/specs/50-model-pipelines-that-pick-targets/tasks.md))*

<!-- map:start -->
### The flow, and where its code lives

```text
1. Data in      services/internal/ingest       dataset records, uploads, S3 and URL imports, log runs, personal values split
2. Understand   services/internal/understand   story, checks, needs, data home, packs, business questions, clean rules, cube story, question engine, enrichment, business actions, guidance plans
3. Act          services/internal/act          programs (with the guidance kind), gaps, chooser, arbiter, executors, result capture for Prove
4. Prove        services/internal/prove        holdout readouts, memos, reports, pins, audit
5. Model loop   services/internal/models       brain, registry, candidate gate, pipeline cards, health, remedy
   Platform     services/internal/platform     API, MCP, access, store, LLM, apps, org

services/cmd    api                     REST API Lambda
                mcp                     MCP server, Lambda and stdio
                worker                  work queue Lambda: long pulls and loads
                proposer                schema proposal Lambda (Bedrock)
                copier                  server-side S3 and URL copies into the landing bucket
                arbiter                 budgets and priority Lambda
                executor                runs each action, by kind
                scorer                  online score Lambda, in shadow
                installer               app install steps
                app-csv-url-connector   app: pull a CSV from a URL
                app-github-route        app: open an issue for the owner
                app-log-connector       app: name a source of log files
                app-rag-enrich          app: fill from matching rows
                app-slack-ask           app: ask a person in Slack
                ceap                    command line tool
                orgmove                 one-time move of records into the organization tree
                auditcopy               one-time copy of old histories into the audit log
                uploadproof             non-prod test Lambda: a generated large file uploaded in parts

jobs/src/ceap_jobs  ingest         file to Iceberg tables
                    profile        column profiles
                    logmine        log lines to event types (drain3), accuracy, the proof repeat
                    personal       personal values split and hashed
                    checks         built-in data checks, findings
                    anomaly        unusual rows scan
                    cube           one aggregate pass per version: the story, clean rules, field starts
                    rollup         per-product rollup of a family
                    status         per-record status columns
                    gaps           a program's gap SQL, eligibility
                    features       point-in-time features
                    outcomes       outcomes and holdout readouts
                    brain          learn outcome models
                    train          program model training
                    score          batch and online scoring
                    trust          training checks, calibration, recipe
                    monitor        drift and model health
                    remedy         the fix ladder, retrain
                    data           public data download, fixtures

infra/lib (CDK stacks) · web/src (React GUI) · apps/ (app manifests)
```

Each model follows one [lifecycle](docs/13-how-ceap-learns.md#the-model-lifecycle).
The state of every milestone is in the
[implementation plan](docs/04-implementation-plan.md).

### Architecture

People and agents reach one Go service layer. Data flows into Iceberg tables through gated Glue jobs.

<picture><source media="(max-width: 700px)" srcset="docs/figures/architecture-front-narrow.svg"><img src="docs/figures/architecture-front.svg" alt="Architecture 1 of 2: how people and agents reach CEAP"></picture>

<picture><source media="(max-width: 700px)" srcset="docs/figures/architecture-data-narrow.svg"><img src="docs/figures/architecture-data.svg" alt="Architecture 2 of 2: how data gets in, is checked and is queried"></picture>
<!-- map:end -->

### Measured on real runs

- 1,016 of 1,036 product descriptions present and right after CEAP acted; 0 of 147 in the control group (UCI Online Retail II, 1,067,371 rows). ([source](docs/proof/2026-12-13.md))
- 10 million rows ready in 24 minutes and a live run in 3 minutes, for about $0.47 of Glue compute in total. ([source](docs/10-scale-and-availability.md))
- Grounded Enrich wrote 195 of 200 hidden product descriptions right (97.5%); copying from a matching row got 28.0%. ([source](docs/09-reliability-and-ai.md))
- API reads at 50 requests per second: p95 131 ms, 99.92% answered (k6, 10 minutes). ([source](docs/10-scale-and-availability.md))
- The operations agent named the expected cause of 13 of 16 recorded failures, for $0.0058 in total. ([source](docs/09-reliability-and-ai.md))

### Who it is for

- Data teams that own customer, order or payment tables and must show what their work changed.
- Teams that already run on AWS and want the data to stay in their own account.

Not for:

- Dashboards only. CEAP acts; charts are a side effect.
- Real-time streaming. Runs are daily; online scores run in shadow beside them.
- Teams without an AWS account.

### Use case packs

- **Stop suspicious payments** (`fraud-check`, `anomaly-watch`): Which payments should wait until the account holder confirms them? Needs: a payments table with an amount, a time and an account id. CEAP does not score credit, decide loans or replace your fraud system.
- **Complete your product catalog** (`catalog-fill`, `catalog-fill-grounded`, `rag-enrich`, `data-insights`): Which products miss a description, and who can fill it? Needs: a product or order table with a product code and a description column. CEAP does not write marketing copy; it fills from your own rows or asks the owner.
- **Hear from your customers** (`review-request`, `slack-ask`): Which customers should we ask for a review, and how often? Needs: an order table with a delivery date and a customer contact. CEAP does not send bulk campaigns; it asks one person at a time within a daily cap.
- **Keep your data pipelines whole** (`data-fix`, `github-route`, `csv-url-connector`): Which daily loads missed data, and who fixes them? Needs: a table loaded by a scheduled job, with a load date. CEAP does not run your pipelines; it reruns the failed job or opens an issue for its owner.
- **Know your best and most at-risk customers** (`customer-value`): Who are your most valuable customers, and who is about to leave? Needs: a transactions table with a customer id, an amount and a time. CEAP picks the customers; your campaign tool contacts them. CEAP sends no campaign email.

### Safe by design

- Runs in your own AWS account. Your data does not leave it. ([source](docs/07-install-on-aws.md))
- Raw personal values (names, phones, citizen ids) stay in a separate store that only the loading job writes and the send step reads. Shared tables hold hashes, and a guard refuses any model call that holds a personal value. ([source](docs/15-company-data.md))
- A person approves the first real run of every program version. ([source](services/internal/act/gap/live.go))
- Budgets cap every action, for example asks per person per day. ([source](services/internal/act/arbiter/budget.go))
- App changes, accepted checks and agent proposals are written to an audit log. ([source](services/internal/platform/store/audit.go))
- Every program keeps a control group that CEAP leaves alone on purpose. ([source](services/internal/act/chooser/holdout.go))
<!-- story:end -->

| Understand your data | Pick targets | Measure the result |
|---|---|---|
| ![About this data](docs/images/gui/dataset.png) | ![A run](docs/images/gui/run.png) | ![A result against the control group](docs/images/gui/program-overview.png) |

### Try it

- Explore the GUI with demo data on your laptop, no AWS needed: `make web-demo`.
  A five-step retail bank tour on synthetic payments starts from the demo's
  first screen.
- Install it in your own AWS account: [install guide](docs/07-install-on-aws.md).
- Read [why CEAP](docs/11-why-ceap.md) for what it does for a bank, a shop or a marketplace.
- Read [how CEAP learns](docs/13-how-ceap-learns.md) for the terms every doc uses, for example test set, holdout (control group) and rule baseline.

## What problem does it solve?

Data has gaps all the time: a product with no description, an order with no
rating, a payment nobody has confirmed, a partition that never arrived.

- **One fix per team.** One team writes an imputation script, another sends
  emails, a third pages an owner. Nothing decides which action fits which gap.
- **People are asked too often.** Asking is the most expensive action, yet it
  is often the default.
- **Nobody measures the result.** Did the gap really close? Was the filled
  value right?

## How it works

Every gap goes through the same seven steps.

<picture><source media="(max-width: 700px)" srcset="docs/figures/flow-narrow.svg"><img src="docs/figures/flow.svg" alt="The flow: find a gap, pick the cheapest action that closes it"></picture>

1. **Find gaps**: what is missing or wrong, and where.
2. **Eligibility**: remove gaps that must not be acted on.
3. **Choose action**: best expected value minus cost. Each option carries a
   confidence score, which is not a calibrated probability.
4. **Arbitrate**: budgets across all programs: asks per person, API spend,
   job reruns.
5. **Execute**: one executor per action kind.
6. **Capture**: answers, filled values and job results come back as events.
7. **Measure**: did the gap close, and was the value right? Each program
   keeps a holdout (control group); auto-fill is checked on hidden known
   values.

| Action kind | Example |
|---|---|
| Ask | ask a buyer for a rating |
| Auto-fill | copy a description from another row with the same stock code |
| Enrich | geocode an address with an outside API |
| Fix | rerun the job that missed a partition |
| Hold | hold a risky payment until it is confirmed |
| Route | open an issue for the table owner |

**Know your data.** Before any program, CEAP looks at every new dataset
version: it writes a short story of what the data is, charts every column,
runs built-in checks and a learned scan for unusual rows, and proposes the
cheapest fix for each finding. For an empty column it measures how many
hidden values other rows fill right, so "CEAP can fill about 86% of
these" is a measurement, not a guess. Two apps installed by default,
`data-insights` and `anomaly-watch`, do this; "Fix it with a program" turns
a finding into a draft program.

A new use case needs a YAML spec and a SQL file, and no new code:

```yaml
program: catalog-fill
gaps: gaps.sql
subject: stock_code
actions:
  - kind: auto_fill
    method: lookup_same_key
    min_confidence: 0.9
  - kind: ask
    who: catalog_owner
    channel: webhook
choose: best_value_minus_cost
arbitration: { priority: 40, budget: { asks_per_owner_per_day: 20 } }
holdout: 0.10
success: description_present_and_correct
```

## Data home

Open a dataset and CEAP shows its family (the main table and the tables
linked to it) on one Summary page:

- **What it contains:** the family total, which adds up its tables, then
  one row per table with its name, row noun and rows, and up to 2 facts
  CEAP found. Products and Customers pages give one row per product and
  counts per customer group.
- **How good it is:** the share of values filled and the top issues, each
  naming its table and denominator and who can fix it: the data owner,
  customers or CEAP. A column that was not collected (filled in at most 1
  in 100,000 rows, or empty in every month before a date) and a column
  whose emptiness means "none" (such as `errors`) are not gaps.
- **How long it took:** the first and the latest load, end to end and per
  step, with rows, cost and the estimate.
- **What to do:** the main point. Actions are ranked by expected outcomes
  (treated records × chance) once CEAP has learned the outcome, else by how
  many records they reach. Expected outcomes are not the effect of the
  action; the effect needs uplift, which is planned.
  One click starts a daily or weekly campaign that asks
  customers for reviews, questions or photos, sends a data request to
  the data owner, or turns on status columns, a row per record with its
  next action.

On the real Olist data, the Summary shows 443,707 rows in 5 tables
(99,441 orders, 112,650 order lines), 32,951 products (162 with no
review) and 96,096 people, 95.0% of values filled. The top action, a
questions campaign for 93,358 people, waits for a contact column. See
[real data](docs/12-real-data.md) for the numbers and the
[GUI guide](docs/06-gui-guide.md#a-data-home) for how to start an action.

**Bank data.** A role pack tells CEAP what a domain's columns mean. On the
PaySim payments sample CEAP suggests the bank pack ("11 of 11 columns match
the bank pack"). Once you confirm it, the Summary opens with "Payments: 5,000 transactions
from 5,000 sender accounts, 57 marked as fraud (1.1%)", leads with the fraud
fact (fraud is 2.5 times as common for cash withdrawals: 2.8% of 1,060
rows, against 1.1% over all 5,000 rows), shows what the
data can answer (fraud: can learn, through the Fraud check app; dormant
accounts: cannot test fairly, because each account has 1 transaction) and
hides the product pages. See [company data](docs/15-company-data.md).
CEAP never reads data as a shop by default: a family reads the pack its
own columns suggest. On a card payments family of 24,937,300 rows the
bank pack wins because `is_fraud` reads as its label, and the first
action is "Learn which card payments are fraud: is_fraud marks 105,740 of
24,937,300 card payments (0.42%)", with 10 columns that give the label
away left out ([real data](docs/12-real-data.md#meaning-from-the-data-milestone-44b)).

**Log files at scale.** Name an S3 prefix or a URL of log files, and each
run reads only the new files, groups their lines into event types and adds
the rows to one dataset. On dev, 9 runs of HDFS v1 repeated with shifted
dates added 1,005,806,610 rows. Run 1 learned 38 event types, run 2 added 7
from the 660 lines run 1 left unmatched, and runs 3 to 9 matched every line
before mining and kept each id. The telco pack reads
subscribers, cells and network events, and refuses churn on a table that
says who left but never when. See [real data](docs/12-real-data.md).

**How CEAP read your data.** Each family has a Pipeline page: the eight
steps of loop 1, from problem framing to a decision policy, and the five of
loop 2, from monitor to gate. Each card shows what CEAP did, with live
counts, and its run state. Every number opens its source: the SQL and the
snapshots it read (with Run again), the job run, or the formula. On Olist,
5 tables hold 443,707 rows; 4 models were tested and 2 beat the rule; 10 actions are
ranked, 2 running and 2 blocked by the missing contact column. See the
[GUI guide](docs/06-gui-guide.md#a-data-home).

**Decide on one page.** Make a memo from a proposal or a model: six parts,
every number a pin, and an honest range. On Olist the watch on late
orders reaches 52 open orders; CEAP expects about 31 bad reviews, range 24
to 38 (a 95% predictive interval), and says the count is likely too high
because open orders get the rate of orders reviewed before delivery. Build
reports from pinned numbers and charts, see every model with what is at
stake per week, and read the audit trail of who decided what and what
happened after. Nobody can edit an audit entry, and each one has a locked
copy.

### A brain, not a rule book

CEAP uses a model only when it beats the rule baseline it replaces on a
time-based test set. Otherwise the rule decides, with band rates measured
on your own training examples, and CEAP says so. CEAP notices facts in
your data, predicts outcomes from your own history, ranks actions by
expected outcomes, acts and learns from what happened. See
[how CEAP learns](docs/13-how-ceap-learns.md).

Before it trains, CEAP checks that the labels support a fair test: enough
positives and negatives, labels old enough to be known, no customer or
other entity key in both the train split and the test set, and a screen
for target leakage that flags any single feature with an AUC above 0.98.
The screen is not a proof; the point-in-time feature build is the main
guard. A model also
needs calibrated chances, so that a 30% chance comes true about 30% of
the time. CEAP fits an isotonic calibration map on held-back training
examples, and the calibration error after it must be at most 0.05. Each
model card shows the recipe that made the model and 95% intervals on its
results. On the real Olist data (2026-12-15, version 9) the review-writer
model passed, with a top-10% gain over the rule of +20% and a calibration
error of 0.017. The bad-review and repeat-order models did not, so the
rule decides there. Limits: the ranking models of programs still serve
raw scores (their calibration only gates promotion), models trained
before milestone 38 show "Recipe not recorded", and the monitor sees only
a change of the features until new labels arrive. The bad-review rule has a training-serving skew: its band
"not delivered when reviewed" uses the delivery state at the review time,
which an open order does not have yet.

Simulated, not a real run: in the Olist `review-request` program, asked
customers answered 61.6% of the time and the control group 5.7%. A model
replayed the answers, so no ask went to a real person
([source](docs/proof/2026-12-13.md)). The `response-propensity` model
learned from these replayed labels; its versions 4 and 5 failed the label
checks, and its health page names the fix.

**Find the cause, then repair the cheapest way.** When the monitor flags
drift, CEAP finds where the error comes from: the slices of examples whose
log loss is above what their own base rate explains, ranked on one half of
the examples and confirmed on the other. On the planted Olist version (+5
days of delivery for orders in SP) it names buyer region = SP first for the
bad-review and review-writer models. Then the remedy ladder picks the
cheapest repair whose trigger holds: let the rule decide, recalibrate,
retune the threshold, retrain on a recent window with replay, fix
features, or a new model. Each rung has its own gate on records it did not
see and its own monthly cost cap. The weekly relearn is the retrain rung:
in Propose mode a better model waits for you, in Auto mode it becomes the
champion, and Roll back brings the old one back. See [how CEAP
learns](docs/13-how-ceap-learns.md).

<picture><source media="(max-width: 700px)" srcset="docs/figures/models-narrow.svg"><img src="docs/figures/models.svg" alt="How CEAP learns and scores: one training path in Glue"></picture>

**A first model, by itself (milestone 44c).** When a new version holds
a label column with at least 500 train and 100 test positives, CEAP
trains a capped first model by itself, for at most 0.50 USD. The
proposal card shows the measured numbers. Nothing scores or acts until a
person clicks Accept.

**Stage slots (milestone 44d).** An app can replace the features stage
or the model stage of one outcome. It runs under a slot role with no raw
personal columns, no outside network and no test labels, and the same
gates judge it against the default. On PaySim fraud the `features-sql`
app reached a PR-AUC of 0.994 against the default's 0.953 and became the
champion ([plan](docs/04-implementation-plan.md)).

### From a data story to a measured action

Milestone 46 reads the whole dataset once per version into a cube, one
grain per shape: trips, customers, payments or logs. On dev the cube of
962,681,221 NYC taxi rides costs about 0.50 USD on Glue Flex. The
Summary opens with a short data story. For the taxi data: rides fell
25.9% from 2011 to 2016, and weekday daytime trips move at 10.5-11.6 mph
against 19-25 mph at night ([spec 46](.kiro/specs/46-insight-you-can-act-on/requirements.md)).

CEAP then asks the questions that matter for the owner's goal and role,
answers each as far as the data allows, and labels the answer
*observed*, *estimated from a change* or *proven by test*. Outside data
(weather, taxi zones, for-hire trips) joins on the cube after a license
check. A business action such as "busy here now" guidance is measured
on 15 pairs of zones that do not touch, after an A/A power check.

<picture><source media="(max-width: 700px)" srcset="docs/figures/insight-narrow.svg"><img src="docs/figures/insight.svg" alt="From data to a measured action: the data story, questions and guidance"></picture>

### Ask CEAP, and see what it understood

**Ask CEAP in your own words (milestone 47, built).** A person types a
question into the Ask box of the Summary, or an agent calls the MCP tool
`ask_ceap`, for example "How many rides did Manhattan lose from 2015 to
2016?". A Bedrock knowledge base on S3 Vectors holds what CEAP
understood, never the rows. The model picks a typed query plan, code
checks it and runs the SQL in Athena under the cost check, and code
writes every number. The answer shows "CEAP read this as: ...", the
numbers, the strength label, the SQL and the data date. On dev, 130 test asks over six datasets, 3 phrasings by 3 runs (1,170 runs), gave 0 confident wrong answers; 57 of the 918 runs that have a true answer were declined or asked to clarify (6.2%). A free ask took 2.0 s at the median and 3.7 s at p95, and cost about 0.008 USD
([spec 47](.kiro/specs/47-ask-ceap-in-your-own-words/requirements.md)).

<picture><source media="(max-width: 700px)" srcset="docs/figures/ask-47-narrow.svg"><img src="docs/figures/ask-47.svg" alt="Built in milestone 47: ask CEAP in your own words"></picture>

**Understanding with models (milestone 48, planned).** After each load,
CEAP trains models that need no label in Glue: a zone x hour forecast,
groups of zones, cards or customers, unusual days and entities, and
what moved when a measure changed. Each output must beat a baseline or
pass a stability check before it shows. A Bedrock analyst proposes
ideas such as "yellow rides fell while for-hire pickups rose", and code
checks each one with SQL; rejected ideas are kept and counted. The
models drive actions such as a peak push through the owner's own app,
with control zones, waiting for a person's Accept
([spec 48](.kiro/specs/48-understanding-with-models/requirements.md)).

**The written brief (milestone 49, planned).** The Summary opens with a
short text in six parts: what CEAP analysed, what it learnt, what it
built, what runs on its own, what it costs a day and what it suggests.
Code picks stored facts and writes every number and every direction;
Bedrock writes only the words between them, and checks on the rendered
text refuse any other digit or direction word. The brief replaces text,
so the Summary stays within today's 475 words. CEAP names the domain,
for example "New York city taxi trips", only when the columns have
meanings, and checks practices from a cited playbook against the data.
For the taxi data it says plainly that a rush-hour extra is in force in
all 72 months and that the regulator sets the fare; the 2012 fare rise
applied to all hours, so it says nothing about peak pricing
([spec 49](.kiro/specs/49-the-written-brief/requirements.md)).

**Pictures in your pages (milestone 45, built).** The default
`drawings` app draws two pictures in this card style, from live state.
The Summary's **What CEAP understood** shows four lanes: your tables,
what CEAP read, what it can predict and how many actions it proposes.
Titles come from what the data means, for example "Taxi rides
2011-2016" and "Taxi-tip model (weak)", never from table ids. The
Pipeline tab's **Flows CEAP runs** shows each flow with its trigger,
last and next run, typical time, cost per run and per month, and the
steps that wait for you, then at most 3 proposed flows, dashed. An
admin can switch to the engineer view for AWS icons, resource names
and console links. Each flow is bound to the CDK stacks, and a test
fails when the two drift
([spec 45](.kiro/specs/45-see-your-pipelines/requirements.md)).

<picture><source media="(max-width: 700px)" srcset="docs/figures/drawings-45-narrow.svg"><img src="docs/figures/drawings-45.svg" alt="Built in milestone 45: CEAP draws what it understood and the flows it runs, in your words"></picture>

## First programs, on free public data

| Program | Dataset | Actions | Success metric |
|---|---|---|---|
| Catalog fill | [UCI Online Retail II](https://archive.ics.uci.edu/dataset/502/online+retail+ii) | auto-fill, else ask the owner | accuracy on masked rows |
| Review request | [Olist e-commerce](https://www.kaggle.com/datasets/olistbr/brazilian-ecommerce) | ask | answers per 1,000 asks |
| Fraud check | [PaySim](https://www.kaggle.com/datasets/ealaxi/paysim1) | hold, then ask | loss vs holdout |
| Data fix (later) | [NYC taxi trips](https://www.nyc.gov/site/tlc/about/tlc-trip-record-data.page) | fix, else route | time to fix |

Raw data is downloaded into your own S3 bucket and never committed. Tests use
small seeded synthetic fixtures.

## Architecture

The two architecture pictures are at the top of this page, under "Architecture".

- **Control plane (Go):** REST API, MCP server, program catalog, action
  chooser, arbiter, executors and the online scorer, all on Lambda, with Step
  Functions for runs.
- **Data plane (Python, SQL):** Glue Spark jobs find gaps and build features
  and batch scores over Apache Iceberg tables. Athena serves profiles and
  readouts.
- **Two doors, one service:** the REST API (OpenAPI 3.1) is the contract for
  the GUI and scripts. The MCP server is a thin adapter so AI agents can draft
  programs, preview runs and read results.
- **Model training:** one path, XGBoost in Glue. A program model is
  promoted only when it beats the champion model at the same action
  budget; a brain model is used only when it beats the rule baseline. See
  [the model lifecycle](docs/13-how-ceap-learns.md#the-model-lifecycle).
- **Idle cost near zero:** no always-on endpoints or clusters.

## Tech stack

| Layer | Technologies |
|---|---|
| Languages | **Go** (API, MCP server, action chooser, arbiter, executors, online scorer, CLI), **Python** (Glue PySpark jobs, training, data download), **TypeScript** (React GUI, AWS CDK), **SQL** (Athena, Spark SQL), **Rust** (optional, online scorer) |
| Compute and orchestration | AWS Lambda, Step Functions, EventBridge and EventBridge Scheduler |
| Data | Amazon S3 Tables (Apache Iceberg), AWS Glue, Amazon Athena, Amazon Data Firehose |
| State | Amazon DynamoDB |
| ML and AI | XGBoost in AWS Glue, Amazon Bedrock |
| API and access | Amazon API Gateway (HTTP API), Amazon Cognito, AWS Secrets Manager, Model Context Protocol (MCP) |
| Delivery | Amazon SES, Amazon SNS, webhooks |
| Web | React, Vite, TanStack Query, CloudFront |
| Libraries | aws-sdk-go-v2, aws-lambda-go, oapi-codegen, MCP Go SDK, PySpark, XGBoost, scikit-learn |
| Build and CI | AWS CDK, GitHub Actions, uv, npm workspaces, mise |

## Roadmap

Each milestone is a feature with its own Kiro spec in
[.kiro/specs](.kiro/specs). The
[implementation plan](docs/04-implementation-plan.md) lists every
milestone, what a user can do after it, its effort and its state.

## Docs

- [Why CEAP](docs/11-why-ceap.md): what CEAP does for a bank, a shop or a
  marketplace, in plain words.
- [CEAP for a retail bank](docs/14-for-banks.md): day 1, week 1 and month
  1 at a bank, what CEAP needs, what stays in your account, and the limits.
- [Measured results](docs/proof/2026-12-13.md): the readouts behind the
  proof lines.
- [Real data with several tables](docs/12-real-data.md): the Olist
  e-commerce tables on dev, their source and license, and how well they
  join.
- [How CEAP learns](docs/13-how-ceap-learns.md): the learning terms
  (label, test set, rule baseline, AUC, calibration, recipe, holdout) and the CEAP
  part behind each one.
- [Vision](docs/01-vision.md): the problem, the solution, the alternatives
  and the trade-offs.
- [High-level design](docs/02-hld.md): architecture, program spec, data
  model, datasets, model training, API and MCP, tech stack and plan.
- [Implementation plan](docs/04-implementation-plan.md): every milestone,
  gates, effort and the test plan per milestone.
- [Entities](docs/05-entities.md): logic entities, data-store entities,
  lifecycles and the rules they keep.
- [App Store](docs/08-app-store.md): apps that add templates, channels,
  connectors, models and panels without changing the core.
- [Reliability and AI actions](docs/09-reliability-and-ai.md): idempotent
  app calls, queues, tracing, grounded Enrich, evaluation, an operations
  agent and online scoring.
- [Scale and availability](docs/10-scale-and-availability.md): targets,
  limits, behaviour under high load, failure modes and how we prove them.
- [Install on AWS](docs/07-install-on-aws.md): account setup, deploy, first
  sign-in, cost and removal.
- [New account and timeline](docs/16-new-account-and-timeline.md): the short
  path to a dev stage with the `admin` / `admin` sign-in, and the driver that
  times CEAP from an upload to its brief with nobody touching anything.
- [GUI guide](docs/06-gui-guide.md): every page of the GUI (Home, Data,
  Programs, Apps, Settings), with screenshots.
- [Customer journey](docs/03-customer-journey.md): how a new customer goes
  from deploy to a first preview and a first result, from the GUI, the API
  or an AI agent.


## Develop

Tools come from [mise](https://mise.jdx.dev) (`mise.toml`).

```text
make setup                                  install toolchains and dependencies
make check                                  lint and unit tests, the same as CI
cp infra/stages/example.json infra/stages/dev.json   then set account, region, alarm email
make deploy STAGE=dev                       deploy foundation, data and control
make admin STAGE=dev EMAIL=you@example.com  create the first user
cd services && go run ./cmd/ceap login --stage dev
make login STAGE=dev                        dev only: sign in with the short admin login from ceap/dev/admin-login
cd services && go run ./cmd/ceap health --stage dev
cd services && go run ./cmd/ceap dataset upload ../fixtures/online_retail.csv --id retail --stage dev
cd services && go run ./cmd/ceap dataset show retail --profile --stage dev
cd services && go run ./cmd/ceap dataset confirm retail --stage dev   accept or edit the schema proposal
make fixtures                               rewrite fixtures/ from seed 42
make data STAGE=dev                         download UCI Online Retail II and upload it as online_retail
make smoke STAGE=dev                        run the smoke scenarios against a deployed stage
make destroy STAGE=dev
```

Before the first deploy, turn on the S3 Tables integration with AWS analytics
services for the account and region (S3 console, Table buckets). The Glue jobs
and Athena reach the table bucket through it. The schema proposal calls the
Bedrock model in the stage config `bedrockModelId`; turn on access to that
model in the Bedrock console for the region.
