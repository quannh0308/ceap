# Implementation Plan: Organizations and teams

Effort is in focused days, as in `docs/04-implementation-plan.md`. All
sizes are estimates. Total: 21-26 days in five parts. Each part
ships alone and has its own row in the plan. Every task writes its
tests first: the test is in the same commit, and it failed before the
code was written.

Build order: 41a, 41b, 41c, 41d, 41e. The build starts after 40d is on
`develop`, by the owner's choice of 2026-12-15.

Start rules:

- 41a starts after 40d, because the move must own memos and reports.
- 41b starts after 41a. It touches every handler, so it rebases on
  `develop` first and lands as one change set.
- 41c and 41d start after 41b and can run side by side. 41c also needs
  the 39b match job for its proof; without it, 41c proves the role with
  `SimulatePrincipalPolicy` only.
- 41e starts after 41d.

Risks that could double a part:

- 41b: 76 operations today, more after 40. Some take an object in the
  body, not the path, and some list by scanning. Task 41b.1 counts them
  first and lists each one that needs a handler change.
- 41a: the user pool may hold users the move cannot place (no email, a
  machine client). Task 41a.4 prints them and stops before any write.
- 41d: Glue spend is known only when a job ends, so a limit can be
  passed by one job. The task measures how far on the Olist brain run.

## Part 41a: Units, members and the move to a root unit (5.5-6.5 days)

- [ ] 41a.0 Contract (0.5 day)
  - [ ] 0.1 `Org`, `Unit`, `Member`, `Role`, `Right`, `Owner`; routes of 41a; MCP `list_units`, `get_unit`; `make generate`
  - _Requirements: 1.1, 2.1_

- [ ] 41a.1 Tree (1 day)
  - [ ] 1.1 Test first: add, rename, remove (refused with children or objects), sibling names unique, depth 8, free `kind`
  - [ ] 1.2 Test first: move a unit rewrites paths of the subtree, members and owner items; a stopped move resumes from `ORGMOVE#`
  - _Requirements: 1.1-1.6_

- [ ] 41a.2 Members and the resolver (1.5 days)
  - [ ] 2.1 Test first: the highest role on the path wins; whole-segment prefix test (`u_ret` does not match `u_retail`); a role change holds within 60 s
  - [ ] 2.2 `org.Resolve`, `access.Decide` with 404 and 403; machine clients keyed by `client_id`
  - _Requirements: 2.1-2.6_

- [ ] 41a.3 Index (0.5 day)
  - [ ] 3.1 Test first: `gsi2` on the state table (`infra/test/org-index.test.ts`); deploy to dev and wait for the index to be active
  - _Requirements: 4.5_

- [ ] 41a.4 The move (1-1.5 days)
  - [ ] 4.1 Test first: dry run counts; only conditional writes; a second run writes zero; a missing owner item fails the check; users it cannot place stop the move before any write
  - [ ] 4.2 `services/cmd/orgmove`: org, root unit, owner items, members from `approvers` and the pool, run approver lists, the stage switch to `log`
  - _Requirements: 3.1-3.7_

- [ ] 41a.5 Settings > Organization, Tree and Members (0.5-1 day)
  - [ ] 5.1 Test first: Tree shows kind and member count; Members adds, changes and removes a role; roles from above show as "from <unit>"; 390 px
  - _Requirements: 12.2, 12.3_

- [ ] 41a.6 Proof and docs (0.5 day)
  - [ ] 6.1 The move on a copy of the dev state table; counts into the proof doc; then on dev
  - [ ] 6.2 Doc 05 terms (organization, unit, kind, unit path, owning unit, member, role, right, reach); docs 02, 04, 06, 07, README
  - _Requirements: 15.1, 15.3_

## Part 41b: Subtree checks in the API (4-5 days)

- [ ] 41b.1 Declarations (1 day)
  - [ ] 1.1 Count every operation and its object; list those with the object in the body or a scanning list
  - [ ] 1.2 `x-ceap-right` and `x-ceap-object` on every operation; `table_gen.go`; test first: an operation with no row fails
  - _Requirements: 4.1_

- [ ] 41b.2 Middleware and child records (1-1.5 days)
  - [ ] 2.1 Test first: `access.ParentOf` for every child key; a run maps to its program through `gsi1`
  - [ ] 2.2 `access.Middleware` in the strict server; the 12 `checkAppApprover` calls become rows; app routes need `administer` on `org`; `off`, `log` and `on`
  - _Requirements: 4.2-4.4, 3.7_

- [ ] 41b.3 Lists, search, MCP and pins (1 day)
  - [ ] 3.1 Test first: every list returns only objects in reach and takes `unit`; search, portfolio, memos, reports and audit too
  - [ ] 3.2 Test first: an MCP tool and the agent get the caller's reach; a pin needs `read` on each dataset it names
  - _Requirements: 4.5-4.8_

