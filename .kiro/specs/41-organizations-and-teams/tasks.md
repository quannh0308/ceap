# Implementation Plan: Organizations and teams

Effort is in focused days, as in `docs/04-implementation-plan.md`. All
sizes are estimates. Total: 27.5-33.5 days in six parts, none above
6.5 days. Each part ships alone and has its own row in the plan. Every
task writes its tests first: the test is in the same commit, and it
failed before the code was written.

Build order: 41a, 41b1, then 41b2, 41c and 41d side by side, then 41e.
The build starts after 40d is on `develop`, by the owner's choice of
2026-12-15.

Start rules:

- 41a starts after 40d, because the move must own memos and reports,
  and 40d's audit writer must already write `unit` (design, Audit).
- 41b1 starts after 41a. Task 41b1.1 (declarations and the generated
  guard) is its own first commit, so that 41b2, 41c and 41d can start
  against the table while 41b1 wires the callers.
- 41b2, 41c and 41d start after the 41b1.1 commit and can run side by
  side. 41c starts with its gate task 41c.0.
- 41e starts after 41b2 and 41d.

Risks that could double a part:

- 41b1: 82 operations today, more after 40. A handler may read a
  second object that no declaration names. Task 41b1.1 reads every
  handler, not only the operation summaries.
- 41c: Glue Spark may not accept assumed-role credentials for the S3
  Tables catalog, or a match run may pass the 1 h session limit. Task
  41c.0 tests both first; the fallback is in the design.
- 41b2: a catalog reader the design does not list. The grep test in
  41b2.1 finds it.

## Part 41a: Units, members and the move to a root unit (5.5-6.5 days)

- [x] 41a.0 Contract (0.5 day)
  - [x] 0.1 `Org`, `Unit`, `Member`, `Role`, `Right`, `Owner`, `Grant`; routes of 41a; MCP `list_units`, `get_unit`; `make generate`
  - _Requirements: 1.1, 2.1_

- [x] 41a.1 Tree (1 day)
  - [x] 1.1 Test first: add, rename, remove (refused with children or objects), sibling names unique, depth 8, free `kind`
  - [x] 1.2 Test first: a unit move rewrites only unit items in one transaction with a `rev` condition; a request during the move sees the old or the new tree; a subtree of 100 units is refused
  - _Requirements: 1.1-1.6_

- [x] 41a.2 Members and the resolver (1.5 days)
  - [x] 2.1 Test first: paths come from unit items only; the highest role on the path wins; whole-segment prefix test (`u_ret` does not match `u_retail`); a role change holds within 60 s
  - [x] 2.2 `org.Units`, `org.Resolve`, `access.Decide` with 404 and 403; a grant to a unit holds on its subtree; `viaGrant` on the decision
  - _Requirements: 2.1-2.5, 8.5_

- [x] 41a.3 Index and IAM (0.5 day)
  - [x] 3.1 Test first: `gsi2` on the state table in `control-stack.ts` (`infra/test/org-index.test.ts`); the 41a rows of the design's IAM table (`infra/test/org-iam.test.ts`)
  - [x] 3.2 Deploy to dev; wait for the index to be active; one `TransactWriteItems` from the API role on dev to confirm the per-action IAM rule
  - _Requirements: 5.1_

- [x] 41a.4 The move (1-1.5 days)
  - [x] 4.1 Test first: an empty `approvers` group stops the move before any write; the dry run prints counts, future admins, the rights a scientist loses and each differing data owner channel; only conditional writes; a second run writes zero; a missing owner item fails the check; run approver lists get no role
  - [x] 4.2 `services/cmd/orgmove`: org, root unit, owner items, members from `approvers` and the pool, channel carry-over, the stage switch to `log`
  - _Requirements: 3.1-3.9_

- [x] 41a.5 Settings > Organization, Tree and Members (0.5-1 day)
  - [x] 5.1 Test first: Tree shows units in reach with kind and member count, and units above as names only; Members adds, changes and removes a role; roles from above show as "from <unit>"; 390 px
  - _Requirements: 12.2, 12.3_

- [x] 41a.6 Proof and docs (0.5 day)
  - [x] 6.1 The move on a copy of the dev state table; counts and the dry-run lists into the proof doc; then on dev
  - [x] 6.2 Doc 05 terms (organization, unit, kind, unit path, owning unit, member, role, right, reach, run approver list); docs 02, 04, 06, 07, README
  - _Requirements: 15.1, 15.3_

## Part 41b1: One guard for every caller (3.5-4.5 days)

