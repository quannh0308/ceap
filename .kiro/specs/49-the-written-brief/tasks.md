# Implementation Plan: The written brief

Effort is in focused days, estimated conservatively. Total: 31-46.5
days. It counts no wait for review. The risk that would double a part:
the linking words fail the checks on most sections and lane A grows a
second wording path with examples per shape and a repair loop (about
4-6 more days), or the playbook sources for six domains are hard to
find and quote (lane D, about 3-5 more days).

| Part | Days (estimate) |
|---|---|
| I0 Integrator contract commit | 1-1.5 |
| 49a Composer and store | 6-9 |
| 49b Built reader | 2.5-4 |
| 49c Runs, cost ledger and Cost Explorer check | 4.5-6.5 |
| 49d Domain step and playbook | 5.5-8 |
| 49e Actions: ask by place, price test | 4-6 |
| 49f Summary and brief GUI | 3.5-5 |
| I1 Integration and merges | 1.5-2.5 |
| 49.P Proof and docs | 2.5-4 |
| Total | 31-46.5 |

Calendar with the parallel split below: 11-17 working days on the
critical path (I0, then lane D, then lane A's practice facts, then I1
and 49.P), if lanes A to F run at once. Builds and deploys still run
one heavy worker at a time on the host, so authoring runs in parallel
and heavy steps queue.

Cost per run (estimate, from list prices and the dev reads of
2026-12-19): one brief rebuild 0.01-0.03 USD of Bedrock (Haiku 4.5,
about 4,000 tokens in and 600 out, one repair at most); the domain step
0.01-0.03 USD (Sonnet 4.6, once per version); practice checks under
0.01 USD of Athena each on the cube (measured: 0.012 GB for the hour
check); the daily size read 0.0 GB; Cost Explorer 0.01 USD a month per
stage. At six families with one load each a month: under 1 USD a month.
The proof costs about 3-8 USD once, with reruns.

## Parallel build split

One integrator owns every shared file. It lands the contract commit
I0 first. After I0, each lane edits only new files or files no other
lane touches. Each lane names its hand-over.

**Shared files (integrator only):** `api/openapi.yaml` and the
generated `server.gen.go`, `client.gen.go` and `web/src/api/schema.ts`;
`infra/lib/control-stack.ts`; `infra/lib/stage-config.ts`;
`models/pipeline/flows.go` and `testdata/bindings.json`; the
`RefreshHome` wiring; `platform/kb` entry kinds; the deploy; the README
and docs.

| Lane | Owns (only these files) | Tasks | Hand-over |
|---|---|---|---|
| A. Composer | new `services/internal/understand/writeup/*` (facts, pick, words, check, templates, store) | 49a.1-49a.5 | `Compose(family, version)` and the handler for `GET /written-brief`, tested on I0 fixtures and the 40 bad texts |
| B. Built | new `services/internal/understand/built/*` | 49b.1-49b.3 | `ReadBuilt(family)` with purposes, sizes and counts; the suffix test |
| C. Runs and cost | new `platform/store/costledger.go`, new `understand/writeup/runs.go` and `cost.go` (A leaves these two files to C), writers in `platform/gate/gate.go`, `platform/athenarun/run.go`, `platform/llm/bedrock.go`; new `services/cmd/costcheck/*` | 49c.1-49c.5 | Ledger writers, quiet-day and 14-day readers, the monthly Cost Explorer Lambda |
| D. Domain and playbook | new `playbook/*`, new `services/internal/understand/domain/*` | 49d.1-49d.5 | `PickDomain`, the six playbook files with quoted sources, `CheckPractices` with stored states |
| E. Actions | new `act/program/ask_place.go`, `act/program/price_test.go`; `act/program/values.go`, `act/arbiter/budget.go`, `understand/cube/roles.go`, `platform/api/model_actions.go` | 49e.1-49e.4 | The two action kinds, their records, the letter, the rank rule |
| F. Web | new `web/src/pages/data/WrittenBrief.tsx`; `Summary.tsx`, `DataHomeLayout.tsx`, `summaryBudget.test.tsx`, e2e tests | 49f.1-49f.4 | The Summary order, the brief, folds, the phone layout, word and height tests |

Lane rules:

- Lanes A to F can all run at once after I0. A builds against I0's
  fixture facts, including fixture practice states, and does not wait
  for D. F builds against I0's API fixture.
