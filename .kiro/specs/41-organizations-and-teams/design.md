# Design: Organizations and teams

## Overview

CEAP gets one tree of org units per organization. One rule holds in
every part: the API decides access from the state table, never from
the web app and never from the token alone. The token says who the
person is. The unit records say what the person may do.

Build order: 41a, 41b, 41c, 41d, 41e. The build starts after 40d.

| Part | New | Builds on | Main code |
|---|---|---|---|
| 41a | unit tree, members, roles, the access resolver, the move to a root unit, the stage switch | sign-in (1), state table, `approvers` group | `services/internal/org`, `services/cmd/orgmove` |
| 41b | a right and an object on every operation, 404 outside reach, list by subtree, MCP and agent checks, isolation tests | 41a, every handler in `services/internal/api` | `services/internal/access`, `api/openapi.yaml` (`x-ceap-right`) |
| 41c | unit on every job input, the personal access role with a session policy per dataset, a hash key per organization | 39a personal bucket and key, ingest and match jobs | `infra/lib/personal-grants.ts`, `jobs/src/ceap_jobs/personal/` |
| 41d | owning unit and steward, grants, data requests to unit approvers, budgets and contact rules by unit | 41b, needs (7), budgets (`arbiter/budget.go`), spend (`store/spend.go`) | `services/internal/org`, `services/internal/need` |
| 41e | org switcher, unit picker, Settings > Organization, rollups, audit by unit | 40a menu, 40d portfolio, memos and audit | `web/src/pages/org/`, `web/src/ui/AppShell.tsx` |

The mockup is `docs/mockups/org.html`.

## What CEAP has today

Read on 2026-12-15 on `develop` at `87c62ac`.

- **Sign-in.** One Cognito user pool per stage with self sign-up off.
  One group, `approvers` (`APPROVER_GROUP` in
  `infra/lib/foundation-stack.ts`, created at line 133). Two clients:
  `CliClient` and `WebClient`. The API reads the JWT claims from the
  API Gateway authorizer: `sub` for the person
  (`readPersonSubject` in `services/internal/api/server.go`) and
  `cognito:groups` for the approver check (`readApproverGroup` in
  `services/internal/api/app_admin.go`). `checkAppApprover` guards 12
  handlers (apps, checks, data needs, the data owner, the agent, data
  home actions). Every other handler needs only a signed-in person.
- **Run approvers.** A program's executor config holds an `Approvers`
  list of emails or user names (`store/executors.go`). The web app
  shows the approve button when the person is in the list
  (`canApproveRuns` in `web/src/lib/access.ts`).
- **Keys.** One DynamoDB state table, `pk` and `sk`, with one index
  `gsi1`. Datasets are `DATASET#<id>` / `VERSION#<n>`, listed through
  `CATALOG#DATASET` on `gsi1`. Programs are `PROGRAM#<id>` /
  `VERSION#<n>`, listed through `CATALOG#PROGRAM`. Models are
  `MODEL#<name>` / `VERSION#<n>` with a `CHAMPION` pointer
  (`services/internal/model/registry.go`, `jobs/src/ceap_jobs/brain/job.py`).
  Packs are `PACKS#<family>`, brain state `BRAIN#<dataset>`. Checks,
  findings and data needs hang off the dataset id
  (`CHECK#<dataset>`, `FINDING#<dataset>#<version>`, `NEED#<dataset>`).
  Runs hang off the program (`PROGRAM#<id>` / `RUN#<runId>`). Ids are
  unique per deployment. Milestone 40d adds `MEMO#`, `REPORT#` and
  `AUDIT#<account>` / `T#<time>#<ulid>`.
- **Lake.** Shared Iceberg tables in namespace `ceap` of the table
  bucket `ceap-<stage>-tables` (`ds_<dataset>`, `profiles`, `gaps`,
  `scores_<program>`). The API reads them through Athena with one
  reader role. People never query Athena directly.
- **Personal data (39a).** Raw values sit in the table bucket
  `ceap-<stage>-personal`, one table `ceap.ds_<dataset>` per dataset.
  Only the ingest Glue role may read or write it, and only it may read
  the stage key `ceap/<stage>/personal-key`. The shared lake holds
  `<column>__h` hashes. `services/smoke/personal_test.go` proves the
  denial with `SimulatePrincipalPolicy`.
