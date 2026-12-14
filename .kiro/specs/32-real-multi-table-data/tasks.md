# Implementation Plan: Real multi-table data

## Tasks

- [x] 1. Pick the dataset
  - [x] 1.1 Olist from Olist's own GitHub repository, pinned to one commit; row counts and headers checked against the published description
  - [x] 1.2 License and attribution recorded (CC BY-NC-SA 4.0 for the dataset)
  - _Requirements: 1.1-1.3_

- [x] 2. Ingest reads real CSV files
  - [x] 2.1 Quoted line breaks and doubled quotes read as one row (`multiLine`, `escape`), files over 512 MB still read by line
  - [x] 2.2 A table with no timestamp or date column may be confirmed without a time column
  - _Requirements: 2.3, 2.2_

- [x] 3. Import the tables on dev
  - [x] 3.1 Five datasets through csv-url-connector: `olist_orders_full`, `olist_customers`, `olist_order_reviews`, `olist_order_items`, `olist_products`
  - [x] 3.2 Each READY with a confirmed schema, meanings and row noun; insights and checks computed
  - _Requirements: 2.1, 2.2, 2.4, 3.1_

- [x] 4. Measure the key overlaps with read-only Athena queries
  - _Requirements: 3.2_

- [x] 5. Source note `docs/12-real-data.md`, linked from the README
  - _Requirements: 3.3_

- [x] 6. One combined program from milestone 31 as a dry run on the Olist datasets
  - [x] 6.1 Review request over orders, customers and reviews: 646 gaps, the count Athena gives (run 01M9T17M1QB7ACGFACGP9QE5WD); smoke test added
  - [x] 6.2 The dataset story falls back when it quotes a value that is not in the facts
  - _Requirements: 4.1_

- [x] 7. Dev left clean: connectors disabled, csv-url-connector uninstalled, no programs or schedules
  - _Requirements: 4.2_
