# Structure and shared names

Every spec uses these names. Change them here first, then in the specs.

## Repository

```text
api/openapi.yaml            REST contract, source of truth
services/                   Go module github.com/quannh0308/ceap/services
  cmd/proposer              schema proposal Lambda (Bedrock)
  cmd/api                   REST Lambda
  cmd/mcp                   MCP server Lambda and stdio binary
  cmd/arbiter               arbitration Lambda
  cmd/executor              one Lambda, dispatches by action kind
  cmd/scorer                online fraud scorer Lambda
  cmd/ceap                  CLI
  internal/<stage>/<package>        stages: ingest, understand, act, prove, models, platform
  internal/act/program              spec model, loader, validation
  internal/ingest/dataset           dataset records, schema confirmation
  internal/act/gap                  gap records, preview
  internal/act/chooser              choose action per gap
  internal/act/arbiter              budgets and priority
  internal/act/executor/<kind>      ask, autofill, enrich, fix, hold, route
  internal/act/result               result capture
  internal/prove/readout            readouts from Athena
  internal/models/registry          model registry
  internal/models/brain             outcome models learned from a family's own history
  internal/models/candidate         scorecards, offline gate, live decision, drift
  internal/models/pipeline          step cards of loop 1 and loop 2
  internal/understand/story         dataset meaning, facts and story
  internal/platform/llm             Bedrock client, masking, prompts
  internal/understand/need          data needs, ranking, data requests (milestone 30)
  internal/understand/home          data home: family roles, rollup and status plans, actions (milestone 35)
  internal/platform/store           DynamoDB access
  internal/platform/bus             EventBridge publisher for the ceap events
  internal/platform/api             handlers for generated OpenAPI server
  internal/platform/mcp             MCP tools, mapped to internal/platform/api handlers
  internal/platform/config          stage config loading
  internal/platform/app             app manifests, catalog, channel contract (milestone 14)
  internal/platform/client          generated REST client, sign-in, token store
  smoke/                    Go smoke tests, build tag smoke
jobs/                       Python uv project, package ceap_jobs
  src/ceap_jobs/ingest      file to Iceberg
  src/ceap_jobs/profile     column profiles
  src/ceap_jobs/checks      built-in data checks, findings (milestone 27)
  src/ceap_jobs/rollup      per-product rollup of a family (milestone 35)
  src/ceap_jobs/status      per-record status columns (milestone 35)
  src/ceap_jobs/gaps        run a program's gap SQL, eligibility
  src/ceap_jobs/features    point-in-time features
  src/ceap_jobs/train       program model training (Glue)
  src/ceap_jobs/score       batch scoring
  src/ceap_jobs/outcomes    outcomes and holdout readouts
  src/ceap_jobs/data        public dataset download, fixture generator
apps/<id>/                  app.yaml; template apps hold template/program.yaml, gaps.sql, templates/
web/                        React GUI
infra/                      CDK app
fixtures/                   generated synthetic data, committed, small
docs/                       design docs and figures
```

Import direction: `cmd` imports `internal`; `internal/platform/api` and `internal/platform/mcp`
import domain packages; domain packages never import `api`, `mcp` or `cmd`.

## CDK stacks

| Stack | Holds |
|---|---|
| `ceap-<stage>-foundation` | Cognito, KMS key, landing and artifacts buckets, Secrets Manager prefix, Budgets alarm |
| `ceap-<stage>-data` | S3 table bucket, namespace `ceap`, Glue jobs, Athena workgroup, Firehose |
| `ceap-<stage>-control` | HTTP API, Lambdas, DynamoDB table, Step Functions, EventBridge bus |
| `ceap-<stage>-ml` | training workflow, Scheduler (from milestone 10) |
| `ceap-<stage>-web` | GUI bucket and CloudFront (from milestone 13) |
| `ceap-<stage>-app-<id>` | one Lambda app's function and role (from milestone 15) |

## DynamoDB table `ceap-<stage>-state`

