# Design: Your company's data map

## Overview

Six parts. Each reuses an existing path and adds one thing.

| Part | Reuses | Adds | Code |
|---|---|---|---|
| Log connector | connector contract (16), work queue (20) | Drain templates, event rows, `handoff` to batch | `apps/log-connector`, `services/internal/appkit/logconn`, `jobs/glue/logs.py` |
| Role packs | role tagger (33), family roles (35) | pack files, role kinds, pack choice per family | `packs/`, `services/internal/packs` |
| Outcome templates | brief goals and label queries (37), brain (36) | a pack source of data-only goals | `services/internal/packs/outcomes.go` |
| Entity matching | link discovery and confirm (33), joins (31) | record matching, crosswalk | `services/internal/match`, `jobs/glue/match.py` |
| Personal data | `PIIColumns`, masked profiles (3) | detectors, hashed shadow columns, prompt guard | `services/internal/personal`, `jobs/src/ceap_jobs/personal` |
| Data map | profiles, links, rollups, proposals | one read model and one page | `services/internal/datamap`, `web/src/pages/DataMap.tsx` |

Contract (task 0): `GET /datamap`, `GET/PUT /families/{id}/packs`,
`GET /packs`, `GET /families/{id}/matches`,
`POST /families/{id}/matches/{matchId}/decision`, optional `kind`,
`pack` and `reason` on column roles, optional `personal` (kind,
reason, action) on schema columns, connector reply status `handoff`,
connector runtime `glue`, app permission `storage`. MCP read tools:
`data_map`, `list_packs`, `list_matches`.

## Part 1: Log connector

### Lambda run

`log-connector` declares two connectors in `app.yaml`:

```text
provides:
  connectors:
    - name: daily
      schedule: rate(1 day)
      runtime: lambda
      handler: handler.zip
    - name: batch
      runtime: glue
      handler: logs.py
config:
  - key: source        # s3://bucket/prefix/ or https://host/path
    required: true
  - key: format        # auto | jsonl | syslog | plain
  - key: timeField     # JSON key or regex group for the time
  - key: since         # read only files newer than the last run
permissions:
  - storage: [s3://<bucket>/<prefix>/]   # read only, named at install
  - network: []                          # hosts, when source is https
```

Steps of one run (`logconn.Pull`):

1. List the source files and their sizes. Skip files older than the
   last READY run when `since` is on.
2. Estimate the work: bytes after decompression from the first 1 MB
   ratio. When the estimate is over 2 GB, or the line count is over 5
   million, answer `{"status":"handoff","result":{"bytes":N,"files":F}}`.
3. Detect the format per file from the first 200 lines: valid JSON
   objects, an RFC 3164 or RFC 5424 header, else plain.
4. Mask variables (numbers, IPv4 and IPv6, hex of 8+ digits, UUIDs,
   paths, emails) to typed tokens such as `<IP>` and `<NUM>`.
5. Mine templates with Drain: parse tree depth 4, similarity 0.4, at
   most 100 children per node. The template id is the first 12 hex
   digits of SHA-256 of the template text.
6. Write CSV rows and upload them through the presigned POST.

Event row columns, fixed at the first run of a dataset:

| Column | Meaning |
|---|---|
| `event_time` | parsed time, UTC |
| `source` | file path without the date part, or the syslog app name |
| `host` | syslog host or JSON `host`, when present |
| `level` | INFO, WARN, ERROR or the JSON level |
| `event_type` | JSON `event` or `type` when present, else the template text cut to 80 characters |
| `template_id` | stable template id |
| `param_1` .. `param_8` | the template's variable values, in order |
| top 20 JSON keys | flattened, from the first run |
| `extra` | other JSON keys as one JSON object |

The raw line is not kept. Templates are stored on
`LOGTPL#<dataset>`/`T#<id>`: template text, count, first seen, last
seen. Templates hold typed tokens only, so they hold no personal value.
A language model may name a template in plain words; it gets the
template text only.

### Batch run

The core gets `handoff`, marks the run `handoff`, and starts the `batch`
connector: the Glue job `ceap-<stage>-app-log-connector-batch`. The job
gets the same request plus a staging prefix
`s3://<lake>/landing/<dataset>/<version>/`. The app role can write only
there. The job:

1. Mines templates on a sample: 1% of lines, at least 100,000 and at
   most 2 million, with `drain3` and the same settings and masks.
2. Turns each template into a regex and matches every line on the
   executors. Lines with no match go to template `other`. When `other`
   is over 5% of lines, it mines those lines once more and matches
   again.
3. Writes Parquet parts partitioned by event day, and ends with
   `{"status":"sent"}`.

The core then starts the ingest workflow with format `parquet` on the
staging prefix, as for an upload. The 10-minute connector limit does
not apply to `glue` runtime connectors; a run timeout of 2 hours does.

Parity: `logconn` (Go) and `jobs/src/ceap_jobs/logmine` (Python) read
the same mask list from `apps/log-connector/masks.json`. A test runs
both on the 16 Loghub 2k samples and needs equal template ids and equal
rows.

## Part 2: Role packs

### Role kinds

The engine reads kinds. Today's 9 roles become the first 9 kinds, so
stored tags keep working: `text`, `amount`, `time`, `category`,
`person`, `item`, `score`, `status`, `flag`. This milestone adds
`duration`, `place` and `count`. `key` and `other` stay as they are.

### Pack file

```text
pack: bank
version: 1.0.0
summary: Retail bank accounts, clients, transactions, cards and loans.
roles:
  - name: balance
    kind: amount
    describe: account balance after a transaction, in money
    names: [balance, zustatek, so_du]
    values: { type: number }
  - name: national_id
    kind: person
    personal: national_id
    names: [birth_number, cccd, national_id, ssn]
    values: { pattern: czech_birth_number | vn_citizen_id }
tables:
  - name: transactions
    noun: transaction
    needs: [account, time, amount]
words:
  type: { PRIJEM: credit, VYDAJ: debit }
signals: [account, balance, loan, card, iban, transaction]
outcomes:
  - name: dormant-account
    entity: account
    label: The account has no transaction in the next 180 days
    labelTime: last transaction date + 180 days
    needs: [transactions.account, transactions.time]
    query: outcomes/dormant-account.sql
    rule: Days since the last transaction, longest first
```

Files: `packs/<name>/pack.yaml` and `packs/<name>/outcomes/*.sql`,
embedded with `go:embed` in `packs/embed.go`, the way `apps/embed.go`
embeds the catalog.

| Pack | Roles (kind) | Table roles |
|---|---|---|
| general | the 12 kinds, plain words | events, entities, other |
| shop | product (item), stars (score), order state (status), buyer (person), price (amount), and today's others | orders, lines, products, customers, reviews |
| bank | account (item), client (person), transaction id (key), balance (amount), card (item), loan (item), branch (place), national id (person) | accounts, clients, transactions, cards, loans, standing orders, branches |
| telco | subscriber (person), plan (category), cell (place), session (key), call duration (duration), event type (category), device (item), data volume (count) | subscribers, plans, sessions, cells, network events |

### Loading and checks

`packs.Load` reads every embedded pack. `packs.Validate` fails the
build on four errors: an unknown kind, a name in two roles of one
pack, a regex that does not compile, or an outcome that needs a role
the pack does not define. A pack is immutable once released: a change needs a
new version.

### Active packs per family

`PACKS#<family>`/`LATEST`: `{packs: ["general@1.0.0", "bank@1.0.0"],
confirmedBy, confirmedAt}`. A family with no item reads general and
shop. `packs.Suggest(group)` scores each pack by the share of columns
whose names or values match its `signals` and roles. It suggests a
pack when the share is at least 0.3. The data map shows the suggestion;
`PUT /families/{id}/packs` confirms it. Confirm marks the family's
mined questions stale, so mining runs again with the new words.

### Readers

| Reader today | Change |
|---|---|
| `business/roles.go` `roleTexts`, `ruleRole`, prompt list | from the active packs; tags carry `Role`, `Kind`, `Pack` |
| `business/rfm.go` `personName`, `amountName` | name rules of `person` and `amount` roles in the active packs |
| `business/relation_facts.go`, `floor.go`, `drill.go` | compare kinds, not role names |
| `business/wording.go` | nouns and value words from the packs |
| `home/family.go` table roles and `Shop` | table roles from packs; `Shop` stays filled only when the shop pack is active |
| `home/quality.go`, `home/actions.go` | kinds and pack nouns |

