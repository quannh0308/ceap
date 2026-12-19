# Implementation Plan: The written brief

Effort is in focused days, estimated conservatively. Total:
39.5-58.25 days (was 31-46.5 before the review). It counts no wait for review.
The review moved work into the integrator's contract commit (prices,
tags, the flows reader, derived measures, shared ids, evidence props,
fixtures), widened the cost ledger to every Bedrock and Athena caller,
and added checks on the rendered text. The risk that would double a
part: the linking words fail the checks on most sections and lane A
grows a second wording path with examples per shape and a repair loop
(about 4-6 more days), or the playbook sources for six domains are hard
to find and quote (lane D, about 3-5 more days).

| Part | Days (estimate) | Was |
|---|---|---|
| I0 Integrator contract commit | 5.25-8 | 1-1.5 |
| 49a Composer and store | 7-10 | 6-9 |
| 49b Built reader and snapshot | 3-4.5 | 2.5-4 |
| 49c Runs snapshot, cost ledger and Cost Explorer check | 4.75-7 | 4.5-6.5 |
| 49d Domain step, playbook and finder texts | 6-9.25 | 5.5-8 |
| 49e Actions: ask by place, price test | 4.5-6.5 | 4-6 |
| 49f Summary and brief GUI | 4-5.5 | 3.5-5 |
| I1 Integration and merges | 2-3 | 1.5-2.5 |
| 49.P Proof and docs | 3-4.5 | 2.5-4 |
| Total | 39.5-58.25 | 31-46.5 |

Calendar with the parallel split below: 17.5-25.5 working days on the
critical path (I0, then lane A, the longest lane, then I1 and 49.P),
if lanes A to F run at once. Lane A builds on the I0 fixtures,
practice states included, so it does not wait for lane D. Builds and
deploys still run one heavy worker at a time on the host, so authoring
runs in parallel and heavy steps queue.

Cost per run (estimate, from list prices and the dev reads of
2026-12-19): one brief rebuild 0.01-0.03 USD of Bedrock (Haiku 4.5,
about 4,000 tokens in and 600 out, one repair at most); the domain step
0.01-0.03 USD (Sonnet 4.6, once per version, only with meanings); three
practice checks on the cube, each billed at the 10 MB minimum (about
0.00005 USD each); the daily size read at the 10 MB minimum; Cost
Explorer 0.01 USD a month per stage. At six families with one load each
a month: under 1 USD a month. The proof costs about 3-8 USD once, with
reruns.

## Parallel build split

One integrator owns every shared file and lands I0 first. After I0,
each lane edits only its own files; no two lanes write one file. The
owner of every file is in design.md, "Files and owners".

**Shared files (integrator only):** `api/openapi.yaml` and the
generated `server.gen.go`, `client.gen.go`, `web/src/api/schema.ts`;
the handler stubs `platform/api/writtenbrief.go` and
`platform/api/domain.go`; `understand/cube/roles.go`,
`act/program/values.go`, `act/program/rules.go` (shared ids);
`platform/prices/*` and the three price tables it replaces; `infra/bin`
(tag), `infra/lib/control-stack.ts`, `infra/lib/understanding.ts`;
`models/pipeline/flows_read.go`, `flows_kinds.go`, `flows.go`,
`testdata/bindings.json`; `understand/askceap/derived.go`, `check.go`,
`model.go`; the `hide` prop in `FindingsCard.tsx`, `StandsOut`,
`Quality`; the `understandingRefresh` handler and the `refreshHome`
wiring; `platform/llm/metered.go` and its wiring in the commands;
`platform/store/costfamily.go`; `platform/kb` entry kinds; all fixtures; the deploy; the README
and docs.

| Lane | Owns (only these files) | Tasks | Hand-over |
|---|---|---|---|
| A. Composer | new `understand/writeup/*` except `runs.go` and `cost.go` | 49a.1-49a.5 | `Compose(family)` and the body of the written-brief handler, tested on I0 fixtures and the trap set |
| B. Built | new `understand/built/*` | 49b.1-49b.3 | `WriteBuilt(family)` writing the snapshot and the storage cost line; the ownership and suffix tests |
| C. Runs and cost | new `understand/writeup/runs.go`, `cost.go`; new `platform/store/costledger.go` (with the metering `Recorder`); `appkit/ragenrich/aws.go` (embed call); `platform/athenarun/run.go`; `services/cmd/api/limits.go`; new `services/cmd/costcheck/*` | 49c.1-49c.5 | Ledger writers, runs snapshot, quiet-day and 14-day readers, the monthly Cost Explorer Lambda |
| D. Domain and playbook | new `playbook/*`, new `understand/domain/*`; the finder text builders in `understand/findings` | 49d.1-49d.6 | `PickDomain`, the six playbook files with quoted sources, `CheckPractices` with stored states, fixed finder texts |
| E. Actions | new `act/program/askplace.go`, `act/program/pricetest.go`; `act/arbiter/budget.go`, `act/chooser/chooser.go`, `cmd/executor`, `understand/cube/actions.go`, `platform/api/model_actions.go` | 49e.1-49e.4 | The two action kinds, their records, the letter, the rank inputs |
| F. Web | new `web/src/pages/data/WrittenBrief.tsx`; `Summary.tsx`, `DataHomeLayout.tsx`, `Brief.tsx`, `Proposals.tsx`, `Proposals.test.tsx`, `summaryBudget.test.tsx`, e2e tests | 49f.1-49f.4 | The Summary order, the brief, folds, the phone layout, word, height and 390 px tests |

