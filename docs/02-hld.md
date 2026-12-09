# CEAP: high-level design

**Status:** draft for review, 2026-12-09. Read doc 01, vision, first.

**Summary:** A Go control plane on Lambda runs the ask flow. A Python data
plane on Glue builds candidates, features and scores over Iceberg tables. A
REST API, an MCP server and a React GUI are thin faces on the same Go service
code. Everything is in one GitHub repo and one CDK app.

## 1. Architecture

![Architecture](figures/fig2_arch.png)

- **Control plane (Go):** program catalog, arbiter, run workflow (Step
  Functions), answer API, and the senders behind EventBridge.
- **Data plane (Python, SQL):** Glue Spark jobs for candidates, features and
  batch scores. Athena for profiles, metrics and holdout readouts.
- **Stores:** S3 Tables (Apache Iceberg) for the lake, partitioned by day.
  DynamoDB for asks, per-person caps and the model registry.
- **Everything scales to zero** except small fixed items such as S3 storage
  and logs. Fraud scoring runs in a Lambda, not on an always-on endpoint.

## 2. A program is one YAML file

```yaml
program: review-request
candidates: sql/review_request_candidates.sql   # delivered orders, last 24 h
subject: customer_id
eligibility:
  cooldown_days: 30
  exclude: [opted_out, open_ask_same_program]
rank:
  model: response-propensity        # falls back to the rule below
  rule: "days_since_delivery BETWEEN 2 AND 10"
arbitration: { priority: 50, max_asks_per_subject_per_day: 1 }
send: { channel: email, template: templates/review_request.md }
holdout: 0.10
success: answered_within_days(7)
```

The arbiter reads `priority` and the caps for all programs at once. A new
program needs a spec, a SQL file and a template, and no new code.

## 3. Data model

| Entity | What it is | Example |
|---|---|---|
| Program | one YAML spec, versioned | review-request v3 |
| Subject | a person who can be asked | customer c-1042 |
| Candidate | a subject that one program wants to ask, with a reason | c-1042, order o-77, delivered 3 days ago |
| Ask | a candidate that passed arbitration and was sent, or held out | ask a-9001, email, treated |
| Answer | the response event, joined to its ask | rating 4, after 26 hours |
| Outcome | the program's success metric per ask | answered in 7 days: yes |
| Model | a registered model with its version and metrics | response-propensity v5 |

## 4. Datasets and test data