Ties: when two active packs claim a column at equal confidence, the
domain pack wins over general. Stored tags without `Kind` read their
`Role` as the kind. The brain plan (`brain/plan.go`) is not changed;
it keeps reading `Shop`.

## Part 3: Outcome templates through milestone 37

Milestone 37 is being built now. This milestone needs three things from
it, by these names or their built equals. It does not edit
`services/internal/brief`.

| Needed from 37 | Shape | Used for |
|---|---|---|
| A candidate input to data-only goals | `brief.Candidate{Name, Entity, Label, LabelQuery, Rule, Noun, Source, Origin}` passed to the data-only goal step in `brief/goals.go` | each supported pack template becomes one candidate, `Source: "data"`, `Origin: "pack:bank@1.0.0/dormant-account"` |
| The label query check | the step in `brief/outcome.go` that runs the read-only validator, the version pin and the leak test, and returns accepted or a reason | pack label queries pass the same three checks as a brief goal's query |
| The goal record | `GOALS#<family>`/`LATEST` with `source` in `brief|data|both` and an outcome name | the data map links a template to its goal and its `PROPOSAL#<family>#<goal>` |

A template's SQL uses placeholders such as `{{transactions.account}}`.
`packs.RenderOutcome(family, template)` fills them from the family's
tags and pinned versions, and returns the label query in the shape of
`jobs/glue/brain.py` examples: `entity_key`, `label_time`, `label`. A
template whose table has no `time` role column returns
`Missing: "label time"` and is not passed on.

Milestone 37 may ship without a candidate input. Then task 3.5 adds a
one-function hook in `brief/goals.go` in a separate commit. The
milestone 37 owner agrees to it first. That is the only planned edit to a
milestone 37 file.

| Pack | Template | Needs | Berka | Telco churn table |
|---|---|---|---|---|
| bank | fraud | a `flag` on transactions | missing: flag | |
| bank | dormant-account | account, transaction time | supported | |
| bank | cross-sell | account, card issue date | supported (a card within 365 days) | |
| bank | loan-default | loan status and date | supported (status B or D) | |
| telco | churn | subscriber, churn flag, a label time | | refused: no label time |
| telco | network-complaint | network events with cell and event type | | fixture only |

## Part 4: Entity matching

`match.Plan(map)` lists table pairs from different systems whose key or
columns have the same kind (`person`, `item`). For each pair:

1. **Key overlap.** Normalise values: trim, lower case, digits only
   for phones and ids, hashes for personal keys. Count overlap with the
   milestone 33 Discover query. Overlap of at least 0.5 of the
   smaller side makes a key match with confidence equal to the overlap.
2. **Record matching** when no key overlaps. The Glue job
   `ceap-<stage>-match` reads both pinned tables:
   - Blocking: same postcode or birth year, plus the first letters of a
     phonetic code of the surname.
   - Comparison per field: Jaro-Winkler on names (`rapidfuzz`), exact
     and one-swap birth date, token similarity on address, last 7
     digits of phone.
   - Fellegi-Sunter weights, fit by EM on the comparison vectors; the
     confidence is the posterior match probability.
3. Bands: at least 0.9 is proposed for confirm; 0.6 to 0.9 is shown as a
   review sample; below 0.6 is dropped.

`MATCH#<family>`/`M#<id>`: tables, versions, method, fields, counts per
band, 20 sample pairs (keys and hashed values only), state
`proposed|confirmed|rejected`. Confirm writes the crosswalk table
`match_<id>` (`entity_id`, `left_key`, `right_key`, `confidence`) and a
join of kind `match` in `GROUP#<id>`/`JOINS`. `LoadGroup` joins through
the crosswalk like a confirmed link.

## Part 5: Personal data

### Detect

`personal.Detect(column profile, sample, packs)` returns kind, reason
and confidence. It runs in the profile job on up to 10,000 values, so
raw values stay in Glue.

| Kind | Check |
|---|---|
| name | name rules, 1 to 4 letter words, high distinct share |
| phone | E.164, or a national form (Vietnam `0` or `+84` with 9 digits) |
| national_id | Czech birth number (YYMMDD, month plus 50 for women, mod 11), Vietnamese 12-digit citizen id, pack patterns |
| account_number | IBAN mod-97, or a pack account pattern |
| card_number | 13 to 19 digits with a valid Luhn check |
| email, ip, birth_date, address | patterns and name rules |