Lane rules:

- Lanes A to F all start after I0 and build against its fixtures and
  ids. No lane needs another lane's code to pass its own tests.
- A calls C's `runs.go` and `cost.go` through the interfaces I0.1
  declares; C alone writes them.
- E only writes action records; A alone decides what Suggests shows.
- D's playbook schema test reads the lever and kind ids from I0.3, not
  from E.
- F rebases on develop before it starts, after the spec 48 page fixes
  merge, and edits no evidence component.
- At most 2 heavy builds at once; dev deploys one at a time under the
  lock, by the integrator only.

Order:

| Round | Who | Tasks | Needs |
|---|---|---|---|
| 1 | Integrator | I0.1-I0.8 | develop at 133aae5b or later, spec 48 page fixes merged |
| 2 | Lanes A to F, at once | all lane tasks | I0 |
| 3 | Integrator | I1.1 deploy C and B; the hourly Lambda writes snapshots and the ledger fills | C, B hand-overs |
| 4 | Integrator | I1.2 deploy D; run the domain step and practice checks on the six families | D hand-over, round 3 (cost check needs the ledger) |
| 5 | Integrator | I1.3 deploy A and E; turn the `refreshHome` switch on | A, E hand-overs, round 4 |
| 6 | Integrator | I1.4 deploy F; check words, height and 390 px | F hand-over, round 5 |
| 7 | Integrator | 49.P | round 6 |

## I0 Integrator contract commit

- [ ] I0.1 `api/openapi.yaml`: `GET /families/{id}/written-brief`,
  `PUT /families/{id}/domain`, the `WrittenBrief` schema, the
  `price_test` kind and the `place_hour` mode in the kind enums;
  regenerate the server, client and web schema; handler stubs in
  `platform/api/writtenbrief.go` and `domain.go` that return 501 and
  call the lane interfaces. (0.5-0.75 day)
- [ ] I0.2 Fixtures in the repo, account id replaced: facts, practice
  states, built snapshots, runs snapshots and cost days for NYC
  Yellow, Card, PaySim Full, Telco, Fin and Hdfs 1b from the dev reads
  of 2026-12-19, in `web/src/test/fixtures/written-brief/` and
  `understand/writeup/testdata/`; the 171 dev table names in
  `understand/built/testdata/tables.txt`. Confirm the main table of Fin
  and Telco from the 44b profiles. _Requirements 9.4, 9.5_ (0.5-0.75
  day)
- [ ] I0.3 Shared ids: lever `ask` in `understand/cube/roles.go` (trip
  operator, snapshot retention lead, transaction product owner); kind
  `price_test` and `ask` mode `place_hour` in `act/program/values.go`;
  `price_test` in `kindsWithExecutor`; the `writeup` budget kind;
  `ceap-analyst` read rights for the composer. _Requirements 7.1, 8.1,
  8.3, 11.1, 11.3_ (0.25-0.5 day)
- [ ] I0.4 `platform/prices`: one Go price table, `Price(model)` errors
  on an unknown model; switch `org/limits.go`, `freeask_wire.go`,
  `ragenrich.go` and the agent's `Prices` to it; a test over every model id in `infra/lib/*.ts`
  and the Go code. `Tags.of(app).add('ceap:stage', stage)` in
  `infra/bin`, and check whether S3 table buckets take tags.
  _Requirements 5.6, 5.7_ (0.75-1.25 days)
- [ ] I0.5 Flows reader: an understand reader in `liveReaders()`
  (`flows_read.go`) over the executions of
  `ceap-<stage>-understand-with-models`, the kind in `flows_kinds.go`;
  the test that fails when a family with a cube has no understand
  flow. _Requirements 4.3_ (0.5-1 day)
- [ ] I0.6 Derived measures in the 47 grammar: `askceap/derived.go`
  with `fare_per_mile`, `fare_per_minute`, `speed_mph`; `check.go` and
  the prompt in `model.go`; trap tests (unknown id, missing sums, a
  share that fakes a ratio, zero rows, mph against the story's 10.5
  and 25.0). _Requirements 7.9_ (1.5-2 days)
