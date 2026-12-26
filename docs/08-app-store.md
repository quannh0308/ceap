# CEAP: App Store

**Status:** built through milestone 17, 2026-12-11; block apps (milestone 50) built 2026-12-21; SageMaker apps (milestone 51) built 2026-12-25.

**Summary:** An app is a versioned package that adds capabilities to CEAP
without changing the core: program templates, new channels and methods for
the six action kinds, data connectors, models and readout panels. Apps are
installed per stage from a catalog and enabled per program. App code runs
outside the core, as its own Lambda or behind a signed HTTPS endpoint, so an
app can never skip the arbiter's budgets, the approval step or the holdout
(control group).

<picture><source media="(max-width: 700px)" srcset="figures/appstore-narrow.svg"><img src="figures/appstore.svg" alt="App Store: install once, act only through the core"></picture>

## 1. What is the problem?

- **Every new integration changes the core.** A Slack channel for Ask, a
  Zendesk queue for Route or a Shopify import each needs Go code, IAM and a
  redeploy of the control stack.
- **The core grows with every customer.** Integrations nobody else needs end
  up in the same binary as the arbiter and the chooser.
- **Nobody else can build on CEAP.** There is no way to share a use case
  ("catalog fill for Shopify stores") as one installable unit.

## 2. What is the solution?

**An app extends the six action kinds; it never adds a new way around them.**
Every action an app performs is still chosen by the chooser, capped by the
arbiter, approved by a person and measured against the holdout.

| Extension point | What it adds | Example |
|---|---|---|
| Template | a program spec, its gap SQL and message templates | `catalog-fill`, `review-request` |
| Channel or method | a new way for an existing kind to act | Ask by Slack, Route to GitHub, Enrich by geocoder |
| Connector | a way to bring data in, ending in the normal ingest | pull a CSV from an HTTPS URL every day |
| Model | a model definition and its features SQL | a churn propensity model |
| Panel | a declarative readout widget (JSON, no code) | "fills per day" chart |
| Check | a data check a dataset runs after each version (milestone 27) | "`quantity` is not negative" |
| Block | code for one block of a model recipe, uploaded per family with no deploy (milestone 50) | a select app that picks customers its own way |

**Each app is one folder with a manifest:**

```yaml
app: slack-ask
version: 1.2.0
publisher: ceap
summary: Ask people through a Slack channel or direct message.
provides:
  channels:
    - kind: ask
      name: slack
      runtime: lambda
      handler: dist/handler.zip
config:
  - key: bot_token
    secret: true
  - key: default_channel
permissions:
  - secrets: own
  - network: [slack.com]
```

A program uses it like any built-in channel: `send: { channel: app:slack-ask/slack }`.

**Three runtimes, chosen per app:**

- **Declarative:** templates and panels only. No code runs, so install
  needs no review of code.
- **Lambda:** CEAP deploys the app's zip into its own stack
  `ceap-<stage>-app-<id>`, with a role that can read only the app's own
  secrets and reach only the hosts its manifest lists.
- **External:** the app runs anywhere, and CEAP calls its HTTPS endpoint with
  an HMAC-signed request.

**One contract for every channel or method:**

```text
POST <app endpoint or Lambda>
X-Ceap-Signature: sha256=<hmac of body>
Idempotency-Key: ceap:<actionId>:<n>
{ "actionId": "...", "idempotencyKey": "ceap:<actionId>:<n>",
  "kind": "ask", "gap": { ... }, "config": { ... } }
-> 200 { "status": "sent" | "filled" | "failed", "result": { ... } }
-> 409 { "status": "in_progress" }   (a Lambda app returns this body)
```

Every call carries one idempotency key, the same on every retry of that
action; `n` grows only when a person re-sends the action on purpose. An app
**must** return the first result, without acting again, for a key it has seen
in the last 24 hours. While a first call with the key is still running, it
answers `409 in_progress` and the core retries with backoff. The first-party
Lambda apps get this from the appkit: a keys table `ceap-<stage>-app-<id>-keys`
in the app's own stack (TTL 24 hours) holds each key's status and result. A key
left `in_progress` for more than 5 minutes is stale and the next retry may act
once more; that crash window is the only place a duplicate can still happen.
Calls time out after 30 seconds and retry with backoff. Answers come back
through the existing `POST /results`.

