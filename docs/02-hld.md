# CEAP: high-level design

**Status:** draft for review, 2026-12-09. Read doc 01, vision, first.

**Summary:** A Go control plane on Lambda runs the gap-to-action flow. A
Python data plane on Glue finds gaps and builds features and scores over
Iceberg tables. One executor per action kind closes the gaps. A
REST API, an MCP server and a React GUI are thin faces on the same Go service
code. Everything is in one GitHub repo and one CDK app.

## 1. Architecture

![Architecture](figures/fig2_arch.png)

- **Control plane (Go):** program catalog, action chooser, arbiter, run
  workflow (Step Functions), result API, and the executors.
- **Executors, one per action kind:** Ask (SES, SNS), Auto-fill and Enrich
  (lookups, models, Bedrock, outside APIs), Fix (Glue job reruns), Hold (a
  flag on the record), Route (webhooks and tools on other MCP servers).
- **Data plane (Python, SQL):** Glue Spark jobs find gaps and build features
  and batch scores. Athena serves profiles, metrics and holdout readouts.
- **Stores:** S3 Tables (Apache Iceberg) for the lake, partitioned by day.
  DynamoDB for actions, budgets and the model registry.
- **Everything scales to zero** except small fixed items such as S3 storage
  and logs. Fraud scoring runs in a Lambda, not on an always-on endpoint.

## 2. A program is one YAML file

```yaml
program: catalog-fill
gaps: sql/missing_description.sql
subject: stock_code
eligibility: { exclude: [discontinued] }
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

The chooser tries the actions in order of expected value minus cost. A
filled value below `min_confidence` falls through to the next action. The
arbiter reads `priority` and the budgets of all programs at once. A new
program needs a spec, a SQL file and maybe a template, and no new code.

## 3. Data model

The examples are invented, to show how the entities relate.

| Entity | What it is | Example |
|---|---|---|
| Program | one YAML spec, versioned | catalog-fill v3 |
| Gap | one thing that is missing or wrong, on one subject | stock code 85123A has no description |
| Action | the chosen fix for a gap, with its kind, cost and confidence | auto_fill from 12 matching rows, confidence 0.97 |
| Result | what came back: an answer, a filled value, a job status | description "WHITE HANGING HEART T-LIGHT HOLDER" |
| Outcome | the program's success metric per gap, treated or held out | correct on a masked check: yes |
| Model | a registered model with its version and metrics | response-propensity v5 |

## 4. Datasets and test data

| Dataset | Size and license | Used for |
|---|---|---|
| [UCI Online Retail II](https://archive.ics.uci.edu/dataset/502/online+retail+ii) | 1,067,371 rows, CC BY 4.0 | catalog fill program, real data for CI |
| [Olist e-commerce](https://www.kaggle.com/datasets/olistbr/brazilian-ecommerce) | 100K orders, about 126 MB, CC BY-NC-SA 4.0 | review request program, response model |
| [PaySim](https://www.kaggle.com/datasets/ealaxi/paysim1) | about 494 MB, CC BY-SA 4.0, synthetic | fraud check program, fraud model |
| [NYC taxi trips](https://www.nyc.gov/site/tlc/about/tlc-trip-record-data.page) | monthly Parquet, public | data fix program (later) |

- **Fixtures in git:** a seeded script builds a few thousand synthetic rows
  in the Online Retail, Olist and PaySim shapes. Unit tests and CI use only these.
- **Real data on demand:** `make data` downloads into your own S3 bucket.
  Raw files stay out of git, which respects the NC-SA licenses. Kaggle needs a
  free account token on your machine, never in the repo.

## 5. Model training

![Model training](figures/fig4_training.png)

| Part | Design |
|---|---|
| Scope | any program declares `rank.model` |
| Trigger | EventBridge Scheduler weekly, or on demand |
| Features | Glue Spark jobs, point in time, so no data from after the action leaks in |
| Train | SageMaker training job, built-in XGBoost |
| Evaluate | offline in the job, must beat the champion at a fixed action budget |
| Register, deploy | model file in S3, record in DynamoDB |
| Score | Glue batch job daily for gaps; Go Lambda online for fraud |
| Experiments | notebook toolkit for tuning, comparison and promotion |

A model replaces a program's rule only after it beats the rule on the
holdout. The README reports that lift.

## 6. API and MCP

![API and MCP](figures/fig3_api_mcp.png)

- **The REST API is the contract.** It covers uploads, programs, runs,
  approvals, answers and webhooks. OpenAPI 3.1 is the source, and the Go
  server code is generated with `oapi-codegen`.
- **The MCP server is a thin adapter.** Its tools come from tagged API
  operations: `explain_dataset`, `list_gaps`, `draft_program`, `preview_actions`,
  `explain_action`, `get_readout`. Read tools are open. Tools that execute
  actions need an approval token.
- **CEAP is also an MCP client.** A Route or Fix action can call a tool on another MCP
  server, such as GitHub `create_issue`, with no custom connector code.

## 7. Tech stack

| Layer | Choice |
|---|---|
| Languages | **Go** 1.23+ (API, MCP server, action chooser, arbiter, executors, online scorer, CLI); **Python** 3.11 (Glue PySpark jobs, training scripts, data download); **TypeScript** (React GUI, CDK); **SQL** (Athena, Spark SQL); **Rust** optional (online scorer stretch goal) |
| AWS | Lambda, API Gateway HTTP API, Step Functions, EventBridge and Scheduler, Firehose, S3 Tables (Iceberg), Glue, Athena, SageMaker training jobs, DynamoDB, Bedrock, Cognito, Secrets Manager, SES, SNS, CloudFront, Budgets |
| Go libraries | aws-sdk-go-v2, aws-lambda-go, oapi-codegen, the official MCP Go SDK, a pure-Go tree-model library for scoring (to be checked) |
| Python libraries | PySpark, XGBoost, scikit-learn, uv, pytest |
| Web | React, Vite, TanStack Query, Vitest |
| Infra and CI | AWS CDK (TypeScript), GitHub Actions, mise for tool versions |

## 8. Repository

**One GitHub repo**, with four build units inside:

```text
ceap/
  services/   Go module: cmd/api, cmd/mcp, cmd/arbiter, cmd/executor, cmd/scorer, cmd/ceap (CLI)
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

**Total: 26-35 focused days**, review time included. Waiting time is not
counted.

| Milestone | Exit criteria | Days |
|---|---|---|
| M0 Skeleton | `cdk deploy` to a fresh account, CI green, fixtures and `make data` | 3-4 |
| M1 Lake and specs | Iceberg tables, program spec loader, Athena profiles | 4-5 |
| M2 Ask and Auto-fill | catalog fill and review request run the full flow, with readouts | 7-9 |
| Gate A | the flow runs end to end and gives a readout | |
| M3 Training | trainer workflow, response model registered | 3-5 |
| M4 Fraud check | Hold then Ask on PaySim, arbitration across 3 programs, Go online scorer | 4-6 |
| Gate B | the model beats the rule at the same action budget | |
| M5 GUI and MCP | review screen, MCP tools, 3-minute demo video | 5-6 |

**Risks:**

- **Scope grows.** Only Ask and Auto-fill before Gate A; Fix, Route and
  Enrich after Gate B.
- **Simulated answers.** The replay model can flatter results. Its accuracy
  is reported next to every lift.
- **Cost surprises.** A Budgets alarm is part of the CDK app, and nothing
  bills by the hour when idle.