- **Data owner.** `PUT /datasets/{id}/owner` stores one channel per
  dataset in `NEED#<dataset>` / `OWNER`: `copy`, `hand_off` or
  `webhook` with a signing secret (`needs_owner.go`). A data request is
  posted to that channel.
- **Budgets.** `BUDGET#<scope>#<key>` / `DAY#<yyyy-mm-dd>` per program
  (`arbiter/budget.go`, `store/spend.go`). Glue cost is estimated at
  $0.44 per DPU hour (`brain/state.go`, `chooser/preview.go`). No
  budget covers a group of programs or a month.

## Part 41a: Units, members and roles

### Access: where roles live

People sign in to Cognito, and that stays. The choice is where unit
roles live and how the API reads them. All four options are judged on
the same rows.

| Row | A. Unit table, read per request (preferred) | B. Cognito group per unit and role | C. Token claims from a pre-token Lambda | D. Amazon Verified Permissions |
|---|---|---|---|---|
| Where roles live | `MEMBER#` items in the state table | groups such as `u_care:approver` | the state table, copied into the ID token at sign-in | Cedar policies and an entity store |
| Subtree rule | CEAP code: a prefix test on the unit path | CEAP code; the groups name units only | CEAP code | native: Cedar `in` on the parent chain |
| A change holds | within 60 s (cache time) | after the next token refresh, up to 1 h (ID token validity) | after the next token refresh, up to 1 h | at once |
| Limits | item size only | 10,000 groups per pool, 100 groups per person (Cognito quotas, to check); every group goes into every token | token size grows with units; the access token needs a paid feature plan | API rate quotas; one call per check |
| Idle cost | none (on-demand table) | none | none on the free plan for the ID token | per authorization request (pricing to check) |
| Effort (days, estimate) | 2-2.5 | 2.5-3 (group admin from the API, rename means move) | 3-3.5 (trigger, claim format, refresh) | 4-5 (schema, policies, sync of entities) |
| Testing | plain Go tests with a fake store | needs a Cognito fake for groups | needs the trigger and a token fixture | needs the service or its local engine |
| When it fails | the API refuses (table read error gives 503) | stale groups allow up to 1 h after removal | stale claims allow up to 1 h after removal | the API refuses |
| Fit today | keeps `approvers` only for the move | uses `approvers` style | the pool uses no paid plan (`AwsSolutions-COG8` reason) | adds a new service to every stage |

**Verdict:** A. Roles live in the state table and the API reads them
per request with a 60 s cache, because a removal must hold within a
minute, the subtree rule is a prefix test, and it costs nothing at idle.

The `approvers` group stays only as the input of the move (Requirement
3). After the move CEAP reads `approvers` for nothing else.

### Records

New items in the state table. Every key is under prefixes no other
milestone uses.

| Item | Key | Fields |
|---|---|---|
| Organization | `ORG#<org>` / `META` | `name`, `root` (unit id), `hashKey` (secret name, 41c), `created` |
| Unit | `UNIT#<unit>` / `META` | `org`, `parent`, `path`, `depth`, `name`, `kind`, `limits` (41d), `channel` (41d); `gsi1pk` `ORGUNITS#<org>`, `gsi1sk` `<path>` |
| Member | `MEMBER#<sub>` / `UNIT#<unit>` | `role`, `org`, `path`, `by`, `at`; `gsi1pk` `UNITMEMBERS#<unit>`, `gsi1sk` `<sub>` |
| Owner of an object | `<KIND>#<id>` / `OWNER` | `org`, `unit`, `path`, `steward` (datasets), `at`; `gsi2pk` `ORGOBJ#<org>`, `gsi2sk` `<path>#<kind>#<id>` |
| Grant | `<KIND>#<id>` / `GRANT#<unit>` | `level` (`read` or `use`), `joinHashed` (bool), `by`, `at`, `expires`; `gsi1pk` `UNITGRANTS#<unit>`, `gsi1sk` `<kind>#<id>` |
| Stage switch | `ORGCONFIG` / `ENFORCE` | `mode`: `off`, `log` or `on` |

