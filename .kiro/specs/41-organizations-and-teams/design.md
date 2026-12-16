# Design: Organizations and teams

## Overview

CEAP gets one tree of org units. One rule holds in every part: the API
decides access from the state table, never from the web app and never
from the token alone. The token says who the person is (`sub`). The
unit records say what the person may do.

Milestone 41 ships one organization per deployment (`ORG#default`).
Records carry `org` so that a later milestone can add organizations and
the org switcher without a data move.

Build order: 41a, 41b1, then 41b2, 41c and 41d side by side, then 41e.
The build starts after 40d.

| Part | New | Builds on | Main code |
|---|---|---|---|
| 41a | unit tree, members, roles, the resolver, the move to a root unit, the stage switch | sign-in (1), state table, `approvers` group | `services/internal/platform/org`, `services/cmd/orgmove` |
| 41b1 | a right and an object on every operation, one generated guard used by HTTP, MCP and the agent, body ids, the run approval rule | 41a, `api/openapi.yaml`, `services/internal/platform/api` | `services/internal/platform/access`, `services/internal/platform/access/gen` |
| 41b2 | `access.InReach` in every catalog read, lists by unit, link rules, personal field redaction, isolation tests | 41b1, questions, discover, home, brain, lineage, search | `services/internal/platform/access`, `services/internal/understand/business` |
| 41c | unit on every job input, per-object scheduled work, the personal read role with a session tag | 39a personal bucket, executor, 39b match job | `infra/lib/personal-grants.ts`, `jobs/src/ceap_jobs/personal/` |
| 41d | owning unit and steward, grants, data requests by dataset, budgets with a Glue reservation, contact rules by unit | 41b1, needs (7), `arbiter/budget.go`, `store/spend.go` | `services/internal/platform/org`, `services/internal/understand/need` |
| 41e | unit picker, Settings > Organization, rollups, audit index | 40a menu, 40d portfolio, memos and audit | `web/src/pages/org/`, `web/src/ui/AppShell.tsx` |

The mockup is `docs/mockups/org.html`.

## What CEAP has today

Read on 2026-12-15 on `develop` at `fbe0fc1`.

- **Sign-in.** One Cognito user pool per stage with self sign-up off.
  One group, `approvers` (`APPROVER_GROUP` in
  `infra/lib/foundation-stack.ts`, created at line 133). Two clients,
  `CliClient` and `WebClient`; both are user clients (lines 38-45 and
  154-167). The API reads `sub` for the person (`readPersonSubject` in
  `services/internal/platform/api/server.go`) and `cognito:groups` for the
  approver check (`readApproverGroup` in `app_admin.go`). The MCP
  `readUser` (`services/internal/platform/mcp/server.go`, lines 151-162) prefers
  `username`, then `cognito:username`, `client_id` and `sub`.
- **The approver check.** `checkAppApprover` guards 11 calls:
  `needs.go:95` (`findNeedForWrite`, used by `reviewDataNeed`),
  `app_admin.go:57`, `:85` and `:122` (`enableProgramApp`,
  `disableProgramApp`, `putAppConfig`), `agent.go:80`
  (`putAgentSettings`), `checks.go:55` and `:100`
  (`reviewDatasetCheck`, `markFindingExpected`), `apps.go:99` and
  `:188` (`installApp`, `uninstallApp`), `datahome_actions.go:107`
  (`startDataRequest`, inside `startDatasetAction`) and
  `needs_owner.go:46` (`setDataOwner`). Every other handler needs only
  a signed-in person, including both proposal decisions.
- **Run approvers.** A program's executor config holds `ApproverIDs`
  (person subs). `ExecutorApprovers.IsApprover`
  (`services/internal/platform/api/tokens.go`, lines 73-81) allows a listed
  person to approve that program's runs and grant approval tokens.
  `VerifyApproval` (line 139) re-checks only the list at each use.
- **Who calls the handlers.** `api.NewHandler` (`server.go`, line 131)
  wraps `NewServer` in the generated strict handler. Three other paths
  call `api.NewServer` directly and skip that handler:
  `services/cmd/mcp/lambda.go:55` (MCP tools),
  `services/cmd/mcp/agent.go:61` (agent tools) and
  `services/cmd/api/main.go:213` (`RouteEvents`, scheduled events).
  Each MCP tool calls a method of the raw server
  (`services/internal/platform/mcp/tools_gen.go`).
- **Catalog readers.** `readCatalog` (`services/internal/platform/api/questions.go`,
  lines 144-153) feeds `business.FindCandidates` and `Discover`
  (`services/internal/understand/business/discover.go`, lines 45-140). These run
  overlap SQL between a group's tables and every ready dataset, and
  return the found links in the questions response. `getLineage` and
  `search` (40a) also read every catalog.
- **Body ids.** `postDatasets` takes `body.id`; `RegisterDataset`
  (`services/internal/ingest/dataset/dataset.go`, lines 183-210) appends
  version N+1 to an existing id. `postPrograms` (body id),
  `confirmDatasetLink` (linked dataset in the body), `postTokens`
  (`programId` in the body) and `postProgramDraft` have the same shape.
- **Keys.** One DynamoDB state table, `pk` and `sk`, with one index
  `gsi1` (`infra/lib/control-stack.ts`, lines 231-247). Datasets are
  `DATASET#<id>` / `VERSION#<n>`, listed through `CATALOG#DATASET` on
  `gsi1`. Programs are `PROGRAM#<id>` / `VERSION#<n>`. Models are
  `MODEL#<name>` / `VERSION#<n>` with a `CHAMPION` pointer. Packs are
  `PACKS#<family>`, brain state `BRAIN#<dataset>`. Checks, findings and
  needs hang off the dataset id. Runs hang off the program
  (`PROGRAM#<id>` / `RUN#<runId>`). Ids are unique per deployment.
  Milestone 40d adds `MEMO#`, `REPORT#` and `AUDIT#<account>` /
  `T#<time>#<ulid>`, with no update or delete on `AUDIT#` and an Object
  Lock copy of each entry (`40-scientist-workbench/design.md`,
  "Audit trail").
- **Personal data (39a).** Raw values sit in the table bucket
  `ceap-<stage>-personal`, one table `ceap.ds_<dataset>` per dataset.
  Two roles reach it today. The ingest Glue role has `s3tables:*` on
  the bucket (`buildPersonalStatements`, `personal-grants.ts`, line 71).
  The executor Lambda has `GetTable`, `GetTableMetadataLocation` and
  `GetTableData` on `table/*` (`buildPersonalReadStatements`, lines
  85-96, added to the executor role at `control-stack.ts`, line 505).
  The executor reads contact values through Athena with that role.
- **Data owner.** `PUT /datasets/{id}/owner` stores one channel per
  dataset in `NEED#<dataset>` / `OWNER`: `copy`, `hand_off` or
  `webhook` with a signing secret (`needs_owner.go`).
- **Budgets.** `BUDGET#<scope>#<key>` / `DAY#<yyyy-mm-dd>` per program
  (`arbiter/budget.go`, `store/spend.go`). Glue cost is estimated at
  $0.44 per DPU hour (`brain/state.go`, `chooser/preview.go`), written
  when a job ends. No budget covers a group of programs or a month.
