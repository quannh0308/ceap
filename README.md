# CEAP

**Customer Engagement and Action Platform**: a gap-to-action platform on
AWS. CEAP finds gaps in your data and closes each one with the cheapest
action that works: fill it, fetch it, fix it, hold it, route it, or ask the
right person. Every use case is one YAML program on one shared flow, and every
program is measured against a holdout.

> **Status:** milestones 1-22 are built, tested and running on a dev stage
> in AWS. Milestone 26 is built and measured on dev (10 million rows, k6,
> four game days); its landing-file cleanup is left. Milestone 23 is
> partly built and deployed: candidates, frozen evaluation sets and
> scorecards, without the live challenger arm. Milestone 24 is
> built and running on dev: an operations agent reads each failed run and
> files one proposal a person accepts or dismisses. Milestone 25 is
> specified: see
> [reliability, AI actions and model serving](docs/09-reliability-and-ai.md)
> and [scale and availability](docs/10-scale-and-availability.md). Try the
> GUI without AWS with `make web-demo`, and read the
> [GUI guide](docs/06-gui-guide.md).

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

![One flow, many programs](docs/figures/fig1_flow.png)

1. **Find gaps**: what is missing or wrong, and where.
2. **Eligibility**: remove gaps that must not be acted on.
3. **Choose action**: best expected value minus cost, given its confidence.
4. **Arbitrate**: budgets across all programs: asks per person, API spend,
   job reruns.
5. **Execute**: one executor per action kind.
6. **Capture**: answers, filled values and job results come back as events.
7. **Measure**: did the gap close, and was the value right? Holdout per
   program, masked checks for auto-fill.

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

![Architecture](docs/figures/fig2_arch.png)

- **Control plane (Go):** REST API, MCP server, program catalog, action
  chooser, arbiter, executors and the online scorer, all on Lambda, with Step
  Functions for runs.
- **Data plane (Python, SQL):** Glue Spark jobs find gaps and build features
  and batch scores over Apache Iceberg tables. Athena serves profiles and
  readouts.
- **Two doors, one service:** the REST API (OpenAPI 3.1) is the contract for
  the GUI and scripts. The MCP server is a thin adapter so AI agents can draft
  programs, preview runs and read results.
- **Model training:** a weekly Step Functions workflow builds point-in-time
  features, trains XGBoost on SageMaker, and promotes a model only when it
  beats the current one at the same action budget.
- **Idle cost near zero:** no always-on endpoints or clusters.

## Tech stack

| Layer | Technologies |
|---|---|
| Languages | **Go** (API, MCP server, action chooser, arbiter, executors, online scorer, CLI), **Python** (Glue PySpark jobs, training, data download), **TypeScript** (React GUI, AWS CDK), **SQL** (Athena, Spark SQL), **Rust** (optional, online scorer) |
| Compute and orchestration | AWS Lambda, Step Functions, EventBridge and EventBridge Scheduler |
| Data | Amazon S3 Tables (Apache Iceberg), AWS Glue, Amazon Athena, Amazon Data Firehose |
| State | Amazon DynamoDB |
| ML and AI | Amazon SageMaker training jobs (XGBoost), Amazon Bedrock |
| API and access | Amazon API Gateway (HTTP API), Amazon Cognito, AWS Secrets Manager, Model Context Protocol (MCP) |
| Delivery | Amazon SES, Amazon SNS, webhooks |
| Web | React, Vite, TanStack Query, CloudFront |
| Libraries | aws-sdk-go-v2, aws-lambda-go, oapi-codegen, MCP Go SDK, PySpark, XGBoost, scikit-learn |
| Build and CI | AWS CDK, GitHub Actions, uv, npm workspaces, mise |

## Repository layout (planned)

```text
services/   Go module: API, MCP server, chooser, arbiter, executors, scorer, CLI
jobs/       Python: Glue jobs, training, data download
apps/       app manifests; template apps hold a program spec, SQL and templates
web/        React GUI
infra/      AWS CDK app
fixtures/   seeded synthetic test data
docs/       design docs and figures
```

## Roadmap

![Milestones](docs/figures/fig5_timeline.png)

27 milestones, each a feature with its own Kiro spec in
[.kiro/specs](.kiro/specs). Milestones 1-8 build the core loop for Auto-fill
and Ask (Gate A). Milestones 9-13 add agents, models, fraud holds, data fixes
and the full GUI. Milestones 14-17 add the [App Store](docs/08-app-store.md),
and 18 redesigns the GUI. Milestones 19-25 add
[reliability and AI actions](docs/09-reliability-and-ai.md): idempotent app
calls, queues, tracing, grounded Enrich (RAG), one evaluation harness, an
operations agent and online scoring. Milestone 26 proves
[scale and availability](docs/10-scale-and-availability.md). Milestone 27, built
next, explains any dataset, finds what is wrong with it and proposes the fix.
See the [implementation plan](docs/04-implementation-plan.md).

## Docs

- [Why CEAP](docs/11-why-ceap.md): what CEAP does for a bank, a shop or a
  marketplace, in plain words.
- [Vision](docs/01-vision.md): the problem, the solution, the alternatives
  and the trade-offs.
- [High-level design](docs/02-hld.md): architecture, program spec, data
  model, datasets, model training, API and MCP, tech stack and plan.
- [Implementation plan](docs/04-implementation-plan.md): 27 milestones,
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