`<KIND>` is the object's own prefix: `DATASET`, `PROGRAM`, `MODEL`,
`MEMO` and `REPORT`. The owner item sits under the object's own `pk`,
so a check reads it with one `GetItem` and no new prefix.

**Why one owner item and not a `unit` field on every version.** An
object can move to another unit (Requirement 8.4). With one owner item
a move writes one item, and old versions stay as they were.

**The new index `gsi2`.** It lists the objects of a subtree with one
`Query`: `gsi2pk = ORGOBJ#<org>` and `begins_with(gsi2sk, <path>)`.
DynamoDB builds a new index on a live table and fills it from the
existing items. Only owner items carry `gsi2pk`, so the index stays
small.

**Child records.** Versions, runs, actions, checks, findings, data
requests, pins, briefs, packs and brain state take the owning unit of
their parent object. They get no unit field. `access.ParentOf` maps
each child key to its parent: `CHECK#<dataset>` to `DATASET#<dataset>`,
`RUN#<run>` to its program through `gsi1`, `PACKS#<family>` and
`BRAIN#<dataset>` to the family's main dataset.

**Moving a unit.** A move rewrites `path` on the unit, its subtree, its
members and its owner items, in batches of 25 with
`TransactWriteItems`. The move writes an `ORGMOVE#<id>` item first and
clears it last, so that a stopped move can resume. Reads during a move
use the old path until the last batch lands, because the resolver reads
the path from the unit item, which is written last.

### The resolver

`org.Resolve(ctx, sub)` returns the person's grants as a list of
`(org, unitPath, role)`. It reads `MEMBER#<sub>` with one `Query` and
keeps the result in the Lambda's memory for 60 seconds.

`access.Decide(person, object, right)`:

1. Read the object's owner item (cached 60 s). No owner item gives
   `not_found`.
2. Take the highest role over the person's grants whose `unitPath` is
   a prefix of the object's `path`. When that role holds the right,
   allow.
3. Else, when the right is `read` or `analyse`, read the object's
   grants. When a grant names a unit in the person's reach and the
   right fits the grant level, allow. A grant gives `read` and
   `analyse` with level `read`, and also job input with level `use`.
4. Else, when some grant of the person reaches the object, refuse with
   403 and the right it needs. Otherwise answer 404.

The prefix test compares whole path segments (`/u_retail/` against
`/u_retail/u_care/`), so `u_ret` never matches `u_retail`.

Cache time is the one way a removal is late. The cache key holds the
person and the item version, and a role change bumps the version, so a
second Lambda copy sees the change within 60 s.

### The move to a root unit

`services/cmd/orgmove` runs once per stage, after the 41a deploy:

1. Write `ORG#default` with the name from the stage config
   (`orgName`, default "Your organization") and the root unit
   `UNIT#u_root`.
2. List every dataset (`CATALOG#DATASET`), program
   (`CATALOG#PROGRAM`), model (`MODEL#` items with `sk = CHAMPION` or
   `VERSION#`), memo and report. Write an owner item for each one with
   `unit = u_root`, with the condition `attribute_not_exists(pk)`.
3. List the user pool. Each `approvers` member gets `admin` on
   `u_root`, each other user gets `scientist`. Each name in a program's
   `Approvers` list that is a pool user gets at least `approver` on
   `u_root`.
4. Carry each dataset's owner channel to the units (see Data requests
   in Part 41d).
5. Check: the owner items count equals the listed objects, and each
   pool user has a member item. A gap fails with the missing ids.
6. Set `ORGCONFIG` to `log`.

`--dry-run` prints each count and writes nothing. Every write has a
condition, so a second run writes nothing and prints zero counts. The
move never changes or deletes an existing item, so the way back is the
stage switch: `off` makes the API use today's checks again.

### Stage switch

`mode` is read with the resolver cache.

- `off`: the API uses today's checks: a signed-in person, plus the
  `approvers` group for the 12 approver handlers.
- `log`: the API runs `access.Decide` and logs each refusal as
  `access_denied_shadow` with the operation, person, object and right.
  It then answers as `off` would.