A channel may declare `rateLimit: { perSecond: 1, burst: 1 }`. The core takes
a token from a bucket per stage, app and channel before each call; when the
bucket is empty the action waits, it does not fail, and the run counts it under
"Over the rate limit".

**One contract for every connector:** a person enables a connector for one
dataset (`PUT /apps/{id}/connectors/{datasetId}`), which creates the schedule
`ceap-<stage>-app-<id>-<dataset>`. On each run the core takes a lock (one run
per dataset), creates a dataset version in `PENDING_UPLOAD` and calls the app
once, signed the same way. A `rate(...)` schedule first fires one interval
after the connector is enabled, so enabling never starts a second run next
to the one a person starts with `POST .../runs`:

```text
{ "runId": "...", "datasetId": "...", "version": 4, "maxBytes": ...,
  "upload": { "url": "...", "fields": { ... } }, "config": { ... } }
-> 200 { "status": "sent" | "failed", "result": { ... } }
```

The app can only write through that presigned POST, so the file always goes
through the normal ingest, profiling and schema checks. A failed run marks
its version `FAILED` with the reason; the last `READY` version stays in use.

**Long runs go through a queue (milestone 20).** The core never calls a
connector from the API Lambda. `POST /apps/{id}/connectors/{datasetId}/runs`
writes a connector run in `queued`, puts a work item on the SQS queue
`ceap-<stage>-work` and answers 202 with the run id. The schedule also puts
a work item on that queue. The worker Lambda `ceap-<stage>-worker` claims
the run (`running`), calls the app with up to 10 minutes and the
idempotency key `ceap:<runId>:1`, and ends the run `uploaded` or `failed`.
Connector apps get a 10-minute Lambda timeout; other apps keep 25 seconds.
Read a run with `GET /connector-runs/{id}`; the dataset page shows a queued
or running run and refreshes until it ends. A second delivery of the same
message cannot claim the run again, so it never creates a second version.
After 3 failed deliveries the message moves to a dead-letter queue, a small
Lambda marks the run `failed` with reason `gave_up_after_retries`, and an
alarm emails the stage's alarm address. `csv-url-connector` unpacks a
source whose path ends in `.gz`.
Every URL in a connector's config must be `https` and its host must be in the
app's network permissions.

**Lifecycle:** the catalog lists apps (first from a folder in this repo, later
from an S3 index). On the GUI's Apps page, install shows the permissions
in plain words and installs only after the person confirms; it then records
the manifest version, creates the signing key and deploys the app stack.
`PUT /apps/{id}/config` stores plain settings on the install and secret
settings under `ceap/<stage>/app/<id>/<key>`; no response returns a secret
value. Enable (`PUT /programs/{id}/apps/{appId}`) connects an installed app
to one program, and a program may use an `app:` channel or method only when
the app is enabled for it. When an approver creates a new program that
uses an installed app, creation enables the app for it, so a template
such as `catalog-fill-grounded` is created in one step. The draft step offers only templates of installed
apps. Uninstall disables the app in every program and removes its connector
schedules first, then deletes its secret settings, its stack and the
install. Only people in the user pool group `approvers` may install,
configure, enable, disable or uninstall. Every install, configure, enable,
disable and uninstall writes an audit entry (`AUDIT#<stage>`). Agents can
read the catalog through the MCP tools `list_apps` and `explain_app`; no
MCP tool installs, enables or uninstalls.

**First-party apps we build ourselves:**

1. `catalog-fill` and `review-request` move from built-in templates into
   declarative apps. This proves the model without new features.
