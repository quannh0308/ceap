# Requirements Document

## Introduction

Today each CEAP deployment serves one company as one flat space. Sign-in
has one Cognito group, `approvers` (`infra/lib/foundation-stack.ts`,
line 133). A member of that group may install apps, accept checks,
answer data requests and set a dataset's data owner. Every other
signed-in person can read and change every dataset, program and model.
The data owner is a webhook, a hand-off folder or a copy, set per
dataset (`services/internal/platform/api/needs_owner.go`).

This does not work for a company with several teams. A fraud team and a
customer care team see each other's data and models. Nobody can say
which team owns a dataset. Costs and results do not add up by team. A
data request goes to one webhook per dataset, not to the people who own
the data.

After this milestone CEAP has **organizations and teams**: one tree of
**org units** of any depth. The root of the tree is the
**organization**. Each unit has a free `kind` label, for example
business unit, team, region or branch. Datasets, programs, models,
memos and reports belong to one unit. People get a role on a unit, and
the role holds for the whole subtree. Counts and costs add up the tree.
Sharing across units is an explicit grant. A data request goes to the
approvers of the unit that owns the data.

Milestone 41 ships **one organization per deployment**. Every record
still carries an `org` field, so that a later milestone can add more
organizations and the org switcher without a data move.

The milestone has six parts. Each part ships alone. The build starts
after milestone 40d (memos, reports, portfolio and audit trail).

| Order | Part | Name | Effort (days, estimate) | Depends on |
|---|---|---|---|---|
| 1 | 41a | Units, members and the move to a root unit | 5.5-6.5 | 40d |
| 2 | 41b1 | One guard for every caller | 3.5-4.5 | 41a |
| 3 | 41b2 | Reach inside lists, mining and responses | 4-5 | 41b1 |
| 4 | 41c | Jobs and personal data by unit | 4.5-5.5 | 41b1, 39a |
| 5 | 41d | Ownership, sharing, data requests and limits | 5.5-6.5 | 41b1 |
| 6 | 41e | Unit picker, rollups and audit by unit | 4.5-5.5 | 41b2, 41d, 40a, 40d |

Total: 27.5-33.5 days (estimate). The sizes are estimates, not measured
values. The largest risks are in 41b1 and 41c. The API has 82
operations today (`api/openapi.yaml` on `develop` at `fbe0fc1`), and
each one needs a right and an object. In 41c, Glue Spark may not accept
assumed-role credentials for the S3 Tables catalog; task 41c.0 tests
that first.

Out of scope:

- Single sign-on (SAML or OIDC federation) and SCIM provisioning.
  People still sign in to the stage's Cognito user pool.
- More than one organization in a deployment, and the org switcher. The
  `org` field stays on every record for a later milestone.
- Machine clients (client credentials). Both pool clients are user
  clients today (`infra/lib/foundation-stack.ts`, lines 38-45 and
  154-167). Every caller of the API and MCP is a person with a `sub`.
- Billing, invoices and charge-back. CEAP adds up costs by unit, and it
  does not bill anyone.
- One AWS account, KMS key or Athena workgroup per unit.
- Custom roles. The five roles are fixed.
- Row-level or column-level access inside a dataset, beyond the 39a
  personal data rules and the redaction in Requirement 7.2.
- An approval flow for grants. An admin of the owning unit grants
  directly, and the audit trail records it.

## Glossary

Use the terms of `docs/13-how-ceap-learns.md` exactly. The new terms
below go to `docs/05-entities.md` and `docs/06-gui-guide.md` in each
part's docs task.

- **Organization:** the root unit of the tree. In milestone 41 a
  deployment has one organization.
- **Org unit (unit):** one node of the tree. It has a name, a free
  `kind` label, one parent (none for the root) and any number of
  children.
- **Kind:** a free label on a unit, such as `business unit`, `team`,
  `region` or `branch`. CEAP never decides anything by the kind.
- **Unit path:** the ids from the root to the unit, for example
  `/u_root/u_retail/u_care`. A unit's subtree is every unit whose path
  starts with its path. Only unit records store the path; every other
  record stores the unit id.
- **Owning unit:** the one unit that owns an object (dataset, program,
  model, memo, report).