- C alone writes `runs.go` and `cost.go` under `writeup`; A calls them.
- E only writes action records; A alone decides what Suggests shows.
- Lane F rebases on develop before it starts: fix round B is changing
  the Summary.
- At most 2 heavy builds at once; dev deploys one at a time under the
  lock, by the integrator only.

Order:

| Step | Who | Tasks | Needs |
|---|---|---|---|
| 1 | Integrator | I0 | develop at 4ad98232 or later, fix round B merged |
| 2 | Lanes A to F, at once | all lane tasks | I0 |
| 3 | Integrator | I1.1 deploy C (ledger writers) and B | C, B hand-overs |
| 4 | Integrator | I1.2 deploy D, run the domain step and practice checks on the five families | D hand-over |
| 5 | Integrator | I1.3 deploy A and E | steps 3, 4 |
| 6 | Integrator | I1.4 deploy F, check words and height | step 5 |
| 7 | Integrator | 49.P | step 6 |

## I0 Integrator contract commit

- [ ] I0.1 `api/openapi.yaml`: `GET /families/{id}/written-brief`,
  `PUT /families/{id}/domain`, the `WrittenBrief` schema; regenerate
  the server, client and web schema; handlers return 501. (0.5 day)
- [ ] I0.2 Fixtures: facts, practice states, built items, flows and
  cost days for nyc_yellow, card_history, paysim_full, telco and
  hdfs_1b, taken from the dev reads of 2026-12-19 in
  `ceap-m49/api/*.json`. (0.25-0.5 day)
- [ ] I0.3 `stage-config.ts` price table; the `writeup` budget kind;
  the `ceap-writer` principal; the `RefreshHome` call to
  `writeup.Compose` behind a switch that is off. _Requirements 5.5,
  11.1, 11.3_ (0.25-0.5 day)

## 49a Composer and store

- [ ] 49a.1 Fact builders from the story, the asked answers, the
  findings, the models, the practice checks, the actions and the
  family; slots with code-written phrases; honesty lines from
  `cannot`. _Requirements 2.1, 2.2, 9.2_ (1.5-2 days)
- [ ] 49a.2 Picking: Learnt score and rules, Suggests rank, skip lines,
  the main table by role (telco subscribers). _Requirements 1.3, 1.4,
  8.6, 9.3, 9.5_ (1-1.5 days)
- [ ] 49a.3 Linking words: the request, Haiku 4.5 call, one repair, the
  code template fallback; the checks of Requirement 2.4 with the
  `causeWords` and fee-word lists reused; `personal.FindInText`; the
  AUC 0.99 leak line. _Requirements 2.3, 2.4, 2.7_ (2-3 days)
- [ ] 49a.4 Store `WRITEUP#` per version and `LATEST`; the handler
  merges live Built, Runs and Cost; stale and still-reading states.
  _Requirements 1.7, 1.8, 2.6_ (0.75-1.25 days)
- [ ] 49a.5 Trap set: 40 bad Bedrock texts give 0 accepted; property
  test that every digit re-renders from slots. _Requirements 12.2_
  (0.75-1.25 days)

## 49b Built reader

- [ ] 49b.1 `ListTables` per dataset prefix and accepted source; the
  personal catalog counted only. _Requirements 3.1, 3.2_ (0.5-1 day)
- [ ] 49b.2 Suffix purposes with the test over the tables the jobs
  write; the daily `$files` size read in the hourly Lambda; "size from
  <date>". _Requirements 3.3, 3.6_ (1-1.5 days)
- [ ] 49b.3 State record counts from the owning readers, knowledge
  index, models and finders, flows engineer names; the Built template
  and fold. _Requirements 3.4, 3.5_ (1-1.5 days)

## 49c Runs, cost ledger and Cost Explorer check

- [ ] 49c.1 Runs reader over `ReadFlows`, service words, at most 3
  flows next first. _Requirements 4.1, 4.2, 4.4_ (0.5-1 day)
- [ ] 49c.2 (integrator applies the `flows.go` part) Bind
  `FlowUnderstand` for every family with a cube; last run from the
  machine's executions; the test that fails without it.
  _Requirements 4.3_ (0.5-1 day)