2. `slack-ask`: Ask through Slack.
3. `github-route`: Route a gap to a GitHub issue.
4. `csv-url-connector`: pull a CSV from an HTTPS URL on a schedule.
   `log-connector` (milestone 39c1) is a connector of kind `logs`: config
   `source` names a 43 source with target `logs`, and each run answers
   `handoff` with that source id. It has no S3 right; the platform run
   `ceap-<stage>-logrun` copies the new files and groups the lines. Enabling it
   is refused for a source with another target or a failed access check.
   In 39c2 the same path carried about 1 billion HDFS lines in 9 runs and
   the telco network events (see [real data](12-real-data.md)).
5. `data-insights` and `anomaly-watch` (milestone 27): the two default apps,
   below.
6. `rag-enrich` (milestone 22): grounded Enrich. Its index connector turns
   a dataset's text columns into passages in one S3 Vectors bucket; its
   `grounded` method fills a value only when the passages say it, with
   citations. About $0.0002 per gap.
7. `catalog-fill-grounded` (milestone 22): the catalog-fill template with
   exact match, then grounded Enrich, then Ask.

**Default apps.** A manifest with `default: true` is installed by the stage
on its own. No deploy step seeds it: the API treats a default app with no
install item as installed by `ceap`, and the App Store marks it
"Installed by default". Uninstalling it writes a `disabled` install item;
installing it again replaces that item. When a default app is off, the
dataset page says which cards are gone and links to the app.

| App | Adds | Cost per run |
|---|---|---|
| `data-insights` | the built-in checks and the column charts | part of the checks job, about $0.02 for a million rows |
| `anomaly-watch` | the learned scan of unusual rows | about $0.05 for a million rows; skipped above the stage's row cap |
| `drawings` (milestone 45) | the pictures of what CEAP understood and of the flows it runs | free: it lays out what the API returns and runs no job |

```yaml
app: anomaly-watch
default: true
costPerRun: About $0.05 per run for a million rows (2 Glue workers for about 3 minutes); datasets above the stage's row limit are skipped.
provides:
  checks:
    - kind: anomaly
  panels:
    - name: findings
```

- **`checks`** lists the built-in check kinds an app adds (`not_empty`,
  `unique_key`, `non_negative`, `pattern`, `fresh`, `volume`, `anomaly`).
  A declarative app can only pick from this list; it cannot ship code that
  runs over the data.
- **`costPerRun`** is plain words that the App Store shows on the app's
  card and page, so a person sees the cost before they keep an app on.

- **`requires`** lists, per template, the columns it needs:
  `{id, what, why, anyOf, column, type, personal}`. A column matches when
  its name contains one of `anyOf`. A missing column becomes a data need
  on every dataset page, with the template in its unlocks; a present one
  empty on more than 5% of rows becomes a measured need (milestone 30).
  The request for a need uses the same hand-off layout as milestone 29:
  one JSON line with a `receiptToken`, under `handoff/needs/`, so a
  campaign or tracker tool that reads hand-off files can read it too. The
  tool answers with `POST /results`, kind `data_request`.

### The customer-value app (milestone 29)

`customer-value` is a declarative template app. Its template, "Win back
at-risk customers", finds customers who moved their whole balance out, hands
them to the customer's campaign tool as one `hand_off` file per run, and
measures success with an outcome query against the holdout. The App
Store pack "Know your best and most at-risk customers" lists it and says
plainly that CEAP picks the customers and the campaign tool contacts them.
Two more templates, "Reward top customers" and "Wake up dormant customers",
work the same way. The campaign tool reports what it sent by posting receipts
or by dropping a receipts file next to the hand-off file; a customer with no
receipt is never counted as reached. The value tiers come from the checks
job. It needs a dataset with a person key, a time column and an amount. It
puts each customer in one tier by rules:

- top: the top 5% by spend;
- dormant: no payment in the last quarter of the data;
- at risk: spend in the later half fell by half or more;
- new, or steady.

The dataset page charts the tiers, the story's needs name the
tiers a template acts on, and the new program flow offers these templates
only on such datasets.

### Block apps (milestone 50)

