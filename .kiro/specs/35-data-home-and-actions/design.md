# Design: Data home, products and actions

## Overview

The backend adds one package, `services/internal/understand/home`, two Glue jobs
and seven API operations. The web app replaces the dataset tab set with
a nested menu and six pages. The contract is in `api/openapi.yaml`
(schemas `DataHome`, `DatasetProducts`, `DatasetCustomers`,
`DatasetActions`, `SuggestedAction`, `StatusColumns`).

| Operation | Path | MCP tool |
|---|---|---|
| getDataHome | `GET /datasets/{id}/home` | `data_home` |
| listDatasetProducts | `GET /datasets/{id}/products` | `list_products` |
| getDatasetCustomers | `GET /datasets/{id}/customers` | `dataset_customers` |
| listDatasetActions | `GET /datasets/{id}/actions` | `list_actions` |
| startDatasetAction | `POST /datasets/{id}/actions/{actionId}/start` | none (write) |
| getDatasetStatusColumns | `GET /datasets/{id}/status` | `status_columns` |
| setDatasetStatusColumns | `PUT /datasets/{id}/status` | none (write) |

## Backend

1. **Family** (`home/family.go`): `business.LoadGroup` gives the tables
   and versions. Each table gets a role from its column roles: a line
   table holds an order key and an item key, a products table holds
   the item key as its own key, a reviews table holds a score, a
   customers table holds the person key as its own key, an orders table
   holds the order key, a status and dates. The family name is the
   common prefix of the table names, else the main dataset name.
2. **Home** (`home/home.go`): headline numbers from the profiles and
   the stored rollup; contents from the family tables; at most 2 notes
   from the stored questions; quality issues from the stored checks
   (milestone 25) and the role-column null counts, ranked by rows. An
   issue on a source column (dates, contact) is `fixBy: source`; a
   missing review, answer or photo is `fixBy: customers`; a duplicate or
   contradiction CEAP can flag is `fixBy: ceap`.
3. **Product rollup** (`jobs/glue/rollup.py`): Spark, one row per item
   key over the pinned line table, joined to orders (done status), the
   products table and the reviews table, written to the Iceberg table
   `rollup_<dataset>_product` with the versions read. The rollup state
   item `ROLLUP#<id>`/`PRODUCT` holds the table, versions, row count,
   counts per filter and the build time. It runs after mining when a
   read version changed. Flags: `no_review` (0 reviews), `low_score`
   (average under 3 with 5 reviews or more), `few_photos` (1 photo or
   fewer), `incomplete` (role columns under 80% filled). The API reads a
   page through Athena with `ORDER BY` and `LIMIT/OFFSET` over the
   rollup table.
4. **Customers** (`home/customers.go`): one version-pinned Athena query
   over the family for people, repeat, active 90/180, max orders, top
   region, contactable, and the milestone 33 RFM segments, stored as
   `CUSTOMERS#<id>`/`LATEST` with the versions read.
5. **Actions** (`home/actions.go`): rules turn facts into actions.
   - Review targeting fact, or products with `no_review` buyers:
     `campaign-reviews` (ask review, template `review-request`).
   - Products with few photos and buyers: `campaign-photos`.
   - A questions table or none, with buyers: `campaign-questions`.
   - Each quality issue with `fixBy: source`: `request-<column>`.
   - Always: `status-columns` (`by: ceap`).
   - Each RFM segment with a template: `segment-<name>`.
   Rank by records reached. A campaign with no contact column in the
   family is `blocked: "no contact column"`; replay mode still runs it.
   State comes from the program (running when scheduled), the need
   (done when delivered) and the status setting.
6. **Start** (`home/start.go`): a campaign creates the program from the
   template prefilled by the milestone 33 `next.spec` path, sets
   `schedule: daily` or `weekly`, `holdout: 0.1` unless the template is
   higher, and `cooldown_days: 30`, then syncs the schedule
   (`gap.ProgramScheduler`). The program id is `<action>-<dataset>`, so
   a second start returns the running action. `products` limits the gap
   SQL to those items. A data request calls the milestone 30 request.
7. **Status columns** (`jobs/glue/status.py`, `home/status.go`): the
   setting is `STATUS#<id>`/`SETTING`. The job writes
   `status_<dataset>` (Iceberg, replace per run) with `record_key`,
   `quality_flags`, `segment`, `next_action`, `last_asked_at`,
   `campaign`, `campaign_state`, `written_at`, from the pinned main
   table, the check results, the RFM segment and the run outcomes. It
   runs on turn-on, after each ingest and after each program run.
8. **Infra**: API routes in `infra/lib/control-stack.ts`; the two Glue
   jobs and their step in the ingest state machine and the run state
   machine; IAM to read the family tables and write the two tables.

## Web

- `web/src/pages/data/DataHomeLayout.tsx`: the nested menu (Material 3
  navigation rail with sections) and an `<Outlet>`. Routes:
  `/data/:id` (Summary), `/data/:id/products`, `/data/:id/customers`,
  `/data/:id/quality`, `/data/:id/actions`, `/data/:id/details/tables`,
  `/data/:id/details/columns`, `/data/:id/details/adds`. Old `?tab=`
  links redirect.
- `Summary.tsx` (option A): headline strip, three cards.
- `Products.tsx` (option C): filter chips with counts, search, sort,
  paged table, row checkboxes, bulk "Start campaign for selected".
- `Customers.tsx`: number cards and a segment bar with start buttons.
- `Quality.tsx`: the issues with who fixes them, then the existing
  checks list.
- `Actions.tsx` (option B): ranked list with state chips and a "Why"
  side panel (fact, evidence SQL, records reached, start with cadence).
- `StatusColumns.tsx` under Details: on/off switch, columns, counts,
  sample.
- The existing `DatasetColumns`, `DatasetChecks`, `GroupRoles` and
  `DatasetNeeds` move under Details unchanged. `DatasetQuestions` feeds
  the Summary notes and the Actions "Why" panel.
- The data list (`DataPage.tsx`) groups by family.
- Copy: short labels, one sentence per card at most, no internal terms.

## Testing

- Go: family roles on Olist-shaped and retail-shaped fixtures; home
  numbers from fixture profiles; action rules and ranking; start is
  idempotent and blocked without contact; status setting round trip.
- Python: rollup and status jobs on small Spark fixtures, versions
  pinned (a second version of a table must not double counts).
- Web: each page renders from fixture responses; menu routes; bulk
  select starts one action; 390 px layout has no horizontal scroll.
- e2e on `CEAP_E2E_PORT` 5193-5199: open Olist family, read Summary,
  filter products, start a campaign, see it running.
- Smoke on dev: Olist numbers equal the Athena checks in
  `docs/12-real-data.md` (99,441 orders, 32,951 products, 162 with no
  review, 2,997 repeat buyers).