| Dataset | Size and license | Used for |
|---|---|---|
| [Olist e-commerce](https://www.kaggle.com/datasets/olistbr/brazilian-ecommerce) | 100K orders, about 126 MB, CC BY-NC-SA 4.0 | review request program, response model |
| [PaySim](https://www.kaggle.com/datasets/ealaxi/paysim1) | about 494 MB, CC BY-SA 4.0, synthetic | fraud check program, fraud model |
| [UCI Online Retail II](https://archive.ics.uci.edu/dataset/502/online+retail+ii) | 1,067,371 rows, CC BY 4.0 | lapsed-buyer asks, real data for CI |
| [NYC taxi trips](https://www.nyc.gov/site/tlc/about/tlc-trip-record-data.page) | monthly Parquet, public | data fix program (later) |

- **Fixtures in git:** a seeded script builds a few thousand synthetic rows
  in the Olist and PaySim shapes. Unit tests and CI use only these.
- **Real data on demand:** `make data` downloads into your own S3 bucket.
  Raw files stay out of git, which respects the NC-SA licenses. Kaggle needs a
  free account token on your machine, never in the repo.

## 5. Model training

![Model training](figures/fig4_training.png)

| Part | Design |
|---|---|
| Scope | any program declares `rank.model` |
| Trigger | EventBridge Scheduler weekly, or on demand |
| Features | Glue Spark jobs, point in time, so no data after the ask leaks in |
| Train | SageMaker training job, built-in XGBoost |
| Evaluate | offline in the job, must beat the champion at a fixed ask budget |
| Register, deploy | model file in S3, record in DynamoDB |
| Score | Glue batch job daily; Go Lambda online for fraud |
| Experiments | notebook toolkit for tuning, comparison and promotion |

A model replaces a program's rule only after it beats the rule on the
holdout. The README reports that lift.

## 6. API and MCP

![API and MCP](figures/fig3_api_mcp.png)

- **The REST API is the contract.** It covers uploads, programs, runs,
  approvals, answers and webhooks. OpenAPI 3.1 is the source, and the Go
  server code is generated with `oapi-codegen`.
- **The MCP server is a thin adapter.** Its tools come from tagged API
  operations: `list_programs`, `draft_program`, `preview_run`,
  `explain_ask`, `get_readout`. Read tools are open. Tools that send asks need
  an approval token.
- **CEAP is also an MCP client.** A send can call a tool on another MCP
  server, such as GitHub `create_issue`, with no custom connector code.

## 7. Tech stack

| Layer | Choice |
|---|---|
| Languages | **Go** 1.23+ (API, MCP server, arbiter, senders, online scorer, CLI); **Python** 3.11 (Glue PySpark jobs, training scripts, data download); **TypeScript** (React GUI, CDK); **SQL** (Athena, Spark SQL); **Rust** optional (online scorer stretch goal) |
| AWS | Lambda, API Gateway HTTP API, Step Functions, EventBridge and Scheduler, Firehose, S3 Tables (Iceberg), Glue, Athena, SageMaker training jobs, DynamoDB, Bedrock, Cognito, SES, SNS, CloudFront, Budgets |
| Go libraries | aws-sdk-go-v2, aws-lambda-go, oapi-codegen, the official MCP Go SDK, a pure-Go tree-model library for scoring (to be checked) |
| Python libraries | PySpark, XGBoost, scikit-learn, uv, pytest |
| Web | React, Vite, TanStack Query, Vitest |
| Infra and CI | AWS CDK (TypeScript), GitHub Actions, mise for tool versions |

## 8. Repository

**One GitHub repo**, with four build units inside:

```text
ceap/
  services/   Go module: cmd/api, cmd/mcp, cmd/arbiter, cmd/sender, cmd/scorer, cmd/ceap (CLI)
  jobs/       Python uv project: Glue jobs, training, data download
  programs/   YAML specs, SQL and templates per program
  web/        React GUI (npm workspace)
  infra/      CDK app (npm workspace)
  fixtures/   seeded synthetic test data
  docs/       these docs and figures
```

- **Why one repo:** one change can touch a spec, a job, the API and the GUI,
  and one CI run tests it all.
- **When to split:** only if a program pack gets an outside owner.

## 9. Plan

![Milestones](figures/fig5_timeline.png)

**Total: 25-34 focused days**, review time included. Waiting time is not
counted.

| Milestone | Exit criteria | Days |
|---|---|---|
| M0 Skeleton | `cdk deploy` to a fresh account, CI green, fixtures and `make data` | 3-4 |
| M1 Lake and specs | Iceberg tables, program spec loader, Athena profiles | 4-5 |
| M2 Review request | full flow on Olist with rule ranking and simulated holdout | 6-8 |
| Gate A | the flow runs end to end and gives a readout | |
| M3 Training | trainer workflow, response model registered | 3-5 |
| M4 Fraud check | PaySim program, arbitration with 2 programs, Go online scorer | 4-6 |
| Gate B | the model beats the rule at the same ask budget | |
| M5 GUI and MCP | review screen, MCP tools, 3-minute demo video | 5-6 |

**Risks:**

- **Scope grows.** No third program before Gate B.
- **Simulated answers.** The replay model can flatter results. Its accuracy
  is reported next to every lift.
- **Cost surprises.** A Budgets alarm is part of the CDK app, and nothing
  bills by the hour when idle.