At least 80% of sampled non-empty values must pass for a value-based
kind. The result fills the existing `PIIColumns` proposal and adds
`personal: {kind, reason}` per column. The person confirms it in the
existing schema confirm.

### Hash and mask

The ingest job adds a shadow column `<column>__h` for each confirmed
personal column: HMAC-SHA256 with the stage key in Secrets Manager
`ceap/<stage>/personal-key`, hex. It also writes one view per dataset,
`<table>_safe`, that selects the shadow column in place of the raw one.
Mining, checks, rollups, the brain, matching outputs and the data map
read `_safe` views only. Actions that need a contact column keep
reading the raw table through their existing grants.

Profiles of personal columns stay masked, as today. The log connector
treats each `param_n` like any column: when its values are personal,
the shadow column hashes them.

### Prompt guard

`llm.Guard` wraps every `Converser`. Before each call it scans the
prompt with the same detectors plus the hashes of known personal
values in the request's scope. On a hit it refuses the call, records
`prompt_blocked` with the kind, and the caller falls back to its
no-model path. A property test generates prompts from fixtures with
personal columns and needs zero hits to pass the guard.

### Why

Banks and telcos hold data that data protection rules cover. In
Vietnam, Decree 13/2023/ND-CP set the rules from July 2023. The
Personal Data Protection Law (Law 91/2025/QH15) and Decree
356/2025/ND-CP replaced it from 1 January 2026. CEAP hashes and masks
by default so that the company's own teams can decide. The docs give
no legal advice.

## Part 6: Your data map

`datamap.Build(ctx)` reads stored items only:

| Section | Source |
|---|---|
| Systems | dataset `source` (connector app and host or prefix, or upload) |
| Tables | READY confirmed versions, rows, last ingest, table role, pack |
| Entities | role kinds `person` and `item`, joined through links (33, 31) and matches |
| Completeness | per entity: keys present in each table over the union of keys; fill rate of its fields, from profiles |
| Personal data | `personal` per column, hashed or masked |
| What it can answer | supported templates and their goals and proposals (37); questions (33); missing roles |

The read model is cached on `DATAMAP#<stage>`/`LATEST` with the versions
it read, and rebuilt when any of them changes.