| Item | pk | sk |
|---|---|---|
| Dataset | `DATASET#<id>` | `VERSION#<n>` |
| Program | `PROGRAM#<id>` | `VERSION#<n>` |
| Model champion pointer | `MODEL#<name>` | `CHAMPION` |
| Result | `RUN#<runId>` | `ACTION#<actionId>#RESULT` |
| Opt-out | `OPTOUT#<personHash>` | `PROGRAM#<id>` or `ALL` |
| Fix attempt | `FIX#<program>#<subject>` | `ATTEMPT#<n>` |
| Agent token | `TOKEN#<id>` | `TOKEN` |
| Run | `PROGRAM#<id>` | `RUN#<runId>` |
| Run lock (one active run per version, mode and day) | `PROGRAM#<id>` | `ACTIVE#<mode>#<version>#<runDay>` |
| Action | `RUN#<runId>` | `ACTION#<actionId>` |
| Budget use | `BUDGET#<program or shared>#<key>` | `DAY#<yyyy-mm-dd>` |
| Model | `MODEL#<name>` | `VERSION#<n>` |
| Executor config | `PROGRAM#<id>` | `EXECUTOR#<kind>` |
| App version | `APP#<id>` | `VERSION#<n>` |
| App install | `INSTALL#<stage>` | `APP#<id>` |
| Connector link (milestone 16) | `CONNECTOR#<datasetId>` | `APP#<appId>` |
| Connector lock (milestone 16) | `CONNECTOR#<datasetId>` | `LOCK` |
| App enable (milestone 17) | `PROGRAM#<id>` | `APP#<appId>` |
| Audit entry (milestone 17) | `AUDIT#<stage>` | `AT#<time>#<id>` |
| Rate bucket (milestone 19) | `RATE#<stage>` | `<appId>#<channel>` |
| Finding (milestone 27) | `FINDING#<datasetId>#<version, 6 digits>` | `<kind>:<column>` |
| Proposed data need (milestone 30) | `NEED#<datasetId>` | `proposed:<column>` |
| Data request (milestone 30) | `NEED#<datasetId>` | `REQUEST#<needId>` |
| Mined questions (milestone 33) | `QUESTIONS#<datasetId>` | `LATEST` |
| Confirmed group joins (milestone 33) | `GROUP#<datasetId>` | `JOINS` |
| Cached column embedding (milestone 33) | `EMBED#<hash>` | `TITAN` |
| Stored questions (milestone 33) | `QUESTIONS#<datasetId>` | `LATEST` |
| Product rollup state (milestone 35) | `ROLLUP#<datasetId>` | `PRODUCT` |
| Customer summary (milestone 35) | `CUSTOMERS#<datasetId>` | `LATEST` |
| Status columns setting and result (milestone 35) | `STATUS#<datasetId>` | `SETTING` or `RESULT` |

Rules: version numbers are zero-padded to 6 digits (`VERSION#000001`), so
they sort. Index `gsi1` (`gsi1pk = RUN#<runId>`, `gsi1sk = RUN`) finds a run
by id; app enables carry `gsi1pk = APP#<appId>#PROGRAMS` and connector
links carry `gsi1pk = APP#<appId>#CONNECTORS`, so uninstall finds them. Budget keys: `BUDGET#shared#person:<hash>`,
`BUDGET#<program>#owner:<key>`, `BUDGET#<program>#holds`,
`BUDGET#shared#job_reruns_concurrent`.

## Other AWS names

| Kind | Names |
|---|---|
| Step Functions | `ceap-<stage>-ingest`, `ceap-<stage>-run`, `ceap-<stage>-train` |
| Glue jobs | `ceap-<stage>-ingest`, `-profile`, `-gaps`, `-outcomes`, `-replay`, `-taxi-load`, `-checks`, `-rollup`, `-status` |
| Firehose | `ceap-<stage>-actions`, `ceap-<stage>-results` |
| Lambdas | `ceap-<stage>-api`, `-mcp`, `-arbiter`, `-executor`, `-scorer`, `-proposer` |
| Schedules | `ceap-<stage>-outcomes-daily` |
| SES | configuration set `ceap-<stage>-asks` |
| Secrets | `ceap/<stage>/answer-token-key`, `ceap/<stage>/program/<id>/<kind>`, `ceap/<stage>/app/<id>/<key>` |
| Stage config | `infra/stages/<stage>.json` |