- **API IAM.** The API and MCP roles (`infra/lib/api-access.ts`, lines
  113-150) have `GetItem`, `Query`, `PutItem`, `UpdateItem` on the
  table, `Query` on `gsi1`, and `DeleteItem` only on `INSTALL#`,
  `CONNECTOR#` and `PROGRAM#`. None has `TransactWriteItems`,
  `BatchGetItem` or `Query` on any other index. The arbiter role (lines
  205-208) has `PutItem`, `BatchGetItem` and `ConditionCheckItem`.

## Part 41a: Units, members and roles

### Access: where roles live

People sign in to Cognito, and that stays. The choice is where unit
roles live and how the API reads them. All four options are judged on
the same rows.

| Row | A. Unit table, read per request (preferred) | B. Cognito group per unit and role | C. Token claims from a pre-token Lambda | D. Amazon Verified Permissions |
|---|---|---|---|---|
| Where roles live | `MEMBER#` items in the state table | groups such as `u_care:approver` | the state table, copied into the token at sign-in | Cedar policies and an entity store |
| Subtree rule | CEAP code: a prefix test on unit paths | CEAP code; the groups name units only | CEAP code | native: Cedar `in` on the parent chain |
| A change holds | within 60 s (cache time) | after the next token refresh, up to 1 h | after the next token refresh, up to 1 h | at once |
| Limits | item size only | 10,000 groups per pool, 100 groups per user, not adjustable (Cognito quotas); every group goes into every token | the ID token works on the free feature plan; access token claims need Essentials or Plus | API rate quotas; one call per check |
| Idle cost | none (on-demand table) | none | none for ID token claims | $5 per million single authorization requests |
| Effort (days, estimate) | 2-2.5 | 2.5-3 | 3-3.5 | 4-5 |
| Testing | plain Go tests with a fake store | needs a Cognito fake for groups | needs the trigger and a token fixture | needs the service or its local engine |
| When it fails | the API refuses (a table read error gives 503) | stale groups allow up to 1 h after removal | stale claims allow up to 1 h after removal | the API refuses |
| Fit today | keeps `approvers` only for the move | uses `approvers` style | the pool uses no paid plan (`AwsSolutions-COG8` reason) | adds a new service to every stage |

**Verdict:** A. Roles live in the state table and the API reads them
per request with a 60 s cache, because a removal must hold within a
minute, the subtree rule is a prefix test, and it costs nothing at idle.

### Records

New items in the state table. Every key is under prefixes no other
milestone uses. **Only unit items store a path.** Member, owner and
grant items store the unit id, and the resolver maps ids to paths from
the unit items. A unit move therefore rewrites unit items only.

| Item | Key | Fields |
|---|---|---|
| Organization | `ORG#default` / `META` | `name`, `root` (unit id), `hashKey` (the 39a key name), `created` |
| Unit | `UNIT#<unit>` / `META` | `org`, `parent`, `path`, `depth`, `name`, `kind`, `limits` (41d), `channel` (41d), `rev`; `gsi1pk` `ORGUNITS#<org>`, `gsi1sk` `<unit>` |
| Member | `MEMBER#<sub>` / `UNIT#<unit>` | `role`, `org`, `by`, `at`; `gsi1pk` `UNITMEMBERS#<unit>`, `gsi1sk` `<sub>` |
| Owner of an object | `<KIND>#<id>` / `OWNER` | `org`, `unit`, `steward` (datasets), `at`; `gsi2pk` `UNITOBJ#<unit>`, `gsi2sk` `<KIND>#<id>`; datasets also `gsi1pk` `STEWARD#<sub>`, `gsi1sk` `DATASET#<id>` |
| Grant | `GRANT#<KIND>#<id>` / `UNIT#<unit>` | `level` (`read` or `use`), `joinHashed`, `by`, `at`, `expires`, `warned`; `gsi1pk` `UNITGRANTS#<unit>`, `gsi1sk` `<KIND>#<id>` |
| Stage switch | `ORGCONFIG` / `ENFORCE` | `mode`: `off`, `log` or `on` |

`<KIND>` is the object's own prefix: `DATASET`, `PROGRAM`, `MODEL`,
`MEMO` and `REPORT`. The owner item sits under the object's own `pk`,
so a check reads it with one `GetItem`. Grants sit under their own
`GRANT#` prefix, so IAM can allow `DeleteItem` on grants without
allowing it on dataset versions (IAM has a partition key condition,
`dynamodb:LeadingKeys`, and no sort key condition).

**Why one owner item and not a `unit` field on every version.** An
object can move to another unit (Requirement 8.4). With one owner item
a move writes one item, and old versions stay as they were.

**The new index `gsi2`.** Keyed `gsi2pk` / `gsi2sk`, on the state table
in `infra/lib/control-stack.ts` next to `gsi1`. It lists one unit's
objects with one `Query` on `UNITOBJ#<unit>`. A subtree list is one
`Query` per unit in the subtree, run in parallel. Only owner items
carry `gsi2pk`. DynamoDB builds a new index on a live table and fills
it from existing items. Shortcut: one query per unit is fine for tens
of units; at about 200 units, add a path-keyed index that the unit move
maintains.

**Child records.** Versions, runs, actions, checks, findings, data
requests, pins, briefs, packs and brain state take the owning unit of
their parent object. They get no unit field. `access.ParentOf` maps
each child key to its parent: `CHECK#<dataset>` to `DATASET#<dataset>`,
`RUN#<run>` to its program through `gsi1`, `PACKS#<family>` and
`BRAIN#<dataset>` to the family's main dataset.

**Moving a unit.** A move rewrites `path`, `depth` and `rev` on the
unit and every unit in its subtree, in one `TransactWriteItems` with a
condition on each item's `rev`. A transaction holds up to 100 actions
(DynamoDB API reference), so a move of a subtree with more than 99
units is refused in 41. Shortcut: chunk with a resume record when a
real tree passes 99 units under one moved unit. Because the write is
one transaction, every request sees the old tree or the new one.

### The resolver

`org.Units(ctx)` reads every unit of the organization with one `Query`
on `ORGUNITS#default` and keeps the id-to-path map for 60 seconds.
`org.Resolve(ctx, sub)` reads `MEMBER#<sub>` with one `Query`, keeps it
60 seconds, and returns `(unit, path, role)` per role, with paths from
the unit map.

`access.Decide(person, object, right)`:

1. Read the object's owner item (cached 60 s). No owner item gives
   `not_found`. Take the owning unit's path from the unit map.
2. Take the highest role over the person's roles whose unit path is a
   prefix of the object's path. When that role holds the right, allow.
3. Else, when the right is `read` or `analyse`, or job input, read the
   object's grants (`GRANT#<KIND>#<id>`, cached 60 s). A grant counts
   when its unit's path is a prefix of a unit path where the person has
   a role, so a grant to Retail reaches a member of Customer care. When
   the grant level fits the right, allow and mark the decision
   `viaGrant` (Requirement 7.2 uses it).
4. Else, when the object is in the person's reach, refuse with 403 and
   the right it needs. Otherwise answer 404.

The prefix test compares whole path segments (`/u_retail/` against
`/u_retail/u_care/`), so `u_ret` never matches `u_retail`.

The 60 s cache is the one way a change is late. Another Lambda copy
sees a role change when its own cache entry expires, at most 60 s
later.

### The move to a root unit

`services/cmd/orgmove` runs once per stage, after the 41a deploy:

