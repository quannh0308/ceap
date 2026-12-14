# Requirements Document

## Introduction

Every program so far runs on one table. Real customer data is spread over
several tables that share keys: orders point at customers, reviews point
at orders, order lines point at products. Milestone 31 lets a program
combine datasets. This milestone brings a real public dataset made of
related tables into CEAP, so the combined path is shown on real data and
not only on fixtures.

The dataset is the Olist Brazilian e-commerce public dataset: about
100,000 real orders from a Brazilian marketplace, 2016 to 2018, with
customers, order lines, products and reviews in separate files.

Out of scope: new ingest formats, joining tables at ingest time, and
any change to the Olist data beyond what CEAP's normal ingest does.

## Glossary

- **Source table:** one file of the public dataset, imported as one CEAP
  dataset.
- **Join key:** a column two source tables share, for example
  `order_id` in orders and reviews.
- **Key overlap:** how many key values of one table have a matching row
  in the other table.

## Requirements

### Requirement 1: Pick a real, open, multi-table dataset

**User Story:** As a person judging CEAP, I want it shown on real data
with several tables, so that I can trust it works on data like mine.

#### Acceptance Criteria

1. THE dataset SHALL be real (not generated), downloadable over https
   without a sign-in, and under a license that allows a non-commercial
   demo with attribution.
2. THE dataset SHALL have at least three tables that share keys, and fit
   CEAP's story (customers, orders, reviews or purchases).
3. THE row counts and columns of the downloaded files SHALL match the
   published dataset description.

### Requirement 2: Import each table through the normal path

**User Story:** As a data owner, I want each of my tables to arrive the
same way a single file does, so that nothing special is needed for
related data.

#### Acceptance Criteria

1. EACH source table SHALL become its own CEAP dataset through the
   csv-url-connector app or an upload, and reach READY.
2. EACH dataset SHALL have a confirmed schema: entity key, time column,
   PII columns, column meanings and a row noun.
3. THE ingest SHALL read quoted fields that hold line breaks or doubled
   quotes, as real exported CSV files often do (Olist review comments).
4. NO downloaded data SHALL be committed to the repository.

### Requirement 3: Measure how the tables fit together

**User Story:** As a data owner, I want to see how well my tables join,
so that I know what a combined program can reach.

#### Acceptance Criteria

1. THE System SHALL show insights and data health for each dataset.
2. THE key overlaps SHALL be measured with read-only queries on the
   loaded tables: orders with a customer row, orders with a review,
   order lines with a product row.
3. THE source, license, attribution, table sizes and key overlaps SHALL
   be written in `docs/12-real-data.md` and linked from the README.

### Requirement 4: One combined program on the real tables

**User Story:** As a person judging CEAP, I want one program that needs
two tables to run on this data, so that I see the combined path work.

#### Acceptance Criteria

1. ONE combined program from milestone 31 (for example a review request
   that reads orders and customers) SHALL run as a dry run on the Olist
   datasets, and its preview SHALL count gaps across the joined tables.
2. THE dev stage SHALL be left with no programs, schedules or app
   installs from this milestone, apart from the datasets.
