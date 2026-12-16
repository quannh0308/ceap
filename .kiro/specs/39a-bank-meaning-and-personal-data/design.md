# Design: Bank meaning and personal data

## Overview

Verdict: task groups 0 to 3 can start now, beside milestone 37. Groups
4 to 6 wait until milestone 37 is on `develop`, because they edit files
that milestone 37 also edits (see "Overlap with milestone 37"). 39a
needs no milestone 37 interface, only its edits to those files.

Five parts. Each reuses an existing path and adds one thing.

| Part | Reuses | Adds | Code |
|---|---|---|---|
| Packs and kinds | role tagger (33), family roles (35) | pack files, the `entity` kind, pack fields on tags, suggest and confirm | `packs/`, `services/internal/understand/packs` |
| Outcomes | brain plan (36), fraud-check program (11) | pack outcomes with a state, shop outcomes only with the shop pack | `services/internal/understand/packs/outcomes.go`, `services/internal/understand/brain/plan.go` |
| Summary | mined facts (33), data home (35) | top facts, "What your data can answer", page hiding | `web/src/pages/data/` |
| Personal data, detect | `PIIColumns`, masked profiles (3) | detectors, normalisers, schema confirm with kind and reason | `services/internal/ingest/personal`, `jobs/src/ceap_jobs/personal` |
| Personal data, enforce | the S3 Tables lake, IAM | a personal table bucket, an ingest-only role, hashed shadow columns, the guard | `infra/lib/personal-grants.ts`, `services/internal/platform/llm/guard.go` |

Contract (task 4): `GET /packs`, `GET/PUT /families/{id}/packs`,
optional `pack`, `packRole` and `reason` on column roles, optional
`personal` (`kind`, `reason`, `normaliser`) on schema columns, and an
`answers` list on the family summary. MCP read tool: `list_packs`.

## Part 1: Packs and kinds

### Tags keep their role