1. Read the `approvers` group. When it is empty, stop and print "no
   admin: add a person to approvers first". Nothing is written.
2. Write `ORG#default` with the name from the stage config (`orgName`,
   default "Your organization") and the root unit `UNIT#u_root`.
3. List every dataset (`CATALOG#DATASET`), program
   (`CATALOG#PROGRAM`), model, memo and report. Write an owner item
   for each one with `unit = u_root`, under the condition
   `attribute_not_exists(pk)`.
4. List the user pool. Each `approvers` member gets `admin` on
   `u_root`; each other user gets `scientist`. Run approver lists get
   no role (Requirement 3.4).
5. Carry each dataset's owner channel to the units (Part 41d, Data
   requests).
6. Check: the owner items count equals the listed objects, and each
   pool user has a member item. A gap fails with the missing ids.
7. Set `ORGCONFIG` to `log`.

`--dry-run` writes nothing and prints: each count, the future admins
by email, the rights a scientist loses (below), and each dataset whose
data owner channel differs from the root unit's channel. Every write
has a condition, so a second run writes nothing and prints zero
counts. The move never changes or deletes an existing item, so the way
back is the stage switch: `off` makes the API use today's checks again.

**What a scientist loses.** Today any signed-in person may call these;
after the move they need `approve`: `decideProposal`
(`/proposals/{itemId}/decision`), `decideDataProposal`
(`/datasets/{id}/proposals/{goal}/decision`) and `startDatasetAction`
for actions other than data requests. App connectors
(`enableConnector`, `disableConnector`, `runConnector`) move to `build`,
which a scientist keeps. Task 41b1.1 confirms this list against every
handler, and mode `log` counts each refused call of it.

### Stage switch

`mode` is read with the resolver cache.

- `off`: the API uses today's checks: a signed-in person, plus the
  `approvers` group for the 11 guarded calls.
- `log`: the guard runs `access.Decide` and logs each refusal as
  `access_denied_shadow` with the operation, person, object and right.
  It then answers as `off` would.
- `on`: the guard answers with `access.Decide`.

An admin of the root unit sets the mode in Settings > Organization.
The page shows the count of shadow refusals of the last 7 days by
operation, so the admin switches to `on` after reading them.

## Part 41b1: One guard for every caller

### One declaration per operation

Each operation in `api/openapi.yaml` gets two extensions:

```yaml
x-ceap-right: build
x-ceap-object: dataset:path.id
```

`x-ceap-object` takes one of these forms:

| Form | Meaning | Example |
|---|---|---|
| `<kind>:path.<param>` | the object named by a path parameter | `dataset:path.id` |
| `<kind>:body.<field>` | create or append by a body id (below) | `dataset:body.id` |
| `<child>:path.<param>` | a child record; `access.ParentOf` finds the object | `run:path.id` |
| `list` | a list; the handler filters by reach (41b2) | `listDatasets` |
| `self` | about the caller only | `listTokens` |
| `org` | the root unit | `installApp` |
| `signed_in` | no object; any member of the organization | `getHealth` |
| `public` | no sign-in; only `getAnswerPage` and `postResults` | `/answer` |