- [ ] I0.7 A `hide` prop on `FindingsCard`, `StandsOut` and `Quality`,
  as `StoryCard` has, with no other change. _Requirements 10.3_
  (0.25-0.5 day)
- [ ] I0.8 Infra and wiring: env and IAM in `control-stack.ts`
  (`s3tables:ListTables` on both table buckets, `s3:ListBucket` on the
  landing bucket, `ce:GetCostAndUsage`, the monthly rule); the
  `understandingRefresh` handler calls `built.WriteBuilt` and
  `writeup.WriteRuns`; `platform/llm/metered.go` (the wrapper, a
  no-op `Recorder` by default) wired in `cmd/api`, `cmd/mcp`,
  `cmd/proposer` and `cmd/app-rag-enrich`; a new
  `platform/store/costfamily.go` with
  `WithFamily` and `FamilyOf`, set in the API router for
  `/families/{id}` and `/datasets/{id}` and in the event handlers; the
  `refreshHome` call to `writeup.Compose` behind a switch that is off.
  _Requirements 2.8, 3.7, 4.5, 5.2_ (1-1.25 days)

## 49a Composer and store

- [ ] 49a.1 Fact builders from the story, the asked answers, the
  findings, the models, the practice checks, the actions and the
  family; slots with code-written phrases, directions included; keep
  words from the stored text; the personal flag and group size; honesty
  lines from `cannot`; drop a fact whose stored text fails the checks.
  _Requirements 2.1-2.3, 2.9, 9.2, 9.6_ (1.75-2.5 days)
- [ ] 49a.2 Picking: the main table rule, Learnt score with one source
  fact per item, Suggests rank, skip lines. _Requirements 1.3, 1.4,
  2.5, 8.6, 9.3, 9.5_ (1-1.5 days)
- [ ] 49a.3 Linking words: the request, Haiku 4.5 call through the
  metered wrapper, one repair, the template fallback; the checks of
  Requirement 2.4 on the rendered text, with `CheckClaims`,
  `doubleSign`, `keepWords`, `causeWords` and the fee-word list reused;
  the direction word list; playbook words with their source; the fold
  text checked the same way; the AUC lines. _Requirements 2.3, 2.4,
  2.6, 2.7_ (2.5-3.5 days)
- [ ] 49a.4 Templates written to each section budget; store
  `WRITEUP#<family>` / `STATE#<main version>.<hash>` and `LATEST`; the
  handler merges the snapshots and the cost reader; stale and
  still-reading states; the version line. _Requirements 1.5, 1.7, 1.8,
  2.8_ (1-1.5 days)
- [ ] 49a.5 Trap set: at least 48 bad Bedrock texts give 0 accepted;
  property test that every digit and direction word re-renders from
  slots; a budget test per section over the six fixtures.
  _Requirements 1.5, 12.2_ (0.75-1 day)

## 49b Built reader and snapshot

- [ ] 49b.1 `ListTables` on the table and personal buckets; ownership by
  `ds_<id>` or `ds_<id>__`, and longest-id match for the kind
  prefixes; stage tables to the stage line. _Requirements 3.1-3.3_
  (0.75-1 day)
- [ ] 49b.2 Suffix and prefix purposes with the test over the 171 dev
  names; the daily Athena read of `$files` and `$snapshots`; landing S3
  prefixes; S3 Vectors from the knowledge index; "size from <date>";
  the storage line of the ledger. _Requirements 3.4, 3.7, 5.2_ (1.25-2
  days)
- [ ] 49b.3 State record counts from the owning readers, built and
  history apart; knowledge index, models and finders, flows engineer
  names; the Built template and fold. _Requirements 3.5, 3.6_ (1-1.5
  days)

## 49c Runs snapshot, cost ledger and Cost Explorer check

- [ ] 49c.1 Runs snapshot over `ReadFlows` in the hourly Lambda,
  service words, at most 3 triggers with the next run, the fold with
  last runs and cost per run. _Requirements 4.1, 4.2, 4.4, 4.5_
  (0.5-1 day)
- [ ] 49c.2 Ledger record `COST#<family>` / `DAY#`, `_stage`, TTL; the
  Glue writer in `limitedGlue.Settle` before the reservation check.
  _Requirements 5.1, 5.2_ (1-1.25 days)
- [ ] 49c.3 The Athena writer in `athenarun.Run` with the 10 MB
  minimum; the ledger `Recorder` behind `llm.Metered`, every try
  counted, failed tries included; `Embed` used by the `InvokeModel`
  call in `appkit/ragenrich/aws.go`; the knowledge base embedding
  estimate. _Requirements 5.2, 5.3_ (1.5-2.25 days)
- [ ] 49c.4 Quiet-day and 14-day readers, the Glue job-run fallback,
  the fold by service with the accuracy words and the not-counted line.
  _Requirements 5.3-5.5, 5.8_ (0.75-1.25 days)
