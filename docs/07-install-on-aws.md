# CEAP: install on your AWS account

**Status:** 2026-12-10. The steps were run end to end on a live account in
us-east-1: deploy, sign-in, upload of `fixtures/online_retail.csv`, schema
proposal and confirmation, the catalog-fill template, a dry run, a live run
with auto_fill and a webhook ask, the outcomes job and the readout.

**Summary:** CEAP installs into one AWS account and one region with
`make deploy`. Plan about 45 minutes the first time: 15 for the one-time
account setup, 20 for the deploy, and 10 to sign in and run the sample. When
nothing runs, the cost is a few dollars a month.

## 1. What you need

| Need | Why |
|---|---|
| An AWS account and a region with Amazon S3 Tables, AWS Glue 5.0, and Amazon Bedrock | CEAP uses all three |
| An IAM role or user that can create CloudFormation stacks and IAM roles (for example `AdministratorAccess` on a sandbox account) | the deploy creates roles, buckets, tables and Lambdas |
| A machine with `git`, `bash`, `make` and [mise](https://mise.jdx.dev) | mise installs the pinned Go, Python, Node, uv and Java |
| The AWS CLI v2, signed in to that account (`aws sts get-caller-identity` works) | the deploy and the admin step call AWS |
| An email address you can read | for the first sign-in and the budget alarm |

Use a sandbox account for your first install. Do not install CEAP into an
account that runs production workloads until you have read the IAM roles it
creates.

## 2. One-time account setup

Do these once per account and region:

1. **Turn on the S3 Tables integration with AWS analytics services, with
   IAM access control.** CEAP's roles reach the table bucket through IAM
   policies, so the federated `s3tablescatalog` catalog must defer to IAM.
   Run these two commands once (replace the account and region):

   ```text
   aws glue create-catalog --name s3tablescatalog --catalog-input '{
     "FederatedCatalog": {"Identifier": "arn:aws:s3tables:<region>:<account-id>:bucket/*",
                          "ConnectionName": "aws:s3tables"},
     "CreateDatabaseDefaultPermissions": [{"Principal": {"DataLakePrincipalIdentifier": "IAM_ALLOWED_PRINCIPALS"}, "Permissions": ["ALL"]}],
     "CreateTableDefaultPermissions": [{"Principal": {"DataLakePrincipalIdentifier": "IAM_ALLOWED_PRINCIPALS"}, "Permissions": ["ALL"]}],
     "AllowFullTableExternalDataAccess": "True"}'
   aws lakeformation grant-permissions \
     --principal DataLakePrincipalIdentifier=IAM_ALLOWED_PRINCIPALS --permissions ALL \
     --resource '{"Catalog": {"Id": "<account-id>:s3tablescatalog"}}'
   ```

   Without the grant, Lake Formation gives access only to the role that
   created the catalog, and the `ceap-<stage>-data` deploy fails on the
   Firehose streams with "not authorized to perform: glue:GetTable".

   Then make the CDK CloudFormation execution role a Lake Formation data lake
   admin, so the stacks can grant table permissions to CEAP's roles.
   `put-data-lake-settings` replaces the whole admin list, so read the
   current settings first and pass them back with the new role added:

   ```text
   aws lakeformation get-data-lake-settings > lf.json
   # add {"DataLakePrincipalIdentifier": "arn:aws:iam::<account-id>:role/cdk-hnb659fds-cfn-exec-role-<account-id>-<region>"}
   # to DataLakeSettings.DataLakeAdmins in lf.json, keep every existing admin
   aws lakeformation put-data-lake-settings --cli-input-json file://lf.json
   ```
2. **Check Bedrock model access.** The default model is
   `amazon.nova-lite-v1:0`, an on-demand model that most accounts can call at
   once (Claude 3 Haiku reached end of life). Test it:

   ```text
   aws bedrock-runtime converse --model-id amazon.nova-lite-v1:0 \
     --messages '[{"role":"user","content":[{"text":"Hi"}]}]'
   ```

   If you set another model, it must support on-demand calls and forced tool
   use; models that need an inference profile (for example Claude Haiku 4.5)
   do not work with the stage's IAM scope. CEAP uses the model only to
   propose column meanings and draft programs.
3. **Bootstrap the CDK** for the account and region:

   ```text
   cd infra
   npx cdk bootstrap aws://<account-id>/<region>
   ```

4. **Optional, for real emails:** verify a sender address or domain in Amazon
   SES. New SES accounts are in the sandbox and can only send to verified
   addresses. The Ask action refuses an unverified sender, and the GUI says so.

## 3. Install

```text
git clone https://github.com/quannh0308/ceap.git
cd ceap
make setup
cp infra/stages/example.json infra/stages/dev.json
```

Edit `infra/stages/dev.json`:

| Key | Set it to | Default |
|---|---|---|
| `account` | your 12-digit account id | none, required |
| `region` | your region, for example `eu-west-1` | none, required |
| `alarmEmail` | the address that gets the budget alarm | none, required |
| `monthlyBudgetUsd` | the monthly budget that triggers the alarm | `20` |
| `removal` | `destroy` to delete data with the stacks, `retain` to keep it | `retain` |
| `bedrockModelId` | an on-demand Bedrock model | `amazon.nova-lite-v1:0` |
| `anomalyRowCap` | the most rows the learned scan (`anomaly-watch`) reads; a bigger version is scanned on its sample, thinned to this many rows | `10000000` |
| `glue.parquetRowsPerWorkerSecond`, `glue.csvRowsPerWorkerSecond`, `glue.tableRowsPerWorkerSecond` | the rates CEAP sizes ingest (Parquet or CSV input) and every job that reads a table with; measured on dev in milestone 43c | `30000`, `7700`, `50000` |
| `glue.targetHours`, `glue.maxWorkers` | the hours a run aims at, and the most G.1X workers one run gets | `2`, `10` |
| `ingest.maxHours` | the ceiling of the ingest and run state machines; a bigger estimate is refused before it starts | `12` |
| `openBuckets` | open data buckets imports may copy from, each `{"bucket", "region"}` | `[]` |
| `sourceAccounts` | the 12-digit accounts whose buckets imports may copy from through a bucket policy | `[]` |
| `imports.maxObjects` | the most files one import lists | `100000` |
| `imports.copyConcurrency` | the copy steps that run at once in one import | `8` |

To import from a company bucket, add the company account to `sourceAccounts`
and deploy once. Register the source in Data > Add data > From S3 with access
"A company bucket". CEAP shows the statements to paste: read on the prefix
and a list right with a prefix condition, for the role `ceap-<stage>-copier`,
plus a key statement when the bucket uses SSE-KMS. Paste them, then press
"Check access". CEAP never changes a bucket policy or an IAM policy itself.
The `bucket-policy` mode has CDK and unit tests but is not proven yet on a
second account.

The stage name (`dev` here) must be 2-8 lowercase letters or digits,
starting with a letter. Stage files are git-ignored, so your account id stays
on your machine.

Then deploy and create the first user:

```text
make check
make deploy STAGE=dev
make admin STAGE=dev EMAIL=you@example.com
```

`make deploy` builds the Lambdas and the GUI, then deploys five stacks:
`ceap-dev-web`, `-foundation`, `-data`, `-control` and `-ml`, in that
order. The web stack goes first because the sign-in setup in the foundation
stack uses its CloudFront address. If you deploy one stack at a time with
`cdk deploy -e`, keep this order; a foundation stack deployed first fails
with "No export named ceap-dev-web:...". `make admin`
creates your user in Cognito, which emails you a temporary password.

Then move the stage into one organization (milestone 41a). Run the dry run
first: it prints how many owner items it would write, who becomes an admin
(the `approvers` group), who becomes a scientist (every other user), and
the rights a scientist loses. It writes nothing.

```text
make org-move STAGE=dev DRY=1 NAME="Your company"
make org-move STAGE=dev NAME="Your company"
```

The move only adds records. It stops when the `approvers` group is empty.
A second run writes nothing. The stage is then in access mode `log`:
CEAP works out what each role allows and refuses nothing yet.

A stage that learned models after the move may hold models with no owner
item (milestone 41d). This writes one for each model with a version, on
the unit of its family's dataset or of its program. A second run writes
nothing.

```text
make org-models STAGE=dev DRY=1
make org-models STAGE=dev
```

## 4. Open the GUI

Get the GUI address from the web stack:

```text
aws cloudformation describe-stacks --stack-name ceap-dev-web \
  --query "Stacks[0].Outputs[?OutputKey=='WebUrl'].OutputValue" --output text
```

Open it, sign in with your email and the temporary password, and set a new
password. Then follow the [GUI guide](06-gui-guide.md) from its Data section.
To try it on sample data first, upload `fixtures/online_retail.csv`
from this repo. On that sample, confirm `stock_code` as the entity key and
`invoice_date` as the time column, then create catalog-fill from its
template. A dry run finds 57 gaps: about 15 auto fills and 42 asks.

To try the Ask action without a real receiver on a non-prod stage, point the
webhook channel at `<ApiUrl>/test/webhook`. That endpoint checks signatures
with the secret `ceap/<stage>/program/data-fix/route`, so give the channel
the same secret value. The endpoint stores each message under
`smoke/webhooks/` in the artifacts bucket.

The CLI works too. `ceap login` reads the password from a terminal:

```text
cd services
go run ./cmd/ceap login --stage dev
go run ./cmd/ceap health --stage dev
```

A stage named `dev` also has a short admin login for people and agents. Its
user and password are the `short_user` and `short_password` fields of the
secret `ceap/dev/admin-login`, next to the real admin user and password. The
welcome page shows a user and password form on dev, and `make login STAGE=dev`
reads the secret and signs the CLI in with the short pair. Both go through
`POST /dev/login`, which checks the pair and signs the real admin user in, so
the tokens carry the admin's rights. The route is throttled to 1 request a
second and exists on no other stage. Add the two fields to the secret by hand
before you use it; anyone with the pair can start paid jobs on that stage.

To stand up a new dev account fast and time CEAP on its own from an upload
to its brief, see [new account and timeline](16-new-account-and-timeline.md).

## 5. Check the install

`make smoke` runs every scenario against your stage, from upload to readout.
It needs a second Cognito user for the tests:

```text
make admin STAGE=dev EMAIL=smoke@example.com
CEAP_SMOKE_EMAIL=smoke@example.com CEAP_SMOKE_PASSWORD='<its password>' make smoke STAGE=dev
```

The `ask`, `readout` and `mcp` scenarios send email, so they also need
`CEAP_SMOKE_SENDER` set to an address on an SES-verified domain (step 2.4).
The full run takes longer than Go's default 10-minute test timeout, so
`make smoke` sets 90 minutes.

To run one scenario, set `SCENARIO` to `ask`, `readout`, `mcp`, `train`,
`fix` or `route`.

To pull the full UCI Online Retail II file (1,067,371 rows) through
`csv-url-connector` and the work queue, run the connector scenario with the
gzip copy on the repository's `datasets` branch:

```bash
CEAP_SMOKE_FULL_CSV_URL=https://raw.githubusercontent.com/quannh0308/ceap/datasets/online_retail_full.csv.gz \
CEAP_SMOKE_FULL_ROWS=1067371 make smoke STAGE=dev SCENARIO=connectorfull
```

## 6. Connect an AI agent (optional)

`ANY /mcp` on your stage's API is an MCP server. To use it from a local agent,
build the stdio binary and point your MCP client at it:

```text
make mcp-local STAGE=dev
```

Agents can read and draft. They can start or approve a run only with an
approval token that you create in the GUI under **Settings > Agent access**.

## 7. Cost

- **Idle:** a few dollars a month, mostly S3 storage, DynamoDB on demand and
  CloudWatch logs. Nothing bills by the hour.
- **Per run:** cents on the sample data. Glue and Athena bill per
  use. Check the current prices for your region.
- **Know your data:** every new dataset version runs two Glue jobs after
  profiling: `ceap-<stage>-checks` (built-in checks and the fill share of
  empty columns) and `ceap-<stage>-anomaly` (the learned scan). On the
  1,067,371-row Online Retail II file they cost about $0.02 (183 DPU-seconds) and $0.04
  a run. The anomaly job skips versions above `anomalyRowCap` rows, so a
  very large file cannot run up its cost; turn `anomaly-watch` off in the
  App Store to stop it altogether.
- **Work queue:** connector runs go through the SQS queue `ceap-<stage>-work`
  (15-minute visibility, 3 deliveries) to the worker Lambda
  `ceap-<stage>-worker` (12-minute timeout, 2 reserved slots). A message
  that fails 3 times moves to `ceap-<stage>-work-dlq` (kept 14 days), and
  the alarm `ceap-<stage>-work-gave-up` emails `alarmEmail` through the SNS
  topic `ceap-<stage>-work-alarms`; confirm that subscription email once.
  Idle, the queue, the topic and the alarm cost about $0.10 a month (the
  alarm). One run of the 1,067,371-row file costs well under one cent of
  SQS and Lambda; its ingest and profiling Glue jobs cost the same as an
  upload.
- **Tracing and dashboard:** every Lambda and state machine sends traces to
  X-Ray. X-Ray records 100,000 traces a month free, then about $5 per
  million; a dev stage stays inside the free tier. The dashboard
  `ceap-<stage>` (requests, errors and p95 latency per service, API
  requests, work queue depth, DLQ size and app call outcomes) costs $3 a
  month after the first three dashboards of the account. The app call
  widget runs a Logs Insights query on the executor log group, billed per
  GB scanned when you open it. To follow one run, open the run page and
  click **Open the trace**: it opens the run's Step Functions execution,
  whose X-Ray trace includes the API call that started it.
- **Installs:** installing a Lambda app runs the state machine
  `ceap-<stage>-install` (a few state transitions, under one cent).
- **A run of 10 million rows:** the load test on dev (2026-12-13) used
  about 3,900 Glue DPU-seconds: ingest 2,032, profile 385, checks 391,
  dry run 716, live run 351. At $0.44 per DPU-hour in us-east-1 that is
  about $0.47. Athena scanned 29 MB per run, under one cent. The
  dry run's own estimate was $0.09 and the live run's $0.04, because the
  estimate counts only the run, not the upload.
- **Guard:** the stage's `monthlyBudgetUsd` creates an AWS Budgets alarm that
  emails `alarmEmail`.

## 8. Remove CEAP

```text
make destroy STAGE=dev
```

With `removal: destroy`, this also deletes the buckets, tables and their
data. With `retain`, delete the retained buckets and the table bucket by
hand afterwards.

## 9. When something fails

| Symptom | Likely cause | What to do |
|---|---|---|
| `ceap-<stage>-data` fails with "not authorized to perform: glue:GetTable" | the Lake Formation grant or the data lake admin in step 2.1 is missing; the CloudTrail `s3tables` events show the real denied call | do step 2.1, wait until the table bucket name is free again (about 10 minutes after the rollback), then deploy again |
| `ceap-<stage>-data` fails with "Insufficient Lake Formation permission(s)" on a `PrincipalPermissions` resource | the CDK execution role is not a data lake admin | do the admin part of step 2.1 |
| `ceap-<stage>-data` fails with "The bucket is in a transitional state" | a rollback deleted the table bucket a few minutes ago | wait about 10 minutes, then deploy again |
| `make deploy` says the environment is not bootstrapped | step 2.3 was skipped | run `cdk bootstrap` for the account and region |
| A dataset stays in `INGESTING` or fails with an access error | the S3 Tables integration is off | do step 2.1, then upload again |
| The schema goes to `NEEDS_INPUT` with "the schema proposal failed" | Bedrock model access is off | do step 2.2; you can also confirm the columns by hand |
| The Ask action is disabled with an SES message | the sender is not verified, or SES is in the sandbox | do step 2.4 |
| The schema goes to `NEEDS_INPUT` and the proposer log shows `TABLE_NOT_FOUND` for `ceap.profiles` | a build before 2026-12-10 lacks `s3tables:GetTable` on the query roles | deploy the current code, then upload again |
| A dry run fails with `No module named 'yaml'` | a build before 2026-12-10 does not install PyYAML in the Glue jobs | deploy the current code |
| A live run fails with "has no fix action" | a build before 2026-12-10 runs the fix kind for every program | deploy the current code |
| `make` says the stage is invalid | the stage name breaks the rule in section 3 | use 2-8 lowercase letters or digits |
| A connector run stays `queued` | the worker Lambda `ceap-<stage>-worker` is not reading `ceap-<stage>-work`, or both reserved slots are busy | check the worker log group; a run older than 3 x 15 minutes ends `failed` `gave_up_after_retries` |
| The `ceap-<stage>-work-gave-up` alarm email never arrives | the SNS subscription was not confirmed | confirm the email SNS sent to `alarmEmail` |
| The budget alarm email never arrives | the subscription was not confirmed | confirm the email AWS Budgets sent to `alarmEmail` |