- `on`: the API answers with `access.Decide`.

An admin of the root unit sets the mode in Settings > Organization.
The page shows the count of shadow refusals of the last 7 days by
operation, so the admin switches to `on` after reading them.

## Part 41b: Subtree checks in the API

### One declaration per operation

Each operation in `api/openapi.yaml` gets an extension:

```yaml
x-ceap-right: build
x-ceap-object: dataset:id   # path parameter that names the object
```

`x-ceap-object` takes `dataset`, `program`, `model`, `memo`, `report`,
`run`, `unit` or `org`, plus the parameter, or `list` for list
operations and `self` for operations about the caller. `make generate`
writes `services/internal/access/table_gen.go` with one row per
operation. A test fails when an operation in the spec has no row, so a
new operation without a declaration fails the build.

`access.Middleware` is a strict-server middleware in front of every
handler. It reads the row, resolves the object from the path
parameters and calls `access.Decide`. Handlers keep their own checks of
body fields that name a second object, for example a program spec
that names a dataset: `program.Save` calls `access.Decide` with `use`
on each input dataset.

Today's `checkAppApprover` calls become rows with right `approve` on
the dataset or program they touch. App install, configure and
uninstall get right `administer` on `org`, which only a root admin
holds.

### Lists

List operations (`GET /datasets`, `/programs`, `/models`, `/memos`,
`/reports`, `/audit`, `/search`) read `gsi2` for each unit in the
person's reach (one `Query` per top unit of the person's grants), plus
the objects granted to those units. The `unit` query parameter limits
the result to one subtree, which must be in reach. The catalog keys
`CATALOG#DATASET` and `CATALOG#PROGRAM` stay for jobs that list
everything.

### MCP and the agent

The MCP server already picks the caller from the token
(`services/internal/mcp/server.go`, `username`, `client_id` or `sub`)
and calls the API handlers. It passes the same context, so the same
middleware runs. The agent acts through `WithActingPerson`, which
already carries the person, so its tool calls get the person's reach.
A machine client gets member items like a person, keyed by its
`client_id`.

### Pins

A pin (40a) names the dataset versions it read. `GET /pins/{id}` and
`POST /pins/{id}/rerun` need `read` on every dataset it names. A pin
in a memo that a person may read, over a dataset the person may not
read, shows its value and the text "source in another unit".

### Isolation tests

- `services/internal/access/isolation_test.go` builds the example tree
  (Example Group, Retail with Orders and delivery and Customer care,
  Payments with Fraud) in a fake store. It calls every row of
  `table_gen.go` with fake path parameters as three people: a scientist
  of Orders and delivery on a Fraud object (expects 404), a viewer of
  Retail on a Customer care object (expects the role's answer: 200 for
  `read`, 403 for higher rights), and an admin of the root (expects
  200).
- The named case the brief asks for: a scientist of Orders and delivery
  calls `GET /datasets/paysim`, `GET /models/{fraud model}`,
  `GET /datasets/paysim/personal` and `GET /memos/{fraud memo}`. Each
  answer is 404, and the list operations return no Fraud object.
- `services/smoke/org_test.go` runs the same named case on dev with two
  test users.

## Part 41c: Jobs and personal data by unit

### Jobs carry the unit

Every Step Functions input and Glue argument gets `--unit` and
`--unit-path`. The API sets them from the owner item when it starts a
job. Scheduled starts (`infra/lib/brain-schedule.ts`, the score
schedule, the 40b monitor rule) call a small start Lambda that reads
the owner item and adds the same two fields. Jobs write the unit into
every audit entry and every spend record they make (41d).

A program or family that reads a dataset of another unit needs a `use`
grant. `program.Save` and the family save check it, and the start
Lambda checks it again, because a grant may have expired in between.

### Personal data: how access becomes unit-scoped

The 39a rule stays: only CEAP jobs touch raw personal values, never a
person. Unit scope then means three things: who may start such a job,
which table the job may read, and whether hashes may link two units.

**Who may start.** Only a person with `approve` on the dataset's owning
unit starts an action that uses contact values (Requirement 7.4). The
ingest job writes the personal table of the dataset it ingests, and its
start needs `build` on the owning unit.