`business.RoleTag.Role` stays the role kind. Every reader that reads it
today (`rfm.go`, `relation_facts.go`, `floor.go`, `drill.go`,
`home/family.go`, milestone 37's `isFlag`) keeps working with no change.
A tag gains three optional fields: `Pack` (`bank@1.0.0`), `PackRole`
(`balance`) and `Reason`. Only words change: `wording.go` and the
prompts read the pack role's description and nouns.

This changes the old spec, which put a new `Kind` field beside `Role`
and changed every reader. Keeping `Role` as the kind gives the same
result with fewer edits, and it keeps milestone 37's reads valid.

The kinds are today's 9 roles, plus `key`, `other` and one new kind,
`entity`. Bank accounts, cards and loans have the kind `entity`.
`home/family.go` reads only `item` as a product, so product readers
skip them. Personal columns keep their kind (a citizen id is `other`)
and get the `personal` field. `rfm.go` and `family.go` skip a column
with `personal` set when they pick the person key or the item key. A
client id that is not personal can still be the person key.

### Pack file

```text
pack: bank
version: 1.0.0
summary: Retail bank clients, accounts, transactions, cards and loans.
roles:
  - name: balance
    kind: amount
    describe: account balance before or after a transaction, in money
    names: [balance, oldbalance, newbalance, so_du]
    values: { type: number }
  - name: fraud_flag
    kind: flag
    describe: 1 when the transaction was fraud
    names: [is_fraud, isfraud, fraud]
    values: { set: ["0", "1"] }
  - name: citizen_id
    kind: other
    personal: citizen_id
    names: [cccd, citizen_id, national_id, birth_number]
tables:
  - name: transactions
    noun: transaction
    needs: [time, amount]
words:
  type: { CASH_OUT: cash withdrawal, CASH_IN: cash deposit, TRANSFER: transfer, PAYMENT: payment, DEBIT: debit }
signals: [account, balance, loan, card, iban, transaction, fraud, step]
outcomes:
  - outcomes/fraud.yaml
  - outcomes/dormant-account.yaml
  - outcomes/cross-sell.yaml
  - outcomes/loan-default.yaml
```

Files: `packs/<name>/pack.yaml` and `packs/<name>/outcomes/*.yaml`,
embedded with `go:embed` in `packs/embed.go`, the way `apps/embed.go`
embeds the catalog. `packs.Load` reads them. `packs.Validate` fails the
build on the four errors in Requirement 1.7. A test hashes each released
version and fails when its bytes change.

| Pack | Pack roles (kind) | Table roles |
|---|---|---|
| general | the 12 kinds, plain words | events, entities, other |
| shop | today's 9 roles and words: product (item), stars (score), order state (status), buyer (person), price (amount) and the others | orders, lines, products, customers, reviews |
| bank | client (person), account (entity), card (entity), loan (entity), transaction id (key), balance (amount), amount (amount), transaction type (category), branch (category), fraud flag (flag), citizen id and birth date code (other, personal) | clients, accounts, transactions, cards, loans |

### Suggest and confirm

`PACKS#<family>`/`LATEST` holds `{packs: ["general@1.0.0",
"bank@1.0.0"], confirmedBy, confirmedAt}`. With no item, a family reads
general and shop.

`packs.Suggest(group)` scores each domain pack by the share of columns
whose names or values match its `signals` and pack roles. It suggests
the top pack when the score is at least 0.3 and at least 0.15 above the
next pack. Shop and bank share `amount` and `price`, so the margin keeps
one shared column from deciding. The test runs on the three loaded
datasets: Olist gives shop, PaySim gives bank, Online Retail gives shop.

`PUT /families/{id}/packs` confirms. Confirm marks the family's tags and
mined questions stale, so the role tagger and mining run again, as a new
confirmed version does today.

## Part 2: Outcomes the data supports

`services/internal/understand/brain/plan.go` changes in two ways:

1. `PlanOutcomes` adds the three shop outcomes only when the shop pack
   is active. A family with no pack list still gets them.
2. It adds each active pack's outcome templates as plan outcomes with
   a new optional field `Via` and the existing `Missing` field. The
   brain job already skips an outcome with `missing` set
   (`learn_one` in `jobs/src/ceap_jobs/brain/job.py`). It also skips
   one with `via` set, so it never trains one it cannot learn.

An outcome template:

```text
name: fraud
entity: transaction
label: The transaction is fraud
needs: [transactions.fraud_flag, transactions.time, transactions.amount]
labelTime: transaction time
learn: { via: app, app: fraud-check }
rule: Amount, largest first
```

`packs.Outcomes(family)` returns each template with its state:

| Template | Needs | State on PaySim | State on the bank fixture |
|---|---|---|---|
| fraud | fraud flag, time, amount on one table | can learn, through the Fraud check app | can learn |
| dormant-account | account, transaction time, at least 2 transactions per account | refused: each account has 1 transaction | learned on accounts in milestone 39b |
| cross-sell | account, card issue date | missing: card table | learned on accounts in milestone 39b |
| loan-default | loan status and date | missing: loan table | refused: loan status is a snapshot at the data end |

Dormant account uses a cutoff date t. Features come from before t. The
label is "no transaction in (t, t + 180 days]". The label time is
t + 180 days. So t must be at least 180 days before the data ends. This
fixes the old spec, which set the label time from the last transaction,
an outcome value.

Fraud does not go through the brain, because the brain learns order
outcomes only. Milestone 37's `brief.CheckLabel` also needs an order
key. The fraud-check program (milestone 11) already trains the
`fraud-risk` model with `rank.label: is_fraud`. So the fraud template
states `learn.via: app`. The data home then adds one action: "Hold
risky cash withdrawals: install Fraud check", with the mined fact as
its reason (`home/actions.go`).

The PaySim fixture holds about 60 fraud rows in 5,000 (3% of TRANSFER
and CASH_OUT). That is under milestone 37's small-sample risk of 500
examples, so the action shows that risk.

## Part 3: The Summary answers first

- `business.PickQuestions` (`mine.go`) ranks a fact that reads a `flag`
  column above concentration facts at equal score.
- The family summary gains `answers`: the outcome templates with their
  state, reason and next step. It also returns the top 3 facts.
- `Summary.tsx` shows a "What stands out" card with the top facts and
  a link to all questions. It also shows a "What your data can answer"
  card. Words live in `canAnswerWords.ts`.
- `DataHomeLayout.tsx` hides Products unless a table has the `item`
  kind, and hides Customers unless a table has the `person` kind.
- `Brain.tsx` lists the plan outcomes as returned, so no shop model
  shows on a bank family.

## Part 4: Personal data, detect

`personal.Detect` (Go, for tests and the API) and
`ceap_jobs.personal.detect` (Python) run the same rules. The ingest
job runs the Python rules on up to 10,000 values per column, because it
is the only job that reads raw values (Part 5).

| Kind | Check | Normaliser v1 |
|---|---|---|
| name | name rules, 1 to 4 letter words, high distinct share | trim, lower case, strip accents, one space |
| phone | E.164, or Vietnam `0` or `+84` with 9 digits | digits only, `0` becomes `84` |
| citizen_id | Vietnamese 12 digits | digits only |
| birth_code | 6-digit YYMMDD, month plus 50 for women; or 10 digits with mod 11 | digits only |
| account_number | IBAN mod-97, or a pack account pattern | upper case, no spaces |
| card_number | 13 to 19 digits with a valid Luhn check | digits only |
| email, ip, birth_date, address | patterns and name rules | lower case, trim |

At least 80% of sampled non-empty values must pass for a value-based
kind. The ingest job writes each finding (column, kind, reason,
normaliser, no values) to the shared table `personal_columns`. The
proposer reads it, fills the existing `PIIColumns` proposal and adds
`personal: {kind, reason, normaliser: "phone@1"}` per column. The
person confirms it in the existing schema confirm.

## Part 5: Personal data, enforce

### Why not Lake Formation column grants

Task 0 tested Lake Formation column grants on dev on 2026-12-15. A
grant that excluded `phone` did not stop the worker, agent or reader
probe roles from reading `phone`. CEAP installs the S3 Tables
integration with IAM access control (`docs/07-install-on-aws.md`,
section 2): `IAM_ALLOWED_PRINCIPALS` holds `ALL` on the
`s3tablescatalog` catalog, so IAM alone decides access and Lake
Formation grants have no effect. Switching the account to Lake
Formation mode is account-wide, so CEAP keeps IAM mode and separates
the data instead.

### Personal bucket

- `data-stack.ts` adds a second table bucket `ceap-<stage>-personal`
  with the namespace `ceap`. Each dataset with personal columns gets a
  table `ds_<id>` there with `(column, kind, normaliser, hash, value,
  _dataset_version)`, one row per distinct value.
- The ingest job gets its own Glue role (`ingest-jobs.ts`). Only that
  role has `s3tables` and Glue catalog rights on the personal bucket
  and its catalog `s3tablescatalog/ceap-<stage>-personal`. Every other
  role, including the shared Glue role, keeps rights on
  `ceap-<stage>-tables` only, so IAM denies them the personal bucket.
- `infra/lib/personal-grants.ts` builds those statements and a CDK
  test proves that no other role's policy names the personal bucket.
- An action that needs a contact value joins on `__h` through a role
  that milestone 39b or later grants. In this milestone no such role
  exists.

### Hash

The ingest job (`jobs/src/ceap_jobs/ingest/job.py`) replaces each
detected personal column with `<column>__h`: HMAC-SHA256, hex, of the
normalised value, with the stage key in Secrets Manager
`ceap/<stage>/personal-key`. In this milestone only the ingest role can
read the key. Milestone 39b grants it to the match job. A key rotation
needs a re-ingest of every family. Low-entropy values such as birth
dates and phones can be guessed by anyone who holds the key, so the key
grant stays this narrow.

### Denial test

`services/smoke/personal_test.go` asks IAM
(`SimulatePrincipalPolicy`) whether the deployed worker, agent, reader
and ingest roles may call `s3tables:GetTableData` and `glue:GetTable`
on a personal table. Worker, agent and reader must get a denial, and
ingest must get an allow.

### Guard

Every model call goes through a Bedrock client that CEAP builds in a
`cmd` main. `llm.NewGuardedClient(awsCfg, detectors)` wraps the client.
It checks `Converse` input (system, messages and tool results) and
`InvokeModel` bodies (Titan embeddings, the `rag-enrich` app) with the
Part 4 detectors. It does not scan for hashes, so it needs no key.

| Caller | Where the client is built |
|---|---|
| role tagger, Titan embeddings, wording | `services/cmd/api/main.go` line 229 |
| drafter | `services/cmd/api/main.go` line 168, `services/cmd/mcp/lambda.go` line 84 |
| agent and its tool results | `services/cmd/mcp/agent.go` line 59 |
| proposer | `services/cmd/proposer/main.go` line 86 |
| `rag-enrich` app | `services/cmd/app-rag-enrich/main.go` line 33 |
| milestone 37 claim reader | the client passed in `services/cmd/api/main.go` |

On a hit the guard returns `llm.ErrPersonal`, records `prompt_blocked`
with the caller and the kind, and the caller takes its no-model path,
as it does today when Bedrock fails. The brief that a person types is
their own input. It can still hold a phone number, so the guard checks
it too. On a hit the claim reader shows "the brief holds personal
data".

The test does not reuse the detectors to make its inputs. It seeds raw
values from the two fixtures. It runs every caller with a fake Bedrock
client that records each input. It passes only with zero substring hits
of any seeded value.

### Why

Banks hold data that data protection rules cover. In Vietnam the
Personal Data Protection Law (Law 91/2025/QH15) and Decree
356/2025/ND-CP are in force since 1 January 2026. They replaced
Decree 13/2023/ND-CP, which set the rules from July 2023. A hashed
value is still personal data. CEAP hashes and denies raw columns by
default so that the company's own teams can decide. The docs give no
legal advice.

## Proof data

| Source | Pin | License | Use |
|---|---|---|---|
| PaySim shaped fixture | `build_paysim_rows` in `jobs/src/ceap_jobs/data/fixtures.py`, seed 42, 5,000 rows | repo-owned, generated | bank pack, fraud, refusals |
| Synthetic bank fixture | new `jobs/src/ceap_jobs/data/bank.py`, seed 42: clients 2,000, accounts 3,000, transactions 60,000, cards 1,200 | repo-owned, generated | personal detection, grants, guard; matching in 39b |
| PaySim, full (optional) | [Kaggle ealaxi/paysim1](https://www.kaggle.com/datasets/ealaxi/paysim1), about 494 MB | CC BY-SA 4.0, synthetic | optional dev run only: Kaggle needs a sign-in, so it is not in CI |
| Olist | as in `docs/12-real-data.md` | CC BY-NC-SA 4.0 | shop regression |

The bank fixture has Vietnamese names with accents, and phones in the
`0` and `+84` forms. It has 12-digit citizen ids, 6-digit birth date
codes and card numbers with valid Luhn checks. Names and phones have a
2% typo rate. It
writes CSV into the ignored `fixtures/` output folder, like the other
fixtures.

## Files

### New files 39a owns

- `packs/embed.go`, `packs/general/pack.yaml`, `packs/shop/pack.yaml`, `packs/bank/pack.yaml`, `packs/bank/outcomes/{fraud,dormant-account,cross-sell,loan-default}.yaml`
- `services/internal/understand/packs/` (`pack.go`, `suggest.go`, `outcomes.go`, tests)
- `services/internal/ingest/personal/` (`detect.go`, `normalise.go`, tests)
- `jobs/src/ceap_jobs/personal/` (`detect.py`, `normalise.py`, `hash.py`), `jobs/tests/personal/`
- `jobs/src/ceap_jobs/data/bank.py`, `jobs/tests/data/test_bank.py`
- `services/internal/platform/llm/guard.go`, `guard_test.go`
- `services/internal/platform/api/packs.go`, `packs_test.go`
- `infra/lib/personal-grants.ts`, `infra/test/personal-grants.test.ts`
- `services/smoke/personal_test.go` (dev denial test), `services/smoke/packs_test.go`
- `web/src/pages/data/CanAnswer.tsx`, `CanAnswer.test.tsx`, `canAnswerWords.ts`, `PackCard.tsx`
- `docs/15-company-data.md` (39b and 39c add their sections)

### Existing files 39a edits that milestone 37 does not edit

- `services/internal/understand/business/roles.go`, `rfm.go`, `wording.go`, `mine.go`
- `services/internal/understand/home/family.go`, `quality.go`
- `services/internal/ingest/dataset/dataset.go`, `propose.go`
- `services/internal/platform/api/insights.go`
- `jobs/glue/profile.py`, `jobs/src/ceap_jobs/profile/`, `jobs/src/ceap_jobs/ingest/job.py`, `jobs/src/ceap_jobs/brain/job.py`
- `services/cmd/proposer/main.go`, `services/cmd/mcp/agent.go`, `services/cmd/mcp/lambda.go`, `services/cmd/app-rag-enrich/main.go`
- `infra/lib/lake-grants.ts`, `ingest-jobs.ts`, `data-stack.ts`
- `web/src/pages/data/Brain.tsx`, `homeWords.ts`

### Overlap with milestone 37

Checked on 2026-12-15 in `/workplace/nqqua/PERSONAL/ceap-m37`: commit
`18ad68c` (not on `develop` yet) plus its open changes, and its design.

| File | Milestone 37 edit | 39a edit | Rule |
|---|---|---|---|
| `services/internal/understand/brain/plan.go` | `Custom`, `WithGoals`, `GoalRule` (in `18ad68c`) | shop outcomes only with the shop pack; pack outcomes with `Via` | 37 first; 39a rebases and keeps `WithGoals` |
| `api/openapi.yaml`, `services/internal/platform/api/server.go`, generated code (`api/gen`, `client/gen`, `mcp/tools_gen.go`, `web/src/api/schema.ts`) | brief, claims, proposals | packs, `personal`, `answers` | 37 first; 39a adds its paths and runs `make generate`; never hand-merge generated files |
| `services/cmd/api/main.go` | brief wiring (open change) | one line: the guarded client | 37 first |
| `services/internal/understand/home/actions.go` | proposal accept (open change) | the Fraud check suggestion | 37 first |
| `web/src/pages/data/Summary.tsx` | "top proposal first" (design, not built) | two cards | 37 first; 39a adds its cards after 37's |
| `web/src/pages/data/DataHomeLayout.tsx` | Brief and Proposals in the family menu (design) | hide Products and Customers | 37 first; 39a changes only the two entries |
| `infra/lib/control-stack.ts`, `api-access.ts` | routes and IAM (design) | packs routes | 37 first; 39a adds rows below |
| docs 02, 04, 06, 12, README | own sections | own sections | 37 first |

39a does not edit `services/internal/understand/brief`. It needs no milestone 37
interface: fraud learns through the existing app path, and the account
outcomes that need `brief.Candidate` and `brief.CheckLabel` move to
milestone 39b. 39a waits only for milestone 37's edits to the shared
files above to be on `develop`.

## Testing

- Go: pack load and validate errors; a released pack's bytes never
  change; suggest scores and margin on the three datasets; shop
  regression on Olist (tags, facts, actions, outcomes equal to a stored
  copy); `entity` and `personal` skipped as product and person keys;
  outcome states; flag facts ranked first; detectors per kind (Luhn,
  IBAN, citizen id, birth date code in both forms); normalisers give
  one form; the guard blocks each seeded kind.
- Python: detectors and normalisers equal to Go on a shared case file
  (`packs/testdata/personal-cases.json`); `__h` equal for two spellings
  of one phone; bank fixture counts and typo rate.
- Infra: only the ingest role names the personal bucket and the key.
- Web: the two Summary cards, hidden pages, the pack card confirm.
- Dev: the IAM denial test per role; PaySim and bank fixture loads;
  Olist regression; numbers in `docs/12-real-data.md`; a no-context
  review of the PaySim Summary.