- [ ] 49c.3 Ledger `COST#<family>` / `DAY#`, writers in the gate,
  `athenarun` and the Bedrock callers, the `_stage` line, TTL.
  _Requirements 5.1, 5.2_ (1.5-2 days)
- [ ] 49c.4 Quiet-day and 14-day readers, the Glue job-run fallback,
  the fold by service and the not-counted line; the price test.
  _Requirements 5.3, 5.4, 5.5, 5.7_ (1-1.25 days)
- [ ] 49c.5 Monthly Cost Explorer Lambda on the stage tag, the ratio
  record, the off message. _Requirements 5.6_ (1-1.25 days)

## 49d Domain step and playbook

- [ ] 49d.1 Playbook schema, `go:embed`, schema test; the six files'
  signals and price setters. _Requirements 7.1_ (1-1.5 days)
- [ ] 49d.2 Practices with quoted public sources for the six domains
  (at least 2 practices each); the link test with the stored copies and
  the monthly refresh job. _Requirements 7.1, 7.5_ (1.5-2.5 days)
- [ ] 49d.3 Domain step: closed-list Bedrock call, signals check, place
  from the lookup, the owner's choice; `PUT /domain`.
  _Requirements 6.1-6.5_ (1-1.5 days)
- [ ] 49d.4 Practice checks as 47 typed plans and 46b answer ids; the
  named state rules; `fare_per_minute` and `speed` in the trip plan
  grammar; stored per version; the NYC Yellow peak pricing case as a
  test with the dev numbers. _Requirements 7.2, 7.3, 7.6_ (1.5-2 days)
- [ ] 49d.5 (integrator applies the `platform/kb` part) Knowledge
  entries of kind `practice` with state and source.
  _Requirements 7.7_ (0.5 day)

## 49e Actions: ask by place, price test

- [ ] 49e.1 `ask` mode `place_hour`: zones, hours, message, expected
  rides, held-out zone-hours with the 46d pairs, route delivery,
  answers per 1,000 expected rides; the arbiter rule; the lever `ask`
  in `roles.go`. _Requirements 8.1_ (1.5-2 days)
- [ ] 49e.2 `price_test` kind with modes `route` and `letter`, the four
  gates, the fee policy need, the letter text with evidence and
  strength. _Requirements 8.3, 8.4_ (1.5-2.5 days)
- [ ] 49e.3 Fee-word check on every rider-facing message of both kinds.
  _Requirements 8.5_ (0.25-0.5 day)
- [ ] 49e.4 Replace the `set_price` route action with the price test
  letter; keep its evidence ids. _Requirements 8.2, 8.6_ (0.75-1 day)

## 49f Summary and brief GUI

- [ ] 49f.1 `WrittenBrief.tsx`: six sections, run-in titles, folds with
  "CEAP read this as", state chips with source links, the domain line
  with its change control, the version line. _Requirements 1.1-1.4,
  1.7, 1.8, 6.4_ (1.5-2 days)
- [ ] 49f.2 Summary order: drop headline tiles, Suggested actions and
  What CEAP learned; chores into Data quality; Load times into the Cost
  fold; "The evidence" heading hiding items the brief shows.
  _Requirements 10.1-10.5_ (1-1.5 days)
- [ ] 49f.3 Menu "Brief" becomes "Your notes"; the route keeps its
  address. _Requirements 10.6_ (0.25 day)
- [ ] 49f.4 Tests: brief at most 220 visible words at 1280 px and 120
  above the fold at 390 px; Summary at most 600 words and 1,900 px;
  no sideways scroll at 390 px. _Requirements 1.5, 1.6, 10.7_
  (0.75-1.25 days)

## I1 Integration and merges

- [ ] I1 Merge lanes in the order above, apply the `flows.go` and
  `platform/kb` parts, turn the `RefreshHome` switch on, deploy each
  step on dev under the lock, run the domain step and practice checks
  on the five families before A and E. (1.5-2.5 days)

## 49.P Proof and docs

- [ ] 49.P On dev, write the brief for nyc_yellow, card_history,
  paysim_full, telco and hdfs_1b; report each text, word count, facts,
  checks passed and refused, repairs, fallbacks, tokens and cost; the
  NYC Yellow peak pricing practice with its three checks and states;
  the cost section against the ledger and the job runs; screenshots at
  1280 and 390 px; README and docs updated. _Requirements 12_
  (2.5-4 days)
