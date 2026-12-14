# Design Document: Real multi-table data

## Overview

Five Olist files come into CEAP as five datasets through the
csv-url-connector app, each pinned to one commit of Olist's public repository. The
normal ingest, profile, schema proposal and checks run on each. A person
confirms each schema. Read-only Athena queries then measure how the
tables join. Milestone 31's combined program runs on them as a follow-up.

## Architecture

```mermaid
flowchart LR
  SRC[Olist repository<br/>raw.githubusercontent.com<br/>pinned commit] --> CONN[csv-url-connector<br/>one run per file]
  CONN --> ING[ingest job<br/>quoted line breaks read]
  ING --> DS1[(olist_orders_full)]
  ING --> DS2[(olist_customers)]
  ING --> DS3[(olist_order_reviews)]
  ING --> DS4[(olist_order_items)]
  ING --> DS5[(olist_products)]
  DS1 --> PROF[profile, proposal,<br/>checks, insights]
  PROF --> CONF[person confirms<br/>key, time, PII, meanings]
  CONF --> ATH[Athena, read-only:<br/>key overlaps]
  ATH --> DOC[docs/12-real-data.md]
  CONF -.follow-up.-> PROG[combined program<br/>from milestone 31]
```

## Source

- Dataset: Brazilian E-Commerce Public Dataset by Olist, published on
  Kaggle under CC BY-NC-SA 4.0.
- Kaggle needs a sign-in, so the connector reads the same CSV files from
  Olist's own GitHub repository `olist/work-at-olist-data`, pinned to one
  commit. The row counts and headers match the published description
  (see doc 12). A third-party mirror was tried first and dropped: its
  reviews file had been saved again with dates in another format.

## Tables and keys

| CEAP dataset | Entity key | Time column | Joins on |
|---|---|---|---|
| `olist_orders_full` | `order_id` | `order_purchase_timestamp` | `customer_id`, `order_id` |
| `olist_customers` | `customer_id` | none | `customer_id` |
| `olist_order_reviews` | `review_id`, `order_id` | `review_creation_date` | `order_id` |
| `olist_order_items` | `order_id`, `order_item_id` | `shipping_limit_date` | `order_id`, `product_id` |
| `olist_products` | `product_id` | none | `product_id` |

`review_id` repeats across orders in the source, so the reviews key is
the pair. Customers and products carry no date. The schema confirm used
to need a time column on every table; a table with no timestamp or date
column may now be confirmed without one. A table that has one must still
name a time column. `olist_orders` already held a 2,000-row fixture with
another schema, so the full orders file is `olist_orders_full`.

## Ingest change

The ingest job read CSV one line per row, so a review comment with a
line break split into broken rows. It now reads with `multiLine` and
`escape='"'`, which keeps quoted line breaks and doubled quotes. A file
over 512 MB is still read line by line, because `multiLine` makes Spark
read one file in one task, and the 10 million row load (doc 10) must
keep its time.

## Testing

- Unit: a quoted line break and a doubled quote read as one row each; a
  file over the limit is read by line; a table with no timestamp or date
  column confirms without a time column, and one with a date column
  does not.
- Dev: five datasets READY with confirmed schemas; key overlaps from
  Athena; the connectors disabled and the app uninstalled afterwards.

## Combined program on dev

On 2026-12-14 the program in `fixtures/olist` (orders joined to
customers and reviews, delivered orders with no review, `too_recent`
excluded) ran as a dry run (run 01M9T17M1QB7ACGFACGP9QE5WD):

- 646 gaps, 646 eligible. The read-only Athena query with the same
  rules and run day gives 646. Customers has two versions; the run reads
  version 2 only, so rows are not counted twice.
- `datasetsRead`: orders v1, customers v2, reviews v1.
- Relation findings: "768 rows have no matching row in
  olist_order_reviews (matched on order id)"; customers 0 of 99,441
  missing, so no finding shows.

The smoke test deletes its program; dev keeps only the datasets.

## Story guard

The written story for `olist_customers` named "AA" as the most common
state. The guard checked numbers only. It now also requires every
quoted value in the story to be a value in the facts (a column name or
a top value, compared without case and with `_` as a space); otherwise
CEAP drops the story and writes its own from the facts.
