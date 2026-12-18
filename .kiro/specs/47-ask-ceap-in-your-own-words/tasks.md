# Implementation Plan: Ask CEAP in your own words

Effort is in focused days. Total: 20-27.5 days (estimate). It counts no
wait for review.

| Part | Days (estimate) |
|---|---|
| 47a Knowledge entries | 4.5-6 |
| 47b Knowledge base on AWS | 3-4 |
| 47c The ask path | 6.5-8.5 |
| 47d API, MCP and web | 2.5-3.5 |
| 47e Wrong but confident tests | 2.5-3.5 |
| 47.P Proof and docs | 1-2 |
| Total | 20-27.5 |

Order: the build starts after milestone 45. 47a and 47b start in
parallel. 47c needs 47a.1 (the entry model) and 47b.1 (the knowledge
base on dev). 47e.1 (the ask set) can start on day 1, because it needs
only the proof families and reviewed SQL.

The risk that would double it: the query plan cannot express the asks
in the test set, so 47c grows a second plan level, a SQL parser, or
both. 47c.2 measures this early on 40 asks.

- [ ] 47a Knowledge entries (Requirement 1, The knowledge base holds
  understanding only; Requirement 2, Entries follow the data version).
  4.5-6 days.
  - [ ] 47a.1 Entry model and the 12 kinds in
    `services/internal/understand/ask/entries.go`, built from the
    profile, roles, families, story, checks, questions, answers,
    proposals, audit log, outside sources and model cards
  - [ ] 47a.2 Leak checks: the personal-value guard, the 20-row cell
    rule, no key or personal values, size and metadata limits; drop and
    log refused entries
  - [ ] 47a.3 Refresh on `dataset-ready` through
    `ceap-<stage>-understanding`, gated at 0.25 USD; person events
    through the work queue; delete of old versions and of deleted
    datasets
- [ ] 47b Knowledge base on AWS (Requirement 9, Limits). 3-4 days.
  - [ ] 47b.1 First: a CDK probe on dev that makes
    `AWS::Bedrock::KnowledgeBase` with an S3 Vectors store and a custom
    data source. If it fails, switch to the managed knowledge base
    (option B) and record why in the design
  - [ ] 47b.2 `infra/lib/understanding.ts`: vector bucket and index
    (Titan V2, 1,024 dimensions), knowledge base, data source, the
    refresh machine; `bedrock:Retrieve` on the KB ARN for the API and
    MCP roles; CDK tests
  - [ ] 47b.3 On dev: a metadata filter on `unit` and `dataset` returns
    no entry of another unit (two units, one probe each)
  - [ ] 47b.4 For the record only: whether a structured knowledge base
    on Redshift Serverless can read the S3 Tables catalog; delete the
    workgroup after the probe
- [ ] 47c The ask path (Requirements 3 to 6). 6.5-8.5 days.
  - [ ] 47c.1 Scope and retrieval: reach to filter, top 12, the
    post-filter in code, the same reply for missing and out-of-reach
  - [ ] 47c.2 Query plan schema, the model call, one retry; template
    first. Measure on 40 asks how many fit a one-level plan
  - [ ] 47c.3 SQL check on the plan; render with the cube query
    builder; clean rules; `HAVING COUNT(*) >= 20`; `CheckRowLimit`
  - [ ] 47c.4 Run under the gate (1 USD cap), drop small cells,
    `Numbers` from the result and code math, phrase with `CheckPhrase`
  - [ ] 47c.5 Canonical plan hash, `ANSWER#` items, reuse, the older
    version case; strength rules and cause words; clarify readings;
    background run past 20 seconds
- [ ] 47d API, MCP and web (Requirement 7, One door for people and
  agents). 2.5-3.5 days.
  - [ ] 47d.1 `POST /families/{id}/ask` with `x-mcp-tool: ask_ceap`,
    the handler and a demo fixture
  - [ ] 47d.2 `AskBox.tsx` on the Summary page: the answer card, SQL
    Fold, Run again, "Asked before", 390 px, keyboard, axe
- [ ] 47e Wrong but confident tests (Requirement 8). 2.5-3.5 days.
  - [ ] 47e.1 `testdata/asks.json`: at least 120 asks, at least 8 per
    trap, true answers from reviewed SQL
  - [ ] 47e.2 The fake-model run in `make check` and the property tests
  - [ ] 47e.3 The dev run against Bedrock and Athena with its cost
- [ ] 47.P Proof and docs. 1-2 days.
  - [ ] 47.P.1 On dev: the ask set, p95 time per ask, cost per ask, the
    refresh cost of one version per family
  - [ ] 47.P.2 `docs/02-hld.md`, `docs/06-gui-guide.md`,
    `docs/09-reliability-and-ai.md`, the README figure moves from
    planned to built

Human time not counted: the owner's review of the 120 true answers,
about 0.5 day, and a look at the dev page, about 0.5 day.