A block app replaces one block of a model recipe
([how CEAP learns](13-how-ceap-learns.md#model-recipes-milestone-50)) with
your own Python. A code app can run in the **features**, **score**,
**select** and **send** blocks. Train, judge, accept and the arm step stay
CEAP's: the runner never asks an app to run them, and an upload that names
them is refused. The samples are in `fixtures/block-apps/`: `price-shape`
(features), `history-score` (score), `top-select` (select) and `zone-note`
(send).

```yaml
app: top-select
version: 1.0.0
publisher: owner
summary: Picks the units with the highest score, weighting long histories a little higher.
contract: 2
provides:
  blocks:
    - block: select
      purposes: [classify, rank]
      runtime: glue
      entry: select/job.py
      cost: {rowsPerWorkerSecond: 50000}
```

The entry defines `run(rows, ctx)` and returns `{"rows": [...], "report": {...}}`.
A select app returns one row per unit with `unitKey`, a whole-number `rank`
and a `reason` in words. A score app returns a score per unit from a hashed
copy of the champion's feature rows. A features app adds columns to the
examples in the recipe job, before the leak check and the judge, so the
judge sees the app's columns like CEAP's own.

**Upload.** `POST /families/{id}/apps` takes a zip under 4 MB, so the body
fits the API's request limit. CEAP checks the paths, a contract 2 manifest
that provides blocks only and names no network host, and a `run(rows, ctx)`
in each entry. It stores the bundle under `block-apps/<app>/<sha256>/` with no
deploy, and one install record per family at `block-apps/<app>/<sha256>/families/<family>.json`, so the
same bundle uploaded to two families keeps both records (a record from before this change, `manifest.json`, is
still read for the family it names). A recipe version pins the app and its SHA-256, and the loader
refuses bytes that do not match the pin
(`services/internal/platform/api/apps_upload.go`,
`jobs/src/ceap_jobs/blocks/app.py`).

**Where it runs.** On the Glue job `ceap-<stage>-block-app` (2 G.1X
workers, at most 3 runs at once, later runs queue), in the isolated slot
network with no route out. Its role reads only `block-apps/` and
`block-in/` and writes only `block-out/`. It cannot read arm secrets, the
state table, the lake, the personal store or other run outputs, and it
cannot call the executor or start a flow (`infra/lib/block-app.ts`). The
loader stops an app at twice its estimate (60 s at least), and the block
fails with "stopped at twice its estimate".

**What it sees.** A fresh copy of the block's input with every unit key
replaced by a salted hash for that run. The copy has no arm, send state or
reason. Person units carry no place or time fields, and a zone-hour app
sees only treated zones. CEAP maps the keys back.

**Before Accept.** A version that swaps in a code block cannot be accepted
directly. The experiment flow first runs the contract check on real rows,
then a holdout test on the newest practice run: a select app and the live
select pick from the same kept units at the same budget, and a score app's
scores are picked by the live select. The app must beat the live block on
the gap's lower bound. Only a version that the
experiment's promote wrote can be accepted. What an app reports about
itself is shown beside CEAP's numbers and never used. On dev the sample
app reached 0.4400 against 0.5350 for the live select on 5,207 units, so
promote kept the live select.

**Send apps** write one message of at most 300 characters per treated row,
only on lists that name no person. The message rides on the row to the
route executor; CEAP's own send delivers it through the recipe's approve
mode, rate limit and the arbiter, and a code send goes live only with the
approve mode `first_run` or `every_run`.

### SageMaker apps (milestone 51)

**Status:** built and checked on dev 2026-12-25. An endpoint app is refused at upload when it names a CEAP
endpoint in any case, refused at upload and at recipe save when its endpoint does not answer or replies in another
shape, and judged by the holdout trial when it replies right. A training app gets its own role per install. Adding a training app to the train block's
candidate list is built. In one dev run on online_retail_full (2026-12-25) the sample training app trained beside
CEAP's XGBoost candidate on the same export and the judge picked it, because it cleared the top-10% gain bar (0.102
against 0.10) and CEAP's candidate did not (0.099); on other families CEAP's candidate can win. An install role must be 20 s old before its first job, since SageMaker cannot assume a role IAM has only just made;
a retried run that finds the role its first attempt made waits only the rest of the 20 s. If SageMaker still
answers "Could not assume role", the training call retries it with backoff (6 retries), and when those run out the app
candidate fails, and its row, the card and the judge sentence read "SageMaker could not use the app's install role
<app> after 7 tries over about 5 minutes; the stage owner can check that the role exists and trusts SageMaker", with
no ARN, account id or request id (`failure_words` in `blocks/judge_step.py` and `plain.Scrub`); no other candidate
wins by its silence. App ids starting
`ceap-`, in any case, are refused at upload: that prefix is CEAP's own.

A block app can name SageMaker instead of Glue. It ships no Python entry:

```yaml
app: own-churn
version: 1.0.0
publisher: owner
summary: Our own churn model.
contract: 2
provides:
  blocks:
    - block: train
      purposes: [classify]
      runtime: sagemaker
      sagemaker:
        image: <account>.dkr.ecr.<region>.amazonaws.com/own/churn@sha256:<64 hex>
        instanceType: ml.m5.xlarge
      cost: {rowsPerWorkerSecond: 20000}
    - block: score
      purposes: [classify]
      runtime: sagemaker-endpoint
      sagemaker: {endpoint: own-churn-live}
      cost: {rowsPerWorkerSecond: 2000}
```

**A training app** (`runtime: sagemaker`) is one more candidate in the train block, judged by the same gate as
CEAP's own candidates. The image is pinned by digest and runs on a CPU instance. Each install (one bundle uploaded
to one family) gets its own role, `role/ceap/<stage>/app/<app>-<12 hex of a hash of the family and the bundle SHA-256>`, so the same bundle uploaded to two families is two installs, under the boundary
`ceap-<stage>-app-boundary`. The role reads and writes only `app-runs/<install>/`, uses the data key only through
S3 on this bucket (the bucket uses S3 Bucket Keys, so the key sees the bucket, and the S3 rights keep the role to its
prefix), and pulls only its own image. The job runs with `EnableNetworkIsolation`, so the container has no
network; it gets the exported windows through input channels and writes
`scores/{calibration,test}.parquet` (a `row_id` and one raw score per class) to `/opt/ml/output/data`. CEAP refuses
an app job with no network isolation twice: in blockrun before the request leaves (`CheckAppJob`) and in IAM, where
the recipe machines are denied `sagemaker:CreateTrainingJob` on `ceap-<stage>-app-*` without it
(`infra/lib/app-roles.ts`).