Web: `DataMap.tsx` at `/data-map`, first in the Data menu. The page
opens with a one-line verdict ("3 systems, 14 tables, 2 shared
entities; start with: dormant accounts"). Then come systems as cards,
entities with completeness bars, personal data, and "What your data
can answer" with links to proposals. Pack and match suggestions appear as
cards with Confirm and Reject. Words live in `dataMapWords.ts`.

## Proof data

| Source | Pin | License | Use |
|---|---|---|---|
| Berka, PKDD'99 financial data, 8 files | Internet Archive snapshot 20210508083251 of `sorry.vse.cz/~berka/challenge/pkdd1999/data_berka.zip`, sha256 `affa4477...02ce` | no license stated; published for the PKDD'99 Discovery Challenge | bank pack, personal data, outcomes |
| Loghub 2k samples (16 systems) | `github.com/logpai/loghub` commit `dd61d09` | Loghub license: free for research or academic work, cite the paper, keep the notice | template accuracy, parity |
| Loghub HDFS v1 | Zenodo record 8196385, `HDFS_v1.zip`, 186,645,559 bytes | CC BY 4.0 on the record | batch mode |
| IBM Telco Customer Churn | `github.com/IBM/telco-customer-churn-on-icp4d` commit `d5371f5`, `data/Telco-Customer-Churn.csv`, 7,043 rows, sha256 `16320c9c...5e91` | Apache 2.0 (repository) | telco pack, churn refusal |
| Febrl 4 (synthetic people) | `github.com/J535D165/recordlinkage` commit `b93d976`, `dataset4a.csv`, `dataset4b.csv`, 5,000 rows each | BSD-3-Clause (package); data generated by Febrl | matching precision and recall |

Berka files are `;`-separated inside a zip, with dates as `YYMMDD`
numbers. `csv-url-connector` gains three optional settings: `entry` (a
file inside a zip), `delimiter`, and `dates` (columns to rewrite from a
pattern to ISO dates). It still uploads comma CSV.

## Files

New files this milestone owns:

- `apps/log-connector/app.yaml`, `apps/log-connector/masks.json`
- `services/cmd/app-log-connector/main.go`
- `services/internal/appkit/logconn/` (`logconn.go`, `drain.go`, `formats.go`, tests)
- `jobs/glue/logs.py`, `jobs/src/ceap_jobs/logmine/`
- `packs/embed.go`, `packs/{general,shop,bank,telco}/pack.yaml`, `packs/*/outcomes/*.sql`
- `services/internal/packs/` (`pack.go`, `suggest.go`, `outcomes.go`, tests)
- `services/internal/match/`, `jobs/glue/match.py`, `jobs/src/ceap_jobs/match/`
- `services/internal/personal/`, `jobs/src/ceap_jobs/personal/`
- `services/internal/llm/guard.go`
- `services/internal/datamap/`
- `services/internal/api/datamap.go`, `packs.go`, `matches.go`
- `web/src/pages/DataMap.tsx`, `DataMap.test.tsx`, `dataMapWords.ts`
- `infra/lib/match-job.ts`, `infra/lib/app-batch-job.ts`
- `fixtures/m39/` (telco sessions and network events, small and synthetic)
- `docs/15-company-data-map.md`

Existing files this milestone edits:

- `services/internal/business/roles.go`, `rfm.go`, `relation_facts.go`, `floor.go`, `drill.go`, `wording.go`, `group.go`
- `services/internal/home/family.go`, `quality.go`, `actions.go`
- `services/internal/dataset/dataset.go`, `propose.go`, `facts.go`
- `services/internal/app/connector.go`, `work.go`, manifest checks
- `services/internal/appkit/csvurl/csvurl.go`
- `jobs/glue/profile.py`, `jobs/src/ceap_jobs/profile/`, `jobs/src/ceap_jobs/ingest/job.py`
- `api/openapi.yaml`, `services/internal/api/server.go`, generated code (`services/internal/api/gen`, `services/internal/mcp/tools_gen.go`, web api types)
- `infra/lib/control-stack.ts`, `api-access.ts`, `app-stack.ts`, `ingest-jobs.ts`, `lake-grants.ts`
- `web/src/App.tsx`, `web/src/components/Layout.tsx`
- `docs/02-hld.md`, `04-implementation-plan.md`, `05-entities.md`, `06-gui-guide.md`, `08-app-store.md`, `12-real-data.md`, `README.md`

### Overlap with milestone 37

| File | Milestone 37 edit (from its design) | Rule for 39 |
|---|---|---|
| `api/openapi.yaml`, `services/internal/api/server.go`, generated code | brief, claims, proposals routes | rebase on 37, add own paths, run `make generate`; never hand-merge generated files |
| `infra/lib/control-stack.ts`, `api-access.ts` | routes and IAM | add own rows below 37's |
| `web/src/App.tsx`, `Layout.tsx` | Brief and Proposals in the family menu | add Data map to the Data menu only |
| column role tags | confirmed definitions update roles | keep `Role`; add `Kind` and `Pack` as optional fields |
| `services/internal/brief/goals.go` | data-only goals | no edit unless the hook in Part 3 is missing |
| docs 02, 04, 06, 12, README | its own sections | own sections only |

## Testing

- Go: Drain on fixed lines, stable ids, format detection, `handoff`
  threshold; pack load and validate errors; suggest scores; shop pack
  gives the same tags as today on Olist; kinds in every reader;
  template render and missing roles; detectors per kind (Luhn, IBAN,
  birth number); guard blocks a seeded value; match bands and decision;
  data map numbers from fixtures.
- Property: a released pack never changes; no personal value passes the
  guard; a confirmed match never joins below its threshold; the same
  input gives the same template ids in Go and Python.
- Python: `logmine` parity, batch matching and `other` share; match job
  precision and recall on Febrl 4; hashed shadow columns equal across
  two tables.
- Web: data map sections, pack and match confirm, links to proposals.
- Dev: Berka, Loghub and telco loads; numbers in `docs/12-real-data.md`;
  a no-context review of the data map.