- **Steward:** the one person who answers for a dataset's meaning and
  quality. The steward is a member of the owning unit.
- **Member:** a person with a role on a unit. A person is known by the
  `sub` of their sign-in token.
- **Role:** one of `viewer`, `analyst`, `scientist`, `approver` and
  `admin`. Each role holds the rights of the roles before it.
- **Right:** what a role allows: `read`, `analyse`, `build`, `approve`
  or `administer` (Requirement 2).
- **Reach:** the objects a person may see: every object owned by a unit
  in the subtree of a unit where the person has a role, plus every
  object granted to such a unit or to a unit above it.
- **Grant:** a record that lets one other unit and its subtree read
  (`read`) or use (`use`) one object. Read-only by default.
- **Run approver list:** the `ApproverIDs` of a program's executor
  config (`services/internal/platform/api/tokens.go`, lines 69-81).
- **Limit:** a setting on a unit that caps its subtree: the AI budget,
  the Glue budget and the contact rules.
- **Rollup:** a count or a cost of a unit, summed over its subtree.

## Requirements

### Part 41a: Units, members and the move to a root unit

#### Requirement 1: One tree of units

**User Story:** As an admin, I want to draw my company as one tree of
units of any depth, so that CEAP matches how my company works, not a
fixed company, business unit and team model.

1. An organization SHALL be the root unit of one tree. A unit SHALL
   have an id, a name, a `kind` label, a parent (none for the root)
   and a unit path.
2. The tree SHALL allow any depth up to 8 levels, and any number of
   children per unit.
3. `kind` SHALL be free text of 1 to 40 characters. CEAP SHALL suggest
   `business unit`, `team`, `region` and `branch`, and SHALL accept any
   other label.
4. An admin of a unit SHALL add, rename and remove units below it. A
   unit SHALL be removed only when it owns no object and has no child.
5. An admin of both the old parent and the new parent SHALL move a
   unit. The move SHALL be atomic: no request SHALL see half of a move.
   CEAP SHALL record one audit entry for the move.
6. Unit names SHALL be unique among siblings, not across the tree.

#### Requirement 2: Members and roles

**User Story:** As an admin, I want to give each person one role on a
unit, so that a fraud analyst works on fraud data and does not see
customer care data.

1. A member SHALL have one role per unit: `viewer`, `analyst`,
   `scientist`, `approver` or `admin`.
2. A role on a unit SHALL hold on the unit and on its whole subtree.
   The person's right on an object is the highest role on any unit in
   the path of the object's owning unit.
3. The rights SHALL be:

   | Right | Lowest role | What it allows |
   |---|---|---|
   | `read` | viewer | see pages, numbers, pins, memos, reports, audit entries |
   | `analyse` | analyst | run read-only queries, pin to a report, write memos and reports, open data requests |
   | `build` | scientist | upload and confirm data, edit briefs, checks and programs, train and relearn models, practice runs |
   | `approve` | approver | accept proposals and checks, approve live runs, start and stop actions, answer data requests, use contact values in an action |
   | `administer` | admin | members, units, limits, ownership and grants of the subtree |

4. Only an admin of the organization (the root unit) SHALL install,
   configure and uninstall apps and change the agent settings, because
   these serve the whole deployment.
5. A change to a member's roles SHALL hold for that person's next
   request within 60 seconds, with no sign-out.
6. A person SHALL approve a live run of a program WHEN the person has
   `approve` on the program's owning unit, OR the person is in the
   program's run approver list AND has `build` on the owning unit.

#### Requirement 3: Move today's data into a root unit

**User Story:** As the owner of a running deployment, I want my data to
keep working after the upgrade, so that the upgrade loses nothing and
I see in advance what changes before I draw my tree.

1. A one-time move SHALL create one organization with one root unit and
   SHALL make the root unit the owning unit of every dataset, program,
   model, memo and report.
2. Every member of the Cognito `approvers` group SHALL become `admin`
   of the root unit. Every other user of the pool SHALL become
   `scientist` of the root unit.
3. A `scientist` SHALL lose the rights that today need no group but
   need `approve` after the move. The design lists them (design,
   "What a scientist loses"). The dry run SHALL print that list, and
   mode `log` SHALL count each refused call of it.