To use a training app, name it on the recipe's train block, which keeps CEAP's own code (`source: default`):
`"train": {"source": "default", "version": 1, "app": {"app": "own-fit", "sha256": "<bundle SHA-256>"}}`. The
app is never the only candidate: CEAP's own candidate trains on SageMaker beside it, even when the backend rule
alone would keep today's Glue flow, and both go through the same export, judge step, gate and promote path; there
is no other way for the app to win. A train block that names an app may not pin the Glue backend, and every other
protected block (judge, accept, arm, store, monitor, promote and the rest) still refuses an app. A train run is
refused before anything starts when the bundle does not fill the train block with `runtime: sagemaker`, or when
the stage has no app boundary or data key, since then the job could not run isolated in its own install's role.
When the app's job ends, CEAP streams `scores/calibration.parquet` and `scores/test.parquet` out of the job's output
archive, one archive entry at a time in 16 MiB parts (so no file size is bounded by the block runner's memory; each
scores file may be up to 2 GiB), into the candidate's scores folder, `sagemaker/<family>/<run>/candidates/app/scores/`, where
the judge step reads every candidate's scores. An app that wrote either file nowhere is a failed candidate whose
reason names the missing file.
A copy that fails part way aborts its multipart upload (the block runner may `s3:AbortMultipartUpload` on the scores
prefix), and the artifacts bucket's `AbortIncompleteUploads` rule removes any upload left open after 1 day.
A new install role can take minutes to spread through IAM, so a training start refused with "Could not assume role"
is tried again up to 6 times with jittered waits (about 5 minutes at most); after that the candidate fails and reads
"SageMaker could not use the app's install role <app> after 7 tries over about 5 minutes ...", and any other
validation error fails it at once, worded by its kind.

