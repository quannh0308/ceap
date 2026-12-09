# Structure and shared names

Every spec uses these names. Change them here first, then in the specs.

## Repository

```text
api/openapi.yaml            REST contract, source of truth
services/                   Go module github.com/quannh0308/ceap/services
  cmd/api                   REST Lambda
  cmd/mcp                   MCP server Lambda and stdio binary
  cmd/arbiter               arbitration Lambda
  cmd/executor              one Lambda, dispatches by action kind
  cmd/scorer                online fraud scorer Lambda
  cmd/ceap                  CLI
  internal/program          spec model, loader, validation
  internal/dataset          dataset records, schema confirmation
  internal/gap              gap records, preview
  internal/chooser          choose action per gap
  internal/arbiter          budgets and priority
  internal/executor/<kind>  ask, autofill, enrich, fix, hold, route
  internal/result           result capture
  internal/readout          readouts from Athena
  internal/model            model registry
  internal/llm              Bedrock client, masking, prompts
  internal/store            DynamoDB access
  internal/api              handlers for generated OpenAPI server
  internal/mcp              MCP tools, mapped to internal/api handlers
jobs/                       Python uv project, package ceap_jobs
  src/ceap_jobs/ingest      file to Iceberg
  src/ceap_jobs/profile     column profiles
  src/ceap_jobs/gaps        run a program's gap SQL, eligibility
  src/ceap_jobs/features    point-in-time features
  src/ceap_jobs/train       SageMaker training entry point
  src/ceap_jobs/score       batch scoring
  src/ceap_jobs/outcomes    outcomes and holdout readouts
  src/ceap_jobs/data        public dataset download, fixture generator
programs/<name>/            program.yaml, gaps.sql, templates/
web/                        React GUI
infra/                      CDK app
fixtures/                   generated synthetic data, committed, small
docs/                       design docs and figures
```

Import direction: `cmd` imports `internal`; `internal/api` and `internal/mcp`
import domain packages; domain packages never import `api`, `mcp` or `cmd`.

## CDK stacks

| Stack | Holds |
|---|---|
| `ceap-<stage>-foundation` | Cognito, KMS key, landing and artifacts buckets, Secrets Manager prefix |
| `ceap-<stage>-data` | S3 table bucket, namespace `ceap`, Glue jobs, Athena workgroup, Firehose |
| `ceap-<stage>-control` | HTTP API, Lambdas, DynamoDB table, Step Functions, EventBridge bus |
| `ceap-<stage>-ml` | SageMaker role, training workflow, Scheduler |
| `ceap-<stage>-web` | GUI bucket and CloudFront |

## DynamoDB table `ceap-<stage>-state`

| Item | pk | sk |
|---|---|---|
| Dataset | `DATASET#<id>` | `VERSION#<n>` |
| Program | `PROGRAM#<id>` | `VERSION#<n>` |
| Run | `PROGRAM#<id>` | `RUN#<runId>` |
| Action | `RUN#<runId>` | `ACTION#<actionId>` |
| Budget use | `BUDGET#<program or shared>#<key>` | `DAY#<yyyy-mm-dd>` |
| Model | `MODEL#<name>` | `VERSION#<n>` |
| Executor config | `PROGRAM#<id>` | `EXECUTOR#<kind>` |

## Iceberg tables, namespace `ceap`

`ds_<dataset>` (raw, partitioned by ingest day), `profiles`, `gaps`,
`actions`, `results`, `outcomes`, `features_<program>`, `scores_<program>`.

## REST routes

`GET /health`; `POST /datasets`, `GET /datasets/{id}`,
`GET /datasets/{id}/profile`, `PATCH /datasets/{id}/schema`;
`POST /programs`, `POST /programs/draft`, `GET /programs/{id}`,
`POST /programs/{id}/preview`, `PUT /programs/{id}/actions`,
`POST /programs/{id}/runs`, `GET /programs/{id}/readout`;
`GET /runs/{id}`, `POST /runs/{id}/approve`; `POST /results`;
`GET /models/{name}`.

## Events on bus `ceap-<stage>`, source `ceap`

`RunStarted`, `GapsFound`, `ActionsChosen`, `ActionsArbitrated`,
`ActionExecuted`, `ResultCaptured`, `RunCompleted`, `ModelPromoted`.

## MCP tools

Read: `explain_dataset`, `list_gaps`, `draft_program`, `preview_actions`,
`explain_action`, `get_readout`. Write (need a person's approval token):
`start_run`, `approve_run`.

## Milestone spec folders

`.kiro/specs/NN-<slug>/` with `requirements.md`, `design.md`, `tasks.md`.