- [ ] 49c.5 Monthly Cost Explorer Lambda on the stage tag, the ratio
  record, the off message. _Requirements 5.7_ (1-1.25 days)

## 49d Domain step, playbook and finder texts

- [ ] 49d.1 Playbook schema, `go:embed`, schema test against the I0.3
  ids; the six files' signals (cube plan fields) and price setters.
  _Requirements 7.1_ (1-1.5 days)
- [ ] 49d.2 Practices with quoted public sources for the six domains
  (at least 2 practices each); the link test with the stored copies and
  the monthly refresh job. _Requirements 7.1, 7.10_ (1.5-2.5 days)
- [ ] 49d.3 Domain step: *not recognised* with empty meanings and no
  model call; closed-list Bedrock call; signals check on the cube plan;
  place from the lookup; the owner's choice; the body of
  `PUT /domain`; trap tests for fin, paysim_full and empty meanings.
  _Requirements 6.1-6.7_ (1.25-1.75 days)
- [ ] 49d.4 Practice checks as 47 plans and 46b answer ids; the named
  rules; the state table with one test per row and the who-sets-it
  tests; stored per family state; the NYC Yellow peak pricing case with
  the dev numbers. _Requirements 7.2-7.6, 7.11_ (1.5-2 days)
- [ ] 49d.5 The `practice` knowledge entry body (the integrator adds
  the kind in `platform/kb`). _Requirements 7.7_ (0.25-0.5 day)
- [ ] 49d.6 Fix the finder texts that fail the checks today (card
  "hold is fraud rows", telco "WARN at 0", fin card count, raw code
  values). _Requirements 9.6_ (0.5-1 day)

## 49e Actions: ask by place, price test

- [ ] 49e.1 `ask` mode `place_hour` in `askplace.go`: zones, hours,
  message, audience from expected rides, held-out zone-hours with the
  46d pairs, route delivery, answers per message delivered; the arbiter
  rule. _Requirements 8.1_ (1.5-2 days)
- [ ] 49e.2 `price_test` in `pricetest.go` with modes `route` and
  `letter`; the gates per mode (a fee policy only for `route`); the
  letter text with evidence and strength; the chooser and the executor
  for the letter. _Requirements 8.3, 8.4_ (1.75-2.5 days)
- [ ] 49e.3 Fee-word check on every rider-facing message of both kinds.
  _Requirements 8.5_ (0.25-0.5 day)
- [ ] 49e.4 Replace the `set_price` route action in
  `cube/actions.go` with the price test letter; keep its evidence ids.
  _Requirements 8.2, 8.6_ (1-1.5 days)

## 49f Summary and brief GUI

- [ ] 49f.1 `WrittenBrief.tsx`: six sections, run-in titles, folds with
  "CEAP read this as", state chips with both parts and source links,
  the domain line with "Change" or "Pick a kind", the version line.
  _Requirements 1.1-1.4, 1.7, 1.8, 6.2, 6.5_ (1.5-2 days)
- [ ] 49f.2 Summary order: drop the subtitle, headline tiles, Suggested
  actions and What CEAP learned; chores into Data quality; Load times
  into the Cost fold; "The evidence" heading, hiding items through the
  `hide` props. _Requirements 10.1-10.5_ (1-1.25 days)
- [ ] 49f.3 Menu "Brief" becomes "Your notes" in `DataHomeLayout.tsx`,
  `Brief.tsx`, `Proposals.tsx` and `Proposals.test.tsx`; the route
  keeps its address. _Requirements 10.6_ (0.25 day)
- [ ] 49f.4 Tests: the section budgets on the six fixtures; the
  Summary at most 475 words (`LANE_GUI_WORDS`) with the brief and rest
  split recorded; 1,900 px height; a Playwright e2e at 390 x 844 px for
  at most 120 brief words above the fold and no sideways scroll.
  _Requirements 1.5, 1.6, 10.7_ (1.25-2 days)

## I1 Integration and merges

- [ ] I1 Merge lanes in the order above, add the `practice` kind in
  `platform/kb`, turn the `refreshHome` switch on, deploy each round on
  dev under the lock, run the domain step and practice checks on the
  six families before A and E. (2-3 days)

## 49.P Proof and docs

- [ ] 49.P On dev, write the brief for NYC Yellow, Card, PaySim Full,
  Telco, Fin and Hdfs 1b; pick "card payments" for Card by hand to show
  a second domain; report each text, words per section, facts, checks
  passed and refused, repairs, fallbacks, tokens and cost; the NYC
  Yellow peak pricing practice with its three checks and state pair;
  the cost section against the ledger and the job runs; screenshots at
  1280 x 900 and 390 x 844 px; README and docs updated.
  _Requirements 12_ (3-4.5 days)