**Which table.** Three ways to limit a reader job to one dataset's
personal table, judged on the same rows:

| Row | A. Session policy per job run (preferred) | B. One table bucket per unit | C. One namespace per unit and an IAM condition on it |
|---|---|---|---|
| How | the job assumes the role `ceap-<stage>-personal-access` with an inline session policy that names the one table ARN and the key secret | `ceap-<stage>-personal-<unit>`; each unit's reader role names its bucket | `ceap.<unit>` namespaces; a policy condition on the namespace |
| Works in IAM mode | yes; a session policy only narrows the role | yes | only if S3 Tables offers a namespace condition key for the data actions (not checked) |
| Limits | none new | 10 table buckets per region by default (quota, to check); many units pass it | none new |
| Move of a dataset to another unit | nothing to move | copy the table to another bucket | rename the table to another namespace |
| Effort (days, estimate) | 1-1.5 | 2-3 | 1-1.5, plus a test that may fail |
| Proof | `SimulatePrincipalPolicy` with the session policy: the other table is denied | as in 39a, per bucket | as in 39a, per namespace |

**Verdict:** A. A session policy narrows the reader role to one table
per run, works in CEAP's IAM mode, and needs no new bucket or quota.

How A works: `personal-grants.ts` adds the role
`ceap-<stage>-personal-access`. Its trust policy lets only the match
job role (39b) and later reader roles assume it, with a session tag
`dataset`. Its own policy allows `s3tables:GetTableData`,
`glue:GetTable` on the personal catalog and `GetSecretValue` on the
key. The job calls `sts:AssumeRole` with a session policy that names
exactly the table ARN of `ceap.ds_<dataset>` (read with
`s3tables:GetTable` first) and the organization's key secret. The
effective rights are the intersection, so the run can read that one
table. The trust policy requires a session tag `dataset`, and CloudTrail
records it on each assume, so every read names its dataset.

What this guards and what it does not: the job code sets its own
session policy from its `--dataset` argument. So the session policy
stops a job bug from reading a second dataset's values. It does not
stop changed job code, because that code could ask for a wider policy.
The control on people is the start check above: only the API and the
start Lambda start these jobs, after `access.Decide`. The ingest role
keeps its 39a grant, because it writes every dataset's table and its
start is already checked.

**Linking units by hashes.** The shared lake holds `<column>__h` for
every dataset. A program that joins on `__h` across two units would
link the same people across teams. `program.Save` refuses a join on a
`__h` column of a dataset of another unit unless that dataset's grant
to the program's unit has `joinHashed: true`. Only an admin of the
owning unit sets it.

**A hash key per organization.** `ORG#<org>.hashKey` names the secret
`ceap/<stage>/<org>/personal-key`. The default organization keeps the
39a key `ceap/<stage>/personal-key`, so no dataset needs a re-ingest.
A new organization gets a new key at creation, so its hashes never
match another organization's.

**Findings.** `GET /datasets/{id}/personal` (column, kind, reason)
needs `read` on the owning unit itself. A `read` grant does not show
it (Requirement 7.2). The schema confirm keeps showing the kinds to
people with `build`.

## Part 41d: Ownership, sharing, data requests and limits

### Ownership and stewards

- `PUT /datasets/{id}/owner` changes meaning: it sets the owning unit
  and the steward (`{unit, steward}`). It needs `administer` on the old
  and the new unit. The old body (`{channel, url, secret}`) moves to
  the unit channel below and is refused with a pointer to it.
- A new dataset, program, memo or report gets the unit from the request
  (`unit`, from the unit picker) or from the person's only unit. The
  person needs `build` there.
- The brain job writes a model's owner item at its first version, from
  the family's main dataset. The train job does the same from the
  program.
- `POST /{kind}/{id}/move` moves one object. Its child records follow,
  because they have no unit of their own.

### Grants

`PUT /{kind}/{id}/grants/{unit}` with `{level, joinHashed, expires}`
and `DELETE` for removal. Both need `administer` on the owning unit.
The default level is `read`, the default expiry 90 days. A daily
sweep in the start Lambda's schedule deletes expired grants and writes
an audit entry for each.

