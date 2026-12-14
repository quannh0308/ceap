# Requirements Document

## Introduction

The dataset page was one long tab set: column lists, checks, roles,
mined questions and data needs, each in its own wording. A reviewer
with a design background could not tell what the data holds, whether
it is good, or what to do next.

After this milestone a dataset opens as a **data home** for its family
(the main table and the tables linked to it). A nested menu leads to
Summary, Products, Customers, Quality, Actions and Details. The Summary
answers three questions on one screen: what the data contains, how good
it is, and what to do. Every page ends in an action a person can start
with one click: a daily or weekly campaign that asks customers for
reviews, questions or photos; a data request to the source owner; or
status columns that CEAP writes on every record.

Mockup: `docs/mockups/data-home.html` (options A, B and C). The build
uses A for Summary, C for Products and B for Actions.

## Glossary

- **Family:** the main dataset and the tables its programs join or its
  confirmed links name (milestones 31 and 33, `LoadGroup`).
- **Suggested action:** a step CEAP proposes from a fact it measured,
  with who it asks (customers, the source owner or CEAP), why, how many
  records, and its state (suggested, running, done, blocked).
- **Campaign:** a scheduled program (daily or weekly) built from a
  template, with a holdout, that hands its list to the connected
  delivery app (milestone 29). CEAP decides; another system sends.
- **Product rollup:** one row per product across the family: units,
  orders, buyers, revenue, reviews, score, buyers with no review,
  photos, completeness and flags.
- **Status columns:** a table CEAP writes per record of the main
  dataset with quality flags, segment, next action, last asked and
  campaign state.

## Requirements

### Requirement 1: Nested menu per family

1. The data list SHALL group datasets by family, one group per main
   dataset, and list unlinked datasets under "Other data".
2. Each family SHALL show Summary, Products, Customers, Quality and
   Actions, then a Details group with Tables and links, Columns and
   checks, and Columns CEAP adds. Each page SHALL have its own URL.
3. Products, Customers and Actions SHALL show a count in the menu.
4. On screens under 900 px the menu SHALL become a section picker at
   the top of the page.

### Requirement 2: Summary on one screen

1. The Summary SHALL show one sentence, at most 4 headline numbers, and
   three cards: What it contains, Data quality, Suggested actions.
2. What it contains SHALL list each family table in plain words with
   its row count, and at most 2 mined facts.
3. Data quality SHALL show completeness and at most 5 issues with count,
   share and who can fix each one (source, customers or CEAP).
4. Suggested actions SHALL show the top 3 actions with a start button.
5. Every number SHALL come from a stored profile, a version-pinned query
   or a stored rollup. The Summary SHALL fit in 900 px at 1280 px width.

### Requirement 3: Products page

1. CEAP SHALL build the product rollup for any family with an item key
   in a line table, by a job after mining, pinned to the versions read.
2. The page SHALL sort by units, revenue, reviews, score, buyers with
   no review or completeness, filter by no review, low score, few photos
   or incomplete, and search by product or category.
3. Each row SHALL show its flags and its next action. A person SHALL be
   able to select products and start a campaign for them.
4. A family without an item key SHALL show why there is no rollup.

### Requirement 4: Customers page

1. The page SHALL show people, repeat buyers, active in 90 and 180
   days, the most orders by one person, the top region, and people with
   a contact value.
2. It SHALL show the value segments (champions, loyal, new, at risk,
   dormant) with a start action each.
3. It SHALL show no personal values, only counts and shares.

### Requirement 5: Actions

1. CEAP SHALL derive actions from the mined questions, the quality
   issues and the rollup, rank them by records reached, and explain
   each with the fact and its evidence.
2. A campaign action SHALL create a program from the matching template
   with a daily or weekly schedule, a holdout of at least 10% and a
   cooldown, and SHALL show `blocked` with the reason when the family
   has no contact column.
3. A data request action SHALL open the milestone 30 request to the
   source owner with the affected column and count.
4. Starting an action twice SHALL return the running action, not a
   second program.
5. The Actions page SHALL list all actions ranked, with a "Why" panel.

### Requirement 6: Status columns

1. When turned on, CEAP SHALL write a status table for the main dataset
   with one row per record: key, quality flags, segment, next action,
   last asked, campaign and campaign state, and the time written.
2. CEAP SHALL write it on turn-on, after each ingest and after each
   program run, pinned to the versions read.
3. The page SHALL show the table name, the columns with a description,
   counts per next action and a 20-row sample.

### Requirement 7: Proof

1. Olist on dev SHALL show the real numbers in the Summary, Products,
   Customers and Actions pages, matching an Athena check.
2. Online retail and PaySim SHALL get their own pages; Products shows
   why there is no rollup where there is no item key.
3. A no-context reviewer SHALL say what the data contains, whether it
   is good, and what to do next within one minute on the Summary.