An operation that also names a second object in its body (a program
spec's input datasets, the linked dataset of `confirmDatasetLink`)
declares it as `x-ceap-also: dataset:body.<field>:use`. The appendix
lists a draft declaration for every one of today's 82 operations.

### The generated guard

`services/internal/platform/access/gen` is a small generator, like
`services/internal/platform/mcp/gen`. From the declarations it writes
`services/internal/platform/access/guard_gen.go`: a type `Guard` that implements
`gen.StrictServerInterface`. Each method does three steps: read the
object from the request object, call `access.Decide` for each declared
object, then call the same method on the inner server or return the
404, 403 or 409 answer.

```go
func (g *Guard) GetDataBrain(ctx context.Context, req gen.GetDataBrainRequestObject) (gen.GetDataBrainResponseObject, error) {
	if refusal := g.decide(ctx, rows.GetDataBrain, objectOf(dataset, req.Id)); refusal != nil {
		return refusal.GetDataBrain(), nil
	}
	return g.inner.GetDataBrain(ctx, req)
}
```

`access.Wrap(server, decider)` returns a value of type `access.Guarded`.
Every caller that acts for a person takes that type, so the compiler
refuses a raw server:

| Caller | Today | After 41b1 |
|---|---|---|
| HTTP | `api.NewHandler` wraps `NewServer` (`server.go:136`) | `NewHandler` takes `access.Guarded` |
| MCP tools | `mcp.NewServer(api.NewServer(...))` (`lambda.go:55`) | `mcp.NewServer` takes `access.Guarded` |
| Agent tools | `buildAgentTools(api.NewServer(...))` (`agent.go:61`) | `buildAgentTools` takes `access.Guarded` |
| Scheduled events | `RouteEvents(proxy, api.NewServer(...))` (`main.go:213`) | unchanged: runs as `system` (below) |

A generated test fails when `guard_gen.go` misses an operation of
`gen.StrictServerInterface`. A second test builds the MCP server the
way `lambda.go` builds it and calls a Fraud tool as a scientist of
Orders and delivery; it expects 404.

**The person.** The guard reads the person from `sub` only. The MCP
`readUser` changes to `sub` only, so the MCP and the API name the same
person. A request with no `sub` gets 401.

**The system path.** `RouteEvents` handles scheduled events with the
raw server. It runs as the person `system`, which `access.InReach`
treats as a unit's reach per object (Part 41c). It never handles a
request from a person.

### Create or append by a body id

For `<kind>:body.<field>`:

1. The id does not exist: the person needs `build` on the picked unit
   (`body.unit`, or the person's only unit). The handler writes the
   owner item in the same call.
2. The id exists and is in reach: the person needs `build` on its
   owning unit.
3. The id exists outside reach: 409 `id_taken`, with no other detail.
   This tells the person that the name is used, and nothing else
   (Requirement 4.2).

Today this covers `postDatasets` (`body.id`), `postPrograms`
(`body.id`), `confirmDatasetLink` (linked dataset, `use`),
`postTokens` (`body.programId`, run approval rule) and
`postProgramDraft`. Task 41b1.1 reads every handler for others.

### The run approval rule

`approve_run` is a right the guard computes: allow when the person has
`approve` on the program's owning unit, OR the person's `sub` is in the
program's `ApproverIDs` and the person has `build` on the owning unit.
`postRunApproval` and `postTokens` declare it. `VerifyApproval` calls
`access.Decide(granter, program, approve_run)` at each use, so a token
of a removed member stops working within 60 s.

### Checks that move into the table

The 11 `checkAppApprover` calls become rows: `approve` on the dataset
for checks, findings, needs and data requests; `approve` on the program
for program apps; `administer` on `org` for app install, configure,
uninstall and the agent settings. In mode `on` the handlers' own
`checkAppApprover` calls are removed.

## Part 41b2: Reach inside lists, mining and responses

### `access.InReach`

`access.InReach(ctx, principal)` returns the reach as two sets: the
unit ids in the subtree of each unit where the principal has a role,
and the objects granted to those units or to units above them (with
level and `joinHashed`). A principal is a person, or a unit when the
system works for an object (Part 41c). Every internal catalog read
takes a reach and drops the rest:

| Reader | File | Rule |
|---|---|---|
| `readCatalog` | `services/internal/platform/api/questions.go` | only datasets in reach |
| link discovery | `services/internal/understand/business/discover.go` | a dataset of another unit only with a `use` grant, and `joinHashed` when the key is a `__h` column |
| home refresh | `services/internal/understand/home` | only datasets in reach of the dataset's owning unit |
| brain family assembly | `LearnBrains` in `services/internal/platform/api` | per family, the reach of the family's owning unit |
| lineage | `getLineage` | nodes outside reach are dropped, with a count "n sources in another unit" |
| search | `search` | only objects in reach |

A test fails when a function reads `CATALOG#DATASET` or
`CATALOG#PROGRAM` without a reach argument (a grep test over
`services/internal`, with the move tool and the reach code allowed).

### Lists

List operations read `gsi2` for each unit in reach, plus the granted
objects. The `unit` query parameter limits the result to one subtree,
which must be in reach. `listProposals` (the stage-wide agent inbox)
drops proposals on datasets outside reach. `listAlarms` and
`getAgentSettings` are `org` objects: they need a role on the root
unit. The catalog keys `CATALOG#DATASET` and `CATALOG#PROGRAM` stay for
jobs and the move.

### Personal fields for grant holders

Personal column findings ride inside the dataset payloads:
`Dataset.personal` (`api/openapi.yaml`, line 2481) and the column field
`personal` (line 3026). There is no `/personal` route. When
`access.Decide` returns `viaGrant`, a response filter removes those
fields from `getDataset`, `getDatasetProfile`, `patchDatasetSchema`,
`getDataHome` and `getDatasetCustomers`, and adds
`personalHidden: true`. Task 41b2.3 lists every response type that
holds a `personal` field and tests each.

### Pins

A pin (40a) names the dataset versions it read. `getPin` and `rerunPin`
need `read` on every dataset it names. A pin in a memo that a person
may read, over a dataset the person may not read, shows its value and
the text "source in another unit".

### Isolation tests

- `services/internal/platform/access/isolation_test.go` builds the example tree
  (Example Group, Retail with Orders and delivery and Customer care,
  Payments with Fraud) in a fake store. It calls every method of the
  guard with fake parameters as three people: a scientist of Orders and
  delivery on a Fraud object (expects 404), a viewer of Retail on a
  Customer care object (expects 200 for `read`, 403 for higher rights),
  and an admin of the root (expects 200).
- `services/cmd/mcp/isolation_test.go`: the MCP server built as in
  `lambda.go`; a Fraud tool call as the Orders scientist returns 404.
- `services/internal/platform/api/questions_reach_test.go`: mining on `olist_*`
  while `paysim` exists returns no PaySim link.
- The named case: a scientist of Orders and delivery calls
  `getDataset paysim`, `getModel` on the fraud model and the fraud
  memo. Each is 404, and every list returns no Fraud object.
- `services/smoke/org_test.go` runs the named case on dev with two test
  users.

## Part 41c: Jobs and personal data by unit

### Jobs carry the unit

Every Step Functions input and Glue argument gets `--unit`. The API
sets it from the owner item when it starts a job. Jobs write the unit
into every spend record they make (41d).

**Scheduled work runs per object.** There is no start Lambda per
object today. The weekly `LearnBrains` event is one event for all
families (`services/internal/platform/api/events.go`, lines 21-26). After 41c,
the learn loop calls `org.OwnerOf(family main dataset)` for each
family, uses that unit's reach for family assembly, and checks the
unit limits before each family. The score schedule and the 40b monitor
rule and 500-record health job do the same per program. The 40c remedy
ladder retrains in `auto` mode; it calls the limit hook that 41d adds
(Part 41d, Limits) before each retrain.

A program or family that reads a dataset of another unit needs a `use`
grant. `program.Save` and the family save check it, and the start
checks it again, because a grant may have expired in between.

### Personal data: one table per reader

The 39a rule stays: only CEAP code touches raw personal values, never a
person. Two readers exist: the executor Lambda (contact values for
actions, through Athena) and the 39b match job (Glue Spark). Both must
read only the table of the dataset they work on, and their own code
must not be able to widen that (Requirement 7.3).

| Row | A2. Session tag set by trusted code (preferred) | A. Session policy set by the job | B. One table bucket per unit | C. One namespace per unit |
|---|---|---|---|---|
| How | trusted code assumes `ceap-<stage>-personal-read` with tag `dataset=<id>`; the role allows only `ds_${aws:PrincipalTag/dataset}` | the job assumes a role and narrows it with its own session policy | `ceap-<stage>-personal-<unit>`; a reader role per unit | `ceap.<unit>` namespaces; a role per unit with an `s3tables:namespace` condition |
| Scope | one dataset | one dataset | one unit (every dataset of it) | one unit |
| Can the reader's code widen it | no: the role policy fixes the table from the tag, and the reader cannot set the tag | yes: changed code asks for a wider policy | no | no |
| Meets Req 7.3 | yes | no | no (unit, not dataset) | no (unit, not dataset) |
| Limits | session tags need `sts:TagSession`; a chained session lasts at most 1 h | none new | 100 table buckets per region, adjustable | none new |
| Dataset move to another unit | nothing to move | nothing to move | copy the table to another bucket | move the table to another namespace |
| Effort (days, estimate) | 2-2.5, with the gate task | 1-1.5 | 2-3 | 1.5-2 |
| Main risk | Glue Spark may not take assumed-role credentials for the S3 Tables catalog | the gap above | dynamic roles per unit | dynamic roles per unit |

**Verdict:** A2, because it is the only option that holds per dataset
against changed reader code. The condition keys exist:
`s3tables:tableName` and `s3tables:namespace` apply to `GetTable`,
`GetTableMetadataLocation` and `GetTableData` (Service Authorization
Reference, Amazon S3 Tables).

**Trusted code** is code that reads the dataset id from the state
table after `access.Decide`, never from a job argument or a request
body: the API, the start step of the run machine, and the executor.

How A2 works:

- `personal-grants.ts` adds the role `ceap-<stage>-personal-read`. Its
  trust policy allows `sts:AssumeRole` and `sts:TagSession` only to the
  executor role and the start step role, only with
  `aws:RequestTag/dataset` set, and with `aws:TagKeys` equal to
  `["dataset"]`.
- Its policy allows `s3tables:GetTable`, `GetTableMetadataLocation`
  and `GetTableData` on `bucket/ceap-<stage>-personal/table/*` with
  `StringEquals` `s3tables:namespace = ceap` and `s3tables:tableName =
  ds_${aws:PrincipalTag/dataset}`. It allows `GetTableBucket` and
  `GetNamespace` on the bucket, and `glue:GetCatalog`, `GetDatabase`
  and `GetTable` on the personal catalog, with the Glue table resource
  `table/<personal catalog>/ceap/ds_${aws:PrincipalTag/dataset}`. The
  match job also gets `secretsmanager:GetSecretValue` on the key.
- **Executor.** The executor role loses `buildPersonalReadStatements`
  (`control-stack.ts`, line 505). It gains `sts:AssumeRole` and
  `sts:TagSession` on the read role. For each action it assumes the
  role with the tag of the action's dataset and runs the Athena query
  with those credentials.
- **Match job.** The start step assumes the role with the tag and
  writes the credentials to the secret
  `ceap/<stage>/personal-run/<runId>`. The job reads that secret, and
  sets them on the Spark catalog for the personal bucket only. The job
  deletes the secret at its end, and a daily sweep deletes any left
  over. The job role can read `personal-run/*`, so a job could read the
  credentials of another match run in flight; those are also limited
  to one dataset each. The shared lake catalog keeps the job role.
- **Ingest.** The ingest role keeps its 39a rights, because it writes
  every dataset's table and its start already needs `build`.
- **Proof.** `SimulatePrincipalPolicy` on the read role with the
  context entries `aws:PrincipalTag/dataset = paysim` and
  `s3tables:tableName = ds_paysim` allows `GetTableData`; with
  `s3tables:tableName = ds_olist_customers` it denies it. The trust
  policy denies `AssumeRole` to the match job role and the API role.
  The executor role has no `s3tables` action left.

**Gate first (task 41c.0).** Two facts are not checked: that Glue Spark
4 with the Iceberg S3 Tables catalog accepts static session credentials
on one catalog (`client.credentials-provider` or the `rest.*` signing
properties), and that a match run ends within the 1 h session limit.
41c.0 tests both on dev with a two-table fixture before any other 41c
work. **Fallback:** when Spark cannot take the credentials, the
executor still uses A2, and the match job uses option A for its own
reads. The spec then records that Requirement 7.3 holds for the match
job against job bugs only, and the owner decides whether to accept it
(open question 1 of this revision, with that default).

**Gate result (2026-12-16): passed.** Glue 5.0 (Spark 3.5, Iceberg 1.7)
read `ds_bank_clients` (8,485 rows) through an Iceberg REST catalog on
`https://s3tables.<region>.amazonaws.com/iceberg` with `rest.sigv4-enabled`,
`rest.signing-name=s3tables`, the `rest.*` and `s3.*` session credential
properties and `io-impl=S3FileIO`. The same session got Forbidden on
`ds_gate_other`, and the shared lake kept the job role (99,441 rows of
`ds_olist_customers`). The Olist self-match sample took 8.4-11.9 s against
the 1 h session limit. The fallback is not needed. Evidence:
`docs/15-company-data.md`, section "Jobs and personal data by unit".

**As built in 41c (differences from the plan above).**

- The executor does not run its whole contact query with the read role.
  It reads the hashes from the shared lake with its own role, then reads
  the raw values of those hashes in a second Athena query with the read
  role session. The query runs in its own workgroup
  `ceap-<stage>-personal`, which does not enforce a result place, and
  each query writes to `athena-personal/<dataset>/`. The read role may
  write and read only `athena-personal/${aws:PrincipalTag/dataset}/*`.
  It also gets Athena on that workgroup and `glue:GetCatalog`,
  `GetDatabase` and `GetTable` on the root catalog and `s3tablescatalog`,
  which Athena checks.
- The 39b match job and its start step do not exist yet. The read role
  trusts the executor and the probe job `ceap-<stage>-personal-probe`,
  which stands in for the match job and writes its own run secret. The
  API gets `sts:AssumeRole` when the 39b start step lands.
- There is no daily sweep schedule yet. Each start of a job that writes
  run secrets first deletes those older than 2 hours.

**Linking units by hashes.** The shared lake holds `<column>__h` for
every dataset. `program.Save` and link discovery refuse a join on a
`__h` column of a dataset of another unit unless that dataset's grant
to the program's unit, or a unit above it, has `joinHashed: true`.
Only an admin of the owning unit sets it.

**The hash key.** One organization keeps the 39a key
`ceap/<stage>/personal-key`, named in `ORG#default.hashKey`, so no
dataset needs a re-ingest. A key per organization comes with the
multi-organization milestone.

**Who may start.** Only a person with `approve` on the dataset's owning
unit starts an action that uses contact values (Requirement 7.4). The
ingest start needs `build` on the owning unit.

## Part 41d: Ownership, sharing, data requests and limits

### Ownership and stewards

- `PUT /datasets/{id}/owner` changes meaning: it sets the owning unit
  and the steward (`{unit, steward}`). It needs `administer` on the old
  and the new unit. The old body (`{channel, url, secret}`) is refused
  with a pointer to the unit channel.
- A new dataset, program, memo or report gets the unit from the request
  (`unit`, from the unit picker) or from the person's only unit. The
  person needs `build` there.
- The brain job writes a model's owner item at its first version, from
  the family's main dataset. The train job does the same from the
  program.
- `POST /{kind}/{id}/move` moves one object: one `UpdateItem` on its
  owner item. Its child records follow, because they have no unit of
  their own.

### Grants

`PUT /{kind}/{id}/grants/{unit}` with `{level, joinHashed, expires}`
writes `GRANT#<KIND>#<id>` / `UNIT#<unit>`. `DELETE` removes it. Both
need `administer` on the owning unit. The default level is `read`, the
default expiry 90 days. A daily sweep, on the existing schedule bus
and running as `system`:

- 7 days before `expires`, tells the admins of both units (Programs >
  Requests and the unit channel) and sets `warned`;
- after `expires`, deletes the grant and writes an audit entry.

The grants of an object are one `Query` on `GRANT#<KIND>#<id>`. The
grants a unit received are one `Query` on `UNITGRANTS#<unit>`.

### Data requests

A data request (`POST /datasets/{id}/needs/{needId}/request`) today
posts to the dataset's owner channel. After 41d:

1. CEAP writes the request to `INBOX#<dataset>` / `T#<time>#<needId>`
   with `status: open`. The inbox follows the dataset, so a dataset or
   unit move needs no rewrite.
2. **Programs > Requests** (`GET /org/inbox`) lists open requests on
   every dataset where the person has `approve` (one `gsi2` query per
   unit where the person is approver or admin) or is steward (the
   `STEWARD#<sub>` index). Approvers of units above the owning unit see
   it too, because their role holds on the subtree.
3. When the owning unit, or the nearest unit above it, has a
   `channel`, CEAP also posts there with today's code
   (`deliverRequest`, `postOwnerWebhook`). The secret name becomes
   `ceap/<stage>/unit/<unit>/owner-webhook`.
4. An approver or the steward answers in the inbox. The answer writes
   the request status that `needs.go` writes today, and an audit entry.

**Carrying today's channels over.** The move (41a) reads every
`NEED#<dataset>` / `OWNER` item:

- When every dataset has the same channel and URL, it sets that
  channel on the root unit.
- Else it sets the most common channel on the root unit and keeps each
  other dataset's channel as a dataset override, shown in Ownership as
  "set before units". The dry run lists each one.
- Webhook secrets are copied, not moved. The old secret stays until an
  admin deletes it.

### Limits

`UNIT#<unit>.limits`: `aiUsdMonth`, `glueUsdMonth`,
`asksPerPerson30d` and `quietHours`. Spend items:
`BUDGET#UNIT#<unit>#ai` and `BUDGET#UNIT#<unit>#glue` / `MONTH#<yyyy-mm>`
with `spent` and `reserved`.

- **Count up the tree.** Each spend write adds the amount to the item
  of every unit in the path, in one `TransactWriteItems` (at most 8
  units plus the program item, well under 100 actions).
- **Reserve Glue at start.** A Glue start adds its largest cost to
  `reserved` on every unit in the path, with a condition that
  `spent + reserved + cost <= limit` on each. Largest cost = DPU count
  times timeout in hours times $0.44. At the end the job moves its real
  cost to `spent` and removes its reservation. A job that never reports
  its end is released by the daily sweep after its timeout. Because the
  reservation and the check are one conditional transaction, two
  parallel starts cannot both pass a limit that only one fits.
- **Check model calls before start.** A model call reads at most 8
  items with one `BatchGetItem` and starts only when every unit is
  under its AI limit. A model call costs cents, so it is checked, not
  reserved; the page says so.
- **Limit hook.** `org.CheckStart(ctx, unit, kind, cost)` is the one
  call every automatic start uses: the learn loop, scores, the monitor,
  and the 40c remedy ladder. 40c exposes the place that calls it;
  41d does not edit `remedy`.
- **Child under parent.** Saving a limit above the parent's limit is
  refused with the parent's value.
- **Contact rules.** The arbiter (`arbiter/budget.go`) checks asks per
  person with the strictest rule on the path. Asks of all units count
  toward one person, keyed by the person's `__h` hash, so a person
  asked by two teams is counted once.

### As built in 41d

- **Routes.** The object routes are `/objects/{kind}/{id}/move` and
  `/objects/{kind}/{id}/grants[/{unit}]`, so that no route starts with a
  free path segment. Their declaration is `any:path.id`: the generator
  reads the kind from the path parameter `kind`. Settings read
  `GET /org/units/{id}/limits`, `GET /org/units/{id}/objects` (owned
  objects with steward and grants given) and
  `GET /org/units/{id}/received`.
- **Grant notices.** The sweep writes a notice item
  (`NOTICE#<unit>`, kept 30 days) for each of the two units, and
  Programs > Requests shows it to their admins. It does not post grant
  notices to the unit channel.
- **Reservations.** DynamoDB conditions have no arithmetic, so each spend
  item keeps `used = spent + reserved` next to both, and the condition is
  `attribute_not_exists(used) OR used <= limit - cost`. A reservation item
  (`RESERVE#<id>`) is closed, not deleted, so the API keeps its one new
  delete prefix, `GRANT#*`. The run carries `--reservation`; the Glue
  state change rule (the fix rule) gets a second target, the API
  function, which reads `DPUSeconds` of the run and settles. Budgets are
  read with one `GetItem` per unit (at most 8), so the API needs no
  `BatchGetItem`.
- **Where the check runs.** Every Glue start of the API goes through one
  limited starter: checks, rollup, status, the brain (the learn loop and
  40c's relearn rung, which starts through `brain.StartLearning`), the
  monitor and the daily scores. The daily score schedule now calls the
  API function, which starts one score run per ranked program with its
  unit. Model calls of the grounded enrich method check the AI budgets of
  the program's path before each call and add the real cost to every
  unit after it. Other model calls (wording, memos, the agent) are not
  checked yet.
- **Contact rules.** Asks per person count in fixed 30-day windows from
  the epoch, not a rolling window. Quiet hours are UTC hours.
- **Model owners.** The brain job writes `MODEL#<name>@<family>` /
  `OWNER` on the unit it runs for (`--unit`, the family's main dataset).
  The train machine writes `MODEL#<model>` / `OWNER` on the program's unit
  after it reads the next version, and goes on when the item exists.
  `make org-models` writes the missing ones for older models.
- **Sharing tab.** An admin can grant to the units in their own reach
  only; a root admin reaches every unit.

## Part 41e: Unit picker, Settings and rollups

### Unit picker

`GET /me/units` returns the units in reach as a tree, each with the
person's role, plus the names of units above them. The top bar
(`web/src/ui/AppShell.tsx`, as 40a rebuilt it at `fbe0fc1`) gets the
**unit picker**, a button with the unit path that opens a tree with a
filter box. "All of Retail" picks the subtree of Retail. There is no
org switcher in 41.

The picked unit goes in the URL (`?unit=u_care`) and in each list
request. Home, Data, Models and Reports read it. Programs and Apps show
it too, but Apps stays one list per deployment.

### Settings > Organization

`web/src/pages/org/`: `Tree.tsx`, `Members.tsx`, `Roles.tsx`,
`Limits.tsx`, `Ownership.tsx`, `Sharing.tsx`. The Settings menu gets
one entry, **Organization**. `GET /org/tree` returns the units in reach
with their rollups (members, datasets, rows, models, spend) as
`derived` pins, and the units above them as names only. An admin of
Customer care sees "Example Group > Retail" as plain names and
Customer care with its numbers and actions.

### Rollups

`org.Rollup(unit)` sums each child's numbers. Counts come from `gsi2`
per unit and the dataset records. Row counts come from the dataset
versions. Spend comes from the unit spend items, so no sum is needed.
Each rollup number is a `derived` pin whose inputs are the pins of each
unit. The portfolio (40d `GET /models`) gets `groupBy=unit` and returns
subtotals of at stake per week per unit.

### Audit

40d writes `AUDIT#<account>` / `T#<time>#<ulid>`, and its role may not
update or delete those items. 41 never changes them.

- **Hand-back to 40d.** 40d writes a `unit` field on every entry from
  its first entry, `u_root` by default. Until 41a exists, every entry
  is `u_root`. The 40d builder reads this note.
- **The index item.** For each entry 41e writes
  `AUDITIDX#<unit>` / `T#<time>#<ulid>` with `ref` (the `AUDIT#` key)
  and `path` (the unit path at that time), with
  `attribute_not_exists(pk)`. New entries get it in the same
  `TransactWriteItems` as the entry. A one-time backfill writes an
  index item for each old entry from its `unit` field and never
  touches the entry.
- **Reading.** `GET /audit?unit=` runs one `Query` per unit in the
  subtree on `AUDITIDX#<unit>`, merges by time and reads the entries
  with `BatchGetItem`. The index key uses the unit id, not the path,
  so a unit move does not make old index items wrong.

### As built in 41e

- **Picker.** `web/src/components/UnitPicker.tsx` reads `GET /me/units`.
  The pick is `?unit=` in the URL, with a copy in session storage so that
  a page without the parameter keeps it; the menu links add it. Picking
  the only top unit in reach clears it. The picker is a panel below the
  top bar on a wide screen and a bottom sheet at 839 px and below.
- **Owner line.** `GET /objects/{kind}/{id}/owner` (`read` on the object)
  returns the owner with `unitPath` and `stewardEmail`; an object with no
  owner item answers the root unit. `OwnerLine` shows it on the data
  home, the program page, the model health page, the memo and the report.
- **Rollups.** `GET /org/tree` reads, per unit in reach, the owner items
  (`gsi2`), the member count, row counts from the catalog, models in
  attention from the portfolio, memos shared and not decided, and the
  unit spend items of this month. The response is not cached; the pins
  are written each time and an existing pin is read back. Children are
  listed in id order, so Payments comes before Retail.
- **Audit unit.** The API names the unit from the object's owner item at
  write time; a proposal and an action use their dataset, a run its
  program. The brain job writes the unit it runs for (`--unit`), and its
  index item's `path` is the unit id alone, because the job does not read
  the tree. `ListAudit` reads the whole trail when the reach covers the
  root unit, and the index otherwise.

## IAM statements by role

Each statement gets a CDK test in `infra/test/org-iam.test.ts` that
finds the statement on the role and checks its actions, resources and
conditions.

| Role (file) | Part | Statement |
|---|---|---|
| API (`api-access.ts`, `buildApiStatements`) | 41a | `dynamodb:Query` on `<table>/index/gsi2` |
| API | 41a | `dynamodb:ConditionCheckItem` on the table. IAM authorizes `TransactWriteItems` per action inside it (`PutItem`, `UpdateItem` are already there), from memory; the 41a.3 dev call confirms |
| API | 41d | `dynamodb:BatchGetItem` on the table |
| API | 41d | `dynamodb:DeleteItem` on the table with `ForAllValues:StringLike dynamodb:LeadingKeys` adding `GRANT#*` to `INSTALL#<stage>`, `CONNECTOR#*`, `PROGRAM#*` |
| API | 41c | `sts:AssumeRole` and `sts:TagSession` on `ceap-<stage>-personal-read` (start step for the match job) |
| MCP (`api-access.ts`, `buildMcpStatements`) | 41a | `dynamodb:Query` on `<table>/index/gsi2`; reads only, no grant delete |
| Arbiter (`api-access.ts`, lines 205-208) | 41d | `dynamodb:UpdateItem` with `LeadingKeys` `BUDGET#UNIT#*`, used inside the spend transaction |
| Executor (`control-stack.ts`, `createExecutorFunction`) | 41c | remove `buildPersonalReadStatements`; add `sts:AssumeRole` and `sts:TagSession` on `ceap-<stage>-personal-read` |
| Personal read role (`personal-grants.ts`) | 41c | trust and policy as in Part 41c; test: no `s3tables:*`, every `s3tables` statement has the `tableName` condition |
| Brain and train job roles (`ingest-jobs.ts`, lines 244-248; `train-states.ts`, line 270) | 41d | `PutItem` on `MODEL#*` owner items with `attribute_not_exists(pk)`; add `MODEL#*` to `LeadingKeys` where missing |
| Match job role (39b) | 41c | `secretsmanager:GetSecretValue` and `DeleteSecret` on `ceap/<stage>/personal-run/*` |
| API (40d audit rule) | 41e | `PutItem` on `AUDITIDX#*`; no `UpdateItem` or `DeleteItem` on `AUDITIDX#*`; `BatchGetItem` on the table (as built) |
| MCP, ops agent, brain job role | 41e (as built) | MCP `BatchGetItem` for `list_audit`; ops agent and brain job `PutItem` on `AUDITIDX#*` |
| State table (`control-stack.ts`, lines 231-247) | 41a | `gsi2` with `gsi2pk`, `gsi2sk`, projection all |

## API summary

- 41a: `GET/POST /org/units`, `GET/PUT/DELETE /org/units/{id}`,
  `POST /org/units/{id}/move`, `GET/PUT/DELETE
  /org/units/{id}/members/{sub}`, `GET /me/units`,
  `GET/PUT /org/enforce`
- 41b1: `x-ceap-right` and `x-ceap-object` on every operation
- 41b2: `unit` query parameter on every list; `personalHidden` on
  dataset responses
- 41c: no route; job inputs and the personal read role
- 41d: `PUT /datasets/{id}/owner` (new body), `POST /{kind}/{id}/move`,
  `GET/PUT/DELETE /{kind}/{id}/grants/{unit}`, `GET /org/inbox`,
  `PUT /org/units/{id}/limits`, `PUT /org/units/{id}/channel`
- 41e: `GET /org/tree`, `groupBy=unit` on `GET /models` and
  `GET /memos`, `unit` on `GET /audit`
- MCP read tools: `list_units`, `get_unit`; write tools
  `set_member_role` and `grant_object`, both behind the agent's
  approval rule and the guard.

## Files and overlap

Checked on 2026-12-15 at `fbe0fc1`. Other worktrees change code, so
this list is a plan and each part rebases on `develop` first.

### New files milestone 41 owns

- `services/internal/platform/org/` (tree, members, resolver, move, limits,
  rollup, with tests)
- `services/internal/platform/access/` (decide, reach, redact, `guard_gen.go`,
  isolation test) and `services/internal/platform/access/gen/`
- `services/cmd/orgmove/`, `services/smoke/org_test.go`,
  `services/cmd/mcp/isolation_test.go`
- `infra/test/org-index.test.ts`, `infra/test/org-iam.test.ts`
- `web/src/pages/org/`

### Existing files milestone 41 edits

| File | Edit |
|---|---|
| `api/openapi.yaml`, generated code | new routes, `x-ceap-right`, `x-ceap-object`, `x-ceap-also`, `unit` on lists; `make generate` |
| `services/internal/platform/api/server.go` | `NewHandler` takes `access.Guarded` |
| `services/cmd/mcp/lambda.go`, `agent.go`; `services/internal/platform/mcp/server.go` | pass `access.Guarded`; `readUser` uses `sub` only |
| `services/cmd/api/main.go` | build the guard once; `RouteEvents` keeps the raw server as `system` |
| `services/internal/platform/api/app_admin.go`, `apps.go`, `checks.go`, `needs.go`, `needs_owner.go`, `agent.go`, `datahome_actions.go` | `checkAppApprover` calls become rows |
| `services/internal/platform/api/tokens.go` | `approve_run` in `IsApprover` and `VerifyApproval` |
| `services/internal/platform/api/questions.go`, `services/internal/understand/business/discover.go`, `services/internal/understand/home`, `events.go` | reach filter; per-family unit in `LearnBrains` |
| `services/internal/ingest/dataset/dataset.go` | create or append rule in `RegisterDataset` |
| `services/internal/act/arbiter/budget.go`, `store/spend.go` | unit spend, reservation and contact rules |
| `services/internal/act/program/` | `use` and `joinHashed` checks on save |
| `infra/lib/control-stack.ts` | `gsi2`; executor personal statements |
| `infra/lib/api-access.ts` | the statements above |
| `infra/lib/personal-grants.ts` | the personal read role |
| `infra/lib/brain-schedule.ts`, `infra/lib/program-schedules.ts`, the 40b monitor rule | none beyond IAM; the loops check units per object |
| `jobs/src/ceap_jobs/brain/job.py`, `train/job.py`, the 39b match job | owner item at first version; `--unit`; personal credentials from the run secret |
| `web/src/ui/AppShell.tsx`, `web/src/lib/access.ts` | picker; rights from `GET /me/units` |
| `docs/02`, `04`, `05`, `06`, `07`, `README.md` | own sections |

### Collisions with milestone 40

- **40d:** the audit writer carries `unit` from its first entry (Part
  41e, Audit). 41e adds the index item and does not edit the entry.
- **40c:** the remedy ladder calls `org.CheckStart` through a hook that
  40c exposes; 41d does not edit `remedy`.
- **40b:** the monitor rule and the 500-record health job become
  per-program loops that check the unit (Part 41c).
- **40a:** `AppShell.tsx` changed at `fbe0fc1`; `/search`, `/pins` and
  `/lineage` are live and listed in Part 41b2.

## Testing

- Go: the prefix test on whole segments; the highest role on the path
  wins; a removed role holds no later than the cache time; 404 outside
  reach and 403 inside reach without the right; 409 `id_taken` on a
  body id outside reach; append needs `build` on the owner; every
  operation has a row and a guard method; only two operations are
  `public`; the MCP and agent paths go through the guard; `approve_run`
  allows a listed scientist and refuses a listed viewer; a token of a
  removed granter fails at use; every catalog reader takes a reach;
  mining finds no link outside reach; personal fields are removed for
  grant holders; a grant to a unit holds on its subtree; `read` grants
  give `read` and `analyse` only, `use` adds job input; expired grants
  refuse and warn 7 days before; a unit move is one transaction; the
  move refuses an empty `approvers` group, writes only with conditions,
  writes nothing twice, and fails on a missing owner item; spend adds
  to every unit on the path; two parallel Glue starts at a limit pass
  once; a child limit above its parent fails; the strictest contact
  rule wins; a `__h` join across units without `joinHashed` fails.
- Infra: `gsi2` exists; each statement of the IAM table; the personal
  read role trusts only the executor and the start step;
  `SimulatePrincipalPolicy` with tag `paysim` allows `ds_paysim` and
  denies `ds_olist_customers`; the executor has no direct `s3tables`
  right; the ingest role keeps its 39a rights and nothing more.
- Web: the picker lists only units in reach, the URL keeps the unit,
  each tab of Settings > Organization, the Tree tab of a Customer care
  admin, the portfolio grouped by unit, 390 px without sideways scroll,
  axe checks.
- Dev: the example tree on the Olist and PaySim fixtures; the named
  isolation case with two users; the move on a copy of the dev state
  table with the counts in the proof doc; the 41c.0 gate results.

## Appendix A: draft declarations for today's 82 operations

Read from `api/openapi.yaml` at `fbe0fc1`. Task 41b1.1 confirms each
row against its handler. `approve_run` is the run approval rule.

**Confirmed by task 41b1.1 (2026-12-16).** The declarations now live in
`api/openapi.yaml` on all 106 operations (40 and 41a added 24), and
`services/internal/platform/access/table_gen.go` lists them. Changes from the
draft below, each read from the handler:

- `listApps`, `getApp` and `getEnforce` are `signed_in`, not `org`:
  program templates and Settings read them for every member, and only
  changes need the root (Requirement 2.4).
- `decideProposal` is `approve` on `org`: a proposal comes from the ops
  agent about an alarm, and alarms belong to the root (Part 41b2,
  Lists).
- `postPrograms` declares `program:body.specYaml`: the program id and
  its input datasets (`dataset` and `joins`) sit inside `program.yaml`;
  each input needs `use`.
- `createMemo` is `memo:new` with `analyse`, also
  `dataset:body.source.family:analyse`; `createReport` is
  `report:new`. A `new` object takes the picked unit, and the guard
  writes its owner item from the `201` answer's `id`.
- Unit routes declare `unit:path.id` or `unit:body.parent`; a unit
  above a person's role may be read by name.
- New 40 and 41a reads (`getPin`, `getLineage`, `search`, memos,
  reports, `listAudit`, model health and drift) follow the read rows.
- A second object found in a body: report blocks name pins and memos
  (`blocks[].pin`, `blocks[].memo`, `blocks[].chart.pin`). Part 41b2,
  Pins, checks them.
- One more right a scientist loses: `postRunApproval` on a program with
  an empty run approver list. Today any signed-in person may approve
  such a run; after the move it needs `approve` (the run approval
  rule).

| Operation | Right | Object |
|---|---|---|
| `listTokens` | read | self |
| `postTokens` | approve_run | program:body.programId |
| `deleteToken` | read | self |
| `listApps`, `getApp` | read | org |
| `installApp`, `uninstallApp`, `putAppConfig` | administer | org |
| `enableConnector`, `disableConnector`, `runConnector` | build | dataset:path.datasetId |
| `getConnectorRun` | read | connector-run:path.id |
| `getHealth`, `listCapabilities`, `listPacks` | read | signed_in |
| `listProposals` | read | list |
| `decideProposal` | approve | proposal:path.itemId |
| `getAgentSettings` | read | org |
| `putAgentSettings` | administer | org |
| `listAlarms` | read | org |
| `listDatasets` | read | list |
| `postDatasets` | build | dataset:body.id |
| `getDataset`, `getDatasetProfile`, `getDatasetInsights`, `getDataHome`, `listDatasetProducts`, `getDatasetCustomers`, `listDatasetActions`, `getDatasetStatusColumns`, `getDataBrain`, `getDataBrief`, `listDataClaims`, `listDataProposals`, `listDatasetChecks`, `listDataNeeds` | read | dataset:path.id |
| `listDatasetQuestions` | read | dataset:path.id (mining takes the reach) |
| `confirmDatasetLink` | build | dataset:path.id, also dataset:body (linked):use |
| `acceptQuestionDrill` | analyse | dataset:path.id |
| `getFamilyPacks`, `getPipeline` | read | family:path.id |
| `setFamilyPacks` | build | family:path.id |
| `getPin` | read | pin:path.id (every dataset it names) |
| `rerunPin` | analyse | pin:path.id (every dataset it names) |
| `getLineage`, `search` | read | list |
| `startDatasetAction` | approve | dataset:path.id |
| `setDatasetStatusColumns`, `startBrainLearning`, `putDataBrief`, `runDatasetChecks`, `patchDatasetSchema` | build | dataset:path.id |
| `decideDataProposal`, `reviewDataNeed`, `reviewDatasetCheck`, `markFindingExpected` | approve | dataset:path.id |
| `setDataOwner` | administer | dataset:path.id (41d: also the new unit) |
| `requestDataNeed` | analyse | dataset:path.id |
| `listPrograms` | read | list |
| `postPrograms` | build | program:body.id, also each input dataset:use |
| `postProgramDraft` | build | dataset:body (field named in 41b1.1) |
| `getProgram`, `getProgramActions`, `listProgramApps`, `listProgramRuns`, `getProgramReadout`, `listProgramCandidates`, `explainCandidate` | read | program:path.id |
| `postProgramPreview` | analyse | program:path.id |
| `putProgramActions`, `postProgramRun`, `postProgramCheck`, `postProgramScore` | build | program:path.id |
| `enableProgramApp`, `disableProgramApp` | approve | program:path.id |
| `postRunApproval` | approve_run | run:path.id |
| `getRun` | read | run:path.id |
| `getRunAction` | read | run:path.runId |
| `getAnswerPage`, `postResults` | none | public |
| `getModel` | read | model:path.name |
| `postModelTraining` | build | model:path.name |

## Appendix B: AWS facts used

| Fact | Value | Source |
|---|---|---|
| Cognito groups | 10,000 per pool, 100 per user, not adjustable | Cognito quotas (checked by the review, 2026-12-15) |
| Access token customization | V2 and V3 trigger events need Essentials or Plus | Cognito pre token generation docs (review) |
| Verified Permissions | $5 per million single authorization requests | Verified Permissions pricing (review) |
| S3 table buckets | 100 per region, adjustable | S3 Tables quotas (review) |
| S3 Tables condition keys | `s3tables:tableName`, `s3tables:namespace` on `GetTable`, `GetTableMetadataLocation`, `GetTableData` | Service Authorization Reference, Amazon S3 Tables (fetched 2026-12-15) |
| Table ARN | ends in the table id, not the name; the `tableName` condition avoids a lookup | same |
| `TransactWriteItems` | up to 100 actions, 4 MB | DynamoDB API reference (fetched 2026-12-15) |
| Glue price | $0.44 per DPU hour | as in the code; not re-fetched |
| Glue Spark with assumed-role credentials on one Iceberg catalog | not checked | task 41c.0 |
| Role chaining session length | at most 1 h | from memory; task 41c.0 checks |