4. People in a run approver list SHALL get no extra role. They keep run
   approval on that program through Requirement 2.6.
5. The move SHALL refuse to run when the `approvers` group is empty,
   because nobody would be an admin.
6. The move SHALL only add records. It SHALL not change or delete any
   existing record.
7. The move SHALL have a dry run that prints the counts it would write,
   the list of future admins, the rights a scientist loses, and each
   dataset whose data owner channel differs from the one the root
   unit gets. A check SHALL compare the count of owned objects with the
   count of objects in the catalogs and model records. A gap SHALL fail
   the move.
8. The move SHALL be safe to run twice: a second run writes nothing.
9. Each stage SHALL have an enforcement switch: `off` (old checks),
   `log` (new checks run, denials are logged, nothing is refused) and
   `on`. The move SHALL leave the stage in `log`.

### Part 41b1: One guard for every caller

#### Requirement 4: Every operation checks reach and right

**User Story:** As an admin, I want CEAP to refuse every request outside
a person's reach, so that a team cannot read another team's data by
guessing an id.

1. Every API operation SHALL declare the right it needs and the object
   it acts on. A test SHALL fail when an operation has no declaration.
2. WHEN a request names an object outside the person's reach THEN CEAP
   SHALL answer 404 `not_found`, so that the answer does not say the
   object exists. One case leaks: a create that picks an id already in
   use outside the person's reach SHALL answer 409 `id_taken` with no
   detail. That tells the person only that the name is used.
3. WHEN the object is in reach but the person lacks the right THEN CEAP
   SHALL answer 403 with the right it needs and the unit where it is
   granted, for example "needs approve on Customer care".
4. A create that names an existing id SHALL append to that object only
   with `build` on its owning unit.
5. A child record (a version, run, action, check, finding, data request
   or pin) SHALL take the owning unit of its parent object.
6. The HTTP API, the MCP tools and the agent SHALL go through the same
   guard. No code path SHALL pass a request from a person to the API
   handlers without it. Scheduled events SHALL run as the system on
   their own path.
7. `/answer` and `/results` SHALL stay open without sign-in, because
   they use the answer token. A test SHALL fail when any other
   operation is declared open.
8. An approval token SHALL be checked again at each use: the person who
   granted it SHALL still be allowed to approve that program's runs.

### Part 41b2: Reach inside lists, mining and responses

#### Requirement 5: Reach everywhere CEAP reads catalogs

**User Story:** As an admin, I want lists, search and suggestions to
show only what a person may see, so that no page and no MCP tool
reveals another team's data.

1. Every list operation SHALL return only objects in reach, and SHALL
   take an optional `unit` filter that limits the list to that unit's
   subtree.
2. Every internal read of a catalog SHALL go through one reach filter:
   question mining, link discovery, the data home refresh, brain family
   assembly, lineage and search. A tool result SHALL never hold an
   object outside reach.
3. Link discovery SHALL offer a dataset of another unit as a link
   candidate only with a `use` grant to the asking unit, and only with
   `join on hashed keys` when the join key is a `__h` column.
4. Search (40a **Go to**), the portfolio (40d), memos, reports and the
   audit trail SHALL apply the same reach.
5. A pin (40a) SHALL be read and run again only by a person who can
   read every dataset version it names.

#### Requirement 6: Isolation tests

**User Story:** As an admin, I want proof that one team cannot read
another team's data, so that I can show it to my security team.

1. A Go test SHALL call every operation as a scientist of one team on
   an object of a sibling team, and SHALL expect 404 for each one.
2. The same test SHALL call every operation as a member of the parent
   unit and SHALL expect the answer that the role allows.
3. A test SHALL build the MCP server as the deployment builds it, and a
   Fraud tool call as a scientist of Orders and delivery SHALL return
   404.
4. A test SHALL mine questions on the `olist_*` datasets while
   `paysim` exists, and SHALL find no PaySim link.
5. A dev smoke test SHALL sign in as a scientist of the Orders and
   delivery team and SHALL fail to read the Fraud team's dataset, its
   models, its personal data findings and its memos.
6. In stage mode `log` each refusal SHALL be logged with the operation,
   the person, the object and the right, so that an admin sees what
   `on` would refuse before switching.

