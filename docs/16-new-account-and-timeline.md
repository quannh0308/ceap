**Status:** 2026-12-25. The current dev stage is on account 693521547571
(us-east-1), stood up with section 1 on 2026-12-25 and loaded through the
upload path; the account before it (592791080864) is no longer the dev
target. The timeline recorder and the driver have unit tests only; no run on a
live stage has measured them yet.

**Summary:** this page is the short path to a working `dev` stage on a
brand-new account, with the `admin` / `admin` dev sign-in, and then the test
that times CEAP from an upload to its written brief with nobody touching
anything. Plan about 45 minutes for the stage, then one driver run per
dataset.

## 1. Stand up the stage

Run these from the repository root, signed in to the new account
(`aws sts get-caller-identity` names it). Replace `<account-id>` and
`<region>`; no account id goes into git.

1. **Account setup, once per account and region.** Follow
   [install guide, step 2](07-install-on-aws.md#2-one-time-account-setup):
   the `s3tablescatalog` catalog with `IAM_ALLOWED_PRINCIPALS`, the Lake
   Formation grant, the CDK execution role as a data lake admin, and
   `npx cdk bootstrap aws://<account-id>/<region>` in `infra/`.
2. **Bedrock.** Check that the stage model answers (default
   `amazon.nova-lite-v1:0`):

   ```text
   aws bedrock-runtime converse --model-id amazon.nova-lite-v1:0 \
     --messages '[{"role":"user","content":[{"text":"Hi"}]}]'
   ```

   Without it CEAP reads the columns by rules only, and a rules-only reading
   waits for a person (section 3). The timeline then stops at "Accept the
   reading".
3. **Stage file.** `cp infra/stages/example.json infra/stages/dev.json`, then
   set `account`, `region`, `alarmEmail` and `monthlyBudgetUsd`. The file is
   git-ignored.
4. **Deploy.** `make setup`, then `make deploy STAGE=dev`. It deploys
   `ceap-dev-web`, `-foundation`, `-data`, `-control` and `-ml` in that order.
5. **The admin user.** `make admin STAGE=dev EMAIL=<your address>` creates the
   user in the `approvers` group. Give it a permanent password so no first
   sign-in is needed:

   ```text
   POOL=$(aws cloudformation describe-stacks --stack-name ceap-dev-foundation \
     --query "Stacks[0].Outputs[?OutputKey=='UserPoolId'].OutputValue" --output text)
   aws cognito-idp admin-set-user-password --user-pool-id "$POOL" \
     --username <your address> --password '<a long password>' --permanent
   ```

6. **The `admin` / `admin` dev sign-in.** Create the secret the dev login
   route reads. It holds the real user and password, and the short pair that
   stands for them:

   ```text
   aws secretsmanager create-secret --name ceap/dev/admin-login --secret-string \
     '{"username":"<your address>","password":"<the long password>","short_user":"admin","short_password":"admin"}'
   ```

   Use `put-secret-value` when the secret exists. Anyone with the pair can
   start paid jobs on that stage, so the route exists only on `dev` and is
   throttled to 1 request a second.
7. **One organization.** `make org-move STAGE=dev DRY=1 NAME="<name>"`, then
   the same without `DRY=1`.
8. **Check.** Open the `WebUrl` output of `ceap-dev-web`. The welcome page
   shows a user and password form on dev: `admin` / `admin` signs in.

**New-account limits.** A brand-new account can start with a Lambda limit of
10 concurrent runs for the whole account (`aws lambda get-account-settings`).
Such an account cannot reserve concurrency for any function, so no CEAP
function reserves any, and every stage deploys on it. The limit still
throttles work: many uploads at once get `429` answers and slower jobs, so
space them out, or ask AWS for the usual 1,000 before heavy loads. GPU
training also needs SageMaker GPU quotas (`ml.g5.xlarge for training job
usage`), which can be 1 or 0 on a new account.

## 2. Time CEAP on its own

The driver in `loadtest/timeline/` is a scripted customer. It is not part of
CEAP. It signs in with `admin` / `admin`, uploads one file the way a customer
does, then only reads `GET /datasets/{id}/timeline` until CEAP has understood
the data, waits for a person, or the time is up. Its route guard refuses every
start, rerun, confirm and admin route before a request is sent
(`node loadtest/timeline/drive.mjs --self-test` checks it).

```text
AWS_PROFILE=<the new account's profile> AWS_REGION=<region> \
  node loadtest/timeline/drive.mjs --file fixtures/online_retail.csv --id online_retail
```

The driver reads the API and web URLs from the `ApiUrl` output of
`ceap-dev-control` and the `WebUrl` output of `ceap-dev-web` (`--stage`
picks another stage). `--api` and `--web`, or `CEAP_API_URL` and
`CEAP_WEB_URL`, set them without the AWS CLI. That stack read is the only AWS
call the driver makes.

- A file up to 100 MB goes through the upload page in a headless browser
  (Playwright from `web/node_modules`; set `CEAP_CHROMIUM_PATH` when the
  browser is not in the Playwright cache). A bigger file, or `--mode api`,
  goes through the same routes the page uses: `POST /datasets`, then the
  form post, or the parts and `upload/complete` for a file over 1 GiB.
- The browser may load the upload page's own reads. It may not open a data
  page, because some data pages start work when read (questions are asked on
  read).
- The driver writes `loadtest/timeline/out/<id>-v<version>.json` and `.md`:
  the outcome line, each step's trigger, its start after the upload and how
  long it took.
- Options: `--poll-s` (30), `--timeout-min` (480), `--wait-grace-min` (10),
  `--user` and `--password` (`admin`).

## 3. What runs with no click

From the upload to the brief, CEAP now goes on by itself. When the language
model reads the columns and the key and time column pass the rules, CEAP
accepts its own reading. The pages show "Read by CEAP, not yet confirmed",
and a person can still check it on the Columns tab. A correction of the key,
the time column or the personal columns builds the summary table again, and
the models, the story and the brief follow the new table. A rules-only
reading (the model call failed) or a table with no usable key still waits
for a person; the timeline then says "Waiting for a person".

The steps the Pipeline tab and the timeline show, in run order: upload
received, load the rows, profile each column, read what each column means,
accept the reading, check the data, look for odd values, build the summary
table, tell the data story, ask the first questions, run the models (build
the profiles, forecast, find groups, find unusual days, find what changed,
think of ideas to test, test the ideas, propose actions), learn a first model
and write the brief. The timeline reads "understood" once the brief was
written after every other step ended. The first model learns after the brief
and has its own time. A version whose load or a later step failed reads
"failed": the step that stopped is marked, the timeline gives the reason, and
the driver stops there.

Gates that spend money on actions or reach people stay with a person by
design, and are not part of understanding: accepting an action or a
proposal, starting a guidance test or a campaign, approving a live run,
accepting a model as the champion (which starts its daily scoring), turning
on the status columns, and loading an outside source.
