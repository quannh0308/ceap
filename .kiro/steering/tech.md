# Tech stack

| Part | Choice |
|---|---|
| Control plane | Go 1.26+, AWS Lambda (`provided.al2023`, arm64), aws-sdk-go-v2, aws-lambda-go |
| API | API Gateway HTTP API, OpenAPI 3.1 in `api/openapi.yaml`, server code generated with `oapi-codegen` |
| MCP | official MCP Go SDK, Streamable HTTP behind the same API Gateway, plus stdio for local use |
| Data plane | Python 3.11, PySpark on AWS Glue 5.0, Athena SQL, `uv` for packaging |
| Lake | Amazon S3 Tables (Apache Iceberg), Glue Data Catalog, namespace `ceap` |
| State | one DynamoDB table `ceap-<stage>-state`, on-demand |
| Orchestration | Step Functions (Standard), EventBridge bus `ceap-<stage>`, EventBridge Scheduler |
| Ingest | S3 presigned upload, Amazon Data Firehose into Iceberg |
| ML | SageMaker training jobs (built-in XGBoost); batch scoring in Glue; online scoring in a Go Lambda |
| AI | Amazon Bedrock (Claude), called only from the control plane |
| Access and secrets | Cognito user pool, AWS Secrets Manager |
| Delivery | SES, SNS, signed webhooks |
| Web | React 18, TypeScript, Vite, TanStack Query, hosted on S3 and CloudFront |
| Infra | AWS CDK v2 in TypeScript, stacks prefixed `ceap-<stage>-` |
| CI | GitHub Actions running `make check` |
| Tool versions | `mise.toml` pins Go, Python, Node and uv |

## Testing stack

| Language | Unit | Property | Other |
|---|---|---|---|
| Go | `go test`, table tests, `github.com/google/go-cmp` | `pgregory.net/rapid` | fakes behind small interfaces for every AWS client |
| Python | `pytest`, local Spark session (`local[2]`) | `hypothesis` | `moto` for S3 and DynamoDB |
| TypeScript CDK | `jest` with `aws-cdk-lib/assertions` | | `cdk-nag` AwsSolutions pack, no suppressions without a reason |
| Web | `vitest`, Testing Library | | `msw` for API mocks |
| End to end | `make smoke STAGE=dev` against a deployed stage | | runs the sample programs on fixtures; Playwright for the GUI from milestone 13 |

## Commands

- `make setup`: install all toolchains and dependencies.
- `make check`: lint and unit tests for every unit. CI runs exactly this.
- `make test-go`, `make test-py`, `make test-infra`, `make test-web`.
- `make data`: download the public datasets into the stage's landing bucket.
- `make deploy STAGE=dev`, `make smoke STAGE=dev`, `make destroy STAGE=dev`.