- [x] 41b1.1 Declarations and the generated guard (1.5-2 days, first commit)
  - [x] 1.1 Read every handler; confirm Appendix A of the design; list each body id, second object and catalog read; confirm the list of rights a scientist loses
  - [x] 1.2 `x-ceap-right`, `x-ceap-object` and `x-ceap-also` on every operation; `services/internal/platform/access/gen` writes `table_gen.go` and `guard_gen.go`; test first: an operation with no row fails; a strict-server method with no guard method fails; only `getAnswerPage` and `postResults` are `public`
  - _Requirements: 4.1, 4.7_

- [x] 41b1.2 Every caller through the guard (1 day)
  - [x] 2.1 Test first: `NewHandler`, `mcp.NewServer` and `buildAgentTools` take `access.Guarded`; the MCP server built as in `lambda.go` returns 404 for a Fraud tool call as an Orders scientist; `readUser` uses `sub` only and a token without `sub` gets 401
  - [x] 2.2 `RouteEvents` keeps the raw server as `system`; `off`, `log` and `on`; the 11 `checkAppApprover` calls become rows
  - _Requirements: 4.6, 3.9, 6.3_

- [x] 41b1.3 Body ids and the run approval rule (1-1.5 days)
  - [x] 3.1 Test first: a body id outside reach gives 409 `id_taken`; append needs `build` on the owner; a new id needs `build` on the picked unit; `postDatasets`, `postPrograms`, `confirmDatasetLink`, `postTokens`, `postProgramDraft`
  - [x] 3.2 Test first: `approve_run` allows an approver of the unit and a listed person with `build`, and refuses a listed viewer; `VerifyApproval` refuses a token whose granter lost the right
  - _Requirements: 2.6, 4.2-4.5, 4.8_

## Part 41b2: Reach inside lists, mining and responses (4-5 days)

- [x] 41b2.1 `access.InReach` in every catalog read (1.5-2 days)
  - [x] 1.1 Test first: a grep test fails when code in `services/internal` reads `CATALOG#DATASET` or `CATALOG#PROGRAM` without a reach; mining on `olist_*` while `paysim` exists finds no PaySim link
  - [x] 1.2 Reach in `readCatalog`, `Discover`, the home refresh, `LearnBrains` family assembly, lineage and search; a link candidate of another unit needs a `use` grant, and `joinHashed` on a `__h` key
  - _Requirements: 5.2, 5.3, 6.4_

- [x] 41b2.2 Lists and pins (1 day)
  - [x] 2.1 Test first: every list returns only objects in reach and takes `unit`; `listProposals` drops datasets outside reach; alarms and agent settings need a role on the root; a pin needs `read` on each dataset it names
  - _Requirements: 5.1, 5.4, 5.5_

- [x] 41b2.3 Personal fields for grant holders (0.5-1 day)
  - [x] 3.1 Test first: list every response type with a `personal` field; through a grant each comes back without it and with `personalHidden`; through a role it is unchanged
  - _Requirements: 7.2_

- [x] 41b2.4 Isolation tests (1 day)
  - [x] 4.1 Test: every guard method as a scientist of Orders and delivery on a Fraud object gives 404; as a viewer of Retail gives the role's answer; as a root admin gives 200
  - [x] 4.2 The named case: dataset `paysim`, its models, its personal findings and its memo, each 404; smoke `org_test.go` on dev with two users
  - [x] 4.3 Shadow refusal log in `log` mode; the 7-day count on Settings > Organization
  - _Requirements: 6.1, 6.2, 6.5, 6.6_

## Part 41c: Jobs and personal data by unit (4.5-5.5 days)

- [x] 41c.0 Gate: Spark with tagged credentials (1-1.5 days, first)
  - [x] 0.1 On dev with a two-table personal fixture: a Glue Spark job reads one table through a catalog that uses session credentials from a secret, and the other catalogs keep the job role; record the Glue version and the catalog properties that work
  - [x] 0.2 Measure a match run on the Olist fixture against the 1 h session limit
  - [x] 0.3 Write the result into the design; on failure, switch the match job to the fallback and record it as accepted or not by the owner
  - _Requirements: 7.3_

- [x] 41c.1 Jobs carry the unit (1.5 days)
  - [x] 1.1 Test first: every job input has `--unit`; the learn loop takes the unit and reach per family; scores, the monitor and the health job loop per program; a `use` grant is checked at save and at start. Left for 41d: the daily score job still runs once for all ranked programs, and the executor's fix jobs carry no `--unit`
  - _Requirements: 7.6-7.8_