### Part 41c: Jobs and personal data by unit

#### Requirement 7: Jobs and personal data by unit

**User Story:** As a data protection officer, I want raw personal values
to be reachable only for the dataset a job works on, so that one team's
customer list never reaches another team.

1. No role SHALL read raw personal values in the GUI or the API. This
   keeps the 39a rule.
2. The personal column findings of a dataset (column, kind, reason)
   SHALL be visible only with `read` through a role on the path of its
   owning unit. A person who reads the dataset through a grant SHALL
   get every response with the personal fields removed: the dataset,
   its profile, its schema and its data home.
3. Every reader of raw personal values SHALL read only the personal
   table of the one dataset it works on. Today the readers are the
   executor and the 39b match job. IAM SHALL deny each reader every
   other personal table, and the reader's own code SHALL be unable to
   widen that.
4. Only a person with `approve` on the owning unit SHALL start an
   action that uses contact values.
5. A join on hashed personal columns (`<column>__h`) across units SHALL
   need a grant with `join on hashed keys`, set by an admin of the
   owning unit. It SHALL be off by default.
6. Every job start (ingest, checks, brain learn, train, score, runs)
   SHALL carry the owning unit in its input. The API SHALL check the
   starter's right before the start.
7. Scheduled work (the weekly brain relearn, scores, the 40b monitor,
   the 40c remedy ladder) SHALL take the unit from the owning unit of
   each object it works on, one object at a time.
8. A job that reads another unit's dataset SHALL need a `use` grant on
   it (Requirement 8). CEAP SHALL check this when a program or a family
   is saved, and again when the job starts.

### Part 41d: Ownership, sharing, data requests and limits

#### Requirement 8: Owners, stewards and grants

**User Story:** As a team lead, I want each dataset to name its owning
team and its steward, so that everyone knows whom to ask.

1. Each dataset SHALL have one owning unit and one steward. Each
   program, model, memo and report SHALL have one owning unit.
2. A new object SHALL belong to the unit the person chose in the unit
   picker, or to the person's only unit when there is one. A person
   SHALL need `build` on that unit.
3. A brain model SHALL belong to the owning unit of its family's main
   dataset. A response model SHALL belong to its program's unit.
4. An admin of both units SHALL move an object to another unit. Its
   child records move with it, and its open data requests stay with
   the dataset.