- [ ] 41b.4 Isolation tests (1-1.5 days)
  - [ ] 4.1 Test: every row as a scientist of Orders and delivery on a Fraud object gives 404; as a viewer of Retail gives the role's answer; as a root admin gives 200
  - [ ] 4.2 The named case: dataset `paysim`, its models, its personal findings and its memo, each 404; smoke `org_test.go` on dev with two users
  - [ ] 4.3 Shadow refusal log in `log` mode; the 7-day count on Settings > Organization
  - _Requirements: 5.1-5.4_

## Part 41c: Jobs and personal data by unit (2.5-3.5 days)

- [ ] 41c.1 Jobs carry the unit (1 day)
  - [ ] 1.1 Test first: every job input has `--unit` and `--unit-path`; the start Lambda adds them for scheduled starts; a `use` grant is checked at save and at start
  - _Requirements: 6.1-6.3_

- [ ] 41c.2 Personal access role (1-1.5 days)
  - [ ] 2.1 Test first: only the match job role may assume `ceap-<stage>-personal-access`; `SimulatePrincipalPolicy` with a session policy for `ds_paysim` allows it and denies `ds_olist_customers`; the ingest role keeps its 39a rights only
  - [ ] 2.2 `ceap_jobs.personal.assume_for(dataset)`; `GET /datasets/{id}/personal` needs `read` on the owning unit itself
  - _Requirements: 7.1-7.4_

- [ ] 41c.3 Hashes (0.5-1 day)
  - [ ] 3.1 Test first: a `__h` join across units without `joinHashed` fails at save; a new organization gets its own key; the default organization keeps the 39a key
  - _Requirements: 7.5, 7.6_

## Part 41d: Ownership, sharing, data requests and limits (5-6 days)

- [ ] 41d.1 Owners and stewards (1 day)
  - [ ] 1.1 Test first: a new object takes the picked unit and needs `build`; brain and response models get their owner at the first version; a move needs `administer` on both units; child records follow
  - _Requirements: 8.1-8.4_

- [ ] 41d.2 Grants (1 day)
  - [ ] 2.1 Test first: `read` by default; `use` adds job input; never `build`, `approve` or `administer`; expiry after 90 days; the daily sweep writes an audit entry
  - _Requirements: 8.5-8.7_

- [ ] 41d.3 Data requests to unit approvers (1-1.5 days)
  - [ ] 3.1 Test first: the inbox of the owning unit and the steward; no approver walks up the path; the unit channel posts with today's code; an answer writes the status and an audit entry
  - [ ] 3.2 The move carries per-dataset channels over (same channel to root; others kept as "set before units"); secrets copied, not moved
  - _Requirements: 9.1-9.5_

- [ ] 41d.4 Limits (1.5 days)
  - [ ] 4.1 Test first: spend adds to every unit on the path; a start is refused when any unit is over; a child limit above its parent is refused; the strictest contact rule wins; asks of two units count once per person
  - [ ] 4.2 Glue spend at job end; measure on the Olist brain run how far one job passes a limit
  - _Requirements: 10.1-10.5_

- [ ] 41d.5 Settings tabs and proof (0.5-1 day)
  - [ ] 5.1 Limits, Ownership and Sharing tabs; Programs > Requests inbox
  - [ ] 5.2 Proof: the example tree on dev; a request on `olist_order_reviews` reaches the Customer care approvers
  - _Requirements: 12.5-12.7, 15.1_

## Part 41e: Org switcher, unit picker and rollups (4-5 days)

- [ ] 41e.1 Switcher and picker (1.5 days)
  - [ ] 1.1 Test first: `GET /me/units`; the switcher only with two or more organizations; the picker lists only units in reach; `?unit=` filters Home, Data, Models and Reports; bottom sheet at 390 px
  - [ ] 1.2 Owning unit and steward on each object page
  - _Requirements: 11.1-11.5_

- [ ] 41e.2 Rollups (1-1.5 days)
  - [ ] 2.1 Test first: rollups equal the sum of children; each is a `derived` pin; the portfolio groups by unit with at stake per week; memos group by unit
  - [ ] 2.2 Leader Home rows per child unit
  - _Requirements: 13.1-13.4, 12.2_

- [ ] 41e.3 Audit by unit (0.5-1 day)
  - [ ] 3.1 Test first: each entry stores unit and path; `GET /audit?unit=` reads one subtree; old entries copied with the root path and marked "before units"
  - _Requirements: 14.1-14.3_

- [ ] 41e.4 Proof and docs (1 day)
  - [ ] 4.1 No-context usability review at 1280 px light and 390 px dark; axe checks
  - [ ] 4.2 Docs 02, 04, 05, 06, README; screenshots
  - _Requirements: 15.2, 15.3_