- [x] 41c.2 Personal read role (1.5-2 days)
  - [x] 2.1 Test first: the read role trusts only the executor and the start step, with tag `dataset` only; every `s3tables` statement has the `tableName` condition; `SimulatePrincipalPolicy` with tag `paysim` allows `ds_paysim` and denies `ds_olist_customers`; the executor has no direct `s3tables` right; the ingest role keeps its 39a rights only
  - [x] 2.2 The executor assumes the role per action; the start step writes the run secret; the match job reads and deletes it; the daily sweep deletes leftovers
  - _Requirements: 7.1, 7.3, 7.4_

- [x] 41c.3 Hashed joins (0.5 day)
  - [x] 3.1 Test first: a `__h` join across units without `joinHashed` fails at save and in link discovery; the organization keeps the 39a key
  - _Requirements: 7.5_

## Part 41d: Ownership, sharing, data requests and limits (5.5-6.5 days)

- [x] 41d.1 Owners and stewards (1 day)
  - [x] 1.1 Test first: a new object takes the picked unit and needs `build`; brain and response models get their owner at the first version; a move needs `administer` on both units and writes one item; child records follow
  - [x] 1.2 IAM rows for the job roles (`MODEL#*` owner items) with CDK tests
  - _Requirements: 8.1-8.4_

- [x] 41d.2 Grants (1 day)
  - [x] 2.1 Test first: keys `GRANT#<KIND>#<id>` / `UNIT#<unit>`; `read` by default; `use` adds job input; never `build`, `approve` or `administer`; a warning 7 days before expiry to both units' admins; expiry after 90 days deletes the grant and writes an audit entry; the API may delete `GRANT#*` and no other new prefix
  - _Requirements: 8.5-8.7_

- [x] 41d.3 Data requests (1-1.5 days)
  - [x] 3.1 Test first: `INBOX#<dataset>`; the inbox shows to every person with `approve` on the dataset and to the steward; a dataset move keeps open requests visible to the new approvers; the nearest unit channel posts with today's code; an answer writes the status and an audit entry
  - [x] 3.2 The move carries per-dataset channels over (same channel to root; others kept as "set before units"); secrets copied, not moved
  - _Requirements: 9.1-9.5_

- [x] 41d.4 Limits (2 days)
  - [x] 4.1 Test first: spend adds to every unit on the path; a Glue start reserves its largest cost in one conditional transaction; two parallel starts at a limit pass once; the end moves real cost to `spent`; the sweep releases a lost reservation; a child limit above its parent is refused; the strictest contact rule wins; asks of two units count once per person
  - [x] 4.2 `org.CheckStart` used by the learn loop, scores, the monitor and the 40c remedy hook; the arbiter IAM row with a CDK test
  - _Requirements: 10.1-10.6_

- [x] 41d.5 Settings tabs and proof (0.5-1 day)
  - [x] 5.1 Limits (with reserved), Ownership and Sharing (with the 7-day mark) tabs; Programs > Requests inbox
  - [x] 5.2 Proof: the example tree on dev; a request on `olist_order_reviews` reaches the Customer care approvers
  - _Requirements: 12.5-12.7, 15.1_

## Part 41e: Unit picker, rollups and audit by unit (4.5-5.5 days)

- [x] 41e.1 Picker (1.5 days)
  - [x] 1.1 Test first: `GET /me/units`; the picker lists only units in reach; `?unit=` filters Home, Data, Models and Reports; bottom sheet at 390 px
  - [x] 1.2 Owning unit and steward on each object page
  - _Requirements: 11.1-11.4_

- [x] 41e.2 Rollups (1-1.5 days)
  - [x] 2.1 Test first: rollups equal the sum of children; each is a `derived` pin; the portfolio groups by unit with at stake per week; memos group by unit
  - [x] 2.2 Leader Home rows per child unit
  - _Requirements: 13.1-13.4, 12.2_

- [x] 41e.3 Audit by unit (1-1.5 days)
  - [x] 3.1 Test first: each new entry gets an `AUDITIDX#<unit>` item in the same transaction; the backfill writes an index item per old entry and changes no `AUDIT#` item; `GET /audit?unit=` reads one subtree; the API role has no update or delete on `AUDITIDX#`
  - _Requirements: 14.1-14.3_

- [ ] 41e.4 Proof and docs (1 day)
  - [ ] 4.1 No-context usability review at 1280 px light and 390 px dark; axe checks. Left for a separate no-context review after 41e lands; the builder's own shots and axe checks are in the 41e proof
  - [x] 4.2 Docs 02, 04, 05, 06, README; screenshots
  - _Requirements: 15.2, 15.3_
