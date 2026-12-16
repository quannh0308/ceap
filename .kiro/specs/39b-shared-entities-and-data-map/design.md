# Design: Shared entities and the data map

## Overview

Verdict: start after milestones 37 and 39a are on `develop`. 39b edits
one milestone 37 function (`brief.CheckLabel`) and builds on 39a's
kinds, normalisers and hashes.

| Part | Reuses | Adds | Code |
|---|---|---|---|
| Key overlap | Discover query (33), 39a normalisers and hashes | key-typed check, dense range rejection | `services/internal/match/plan.go` |
| Record matching | Glue jobs (31) | blocking, Fellegi-Sunter, bands | `jobs/glue/match.py`, `jobs/src/ceap_jobs/match/` |
| Confirm and join | link confirm (33), joins (31) | match records, crosswalk, `match` join | `services/internal/match`, `business/group.go` |
| Account outcomes | brain (36), label checks (38), label query checks (37) | an account entity and a cutoff date | `jobs/src/ceap_jobs/brain/entities.py`, `brain/plan.go`, `brief/outcome.go` |
| Data map | profiles, links, rollups, proposals | one read model per family and one page | `services/internal/datamap`, `web/src/pages/DataMap.tsx` |

Contract (task 0): `GET /datamap`, `GET /families/{id}/matches`,
`POST /families/{id}/matches/{matchId}/decision`. MCP read tools:
`data_map`, `list_matches`.

## Part 1: Key overlap

`match.Plan(group)` lists table pairs from different systems whose key
columns have the same kind (`person` or `entity`). A column counts as a
key only when its kind is `key`, `person` or `entity`. A dense integer
range is rejected unless the two column names or pack roles agree. A
range is dense when its distinct count equals max minus min plus one,
from the profile. Small sequential ids overlap near 1.0 between any two
tables, so this check stops false matches.

Values are compared after 39a's normaliser, or as their `__h` hash for
personal keys. Both sides must use the same normaliser version. The
overlap count runs with the milestone 33 Discover query. An overlap of
at least 0.5 of the smaller side makes a key match.

## Part 2: Record matching

The Glue job `ceap-<stage>-match` reads both pinned tables. It is the
only raw reader in this milestone: it gets its own Lake Formation
table grant and its own grant on `ceap/<stage>/personal-key`. It
writes only keys, hashes and scores.

1. **Blocking**, two passes joined by OR: postcode AND the first 3
   characters of the surname's soundex code; birth year AND the same
   soundex prefix. The job reports pair completeness on labelled data.
2. **Comparison** per field: Jaro-Winkler on names (`rapidfuzz`),
   exact and one-swap birth date, token similarity on address, last 7
   digits of the normalised phone.
3. **Weights:** Fellegi-Sunter m and u weights fit by EM on the
   comparison vectors, with the prior match rate estimated by EM too.
   Below 1,000 candidate pairs, or when EM does not converge in 50
   rounds, the job uses fixed m and u priors measured on Febrl 4 and
   records `priors: fixed`.
4. **Bands:** at least 0.9 is proposed for confirm; 0.6 to 0.9 is a
   review sample; below 0.6 is dropped.

## Part 3: Confirm and join

`MATCH#<family>`/`M#<id>`: tables, versions, method (`key` or
`record`), fields, counts per band, priors used, 20 sample pairs (keys
and hashed values only), and state `proposed|confirmed|rejected`.
Confirm writes the crosswalk table `match_<id>` (`entity_id`,
`left_key`, `right_key`, `confidence`), pinned to both versions, and a
join of kind `match` in `GROUP#<id>`/`JOINS`. `LoadGroup` joins through
the crosswalk like a confirmed link, and filters `confidence` at the
confirm threshold.

## Part 4: Account outcomes

The brain learns order outcomes only today. Milestone 37's
`brief.CheckLabel` sets the label key only from the order table. 39b
adds an account entity:

- `brain.Plan` gains `Entity *Table` with a new `Name` field (key,
  time, amount, from the bank pack's `account` and `transactions`
  tables). `PlanOutcomes` fills it when the bank pack is active.
  Milestone 39c reuses it for telco subscribers.
- `brief.CheckLabel` sets `Key` from the entity table when the plan
  has one and the candidate's entity matches its `Name`. This is the only
  edit to a milestone 37 file. It is one function, made after milestone
  37 is on `develop`.
- Each account template becomes a `brief.Candidate` (the struct and
  the `DataGoals(..., candidates...)` parameter exist in milestone 37's
  commit `18ad68c`). `Source` is `data`, and `Origin` is
  `pack:bank@1.0.0/dormant-account`.
- `jobs/src/ceap_jobs/brain/entities.py` builds entity examples (accounts here). It
  picks cutoff dates every 30 days, each at least the horizon before
  the data ends. Features come from transactions before t: count and
  sum in 30, 90 and 365 days, days since the last transaction, and the
  last balance. The label is read in (t, t + horizon]. The label time
  is t + horizon. One account at one cutoff is one example. The
  time-based split, the label checks and the leak check of milestone
  38 run as for orders. The `entities` check keeps an account out of
  both the train split and the test set.