## Shared value lists

- Action kinds: `ask`, `auto_fill`, `enrich`, `fix`, `hold`, `route`.
- Ask channels: `email`, `sms`, `push`, `webhook`.
- App channel or method reference: `app:<id>/<name>` (milestone 15).
- App runtimes: `declarative`, `lambda`, `external`. App contract: `1`.
- Budget keys in a program: `asks_per_owner_per_day`,
  `asks_per_person_per_day`, `api_spend_usd_per_day`, `holds_per_day`,
  `job_reruns_concurrent`, `job_reruns_per_day`.
- Success metrics: `description_present_and_correct`, `answered`,
  `loss_vs_holdout`, `time_to_fix`.
- Dataset status: `PENDING_UPLOAD`, `INGESTING`, `PROFILING`, `READY`,
  `FAILED`. Schema status: `NONE`, `PROPOSED`, `NEEDS_INPUT`, `CONFIRMED`.
- Run mode: `dry_run`, `live`. Run status: `running`, `awaiting_approval`,
  `rejected`, `succeeded`, `failed`.
- Action arm: `treated`, `holdout`. Action status: `chosen`, `allowed`,
  `deferred`, `held_out`, `sending`, `executed`, `failed`.
- Error body: `{ "code": "...", "message": "...", "details": [] }`.

## Iceberg tables, namespace `ceap`

`ds_<dataset>` (raw, partitioned by ingest day), `profiles`, `gaps`,
`actions`, `results`, `outcomes`, `features_<program>`, `scores_<program>`,
`rollup_<dataset>_product` and `status_<dataset>` (milestone 35, replaced per run).

## REST routes

`GET /health`; `POST /datasets`, `GET /datasets/{id}`,
`GET /datasets/{id}/profile`, `PATCH /datasets/{id}/schema`,
`GET /datasets/{id}/insights`, `POST /datasets/{id}/insights/run` (milestone 27),
`GET /datasets/{id}/needs`, `PUT /datasets/{id}/needs/{needId}`,
`POST /datasets/{id}/needs/{needId}/request` (milestone 30), `GET /datasets/{id}/questions`, `POST /datasets/{id}/links` (milestone 33);
`POST /programs`, `POST /programs/draft`, `GET /programs/{id}`,
`POST /programs/{id}/preview`, `PUT /programs/{id}/actions`,
`POST /programs/{id}/runs`, `GET /programs/{id}/readout`;
`GET /runs/{id}`, `POST /runs/{id}/approve`; `POST /results`;
`GET /models/{name}`, `POST /models/{name}/train`;
`GET /answer?token=` (public, answer token); `ANY /mcp`;
`POST /programs/{id}/check` (scorer, milestone 11); list routes and
`/tokens` from milestone 13; `GET /apps`, `GET /apps/{id}`,
`POST /apps/{id}/install`, `DELETE /apps/{id}/install` from milestone 14,
more routes under `/apps` in milestones 15-16, and `PUT /apps/{id}/config`,
`GET /programs/{id}/apps`, `PUT` and `DELETE /programs/{id}/apps/{appId}`
in milestone 17. App writes need the user pool group `approvers`.

## Events on bus `ceap-<stage>`, source `ceap`

`RunStarted`, `GapsFound`, `ActionsChosen`, `ActionsArbitrated`,
`ActionExecuted`, `ResultCaptured`, `RunCompleted`, `ModelPromoted`.

## MCP tools

Read (milestone 9): `explain_dataset`, `list_gaps`, `draft_program`,
`preview_actions`, `explain_action`, `get_readout`. Write (milestone 13,
need a person's approval token): `start_run`, `approve_run`. Read (milestone 17):
`list_apps`, `explain_app`. Read (milestone 27): `list_findings`. Read (milestone 30): `list_data_needs`.

## Milestone spec folders

`.kiro/specs/NN-<slug>/` with `requirements.md`, `design.md`, `tasks.md`.