### Data requests

A data request (`POST /datasets/{id}/needs/{needId}/request`) today
posts to the dataset's owner channel. After 41d:

1. CEAP writes the request to the inbox of the owning unit:
   `INBOX#<unit>` / `T#<time>#<needId>`. Approvers of the unit and the
   steward see it in **Programs > Requests**. When the unit has no
   approver, CEAP walks up the path to the first unit with one.
2. When the unit (or the nearest unit above it) has a `channel`, CEAP
   also posts there, with today's code (`deliverRequest`,
   `postOwnerWebhook`). The secret name becomes
   `ceap/<stage>/unit/<unit>/owner-webhook`.
3. An approver or the steward answers in the inbox. The answer writes
   the request status that `needs.go` writes today, and an audit entry.

**Carrying today's channels over.** The move (41a) reads every
`NEED#<dataset>` / `OWNER` item:

- When every dataset has the same channel and URL, it sets that
  channel on the root unit.
- Else it sets the most common channel on the root unit and keeps each
  other dataset's channel as a dataset override, shown in Ownership as
  "set before units". An admin moves it to a unit or deletes it.
- Webhook secrets are copied, not moved. The old secret stays until an
  admin deletes it.

### Limits

`UNIT#<unit>.limits`: `aiUsdMonth`, `glueUsdMonth`,
`asksPerPerson30d` and `quietHours`. Spend items:
`BUDGET#UNIT#<unit>#ai` and `BUDGET#UNIT#<unit>#glue` / `MONTH#<yyyy-mm>`.

- **Count up the tree.** Each spend write adds the amount to the item
  of every unit in the path, in one `TransactWriteItems` (at most 8
  levels plus the program item). Model calls already record spend per
  program (`store/spend.go`); the same write adds the unit items. Glue
  spend is estimated when a job ends: DPU seconds times $0.44 per DPU
  hour, the rate CEAP already uses.
- **Check before start.** A job or a model call starts only when every
  unit in its path is under its limit. The check reads at most 8 items
  with one `BatchGetItem`. A Glue job's cost is known only at its end,
  so a job that starts under the limit may end over it. The page says
  so.
- **Child under parent.** Saving a limit above the parent's limit is
  refused with the parent's value.
- **Contact rules.** The arbiter (`arbiter/budget.go`) checks asks per
  person with the strictest rule on the path. Asks of all units count
  toward one person, keyed by the person's `__h` hash, so a person
  asked by two teams is counted once.

## Part 41e: Switcher, picker, Settings and rollups

### Switcher and picker

`GET /me/units` returns the person's organizations and the units in
reach as a tree, each with the person's role. The top bar
(`web/src/ui/AppShell.tsx`, which 40a rebuilds) gets:

- the **org switcher**, a menu with the organization names, shown only
  with two or more;
- the **unit picker**, a button with the unit path that opens a tree
  with a filter box. "All of Retail" picks the subtree of Retail.

The picked unit goes in the URL (`?unit=u_care`) and in each list
request. Home, Data, Models and Reports read it. Programs and Apps show
it too, but Apps stays one list per deployment.

### Settings > Organization

`web/src/pages/org/`: `Tree.tsx`, `Members.tsx`, `Roles.tsx`,
`Limits.tsx`, `Ownership.tsx`, `Sharing.tsx`. The Settings menu gets
one entry, **Organization**. `GET /org/tree` returns each unit with its
rollups (members, datasets, rows, models, spend) as `derived` pins.

### Rollups

`org.Rollup(unit)` sums each child's numbers. Counts come from the
owner items in `gsi2` and the dataset records. Row counts come from the
dataset versions. Spend comes from the unit spend items, so no sum is
needed. Each rollup number is a `derived` pin whose inputs are the pins
of each unit. The portfolio (40d `GET /models`) gets `groupBy=unit` and
returns subtotals of at stake per week per unit.

### Audit

40d writes `AUDIT#<account>` / `T#<time>#<ulid>`. 41e adds `unit` and
`path` to each entry and `gsi2pk = ORGAUDIT#<org>`,
`gsi2sk = <path>#<time>#<ulid>`, so `GET /audit?unit=` reads one
subtree with one `Query`. Entries written before 41e get the root unit
path in a one-time copy, marked "before units".

