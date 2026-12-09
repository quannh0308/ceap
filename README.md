# CEAP

**Customer Engagement and Action Platform**: a generic solicitation platform
on AWS. CEAP understands your data, finds what is missing, and asks the right
people to fill it. Every use case is one YAML program on one shared flow, and
every program is measured against a holdout.

> **Status:** design phase. The docs below are drafts. No code yet.

## What problem does it solve?

Products ask people for things all the time: a review after delivery, a
survey answer after a support ticket, "was this you?" after a risky payment,
a fix from the owner of a broken table. Three things usually go wrong:

- **Each program is built on its own**, so eligibility, cooldown and channel
  rules are copied each time.
- **Nobody arbitrates.** Several programs can ask the same person on the same
  day, and nobody picks the ask that matters most.
- **Nobody measures the answer.** Teams count sends and opens, not whether
  the answer filled the gap compared with people who were not asked.

## How it works

One primitive, the **ask**: a request to a person to supply something that is
missing. Every ask goes through the same seven steps.

![One ask flow, many programs](docs/figures/fig1_flow.png)

1. **Candidates**: find who could be asked, and why.
2. **Eligibility**: remove opt-outs and people in a cooldown.
3. **Rank**: value of the answer x chance that the person answers. A rule
   first, a trained model once it beats the rule.
4. **Arbitrate**: cap asks per person per day across all programs.
5. **Send**: email, push, webhook, or a tool on another MCP server.
6. **Capture**: answers come back as events, joined to their ask.
7. **Measure**: lift against a random holdout per program.

A new use case needs a YAML spec, a SQL file and a message template, and no
new code:

```yaml
program: review-request
candidates: sql/review_request_candidates.sql
subject: customer_id
eligibility: { cooldown_days: 30, exclude: [opted_out] }
rank: { model: response-propensity, rule: "days_since_delivery BETWEEN 2 AND 10" }
arbitration: { priority: 50, max_asks_per_subject_per_day: 1 }
send: { channel: email, template: templates/review_request.md }
holdout: 0.10
success: answered_within_days(7)
```

## First programs, on free public data

| Program | Dataset | Who is asked | Success metric |
|---|---|---|---|
| Review request | [Olist e-commerce](https://www.kaggle.com/datasets/olistbr/brazilian-ecommerce) | buyer | answers per 1,000 asks |
| Fraud check | [PaySim](https://www.kaggle.com/datasets/ealaxi/paysim1) | account holder | loss vs holdout |
| Data fix (later) | [NYC taxi trips](https://www.nyc.gov/site/tlc/about/tlc-trip-record-data.page) | table owner | time to fix |

Raw data is downloaded into your own S3 bucket and never committed. Tests use
small seeded synthetic fixtures.

## Architecture

![Architecture](docs/figures/fig2_arch.png)

- **Control plane (Go):** REST API, MCP server, program catalog, arbiter,
  senders and the online scorer, all on Lambda, with Step Functions for runs.
- **Data plane (Python, SQL):** Glue Spark jobs build candidates, features
  and batch scores over Apache Iceberg tables. Athena serves profiles and
  readouts.
- **Two doors, one service:** the REST API (OpenAPI 3.1) is the contract for
  the GUI and scripts. The MCP server is a thin adapter so AI agents can draft
  programs, preview runs and read results.
- **Model training:** a weekly Step Functions workflow builds point-in-time
  features, trains XGBoost on SageMaker, and promotes a model only when it
  beats the current one at the same ask budget.
- **Idle cost near zero:** no always-on endpoints or clusters.

## Tech stack

| Layer | Technologies |
|---|---|
| Languages | **Go** (API, MCP server, arbiter, senders, online scorer, CLI), **Python** (Glue PySpark jobs, training, data download), **TypeScript** (React GUI, AWS CDK), **SQL** (Athena, Spark SQL), **Rust** (optional, online scorer) |
| Compute and orchestration | AWS Lambda, Step Functions, EventBridge and EventBridge Scheduler |
| Data | Amazon S3 Tables (Apache Iceberg), AWS Glue, Amazon Athena, Amazon Data Firehose |
| State | Amazon DynamoDB |
| ML and AI | Amazon SageMaker training jobs (XGBoost), Amazon Bedrock |
| API and access | Amazon API Gateway (HTTP API), Amazon Cognito, Model Context Protocol (MCP) |
| Delivery | Amazon SES, Amazon SNS, webhooks |
| Web | React, Vite, TanStack Query, CloudFront |
| Libraries | aws-sdk-go-v2, aws-lambda-go, oapi-codegen, MCP Go SDK, PySpark, XGBoost, scikit-learn |
| Build and CI | AWS CDK, GitHub Actions, uv, npm workspaces, mise |

## Repository layout (planned)

```text
services/   Go module: API, MCP server, arbiter, senders, scorer, CLI
jobs/       Python: Glue jobs, training, data download
programs/   YAML specs, SQL and templates per program
web/        React GUI
infra/      AWS CDK app
fixtures/   seeded synthetic test data
docs/       design docs and figures
```

## Roadmap

![Milestones](docs/figures/fig5_timeline.png)

M0 skeleton, M1 lake and specs, M2 review request on Olist, then the
training workflow, the fraud check program, and the GUI with MCP tools. Two
gates: the flow must run end to end, and a model must beat the rule before
it is used.

## Docs

- [Vision](docs/01-vision.md): the problem, the solution, the alternatives
  and the trade-offs.
- [High-level design](docs/02-hld.md): architecture, program spec, data
  model, datasets, model training, API and MCP, tech stack and plan.

