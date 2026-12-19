# Implementation Plan: Ask CEAP in your own words

Effort is in focused days. Total: 27-36 days (estimate). It counts no
wait for review. The first draft said 20-27.5 days; the review of
2026-12-18 added the typed plan, the `athena` budget kind, the heavy
path, the reuse key, the poll route, the post-mining refresh, the id
index and a larger test set.

| Part | Days (estimate) |
|---|---|
| 47a Knowledge entries | 5.5-7 |
| 47b Knowledge base on AWS | 2-3 |
| 47c The free ask path | 10-13 |
| 47d API, MCP and web | 3-4 |
| 47e Wrong but confident tests | 5-6.5 |
| 47.P Proof and docs | 1.5-2.5 |
| Total | 27-36 |

Monthly cost at 1,000 free asks and six families: 4-60 USD (estimate).
Store under 0.10 USD, refreshes under 1 USD, model calls 2-25 USD (Nova
Lite to a larger model), Athena 1-30 USD (most free asks read the cube
for under 0.01 USD; a base-table free ask on a billion rows can cost
0.05-0.30 USD). The proof run of 180 free asks, 3 phrasings by 3 runs,
costs about 2-10 USD once (estimate).

The build starts after milestone 45, because 47a.1 reads through the
45.11 reader. No two tasks in one round hand work to each other:

| Round | Tasks | Needs |
|---|---|---|
| 1 | 47a.1, 47b.1, 47c.1, 47e.1 | milestone 45 |
| 2 | 47a.2, 47b.2, 47c.2, 47c.5 | 47a.1; 47b.1; 47c.1 |
| 3 | 47a.3, 47b.3, 47c.3, 47c.6 | 47b.2 (machine and its event names); 47a.2; 47c.2 |
| 4 | 47c.4 | 47c.3, 47c.5, 47c.6 |
| 5 | 47d.1, 47e.2 | 47c |
| 6 | 47d.2 | 47d.1 |
| 7 | 47e.3, 47.P | all |

47b.2 owns the refresh machine and its event contract
(`understandingBuild`, `understandingIngest`, `understandingDelete`).
47a.3 owns the Lambda code behind those events.

The risk that would double it: the query plan cannot express the free
asks in the test set, so 47c grows a second plan level, a SQL parser,
or both. 47c.4 measures this early against the 19 spec 46 templates and
the 120 development asks.

- [x] 47a Knowledge entries (Requirement 1, The knowledge base holds
  understanding only; Requirement 2, Entries follow the understanding).
  5.5-7 days.
  - [x] 47a.1 Entry model and the 11 kinds in
    `services/internal/understand/askceap/entries.go`, built from the
    records that the 45.11 reader returns; no `decision` kind; the
    `read` list on each entry
  - [x] 47a.2 Leak checks: `personal.FindInText`, the 20-row group
    rule, no value of a hidden, key or personal column, no `Examples`,
    size and metadata limits; drop and log refused entries; the
    examples test
  - [x] 47a.3 The Lambda code for the refresh events: build from stored
    blobs only (`storyKey`, `askedKey`, no `tellStory` or `askedOnce`),
    pages of 10, ingest, status poll, delete; the start at the end of
    `MineQuestions`; the work items after a stored story or question
    set and after person events; the `KB#<dataset>#<version>` id index;
    the delete of a deleted dataset's entries and `ANSWER#` items; a
    test with a fake query runner that fails when called
- [x] 47b Knowledge base on AWS (Requirement 9, Limits). 2-3 days.
  - [x] 47b.1 A one-stack deploy check on dev:
    `AWS::S3Vectors::VectorBucket` and `Index`,
    `AWS::Bedrock::KnowledgeBase` with `S3VectorsConfiguration`,
    `AWS::Bedrock::DataSource` with `Type: CUSTOM`. If it fails, switch
    to the managed knowledge base (option B) and record why in the
    design
  - [x] 47b.2 `infra/lib/understanding.ts`: vector bucket and index
    (Titan V2, 1,024 dimensions, `AMAZON_BEDROCK_TEXT` and
    `AMAZON_BEDROCK_METADATA` in `NonFilterableMetadataKeys`), knowledge
    base, data source with chunking `NONE`, the refresh machine (gate,
    build, Map at most 4 at once, poll, delete, settle);
    `bedrock:Retrieve` on the KB ARN for the API and MCP roles;
    `states:StartExecution` for the API role; CDK tests
  - [x] 47b.3 On dev: a filter on `dataset` returns no entry of another
    unit (two units, one probe each). For the record only: whether a
    structured knowledge base on Redshift Serverless can read the S3
    Tables catalog; delete the workgroup after the probe