| Template | Horizon | Label | Rule baseline |
|---|---|---|---|
| dormant-account | 180 days | no transaction in the window | days since the last transaction, longest first |
| cross-sell | 365 days | the account gets its first card in the window | transactions in the last 90 days, most first |

Loan default stays refused: Berka's loan status is a snapshot at the
data end, the same case as a churn flag with no date. Berka has 682
loans with about 76 in status B or D (from the Berka description, not
measured). That is under milestone 37's small-sample risk of 500
examples, so a dated variant would not pass either.

## Part 5: Your data map

`datamap.BuildFamily(ctx, family)` reads stored items only and caches
the result on `DATAMAP#<family>`/`LATEST` with the versions it read. A
new version in one family rebuilds that family's item only.
`GET /datamap` reads every family's item and composes the page at read
time.

| Section | Source |
|---|---|
| Systems | dataset `source` (connector app and host or prefix, or upload) |
| Tables | READY confirmed versions, rows, last ingest, table role, pack |
| Entities | kinds `person` and `entity`, joined through links (33, 31) and matches |
| Completeness | per entity: keys present in each table over the union of keys; fill rate of its fields, from profiles |
| Personal data | `personal` per column; protected by hash, column denial, or both |
| What it can answer | outcome templates in their state, goals and proposals (37), mined questions (33) |

Web: `DataMap.tsx` at `/data-map`, first in the Data menu. The page
opens with a one-line verdict ("3 systems, 9 tables, 2 shared
entities; start with: dormant accounts"). Then come systems as cards,
entities with completeness bars, personal data, and "What your data can
answer" with links to proposals. Match suggestions appear as cards with
Confirm and Reject. Words live in `dataMapWords.ts`.

## Proof data

| Source | Pin | License | Use |
|---|---|---|---|
| Synthetic bank fixture, three systems | `jobs/src/ceap_jobs/data/bank.py` (39a) with `--systems 3`, seed 42: core ledger, card system, CRM, each with its own client keys, a 2% typo rate, and 10% of CRM clients with no ledger account | repo-owned, generated; true pairs known | matching, completeness, account outcomes |
| Febrl 4 (synthetic people) | [recordlinkage](https://github.com/J535D165/recordlinkage) commit `b93d97641952f8c85106be5794ca93b1f1298fbc`, `dataset4a.csv` (sha256 starts `07c7cb3f`), `dataset4b.csv` (sha256 starts `2eed76c9`), 5,000 rows each; the full sha256 is recorded at load | BSD-3-Clause (package); data generated by Febrl | precision, recall, fixed priors |
| Berka PKDD'99 (optional, dev only) | Internet Archive snapshot `20210508083251` of `sorry.vse.cz/~berka/challenge/pkdd1999/data_berka.zip`, 18,074,591 bytes, sha256 `affa4477572e9d8f2de6beff8a525d37c056d5d8e4a9670dd8c7636208c002ce` | no license stated, so all rights reserved by default | dev only, counts only, never in CI or the repo |

For Berka, `csv-url-connector` gains three optional settings: `entry`
(a file inside a zip), `delimiter`, and `dates` (columns to rewrite
from a pattern to ISO dates). Berka dates are `YYMMDD` with 2-digit
years. The `dates` setting pins the century to 19xx for this source,
and its test covers `931231` as 1993-12-31.

## Files

New: `services/internal/match/` (`plan.go`, `record.go`, tests),
`jobs/glue/match.py`, `jobs/src/ceap_jobs/match/`, `jobs/tests/match/`,
`infra/lib/match-job.ts`, `jobs/src/ceap_jobs/brain/entities.py`,
`jobs/tests/brain/test_entities.py`, `services/internal/datamap/`,
`services/internal/platform/api/datamap.go`, `matches.go`,
`web/src/pages/DataMap.tsx`, `DataMap.test.tsx`, `dataMapWords.ts`.

Edited: `services/internal/understand/business/group.go`, `discover.go`,
`services/internal/understand/brain/plan.go`, `services/internal/understand/brief/outcome.go`
(one function), `services/internal/understand/brief/goals.go` caller wiring (pass
pack candidates), `jobs/src/ceap_jobs/brain/job.py`,
`jobs/src/ceap_jobs/data/bank.py`,
`services/internal/platform/appkit/csvurl/csvurl.go`, `api/openapi.yaml`,
`services/internal/platform/api/server.go` and generated code,
`infra/lib/control-stack.ts`, `api-access.ts`, `personal-grants.ts`,
`web/src/App.tsx`, `web/src/components/Layout.tsx`, docs 02, 05, 06,
12, 15, README.

## Testing

- Go: dense range rejection; key overlap on hashed keys with one
  normaliser version; match bands and decision; a confirmed match never
  joins below its threshold; data map numbers from fixtures; one
  family's rebuild leaves the others unchanged.
- Python: pair completeness, precision and recall on Febrl 4 and the
  bank fixture; fixed priors below 1,000 pairs; account examples never
  read a transaction after t; `dates` century rule.
- Web: data map sections, match confirm, links to proposals.
- Dev: the bank fixture's three systems; account outcomes learned or
  refused; numbers in `docs/12-real-data.md`; a no-context review of
  the data map.