## API summary

- 41a: `GET/POST /org/units`, `GET/PUT/DELETE /org/units/{id}`,
  `POST /org/units/{id}/move`, `GET/PUT/DELETE
  /org/units/{id}/members/{sub}`, `GET /me/units`,
  `GET/PUT /org/enforce`
- 41b: `x-ceap-right` and `x-ceap-object` on every operation; `unit`
  query parameter on every list
- 41c: no route; job inputs and the personal access role
- 41d: `PUT /datasets/{id}/owner` (new body), `POST /{kind}/{id}/move`,
  `GET/PUT/DELETE /{kind}/{id}/grants/{unit}`, `GET /org/inbox`,
  `PUT /org/units/{id}/limits`, `PUT /org/units/{id}/channel`
- 41e: `GET /org/tree`, `groupBy=unit` on `GET /models` and
  `GET /memos`, `unit` on `GET /audit`
- MCP read tools: `list_units`, `get_unit`; write tools
  `set_member_role` and `grant_object`, both behind the agent's
  approval rule.

## Files and overlap

Checked on 2026-12-15. Milestones 40a and the bank fixes are in
progress in other worktrees, so this list is a plan and the build
rebases on `develop` first.

### New files milestone 41 owns

- `services/internal/org/` (tree, members, resolver, move, limits,
  rollup, with tests), `services/internal/access/` (decide, middleware,
  `table_gen.go`, isolation test)
- `services/cmd/orgmove/`, `services/smoke/org_test.go`
- `infra/test/org-index.test.ts`
- `web/src/pages/org/`

### Existing files milestone 41 edits

| File | Edit |
|---|---|
| `api/openapi.yaml`, generated code | new routes, `x-ceap-right`, `x-ceap-object`, `unit` on lists; `make generate` |
| `services/internal/api/server.go`, `app_admin.go` | middleware; `checkAppApprover` calls become table rows |
| `services/internal/api/needs.go`, `needs_owner.go` | inbox delivery; the owner route's new body |
| `services/internal/mcp/server.go` | none beyond passing context; test only |
| `services/internal/arbiter/budget.go`, `store/spend.go` | unit spend and contact rules |
| `services/internal/program/` | `use` and `joinHashed` checks on save |
| `infra/lib/data-stack.ts` | `gsi2` on the state table |
| `infra/lib/personal-grants.ts` | the personal access role |
| `infra/lib/foundation-stack.ts` | none; `approvers` stays for the move |
| `infra/lib/brain-schedule.ts`, score and monitor rules | start through the unit start Lambda |
| `jobs/src/ceap_jobs/brain/job.py`, `train/job.py` | owner item at first version; `--unit` |
| `web/src/ui/AppShell.tsx`, `web/src/lib/access.ts` | switcher, picker; rights from `GET /me/units` |
| `docs/02`, `04`, `05`, `06`, `07`, `README.md` | own sections |

## Testing

- Go: the prefix test on whole segments; the highest role on the path
  wins; a removed role holds no later than the cache time; 404 outside
  reach and 403 inside reach without the right; every operation has a
  row; the isolation test over every row; a grant gives `read` and
  `analyse` only, `use` adds job input; expired grants refuse; the move
  writes only with conditions, twice gives zero writes, and a missing
  owner item fails the check; a unit move resumes after a stop; spend
  adds to every unit on the path; a child limit above its parent fails;
  the strictest contact rule wins; a `__h` join across units without
  `joinHashed` fails.
- Infra: `gsi2` exists; only the match job role (and later readers) may
  assume the personal access role; `SimulatePrincipalPolicy` with a
  session policy for `ds_paysim` allows it and denies `ds_olist_customers`;
  the ingest role keeps its 39a rights and nothing more.
- Web: the picker lists only units in reach, the URL keeps the unit,
  each tab of Settings > Organization, the portfolio grouped by unit,
  390 px without sideways scroll, axe checks.
- Dev: the example tree on the Olist and PaySim fixtures; the named
  isolation case with two users; the move on a copy of the dev state
  table with the counts in the proof doc.