**A sample training app** is in `fixtures/sagemaker-apps/own-fit/`: a `Dockerfile` that adds `train.py` to
SageMaker's XGBoost image (pass its digest as `BASE`), and an `app.yaml` that names your pushed image by digest.
Push the image to an ECR repository in the same account: the app boundary pulls only from this account's
repositories. Inside the job, each exported window is its own channel (`/opt/ml/input/data/train`,
`calibration`, `test`) and the export manifest is in `manifest`; there is no network. The app writes
`scores/calibration.parquet` and `scores/test.parquet` under `/opt/ml/output/data`: `row_id` and one raw score
column `raw` for a two-value label, or one column per class. CEAP's judge reads them from the job's output and
judges the app on the same rows as its own candidate.

**An endpoint app** (`runtime: sagemaker-endpoint`) fills the score block with an endpoint you run in the same
account. Tag it `ceap-app` so CEAP may call it; CEAP only invokes it and never creates, updates or deletes it. Each
call sends JSON:

```json
{
  "rows": [
    {"__h": "<salted hash>", "amount": 12.5, "tenure_days": 410}
  ]
}
```

`__h` is a salted hash of the unit key, fresh for each run; the other fields are the recipe's declared feature
columns, and nothing else: never CEAP's score or the unit's own place and time fields (a declared feature such as
days since the last order is sent). The endpoint replies with one finite score per row, a
chance between 0 and 1 for a classify recipe:

```json
{
  "scores": [
    {"__h": "<salted hash>", "score": 0.31}
  ]
}
```

**The contract call.** Every path that installs or attaches an endpoint app calls the endpoint first with 5 probe
rows that carry only `__h` (a column the endpoint expects is missing, so it must score missing values): the upload
(`POST /families/{id}/apps` answers 400) and every recipe save that names the app in any block, by create or
propose (the save answers `saved: false` with the problem). A save that names any app whose bundle was not uploaded
to the recipe's family is refused the same way ("the app X was not uploaded to <family>"), the rule the run applies. A save lists every problem of every check kind in one answer (save rules, number ranges, columns and their types,
required settings, data versions, the run's own checks and app problems; none waits for another to pass): an app problem is shown beside column or
setting problems, since the app checks need only the app, the family and the purpose.
No reply, a reply in another shape, or a classify score
outside 0 to 1 refuses the app with the endpoint's name and the reason. The first 5 rows of every run are a contract
call too, so an endpoint changed after install is refused before more rows are sent. The endpoint then faces the same
holdout trial as a Glue score app, and it is used only when promote keeps it. CEAP compares endpoint names as
SageMaker does, without case: `ceap-`, `CEAP-` or an ARN of a CEAP endpoint is refused at upload, the call code never
sends to one, and IAM denies `InvokeEndpoint` on `endpoint/ceap-*`
(`services/internal/platform/app/endpointcall/`).

## 3. What are the alternatives?

| | A. Manifest, code out of process (preferred) | B. In-process plugins | C. Templates only | D. CDK constructs users deploy |
|---|---|---|---|---|
| What it is | apps declare what they add; code runs in its own Lambda or endpoint | app code loaded into the core Lambdas | apps can only ship program templates | publish constructs; users wire them in their own CDK |
| Safety | strong: own role, own secrets, core enforces budgets | weak: app code shares the core's role | strongest: no code | depends on the user |
| Power | channels, methods, connectors, models, panels | everything | use cases only | everything |
| Install experience | one click in the GUI | one click, plus a core redeploy | one click | write CDK, redeploy |
| Effort | 12-16 days | 8-10 days | 3-4 days | 5-7 days |
| Main risk | the contract needs care to stay stable | one bad app breaks or leaks the core | cannot add Slack or GitHub | no App Store at all |

**Recommendation:** A. It is the only option that adds real integrations
while the core keeps sole control of budgets, approval and the holdout.