5. An admin of the owning unit SHALL grant an object to another unit
   with level `read` (see it and its numbers) or `use` (also read it as
   an input of the other unit's programs and families). A grant SHALL
   be `read` by default. A grant to a unit SHALL hold for that unit's
   whole subtree.
6. A grant SHALL expire after 90 days unless it is renewed. 7 days
   before expiry CEAP SHALL tell the admins of the owning unit and of
   the receiving unit. The owning unit SHALL see every grant it gave.
7. A grant SHALL never give `build`, `approve` or `administer`.

#### Requirement 9: Ask the data owner

**User Story:** As an analyst, I want a data request to reach the people
who own the data, so that I get an answer and not a silent webhook.

1. A data request SHALL show in the **Requests** inbox of every person
   with `approve` on the dataset, and of its steward. Because roles
   hold on the subtree, approvers of units above the owning unit see it
   too.
2. The inbox SHALL follow the dataset: after the dataset or its unit
   moves, open requests show to the approvers of the new place.
3. A unit SHALL be able to add one delivery channel for its requests:
   a webhook or a hand-off folder, as today. The channel SHALL apply to
   the unit's subtree unless a lower unit sets its own.
4. The per-dataset owner setting (`PUT /datasets/{id}/owner`) SHALL be
   replaced by the unit channel. The move (Requirement 3) SHALL carry
   each dataset's channel over without loss (design, Data requests).
5. An approver or the steward SHALL answer a request, and the audit
   trail SHALL record who answered.

#### Requirement 10: Limits

**User Story:** As a head of a business unit, I want to cap what my
teams spend and how often they contact customers, so that one team
cannot spend the whole budget or tire our customers.

1. A unit SHALL have an AI budget (US dollars per month for model
   calls) and a Glue budget (US dollars per month for Glue jobs). No
   limit means the parent's limit holds.
2. Spend SHALL count toward the unit and every unit above it. A job or
   model call SHALL start only when no unit in its path is over its
   limit.
3. A Glue job SHALL reserve its largest cost (DPU count times timeout
   times $0.44 per DPU hour) at start, and release the unused part at
   its end. Two parallel starts SHALL not both pass a limit that only
   one fits.
4. A child limit SHALL never be above its parent's limit.
5. At a limit CEAP SHALL stop new automatic work, say which unit's
   limit stopped it, and let an admin of that unit raise it.
6. A unit SHALL have contact rules: the most asks per person per 30
   days and quiet hours. A lower unit MAY make them stricter, never
   looser. Asks by every unit of the organization count toward the
   person's total.

### Part 41e: Unit picker, rollups and audit by unit

#### Requirement 11: Unit picker

**User Story:** As a person in several teams, I want to choose the unit
I work in, so that every page shows my team's work and nothing else.

1. The top bar SHALL show a **unit picker** with the unit path, for
   example "Example Group > Retail > Customer care". It SHALL list only
   units in the person's reach.
2. The picked unit SHALL filter Home, Data, Models and Reports to its
   subtree. The URL SHALL keep it (`?unit=`), so that a link opens the
   same view.
3. Each object page SHALL show its owning unit and, for a dataset, its
   steward.
4. At 390 px the picker SHALL open as a bottom sheet, and no page SHALL
   scroll sideways.

#### Requirement 12: Settings > Organization

**User Story:** As an admin, I want one place to manage the tree, so
that I do not need the command line.

1. **Settings > Organization** SHALL have the tabs **Tree**,
   **Members**, **Roles**, **Limits**, **Ownership** and **Sharing**.
2. **Tree** SHALL show the units in the person's reach with each
   unit's kind, member count, dataset count and month-to-date spend
   (rollups). Units above them SHALL show as names only, with no
   numbers and no actions.
3. **Members** SHALL add, change and remove roles on the picked unit,
   and SHALL show roles held above it as "from <unit>".
4. **Roles** SHALL show the rights table of Requirement 2.3.
5. **Limits** SHALL show each budget with its spend, its reserved
   amount and its parent's limit, and the contact rules with where each
   rule comes from.
6. **Ownership** SHALL list datasets with owning unit, steward and
   grants, and SHALL let an admin move a dataset or change its steward.
7. **Sharing** SHALL list grants given and received, with level and
   expiry, and mark grants that expire within 7 days.

#### Requirement 13: Rollups

**User Story:** As a head of a business unit, I want counts, costs and
results by unit, so that I see which team needs help.

1. The portfolio (40d) SHALL group models by owning unit, with a
   subtotal of at stake per week for each unit. At stake keeps its 40d
   meaning: expected outcomes per week, not the effect of the actions.
2. Reports > Memos SHALL group memos by owning unit and show how many
   wait for a decision in each unit.
3. Leader Home (40a) SHALL show one row per child unit of the picked
   unit: datasets, rows, models in `attention`, memos waiting and spend.
4. Every rollup number SHALL carry a pin (40a), of kind `derived` over
   the numbers of each unit.

#### Requirement 14: The audit trail names the unit

**User Story:** As an auditor, I want each decision to name the unit it
was made in, so that I can review one team's decisions.

1. Each audit entry (40d) SHALL store the owning unit of its object at
   the time of the decision. 40d SHALL write a `unit` field from its
   first entry, `u_root` by default (design, Audit).
2. The audit trail SHALL be filtered by unit subtree. No existing audit
   entry SHALL be changed to make that possible.
3. Changes to units, members, roles, limits, ownership and grants SHALL
   be audit entries.

### Requirement 15: Proof and docs (each part)

1. Each part SHALL have a dev proof with the example organization of
   the mockup: Example Group with two business units (Retail and
   Payments) and three teams (Orders and delivery, Customer care,
   Fraud), on the Olist and PaySim fixtures.
2. Each part with pages SHALL have a no-context usability review at
   1280 px light and 390 px dark.
3. Docs 02, 04, 05, 06, 07 and the README SHALL be updated. New terms
   SHALL be defined once in doc 05.