- [x] 47c The free ask path (Requirements 3 to 8). 10-13 days.
  - [x] 47c.1 The typed query plan, the SQL check and the renderer, no
    AWS: required grain, code-set version, no `_part`, cube measures,
    `year`, the one lookup join, base-table aggregates, hidden columns,
    the 1,000-value rules, text value matching, the small-group rule on
    every SQL, clean rules on base tables, `CheckRowLimit`; property
    tests
  - [x] 47c.2 Cost: `org.KindAthena`, `Kind` on `gate.Request`, the
    cube path with its 0.01 USD reserve in the default workgroup, the
    heavy runner path with its estimate and result key, settle from
    scanned bytes, the owning unit pays, model calls under `ai`
  - [x] 47c.3 Scope and retrieval: `access.Keep` to the dataset list,
    the filter on `dataset`, top 12, the post-filter on `read`,
    `Reach.Decide` per table, `Reach.Linkable`, the same reply for
    missing and out of reach
  - [x] 47c.4 The model call: the plan schema, one retry, the 46
    question id path (reuse the stored 46 answer), readings, cannot
    answer. Measure against the 19 spec 46 templates and the 120
    development asks how many fit
  - [x] 47c.5 Numbers and words: `Numbers` from values, literals and
    differences; code-written number phrases with sign words and units;
    placeholders; the no-digit check; the read-as line; totals from
    their own SQL and "N small groups hidden"; cause words
  - [x] 47c.6 The reuse key, `ANSWER#` items, the reach check at reuse,
    the older version case, the `analyse` check before a new run, the
    `ASK#` running state and its completion on read
- [x] 47d API, MCP and web (Requirement 10, One door for people and
  agents). 3-4 days.
  - [x] 47d.1 `POST /families/{id}/asks` and
    `GET /families/{id}/asks/{askId}` with `x-mcp-tool` and
    `x-mcp-access: read`, the handlers and a demo fixture
  - [x] 47d.2 `AskBox.tsx` in the "What your data can answer" card: the
    answer card, read-as line, SQL Fold, Run again with the same plan,
    "Asked before", "N small groups hidden", polling while running,
    390 px, keyboard, axe
- [ ] 47e Wrong but confident tests (all but 47e.3's frozen set) (Requirement 11). 5-6.5 days.
  - [x] 47e.1 `testdata/asks.json`: at least 120 development asks, 3
    phrasings each, at least 8 per trap, true answers from reviewed SQL;
    the planted, stale, grant and reach fixtures
  - [x] 47e.2 The fake-model run in `make check` and the property tests
  - [ ] 47e.3 (dev run of the development set done; the frozen set waits for the owner's reviewer) After the prompt freezes: `testdata/asks_frozen.json` with
    at least 60 free asks from the owner's reviewer; the dev run of both
    sets against Bedrock and Athena, 3 runs each, with its cost
- [ ] 47.P Proof and docs. 1.5-2.5 days.
  - [x] 47.P.1 (the development set; the frozen set waits for 47e.3) On dev: both sets, p95 time per free ask, cost per free
    ask, the refresh cost and time of one version per family
  - [x] 47.P.2 `docs/02-hld.md`, `docs/06-gui-guide.md`,
    `docs/09-reliability-and-ai.md`, the README figure moves from
    planned to built

Human time not counted: the owner's review of the 120 true answers,
about 0.5 day; writing the 60 frozen free asks, about 0.5 day; a look at
the dev page, about 0.5 day.