## 4. What are the trade-offs?

- **A stable contract is a promise.** The channel and connector contracts are
  versioned (`contract: 1`), and the core supports the previous version for
  one release.
- **Out-of-process calls are slower.** A Lambda hop adds about 50-200 ms per
  action, which is small next to sending an email or a Slack message.
- **Per-app stacks add deploy time.** Installing a Lambda app takes a few
  minutes. Declarative apps install instantly.

### Installing a Lambda app is a saga (milestone 21)

`POST /apps/{id}/install` for a Lambda app answers `202` with
`status: installing` and starts the state machine `ceap-<stage>-install`.
Its steps, each run by the `ceap-<stage>-installer` Lambda:

```text
record(installing) -> createStack -> wait CREATE_COMPLETE -> putSecrets -> markInstalled
undo, in reverse:     deleteRecord <- deleteStack (wait gone) <- deleteSecrets
```

When a step fails, the undo steps of every step done so far run in reverse
order. The install item then says `status: failed`, the step that failed
and the reason; no stack and no signing key are left, so a retry starts
clean. If an undo step itself fails, the status is `failed_cleanup` and the
GUI says some parts are left. The App Store page polls `GET /apps/{id}`
while the status is `installing`. Declarative and external apps install in
one call as before; an external app still gets its signing key once in the
`200` reply. The signing key of a Lambda app is made inside the installer
Lambda, so it never appears in the execution history.

### Test your app against the contract

`services/internal/platform/appkit/contracttest` checks an app against the app
contract with six checks: a bad signature is refused before any network
call, the same idempotency key gives the same reply, the reply fits the
schema (contract 1, a known status, JSON result) and 64 KB, the app calls
only the hosts its manifest lists, and it answers inside the 30-second
limit. Give it the manifest, one valid request and a builder for your
handler; the kit hands the builder fake secrets, a recording HTTP client
and an in-memory keys store:

```go
func TestMyAppKeepsTheContract(t *testing.T) {
	contracttest.Run(t, contracttest.Target{
		Manifest:   contracttest.ReadManifest(t, "app.yaml"),
		Request:    body,
		WantStatus: app.StatusSent,
		Respond:    func(r *http.Request) *http.Response { return contracttest.Reply(r, 200, `{"ok":true}`) },
		Build: func(env contracttest.Env) contracttest.Handler {
			return appkit.Handler{Secrets: env.Secrets, Stage: env.Stage, AppID: "my-app", Keys: env.Keys, Now: env.Now, Act: act}.HandleEvent
		},
	})
}
```

An external app can point the kit at its HTTPS endpoint with
`contracttest.EndpointHandler(url, client)`; the host check then covers
only what the kit can see. CI runs the kit on `slack-ask`, `github-route`
and `csv-url-connector` in `make check`.
- **Public catalog later.** The first catalog lives in this repo, and only
  apps from it can be installed. A public catalog needs signing and review,
  which is out of scope for now.

## 5. Plan

**Total: 12-16 focused days**, tests included.

| Milestone | Exit criteria | Days |
|---|---|---|
| 14 Apps as packages | manifest schema and validation, app registry, catalog from the repo folder, built-in templates moved into declarative apps | 3-4 |
| 15 Apps that act | channel and method contract, per-app Lambda stack, `slack-ask` and `github-route`, signed external endpoints | 4-5 |
| 16 Apps that bring data | connector contract, `csv-url-connector` on a schedule into the normal ingest | 2-3 |
| 17 The App Store page | browse, install, configure, enable per program, uninstall; MCP tools `list_apps` and `explain_app` | 3-4 |

**Risks:**

- **Scope grows with every app idea.** Only the four first-party apps are in
  scope until milestone 17 ships.
- **Secrets leak between apps.** Each app gets its own Secrets Manager prefix
  and IAM condition, and a CDK test checks that no app role can read another
  app's secrets.

## 6. Open decisions

1. **Option A?** Yes or no.
2. **Slack auth:** an incoming webhook (simple, one channel) or a bot token
   (direct messages and answers back). Proposal: bot token.
