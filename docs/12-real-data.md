# Real data with several tables

**Summary:** CEAP runs on the Olist Brazilian e-commerce dataset: about
100,000 real orders from a Brazilian marketplace, 2016 to 2018, split
over five related tables. Each table is its own CEAP dataset on the dev
stage, READY with a confirmed schema. The tables join almost without
loss: every order has its customer, 98.9% of orders have a review, and
every order line has its product. Measured on 2026-12-14.

## Source and license

- **Dataset:** Brazilian E-Commerce Public Dataset by Olist, published on
  [Kaggle](https://www.kaggle.com/datasets/olistbr/brazilian-ecommerce)
  under [CC BY-NC-SA 4.0](https://creativecommons.org/licenses/by-nc-sa/4.0/).
- **Attribution:** "Brazilian E-Commerce Public Dataset by Olist", Olist,
  Kaggle, 2018. CEAP uses it for a non-commercial demo
  and shares nothing derived from it beyond the counts on this page.
- **Files CEAP reads:** Kaggle needs a sign-in, so CEAP reads the same
  CSV files from Olist's own public repository
  [olist/work-at-olist-data](https://github.com/olist/work-at-olist-data/tree/d9e49802f3e92d09ee94ab9ccc5e457f207a8959/datasets),
  pinned to commit `d9e4980`. The row counts and columns match the Kaggle
  description.
- **How it got in:** the `csv-url-connector` app pulled each raw file
  over https into the normal ingest. The connectors were then disabled and
  the app uninstalled. No downloaded data is in this repository.

## Tables

| CEAP dataset | Olist file | Rows | Columns | Entity key | Time column | Personal data |
|---|---|---|---|---|---|---|
| `olist_orders_full` | `olist_orders_dataset.csv` | 99,441 | 8 | `order_id` | `order_purchase_timestamp` | `customer_id` |
| `olist_customers` | `olist_customers_dataset.csv` | 99,441 | 5 | `customer_id` | none | `customer_unique_id`, `customer_zip_code_prefix`, `customer_city` |
| `olist_order_reviews` | `olist_order_reviews_dataset.csv` | 99,224 | 7 | `review_id`, `order_id` | `review_creation_date` | `review_comment_title`, `review_comment_message` |
| `olist_order_items` | `olist_order_items_dataset.csv` | 112,650 | 7 | `order_id`, `order_item_id` | `shipping_limit_date` | none |
| `olist_products` | `olist_products_dataset.csv` | 32,951 | 9 | `product_id` | none | none |

Notes on the confirmed schemas:

- A person confirmed each schema. The language model proposed keys,
  meanings and a row noun; the person corrected its personal data
  choices (for example it marked a product's category as personal data).
- `review_id` repeats across orders (98,410 distinct values in 99,224
  rows), so the reviews key is the pair `review_id`, `order_id`.
- Customers and products have no date column, so they are confirmed
  without a time column.
- 40,968 reviews have a comment. 3,852 comments hold line breaks; the
  ingest reads them as one row each.

## How the tables fit together

Read-only Athena queries on the loaded tables, 2026-12-14:

| Join | Result |
|---|---|
| orders to customers on `customer_id` | 99,441 of 99,441 orders (100%) have a customer row |
| customers to people | 99,441 customer ids belong to 96,096 people (`customer_unique_id`), so a person can have several orders |
| orders to reviews on `order_id` | 98,673 of 99,441 orders (99.2%) have a review; 547 orders have more than one; no review points at a missing order |
| delivered orders without a review | 646 of 96,478 delivered orders: the gaps a review request would ask about |
| orders to order lines on `order_id` | 98,666 of 99,441 orders (99.2%) have at least one line; no line points at a missing order |
| order lines to products on `product_id` | 112,650 of 112,650 lines (100%) have a product row |

## What it showed in CEAP

- The ingest used to read CSV files one line per row, so a review
  comment with a line break split into broken rows. It now reads quoted
  line breaks and doubled quotes in files up to 512 MB.
- The schema confirm used to need a time column on every table, which a
  customer or product table does not have. A table with no timestamp or
  date column may now be confirmed without one.
- Data health ran on every table: 4 findings on orders, 4 on reviews, 3
  on order lines, 9 on products, none on customers. Order lines have
  shipping limit dates up to 2020-04-09, 18 months after the last order.
- The written story for customers once said the most common state is
  "AA"; it is SP (41,746 customers). The number guard on the written story
  checked numbers only. It now also checks every quoted value against
  the facts and falls back to a story CEAP writes from the facts when
  one is missing. The regenerated story names no state and no wrong
  value.

## One combined program on the real tables

A review request over `olist_orders_full`, joined to `olist_customers`
and `olist_order_reviews`, asks about delivered orders with no review.
The spec and SQL are in [fixtures/olist](../fixtures/olist). A dry run
on dev on 2026-12-14 (run `01M9T17M1QB7ACGFACGP9QE5WD`, run day
2026-12-14):

- 646 gaps, all 646 eligible. A read-only Athena query with the same
  rules counted 646 delivered orders with a customer row and no review.
  No delivered order falls inside the 7-day window, because the data
  ends in 2018.
- The run read orders version 1, customers version 2 and reviews
  version 1.
- Relation findings on the orders: "768 rows have no matching row in
  olist_order_reviews (matched on order id)". Every order has its
  customer (0 of 99,441 missing), so no customer finding shows.

The smoke test `TestCombinedProgramOnOlistFindsDeliveredOrdersWithoutAReview`
repeats this run when `CEAP_SMOKE_OLIST=1` and deletes its program
afterwards.

## Questions CEAP asked

On 2026-12-14 `GET /datasets/olist_orders_full/questions` on dev found
the group by itself: no program joins it, so every link comes from key
values that overlap (orders v1, customers v2, reviews v1, order lines
v2, products v2, each read at that version only). The top questions,
each from a mined fact:

| Question CEAP asked | Fact behind it |
|---|---|
| Why do rows with review score 1 take 21.3 days from purchase to delivery, against 10.7 days for score 5? | days between two order dates, averaged per review score across the reviews link |
| Why is the delivered date more than a day before the shipping limit date in 15,902 order lines? | date order across the order lines link (14.4% of 110,196) |
| Why is the estimated delivery date more than a day before the review creation date in 9,016 reviews? | date order across the reviews link (9.1% of 99,224) |
| Why does customer state "SP" hold 42.0% of customers? | concentration in the customers profile (41,746 of 99,441) |
| Who are the 2,997 customer unique ids that appear in more than one customer row, up to 17 times? | repeats of an id column (2,997 of 96,096) |
| What makes the top 30 of 3,095 sellers hold 26.4% of order lines? | top 1% skew of an id column |

The same code, with no dataset names in it, asked different questions
elsewhere: on `online_retail_full` why "United Kingdom" holds 91.9% of
rows and which rows have a quantity of 80,995, 8,149x the average; on a
PaySim sample of 5,000 rows why fraud is 2.5x higher for `CASH_OUT`
(1,060 rows) and why 41.6% of rows end with a balance of 0.0. The smoke
test `TestQuestionsAreMinedFromEachDataset` repeats this with
`CEAP_SMOKE_QUESTIONS` set to the dataset ids.

Since the questions are stored, mining runs once per new version, after
the ingest's anomaly step, and the GET reads the stored item. On dev on
2026-12-14 mining took 22.2 s for the Olist group (5 tables, 8 queries),
9.5 s for `online_retail_full` and 8.3 s for the PaySim sample, run in
parallel; inside a request the Olist group came close to the 29 s gateway
limit. The smoke test then read all three from the store in 1.8 s,
sign-in included. Each question now opens its next step: the two date
contradictions across the Olist order lines and reviews links propose
the check rules
`order_delivered_customer_date >= shipping_limit_date - INTERVAL '1' DAY`
and `order_estimated_delivery_date >= review_creation_date - INTERVAL '1' DAY`,
the days-by-score relation starts `review-request`, the 2,997 repeat
customers start `customer-value`, and the outliers open the Checks tab.

RFM segments need a person, a time and an amount column in one table,
and at least 10 people who come back. On `online_retail_full` the 5,942
customer ids split into the RFM segments Champions 1,359, Loyal 1,294,
New 482, At risk 911 and Dormant 1,467 (429 in no segment); spend is the sum of unit
prices, since the table has no line total. The PaySim sample has 5,000
accounts with one transfer each, so it gets no segments, and the loaded
Olist tables hold no payments.

Against the coordinator's read-only Athena check: 96,096 people, 2,997
repeat buyers and the maximum of 17 orders match. The miner also finds
the 5,127 reviews written over a day before delivery (5.3% of 96,359),
but ranks it below the top 8, because only 2 facts of one kind come first. The sales ranking (top category
`cama_mesa_banho`, 11,115 items), the active-people counts, the 2,857
reviews on undelivered orders, the 547 orders with several reviews and
the 55 reused texts are not among the mined questions.

### Who could review the items that have none

On 2026-12-14 the review-targeting fact found the roles by itself. They
were the `olist_orders_full` key, `order_status` "delivered", order lines
with `product_id`, reviews with `review_score`, and `customer_unique_id`
through `olist_customers`. The fact asked: "Who could review the 162
product id values that have no review yet?" 135 people own 141 of them in
delivered orders with no review, and 9 of these people reviewed another
order before. The list is ranked by how often the product sold, then the
latest `order_delivered_customer_date`, then past reviews.

Against the coordinator's check (144 products, 135 people, 141 products,
12 past reviewers): 135 and 141 match. A pinned Athena query of the 162
products by the statuses of their orders gives 141 delivered, 13 shipped,
6 canceled and 2 processing, so 144 is not one of these cuts; the same
query without the version pin also gives 162, so loaded versions do not
explain it. For past reviewers CEAP counts people with a review on any
order, by `customer_unique_id`: 9. The difference to 144 and 12 is not
explained yet.

The next step, "Ask these people for reviews, in this order", opens the
new program wizard at the review step with a spec that joins the order
lines, reviews and customers, a 30-day cooldown, and gap SQL that ranks
each order by the product's sales and delivery date.

The `review-request` program on `olist_orders` has a champion model,
`response-propensity` v7. It learned from replayed labels: simulated
answers, not real asks. So on 2026-12-14 at 18:35 the prefilled spec
got a `rank:` block with that model. Its batch scores cover 751 orders
of `olist_orders`, and none of them is an order of `olist_orders_full`
(pinned Athena join: 0 matches), so the fact says "the
response-propensity v7 champion has scored none of these people yet, so
the order is by rule". Scores of the new program's own gaps would rank
them once it runs.

### Worded questions and drill-downs

Mining now also words each question with the stage model (Nova Lite on
dev), grounded by Titan-ranked passages from the profile, roles and a
short glossary. On dev on 2026-12-14 the number guard kept, for example:

- Olist: "Why do 51.0% of products have exactly 1 photo?" (mined as: why
  does product photos qty "1" hold 51.0% of `olist_products` rows).
- Olist: "Why are there 15,902 orders where the delivery date to the
  customer is more than a day before the shipping limit date?"
- `online_retail_full`: "Why does quantity '1' account for 27.6% of
  sales in the online_retail_full dataset?"
- Olist: "Why do orders with a review score of 1 take longer to deliver
  than those with a score of 5?"

The wording changes between runs (on the PaySim sample one run kept "Why
do 40.5% of transactions have an original account balance of 0.0 before
the transaction?", the next a vaguer question with the same numbers), so
the GUI always shows the mined sentence under it.

The number guard dropped wordings that lost the question's numbers, for example
"What is the distribution of sales data across different countries?" for
the 91.9% United Kingdom fact; those questions show the mined sentence.
A run before the meaning guard kept a price outlier worded as a
question about quantity. With the meaning guard (2026-12-14, 18:35 and 18:43)
the price outlier keeps its mined sentence on `online_retail_full`; the
quantity outlier became "What is the total quantity of items sold in
transactions with a quantity up to 80995?", which keeps the column but
asks a different thing, so the mined sentence stays under it.

### Column roles and linked tables

Mining on 2026-12-14 tagged 36 Olist columns (33 by rules, 1 by a
Titan embedding, 2 by the model), 8 on `online_retail_full` (6 rules,
2 model) and 11 on the PaySim sample (5 rules, 6 model). The embedding
tagged `review_comment_message` as text (0.75); the model tagged
`review_comment_title` as text and `seller_id` as a person, and on
PaySim `step` as time and the four balance columns as amounts. It also
tagged `description` on `online_retail_full` as an item and `quantity`
as an amount, which a person should correct in the meanings form.

For `olist_orders_full`, Discover found `olist_order_items` (by
`order_id`) and `olist_products` (by `product_id`) with 100% of key
values matching. "Use this link" on `olist_order_items` stored the join
and mined again: the table now shows as confirmed, and the review
targeting fact reads the same 162 products.

A person accepted the proposed drill-down of the quantity question on
`online_retail_full` (rows where `quantity = 1`, by `country`). It ran on
version 1 only: United Kingdom 290,766, France 629, EIRE 501, Germany
454, Netherlands 357, Spain 351, Portugal 197, Cyprus 184. On the
PaySim sample the accepted drill-down of the `CASH_OUT` fraud question
counted 30 rows where `type = 'CASH_OUT' AND is_fraud = 1`, which matches
0.0283 of the 1,060 `CASH_OUT` rows. Four mining
rounds of the three groups cost about $0.01 of Bedrock (estimate from
token counts: about 80 Nova Lite calls and 400 Titan embeddings).

## The data home on the real tables

On 2026-12-14 the deployed API on dev returned these numbers for the
Olist family (`GET /datasets/olist_orders_full/home`, `/products`,
`/customers`, `/actions` and `/status`).

**Summary.** 99,441 orders from Sep 2016 to Oct 2018, 32,951 products
(162 with no review), 96,096 people (2,997 repeat buyers) and 95.0% of
records complete. Since milestone 44a the first line counts the whole
family: 443,707 rows in 5 tables, Oct 2016 to Aug 2018, with 430 rows
dated outside these months.

**Products.** 32,951 rows. The filters count 162 with no review, 177
with a low score, 16,489 with at most 1 photo and 611 incomplete. The
top product, `aca2eb7d00ea1a7b8ebd4e68314663af`, sold 527 units to 430
people. Its orders have 431 distinct `customer_id` values and 430
distinct `customer_unique_id` values, so the page counts people by the
unique id.

**Customers.** 9,412 people ordered in the last 90 days and 27,744 in
the last 180 days, counted back from the newest order. One person made
17 orders. 42.0% of people live in SP. No person can be contacted,
because no table has an email or phone column. Value segments (RFM
segments): Champions 6,670, Loyal 28,119, New 15,226, At risk 22,868,
Dormant 15,571.

**Actions**, ranked by records reached:

| Action | Reach | State |
|---|---|---|
| `campaign-questions` | 93,358 people | blocked: no contact column |
| `campaign-photos` | 46,209 people, 16,489 products | blocked |
| `segment-at_risk` | 22,868 people | suggested |
| `segment-dormant` | 15,571 people | suggested |
| `request-olist_orders_full` | 2,980 orders, 3 columns | suggested |
| `status-columns` | 99,441 orders | running |
| `request-olist_products` | 610 products | suggested |
| `campaign-reviews` | 135 people, 141 products | blocked |

The campaigns are blocked because Olist has no contact column. A replay
run can still test them.

**Status columns.** `status_olist_orders_full` holds 99,441 rows. Next
action: none 95,815, fix the data 2,980, ask for a review 646. The 646
match the combined program above.

The first status and rollup runs failed with HTTP 403. The tables had no
partition, so Spark tasks that wrote no rows tried to delete files, and
S3 Tables refuses that. Both tables are now partitioned by
`bucket(1, key)`.

## The brain on the real tables

On 2026-12-15 a learn run on dev (`POST
/datasets/olist_orders_full/brain/learn`, Glue, 199 seconds) trained one
model per outcome and judged each against the rule baseline on the test
set: the newest 20% of examples by label time. A model becomes the
champion model only when the lower 95% bound of its AUC gap is above 0
and its top-10% gain over the rule is at least 10%. Otherwise the rule
decides with band rates: each band of the rule gets the outcome rate
measured on the training examples.

| Outcome | Examples | Model AUC | Rule AUC | Top-10% gain over the rule | Decides |
|---|---|---|---|---|---|
| Bad review (1 or 2 stars), `low-score-risk` | 98,673 | 0.729 | 0.665 | +2.9% | the rule: days from purchase to delivery, orders not delivered at review time first |
| Written review, `review-writer` | 98,673 | 0.577 | 0.510 | +19% | the model |
| Repeat order in 180 days, `repurchase` | 71,257 | 0.581 | 0.550 | -25% | the rule: most recent buyers first, then most frequent |

The bad-review model ranks better overall, but its top 10% finds only
2.9% more bad reviews than the rule's, under the 10% bar. So the rule
decides, with these band rates on the 78,938 training orders:

| Rule band | Orders | Bad-review rate |
|---|---|---|
| delivered in 1 to 4 days | 6,962 | 7.2% |
| delivered in 4 to 6 days | 6,962 | 7.6% |
| delivered in 6 to 8 days | 6,962 | 8.0% |
| delivered in 8 to 9 days | 6,963 | 7.9% |
| delivered in 9 to 10 days | 6,962 | 9.1% |
| delivered in 10 to 12 days | 6,962 | 9.0% |
| delivered in 12 to 14 days | 6,963 | 9.4% |
| delivered in 14 to 17 days | 6,962 | 9.9% |
| delivered in 17 to 21 days | 6,962 | 11.7% |
| delivered in 21 to 70 days | 6,963 | 15.8% |
| not delivered when reviewed | 9,315 | 59.8% |

The band "not delivered when reviewed" is a training-serving skew. It
uses the delivery state at the review time. An open order has no review
yet, so at prediction time its review time is unknown. Open orders get
the 59.8% of reviewed orders that may differ from them. [How CEAP
learns](13-how-ceap-learns.md) lists it under Known limits.

**After milestone 38.** Version 9 of each model (dev, 14:09Z on
2026-12-15, git `93db8ca`) gave the same decisions. All three models
passed the six label checks. Each now has an isotonic calibration map, and
the promotion bar adds a calibration error of at most 0.05 after
calibration. The review-writer model stays the champion model, with a
top-10% gain over the rule of +20% and a calibration error of 0.017. The
bad-review model is rejected with a gain of 2.8%, and the repeat-order
model is rejected because the low end of its AUC gap is not above 0.
[How CEAP learns](13-how-ceap-learns.md) lists the recipe, the
calibration and the 95% intervals of each version.

Every judged version stores the rule version it was judged against. The
older bad-review champion model (version 2, judged against the earlier
rule) was retired on this learn, so the registry names no champion model
for it.

**What the brain decides.** `watch-late-orders` reaches all 52 open
orders of the last 60 days, each with a 59.8% bad-review rate. That is
the rule band of similar reviewed orders, not a calibrated chance. The
expected outcomes are about 31 bad reviews caught. Product risk covers the 6 products in those open
orders; the top 3 products by units have no open order. The status
column `risk` marks 15,916 of 99,441 orders at or above the top cut
(15.8%); the cut lands on a band edge, so more than 10% tie at it. The
review campaign values people, not orders: the chance a person writes
at least one review over their eligible orders is 44.1% on average over
635 people, so its 135 people give about 58 people who write a review.
The campaign stays blocked until a contact column exists.

## Packs on the repo fixtures (milestone 39a)

On dev on 2026-12-15, the pack suggestion matched every column of each
dataset: shop for Olist (36 of 36 columns) and bank for the PaySim
fixture (11 of 11). With the bank pack confirmed, the PaySim Summary
leads with the fraud fact (2.83% for cash withdrawals against 1.14%
overall) and the Fraud check suggestion. Olist with the default packs
kept the same 3 shop outcomes in the same states (bad-review risk not
used, review writer in use, repeat buyer not used). Online Retail now
counts its 3,000 rows as order lines. Its invoice and date make an
orders table for the brain, and the repeat outcome says it needs 180
days of data while the sample covers 38 (1 Dec 2010 to 7 Jan 2011). The bank fixture's numbers are
in [Company data](15-company-data.md). The PaySim fixture and the bank
fixture are generated by the repo with seed 42 (`build_paysim_rows` and
`jobs/src/ceap_jobs/data/bank.py`), so no downloaded data is in the
repository.

## The pipeline on the real tables (milestone 40a)

Read on dev on 2026-12-15 from `GET /families/olist_orders_full/pipeline`
and `GET /families/paysim/pipeline`, version `28f2ef9` and later.

| Step | Olist (5 tables) | PaySim (bank pack) |
|---|---|---|
| 0 Problem framing | done: 2 goals in the brief, 4 outcomes | done: 1 goal |
| 1 Ingest and parse | done: 5 tables READY, 443,707 rows | done: 1 table, 5,000 rows |
| 2 EDA | done: 36 columns profiled, 20 Data health findings, 95% of records complete | done: 11 columns, 1 finding, 100% complete |
| 3 Clean and resolve | attention: 19 quality issues; the largest is 2,965 orders with no delivered customer date | attention: 1 issue, 5 unusual rows |
| 4 Insights | done: 8 facts mined | done: 3 facts, 1 question the data can answer |
| 5 Label and features | done: 4 outcomes with labels, 13 features, 4 of 4 passed every label check | done: fraud goes to the Fraud check app; dormant account refused (cannot test fairly) |
| 6 Baseline vs model | done: 2 models beat the rule, the rule decides 2 outcomes | done, as step 5 |
| 7 Decision policy | attention: 10 actions ranked, 2 running, 2 blocked by the missing contact column | not run: 2 actions ranked |
| Loop 2 | monitor, shadow and gap analysis not run; weekly relearn done (15 Dec); 2 models passed the champion bar | not run |

**A pin, clicked back to its SQL.** The "443,707 rows" count is a
`derived` pin over 5 `sql` pins, one per table. The pin for
`olist_orders_full` holds `SELECT count(*) FROM (SELECT * FROM
"ds_olist_orders_full" WHERE _dataset_version = 1) a`, snapshot
`5133812957082448255` (the same snapshot the review-writer recipe names),
Athena query `baa9f718-…`, result 99,441. **Run again** ran it as `... FROM
"ds_olist_orders_full" FOR VERSION AS OF 5133812957082448255 WHERE ...`,
scanned 222 bytes, and answered `same: true` in 2.1 s. The first pipeline
read counts each table once (11.5 s on Olist); later reads take 0.9 s.

**Lineage of review-writer v12 (champion).** 5 source tables at version 1
with their snapshots, 13 features from the recipe, the model, and the
action "Review campaign for products with none" (running).

**S3 Tables expired snapshots.** Before 40a every dataset table had
`icebergSnapshotManagement` on with `maxSnapshotAgeHours` 120, so a
snapshot that a recipe or a pin named would have gone after 5 days. On
2026-12-15 every table in `ceap-dev-tables` was set to `disabled`, and the
ingest workflow now does this for each dataset table it loads.

## Memos, reports, portfolio and audit trail (milestone 40d)

Read on dev on 2026-12-15 from `POST /memos`, `GET /models`, `GET /audit`
and the audit bucket, version `b573bca` and later.

**The memo for "Fewer bad reviews".** The watch on late orders reaches 52
open orders. They all fall in the rule band "not delivered when reviewed":
5,572 of 9,315 reviewed orders in that band got a 1 or 2 star review
(59.8%). CEAP expects about 31 bad reviews, range 24 to 38, a 95%
predictive interval (10,000 draws, seed 7). A Wilson interval on the rate
alone would say 30 to 32. The memo says the count is likely too high:
open orders get the rate of orders reviewed before delivery. The memo
holds 10 pins; its interval is 3 `derived` pins over the order count and
the chance. With `{label:<n>}` tokens for names that hold digits, Nova
Lite worded the problem and the summary with no digit (version 4); before
that it copied "1 or 2 star" and CEAP kept its own text.

**The portfolio.** `GET /models` returns 5 rows in 0.7 s:

| Model | Verdict | At stake (40d build; fix round below) |
|---|---|---|
| low-score-risk | The rule decides: the model is 2.8% better, under the 10% bar. | about 3.6 bad reviews spotted early (31.1 over the 60-day window) |
| review-writer | In use: 20.1% better than the rule, but its action is blocked: no contact column | 0: the campaign runs as a test and reaches no one |
| goal-more-good-reviews | Champion: 10.9% better than the rule, and no action uses it yet. | None: no action uses it |
| repurchase | The rule decides, and no action uses it yet. | None: no action uses it |
| response-propensity | Not trusted yet: simulated labels, and version 5 failed the label checks. | Not counted: simulated labels |

Health is "not monitored" on every learned model; response-propensity is
"attention" because its newest version failed a label check (6 negatives
in the train split, 10 needed).

**The audit trail.** `auditcopy` copied 9 older entries (4 proposal
decisions, 2 run approvals, 2 champions, an app install and uninstall;
a second run copied 0). Sharing the memo and accepting "Fewer bad reviews"
wrote 2 new entries with 10 pins each. Each entry has a copy in
`s3://ceap-dev-audit-945304529654/dev/`, locked in governance mode until
2028-01-19 (400 days). An IAM policy simulation on the API role gives
`explicitDeny` for `UpdateItem` and `DeleteItem` on `AUDIT#dev` and
`allowed` for `PutItem`. The two approved live runs of
`olist-review-request` show "Uplift +85.5 points (95% interval +79.0 to
+92.0 points) against the control group"; that program learns from
replayed answers (doc 13, simulated labels).

**Fix round after the no-context review (2026-12-16).** The memo now leads
its expected outcome with "likely too high", gives "if the rate holds:
about 31 in the 52 orders open as of 2018-10-17, range 24 to 38", and a
cautious case at the rate of the band "delivered in 21 to 70 days"
(15.8%). Its period line names the data span and the 60-day open window.
The portfolio's At stake for low-score-risk reads "about 31 bad reviews
spotted early in the 52 orders open now, one 60-day window (about 3.6 a
week)". The watch count's query now counts open orders above the cut,
the same rule the learn run uses, so it can be a `sql` pin. Uplifts of
`olist-review-request` say "simulated answers" on Home, the program page,
the audit trail and their pins.

## Model health on replayed versions (milestone 40b)

**Summary:** on Olist orders replayed as monthly versions, the monitor
flagged real changes in May to August 2018 and the planted shift in SP. It
did not flag the smaller planted shift in RJ. Measured on dev on
2026-12-16 (`HEALTH#<model>@olist_orders_full` items).

How the replay works. Versions 101 to 106 see only the orders, deliveries
and reviews up to the end of March, April, May, June, July and August 2018.
Each version is monitored against the reference of the model learned on
the version before it, then the brain learns on it. Versions 107 and 108 are
the August version with a planted shift of +5 days on the delivery date,
for orders in RJ (107) and SP (108), and keep the version 106 model. The
labels are real; only the arrival of versions is replayed and the shifts
are planted. A last learn on the full tables restored the live models.
The replayed versions keep their health records, and 108 is the highest
data version, so dev still shows the planted SP version as current health,
under its replay banner, until a real load passes version 108.

Each monitored version has 12,275 to 13,876 scoring records (the orders of
its last 60 days), so the noise limit of PSI is 0.001 to 0.04.

| Version | What CEAP flagged on low-score-risk | State |
|---|---|---|
| 102, to Apr 2018 | days since the buyer's last order: PSI 0.237 (noise up to 0.034) | watch |
| 103, to May 2018 | days late: PSI 0.210 (noise 0.0015), KS 0.171; concept drift: AUC 0.692 on 7,444 new labels against 0.780 on the test set, difference −0.111 to −0.066 | watch |
| 104, to Jun 2018 | days late again: PSI 0.244; concept drift again | attention |
| 105, to Jul 2018 | concept drift again (difference −0.102 to −0.043) | attention |
| 106, to Aug 2018 | days late: PSI 0.738, KS 0.343; prediction drift: PSI 0.316 | watch |
| 107, planted RJ | days to delivery: PSI 0.019, KS 0.060, above noise (0.0014) but under the 0.1 limit | healthy |
| 108, planted SP | days to delivery: PSI 0.390 (noise 0.0014), KS 0.253; days late in watch (PSI 0.172) | watch |

What this shows:

- The spec expected no flag on the real months. That was wrong: in May to
  August 2018 the share of Olist orders delivered late moved well beyond
  noise. The monitor shows the change; it does not say why. Bad reviews
  track late delivery, so the low-score-risk model got worse on the new
  labels (concept drift on 3 versions in a row).
- The flag on days since the buyer's last order on version 102 comes from
  the growing history: each month adds buyers whose earlier order is
  older. Only 3.4% of the records have a value.
- A +5 day shift on RJ orders (11.4% of the reference scoring records)
  stays under the default limits. The same shift on SP orders (47.0%) is
  flagged. The
  0.1 and 0.2 limits are a rule of thumb; this is the first measure of what
  they miss on Olist.
- Shadow inference on low-score-risk, where the rule decides: on the
  labels that arrived after each version, the challenger scored AUC 0.561
  to 0.606 and the rule band rate 0.502 to 0.533 (for example version 104:
  0.606, 95% interval 0.571 to 0.645, against 0.515, 0.501 to 0.528, on
  1,846 records). These AUCs are on open orders and are compared only with
  each other.
- Repurchase labels wait 180 days, so the replay gives 1 shadow point (595
  records, 26 repeat orders) and every scoring record still waits for a
  label.
- Training-serving skew, known at training: days to delivery and days late
  differ between the train split and the scoring records (for example days
  late on the model learned on version 105: PSI 0.22, missing 12.0% in
  training and 18.1% when scoring), which doc 13 Known limits names.

Cost, measured from the Glue runs: a monitor run took 202 to 429 seconds
on 2 DPU (404 to 859 DPU-seconds, USD 0.05 to 0.10 at USD 0.44 per
DPU-hour), with the 500 noise draws per feature. With at most 2 runs a day
a family spends at most about USD 6 a month; the USD 5.00 monthly cap stops
it first. The whole replay with its learns used about USD 1.25 of Glue.

The gate on dev, 2026-12-16. Two real loads 21 seconds apart
(`olist_order_items` at 03:33:47Z, `olist_order_reviews` at 03:34:08Z)
started one monitor run (`jr_2f000c1b...`, 03:49:09Z, 15 minutes after the
second load); the gate run of the first load saw the later ready time and
stopped. A `DatasetReady` event at 03:50:32Z started the second run of the
day at 04:05:41Z. A third event at 04:06:35Z started no Glue job: at
04:21:36Z the gate wrote "The monitor skipped olist_order_reviews version 1:
the family already had 2 monitor runs today."

The two gated runs billed 269 and 298 DPU-seconds, but the job booked only
its own run time, about half of that, because Glue also bills its start-up.
The job now adds 90 seconds per run (69 to 80 seconds measured), so the
USD 5.00 cap counts what Glue bills.

## Slice error analysis and the remedy ladder (milestone 40c)

**Summary:** on the planted SP version, slice error analysis names buyer
region = SP as the slice with the most error beyond its base rate, for
both the bad-review and the review-writer model. The weekly relearn ran as
the retrain rung: both champions' gates failed, so no model changed, and
the ladder moved up to a feature fix proposal. Measured on dev on
2026-12-16 (`GAPS#`, `REMEDY#` and audit items; monitor run
`jr_af22865d...`, learn run `jr_19d554ca...`).

Slice error analysis on version 108 (planted: +5 days on delivery for
orders in SP). No version has new labels after its test set, so CEAP used
the test set of the version 106 model, 19,852 examples. It ranked 76 slices
on half A (42 had fewer than 200 examples or 20 positives) and confirmed
on half B, 2,000 draws at 99.5%:

| Model | Top confirmed slice | Examples | Excess log loss on half B | Calibration gap | Error share | Row share |
|---|---|---|---|---|---|---|
| low-score-risk | buyer region = SP | 8,938 (1,003 bad reviews) | 0.474 (0.448 to 0.504) | +0.445 | 66.7% | 45.0% |
| review-writer | buyer region = SP | 8,938 (3,393 writers) | 0.033 (0.021 to 0.046) | +0.125 | 46.1% | 45.0% |
| repurchase | buyer's earlier orders = 1 | 384 (31 repeat orders) | 0.005 (0.000 to 0.043) | +0.035 | 6.3% | 3.2% |

- The planted shift moves SP orders to longer deliveries, so the
  bad-review model gives them a chance 0.445 above their observed rate.
  The next slices on low-score-risk, days late and days to delivery =
  missing (orders not delivered when reviewed), share most of their
  examples with SP; slices of one feature are not independent of another.
- Drift impact puts days from purchase to delivery first: 89.0% of the
  drift impact for low-score-risk (PSI 0.390, weight 54.3%) and 77.4% for
  review-writer.
- goal-more-good-reviews has no test-set rows in the monitor (a goal
  outcome), so only its drift impact is shown.

The weekly relearn as rung 3. CEAP sent the Monday schedule's own event
(`{"learnBrains":"weekly"}`) to the API function at 06:58Z, with
review-writer in Propose mode and goal-more-good-reviews in Auto mode. The
learn run trained each champion outcome on the newest 180 days plus a 30%
replay sample of older examples, and judged it on the newest 20% of the
window:

| Model | Mode | New version | AUC new vs champion | Gain, 95% interval | Bar vs rule | Result |
|---|---|---|---|---|---|---|
| review-writer | propose | 24 | 0.584 vs 0.588 (version 23) | −0.011 to 0.004 | passed (top-10% gain 15%) | gate failed, champion stays |
| goal-more-good-reviews | auto | 14 | 0.720 vs 0.717 (version 13) | −0.006 to 0.013 | passed (top-10% gain 16%) | gate failed, champion stays |

- Both new versions beat the rule but not the champion beyond noise, so
  neither became a proposal or a champion. The run took 287 s (574
  DPU-seconds, about USD 0.07).
- The ladder then picked rung 4 (fix features) for both, because the
  retrain failed its gate. A person accepted it for review-writer through
  the Remedies page (audit entry 07:12:03Z); CEAP changed no model.
- Roll back on goal-more-good-reviews moved the champion from 13 to 12 and
  back to 13, each with `PREV#` and an audit entry.
- low-score-risk and repurchase have no champion, so the same run learned
  them as before (loop 1).
- No rung 0 to 2 ran: those gates need labels after the champion's test
  set, and every live Olist model's test set ends on 2018-08-31, the last
  label in the data.

## What keeps running on Olist

Once a person accepts a proposal, CEAP keeps its pipeline running. On
dev on 2026-12-15 and 2026-12-16, these parts ran on their own:

- **The review campaign runs weekly.** The Olist brief said "Ask weekly
  at most". Accepting "More reviews on products with none" started
  `campaign-reviews`, and its program spec reads `schedule: weekly(MON)
  09:00` and `holdout: 0.10` (a 10% control group). Without the brief it
  would run daily (milestone 37, read from the API at 17:05-17:20Z on
  2026-12-15). Olist has no contact column, so the campaign runs as a
  test and reaches no one.
- **Status columns** give each of the 99,441 orders its next action
  (running, see [The data home on the real tables](#the-data-home-on-the-real-tables)).
- **Each new data version gets a health check**, 15 minutes after its
  last load, at most 2 monitor runs per family a day (see
  [Model health on replayed versions](#model-health-on-replayed-versions-milestone-40b)).
- **The brain relearns every Monday** (see
  [Slice error analysis and the remedy ladder](#slice-error-analysis-and-the-remedy-ladder-milestone-40c)).

## About a billion taxi trips (milestone 43c)

- **Data:** NYC TLC yellow taxi trips, January 2011 to December 2016,
  from the [TLC trip record data](https://www.nyc.gov/site/tlc/about/tlc-trip-record-data.page)
  files ([AWS Open Data registry](https://registry.opendata.aws/nyc-tlc-trip-records-pds/)),
  under the [NYC terms of use](http://www1.nyc.gov/home/terms-of-use.page).
- **How it got in:** one URL source of 72 monthly Parquet files, copied
  server side into the landing bucket in 56 s. Nothing came to the host,
  and no file was repacked: the ingest read the files in four schema groups.
- **Size:** 962,681,221 rows, 19 columns, 12.5 GB in, from 2011 (176,887,259
  rows) to 2016 (131,131,805 rows).
- **What CEAP found:** 128,603 trips with a negative fare and 128,614 with
  a negative total; tips up to 3,950,588.8 and drop-off times from 1900 to
  2253, which are errors in the source; `congestion_surcharge` and
  `airport_fee` are empty before 2017, as the TLC columns started later.
- **Time and cost:** 72 minutes from the import start to the checks, about
  1.8 USD (doc 10, section 7).

## True numbers on four families (milestone 44a)

Every number on the data home now names its table and its denominator,
and the family total adds up its tables. Read on dev on 2026-12-17 from
`GET /datasets/{id}/home` at commit 96bc528.

| Family | First line | Before 44a |
|---|---|---|
| Fin, 8 tables | 1,079,680 rows in 8 tables, Jan 1993 to Dec 1998. Most are transactions (1,056,320 in fin_trans) | 4,500 rows from Jan 1993 to Dec 1997, in 6 linked tables |
| Card, 2 tables | 24,952,800 rows in 2 tables, Jan 1991 to Mar 2020. Most are transactions (24,937,300 in card_history) | 15,500 rows; `card_history` read as 24,937,300 orders |
| PaySim | 6,362,620 transactions | 6,362,620 rows, in 1 table |
| `nyc_yellow` | 962,681,221 taxi rides, Jan 2011 to Dec 2016 | the same count, with "No congestion surcharge 962,681,191 rows (100.0%)" as a gap |

- **Whole families.** A family holds up to 20 tables. Fin reached 8 after
  discovery learned links named `fk_<table>_<column>`: `fin_loan` links
  through `fk_account_account_id` to `fin_account.pk`, and `fin_district`
  through `fin_account.fk_district_district_id`. Opening `fin_loan`
  shows the Fin family and Fin's pack choice.
- **Denominators.** "No bank" reads "782,812 of 1,056,320 transactions in
  fin_trans (74.1%)". "6 of 6,471 standing orders in fin_order" reads
  "under 0.1%", not 0.1%. The three-column request says "at least 782,812",
  because only the per-column counts are known.
- **Not a gap.** `congestion_surcharge` (30 of 962,681,221 rows filled) and
  `airport_fee` (1 row) are "not collected in this data". `errors` in
  `card_history` lists problems, so its 24,466,074 empty values mean none.
  `stolen_at` is filled only where `kind` is "stolen card" (981 rows); CEAP
  proposes "empty means none" and a person confirms it.
- **Load times.** The Summary keeps the time of each step. On `tlc_slice`
  v2 (99,435,446 rows): copy 24 s, load 369 s against an estimate of 1,188
  s, profile 327 s against 1,026 s, checks 135 s, anomaly scan 136 s and
  mining 13 s, about 0.41 USD. Each Glue time equals its `GetJobRun`.

## Meaning from the data (milestone 44b)

The shop pack is no longer a default. Each family reads general and the
pack its own data suggests. Read on dev on 2026-12-18 from `GET
/families/{id}/packs`, `/home`, `/questions`, `/brain` and `/proposals`
after the re-mine.

| Family | Packs it reads | Why | Line 1 |
|---|---|---|---|
| Fin, 8 tables | general, bank@1.1.0 | 20 of 63 columns match the bank pack | Bank data: 1,079,680 rows in 8 tables, Jan 1993 to Dec 1998 |
| Card, 2 tables | general, bank@1.1.0 | 9 of 24 columns match the bank pack, and `is_fraud` reads as its label | Bank data: 24,952,800 rows in 2 tables; most are card payments (24,937,300 in card_history) |
| PaySim | general, bank@1.1.0 | 11 of 12 columns, and `is_fraud` and `is_flagged_fraud` read as its label columns | Payments: 6,362,620 transactions from 6,362,620 sender accounts, 8,213 marked as fraud (0.1%) |
| `nyc_yellow` | general | bank and shop tie at 4 of 19 columns, so both are offered and neither is used | A dataset: 962,681,221 taxi rides |
| Olist, 5 tables | general, shop@1.1.0 | 36 of 36 columns match the shop pack | An online store: 443,707 rows in 5 tables |
| Online Retail | general, shop@1.1.0 | 8 of 8 columns match the shop pack | A dataset: 3,000 invoices |

- **Label columns.** The card family's first action is "Learn which card
  payments are fraud: is_fraud marks 105,740 of 24,937,300 card payments
  (0.42%)". It lists 10 columns as leakage: `scenario_id`, `scenario`,
  `origin`, `split`, `episode` and `is_probe` in `card_history`, and
  `episode`, `kind`, `compromised_at` and `stolen_at` in `card_episodes`.
  PaySim's label is `is_fraud` (8,213 of 6,362,620, 0.13%), with
  `is_flagged_fraud` (16 rows) as the source's own rule flag. Each label
  is also a brain outcome in state "Suggested" and a proposal. Nothing
  learns it until a person accepts it (44c).
- **No shop words on other data.** Fin, card, PaySim and `nyc_yellow`
  show no order, product, review, customer, champion or loyal word in
  their line 1, headline, contents, issues, actions, brain or proposals,
  and no Products or Customers page. "Ask for reviews after delivery"
  appears only on Olist, the one family with a review score and a
  delivery time. Segments on card holders read "339 most active, 453
  regular, 268 new, 408 slowing, 392 inactive".
- **Olist and Online Retail** keep the shop pack through the suggestion,
  the same suggested actions as before and the same brain outcomes.
- **Re-mine.** `POST /families/remine` with `dryRun: true` listed 8
  families mined with the old default packs, with an Athena estimate of
  1.67 USD in all (1.39 USD of it for `nyc_yellow`). The run with
  `dryRun: false` mined each of them once; the last finished at 00:31Z.

## Learn any outcome (milestone 44c)

The brain now learns label columns that are not shop outcomes. Read on
dev on 2026-12-18 from `GET /datasets/{id}/brain` after each gated run.
Every test number below is on the full, unsampled test window.

| Outcome | Rule | Model | Gate | Cost |
|---|---|---|---|---|
| PaySim `is_fraud` (first model, 1,293,523 test rows) | `is_flagged_fraud`: PR-AUC 0.006, recall in the top 0.5% 0.8% | PR-AUC 0.949, recall 96.7%, calibration error 0.00022 on a base rate of 0.329% | passed; accepted, champion with no retrain | 0.027 USD, reserved 0.164 USD, cap 0.50 USD |
| Card `is_fraud` (full run, 4,987,539 test rows) | rank average of amount against the 90-day mean, mcc fraud rate, distinct merchants in a day: PR-AUC 0.014, recall 4.6% | PR-AUC 0.193 (gap 0.173 to 0.185), recall 24.0% (gap 18.7 to 20.2 pts) | failed on calibration only: error 0.00218 against a bar of 0.00073 | 0.63 USD |
| `nyc_yellow` tip of at least 20% on `payment_type = 1` (105,105,959 test rows) | label rate by `pu_location_id`: AUC 0.535 | AUC 0.581 (gap 0.046 to 0.047), top-10% gain 16.4%, calibration error 0.031 | passed; champion | 3.61 USD (features and learn) |
| Fin loan default | | | refused before any spend: "682 loans in fin_loan; status A 203, B 31, C 403, D 45" | 0 |

- **Card is not a champion.** The model beats the rule on both gaps,
  but its chances are off. The fraud share was 0.486% in the calibration
  window (24,248 of 4,987,918) and 0.365% in the test window (18,227 of
  4,987,539). Chances set on the first do not hold on the second, and the
  card page shows these numbers. 44c builds no correction.
- **Scoring in Glue.** PaySim scored all 6,362,620 rows of version 2:
  31,765 carry the alert flag, drift healthy, chance PSI 0. The taxi tip
  model scored all 525,461,703 card-paid trips of version 2 in two G.1X
  steps of 20 workers (265 s features, 407 s score); 2,632,534 carry the
  alert flag. Drift read "watch" (chance PSI 0.038) with a feature flag,
  which started one challenger through the same gate.
- **Olist and Online Retail** give the same numbers through the new
  workflow: low-score-risk 0.721 and 0.665, review-writer 0.5761,
  repurchase 0.5649, goal 0.6934.

## HDFS v1 logs (milestone 39c1)

- **Data:** Loghub HDFS v1, `HDFS_v1.zip` (186,645,559 bytes) from
  [Zenodo record 8196385](https://zenodo.org/records/8196385), CC BY 4.0,
  by the Loghub authors (Zhu et al., "Loghub: A Large Collection of System
  Log Datasets for AI-driven Log Analytics", ISSRE 2023).
- **How it got in:** one URL source with target `logs`; an import of it
  starts a log run. Zenodo answers a HEAD in 1 to 45 s and names no byte
  ranges there, so the copier streamed the file (a ranged GET does get
  206). The unpack step cut `HDFS.log` (1,577,982,906 bytes) into 12 `.gz`
  parts of about 128 MB and skipped the CSV files in the archive. Nothing
  came to the host.
- **Size:** 11,175,629 lines, counted by the unpack step, the number
  Loghub states; 11,175,629 event rows in version 1, `_run = 3`, 16
  columns, from 2008-11-09 20:35:18 to 2008-11-11 11:16:28 UTC.
- **Grouping:** the first committed run mined a stratified sample of
  999,190 lines in about 5 s on the driver into 38 templates; 96 lines (under
  0.001%) matched none. The largest are "Receiving block", "addStoredBlock",
  "PacketResponder" and "Received block of size", about 1.7 million lines
  each. Every IP parameter is a 64-character hash; ingest found no personal
  column.
- **Matching speed (task 2.6):** the parse and mask pass ran at about 4,900
  lines per core-second (12 tasks of about 932,000 lines in 180 to 206 s on
  one G.1X executor); the spec guessed 10,000. The whole job, both Python
  passes, ran 1,057 s on 2 workers, 5,290 lines per worker-second. The
  stage rate `logs.linesPerWorkerSecond` is 4,500.
- **Learn once, then update:** a rerun of run 3 loaded the saved state and
  matched 11,175,554 lines (99.9993%) to its template ids before mining; it
  mined 75 lines in 0.001 s, and the Glue job ran 895 s.
- **New files only:** a run started while the file was in the ledger
  listed it, found no new file and ended in 14 s with no copy and no Glue
  job.
- **Time and cost:** run 3 took 39 minutes from the import to READY; its
  log job ran 1,057 s for 0.26 USD and its ingest 212 s. The rerun of run 3
  cost, from the version's settled costs: log job 0.22, ingest 0.06,
  profile 0.06, checks 0.24 (976 s against 126 s after run 3), anomaly 0.04 and unpack 0.05 USD. Runs 1 and 2 failed on two
  bugs found here (the ingest prefix and a slow Zenodo HEAD), fixed before
  run 3. All runs together cost 1.50 USD of Glue on the dev ledger.
- **Why the second checks took 976 s:** between run 3 and its rerun, the
  version got a proposed entity key, `param_1`. With a key, the checks job
  measures for each failing not-empty check whether CEAP could fill the gap
  from other rows of the same key. Nine columns fail that check on HDFS
  (`host`, `extra` and `param_2` to `param_8`, the template slots a line does
  not use), and each measure groups all 11,175,629 rows by key and value on
  one executor. The first checks had no key and skipped this step. The data
  files were the same 5 files both times, with no delete files.

## About a billion log lines (milestone 39c2)

On dev on 2026-12-17, 9 log runs took 1,005,806,610 HDFS lines into one
append dataset, `hdfs_1b`, version 1: exactly 90 times 11,175,629 rows. Run
1 learned 38 event types. Runs 3 to 9 matched every line with the saved
state before any mining, and every id of run 1 is in run 9. The 9 runs took
from 12:00Z to 20:07Z and cost 20.26 USD of Glue, all log jobs in Glue Flex.

- **Data:** HDFS v1 (above) repeated 90 times. The `logs-repeat` job read
  the zip that the 39c1 URL import had landed, cut `HDFS.log` into 12 parts,
  and wrote copy k with every date moved by k days, 10 copies per batch, as
  `.gz` files in the dev proof bucket. One batch is 120 files, 111,756,290
  lines and 15,779,829,060 bytes uncompressed; it took about 3 minutes and
  about 0.04 USD on 5 Flex workers. Nothing came to the host.
- **How it went in:** one `s3` source with target `logs` on the proof
  prefix. Before run b the repeat job wrote batch b, and an import started
  run b. Each run listed only the new 120 files.
- **What this proves:** throughput, the bookmark and the incremental path.
  Every copy has the same template mix, so it does not prove grouping
  accuracy; the next section covers that.
- **Sizing from the slice:** run 1, the 10% slice, ran on 4 Flex workers at
  the 39c1 rate and measured 8,800 lines per worker-second. For runs 2 to 9
  the dev stage set `logs.linesPerWorkerSecond` 8,800, `logs.targetMinutes`
  10, `glue.targetHours` 0.25 and `glue.maxWorkers` 20, so the log job got 20
  workers and the ingest, profile and checks got more workers too. The dev
  Data jobs limit went from 20 to 60 USD for the proof, by the owner's
  ruling.

| Run | Matched before mining | Lines mined | Mining (s) | Log job workers | Log job (s) | Log job DPU-s | Run (min) | Glue actual (USD) | Rows after |
|---|---|---|---|---|---|---|---|---|---|
| 1 | 0 (0.0000%) | 999,970 | 5.068 | 4 Flex | 3,169 | 12,371 | 96 | 1.53 | 111,756,290 |
| 2 | 111,755,630 (99.9994%) | 660 | 0.008 | 20 Flex | 794 | 14,503 | 40 | 1.73 | 223,512,580 |
| 3 | 111,756,290 (100.0000%) | 0 | 0.000 | 20 Flex | 820 | 15,083 | 38 | 1.82 | 335,268,870 |
| 4 | 111,756,290 (100.0000%) | 0 | 0.000 | 20 Flex | 896 | 15,624 | 47 | 2.29 | 447,025,160 |
| 5 | 111,756,290 (100.0000%) | 0 | 0.000 | 20 Flex | 798 | 14,066 | 48 | 2.38 | 558,781,450 |
| 6 | 111,756,290 (100.0000%) | 0 | 0.000 | 20 Flex | 778 | 13,918 | 49 | 2.55 | 670,537,740 |
| 7 | 111,756,290 (100.0000%) | 0 | 0.000 | 20 Flex | 842 | 15,298 | 52 | 2.79 | 782,294,030 |
| 8 | 111,756,290 (100.0000%) | 0 | 0.000 | 20 Flex | 848 | 15,123 | 59 | 2.83 | 894,050,320 |
| 9 | 111,756,290 (100.0000%) | 0 | 0.000 | 20 Flex | 795 | 14,158 | 53 | 2.36 | 1,005,806,610 |

Every run read 120 new files: 111,756,290 lines and 15,779,829,060 bytes.
"Glue actual" is the settled cost on the version item for the log job,
second pass, unpack, copy, ingest, profile and checks; the anomaly steps of
runs 2 to 9 settled after it was read and are left out (about 0.05 USD each,
estimate). The dev ledger holds the full spend.

- **Rerun of run 5:** from 20:08Z to 20:56Z. The log job matched all
  111,756,290 lines with the saved state (762 s, 13,615 DPU-seconds, Flex).
  The append ingest replaced only `_run = 5`: the table still holds
  1,005,806,610 rows, 111,756,290 of them in run 5. The rerun first set the
  run count to 5; that bug is fixed (a rerun of an older run keeps the
  count), and the dev item was set back to 9.
- **Ids:** run 1 left 660 lines (0.0006%) as `other`. Run 2 matched all but
  those 660 before mining, mined them in 0.008 s and added 7 event types.
  From run 3 on nothing was mined. The table holds 46 template ids: 38 from
  run 1, `other` and the 7 from run 2. Runs 2 to 9 each use the same 45.
- **Time:** the log job ran 778 to 896 s on 20 Flex workers. The run time
  grew from 38 to 59 minutes, because the profile, checks and anomaly steps
  read the whole table, which grows by 112 million rows a run. Step
  Functions saw the end of a Glue run up to about 5 minutes late.
- **Cost:** in runs 2 to 9 the log job took 13,918 to 15,624 DPU-seconds a
  run in Flex at 0.29 USD per DPU hour, 1.12 to 1.26 USD; run 1 on 4 workers
  took 12,371 (1.00 USD). Ingest took 2,140 to 2,504 DPU-seconds a run. The
  checks grew from 437 to 4,310 and the profile from 571 to 2,702.

## Grouping accuracy (milestone 39c2)

- **CI fixture:** `jobs/tests/logmine/fixtures/` holds 630 labelled lines
  written for this repo: 210 JSON lines, 210 RFC 5424 syslog lines and 210
  plain lines, from 21 templates. The job's own steps (format detection,
  masks, `drain3` mining, then matching) put each line in the right group:
  grouping accuracy 1.000. CI fails under 0.95.
- **Published scores:** the Drain row of the benchmark in Zhu et al.,
  "Tools and Benchmarks for Automated Log Parsing" (ICSE-SEIP 2019), as
  [the logparser Drain benchmark](https://github.com/logpai/logparser/tree/main/logparser/Drain#benchmark)
  lists it. The paper's PDF table was not read here. Mean over 16 systems:
  0.865.
- **Opt-in benchmark:** `make log-bench` downloads the 16 Loghub 2,000-line
  samples from [loghub](https://github.com/logpai/loghub) commit
  `dd61d0952749ee7963bde24220d1be5ede023033` into `data/raw/loghub/`
  (ignored, 6.2 MB) and scores the `Content` column of each. The samples are
  for research or academic use only, so only the scores are here. Run on
  2026-12-17:

| System | CEAP | Drain | Difference |
|---|---|---|---|
| HDFS | 0.998 | 0.998 | 0.000 |
| Hadoop | 0.963 | 0.948 | +0.015 |
| Spark | 0.922 | 0.920 | +0.002 |
| Zookeeper | 0.967 | 0.967 | 0.000 |
| BGL | 0.969 | 0.963 | +0.006 |
| HPC | 0.887 | 0.887 | 0.000 |
| Thunderbird | 0.944 | 0.955 | -0.011 |
| Windows | 0.565 | 0.997 | -0.432 |
| Linux | 0.684 | 0.690 | -0.006 |
| Android | 0.733 | 0.911 | -0.178 |
| HealthApp | 0.900 | 0.780 | +0.120 |
| Apache | 1.000 | 1.000 | 0.000 |
| Proxifier | 0.000 | 0.526 | -0.526 |
| OpenSSH | 0.718 | 0.787 | -0.070 |
| OpenStack | 0.298 | 0.733 | -0.434 |
| Mac | 0.687 | 0.786 | -0.099 |
| Mean | 0.765 | 0.865 | -0.101 |

- **Target not met.** The spec asks for each system within 0.02 of Drain
  and a mean of at least 0.85. CEAP meets the 0.02 bar on 9 of 16 systems
  and scores 0.765 on average. The published runs tune the similarity, the
  tree depth and the masks per system; CEAP uses one mask file and one
  setting for every log. Three causes stand out:
  - Proxifier lines start with a host and port that change on every line,
    and the byte counts add words ("403 bytes (1.39 KB) sent"), so each
    host gets its own group.
  - OpenStack puts one or two client addresses first ("10.0.0.1,10.0.0.2"),
    which splits the largest group in two.
  - Windows and Android groups merge lines that the labels keep apart.
  Changing the similarity (0.4 to 0.6) or the depth (4 or 5) moved the mean
  by at most 0.006. A host and port mask moved Proxifier from 0.000 to 0.015
  and was not kept.

## Data story and clean data on dev (milestone 46a)

Each family now has a cube, built on dev on 2026-12-18 by the cube step,
and its Summary opens with the story told from it. Every number below was
also read from the raw table with an Athena query.

| Family | Rows | Cube build | Story, as the Summary tells it |
|---|---|---|---|
| NYC Yellow (`nyc_yellow` v2) | 962,681,221 | 20 workers, about 8 to 15 minutes, 1.2 to 1.3 USD a build | Rides fell 25.9% from 2011 (176,887,259) to 2016 (131,131,805); weekday trips move at 10.5 mph at 9:00 against 25.0 mph at 5:00; 19:00 holds 6.5% of weekday rides; card payments went from 43.1% to 65.7%; fare per mile, a ratio of sums, went from 3.60 USD to 4.34 USD |
| Card (`card_history` v2) | 24,937,300 | 2 workers, under 5 minutes | is_fraud is set on 105,740 transactions (0.4%), most with online transactions (2.3% of 2,897,650); 61.9% of amounts are 10 to 100 |
| Fin (`fin_trans` v2) | 1,056,320 | 2 workers | transactions rose from 28,205 in 1993 to 322,277 in 1998; VYDAJ holds 60.1% of rows, PRIJEM 51.6% of the amount; no rule on the signed balance |
| IBM telco churn (v1) | 7,043 | 2 workers | churn is 42.7% for month-to-month contracts (1,655 of 3,875), 11.3% for one year, 2.8% for two years; 47.7% at tenure 1 to 12; churners hold 139,131 of 456,117 in monthly charges (30.5%) |
| HDFS logs (`hdfs_1b` v1) | 1,005,806,610 | 20 workers, under 5 minutes | "The data repeats: 9 copies of one 10.6-day window", each 111,756,290 lines |

- **Clean rules on taxi.** The rules name 179,819 rows with an impossible
  value or a reversal, and leave 951,396,858 of 962,681,221 rows clean
  (98.8%). The negative fare rule splits in two: 110,923 rows with
  `payment_type` 3 or 4 are reversals, 17,680 have no such code. The
  clean rules leave out 2,690,659 rows in 2011 and 1,550,964 in 2016.
- **Field starts end both taxi data requests.** `store_and_fwd_flag` is
  "not recorded by vendor id 2 before Aug 2014" (303,961,915 of its
  304,030,531 empty rows), and `improvement_surcharge` is "missing from the
  source files for Aug 2014 to Nov 2014" (53,750,360 of 53,750,503) and "a
  charge that starts Jan 2015". The Actions page no longer asks the source
  owner to fill either column.
- **Telco total charges.** All 11 empty `total_charges` rows have
  `tenure = 0`, so the column reads "not set while tenure is 0" and no
  request asks for them.
- **Outliers moved to Quality.** "The largest trip distance in nyc_yellow
  is 134,619,063" and four more extremes show under Extreme values, not in
  What stands out. The stored "Average congestion surcharge 2.0000 for flag
  Y" fact is left out: the column holds 30 values in 962,681,221 rows.
- **Card refunds.** The IBM card data has no refund code, so its
  1,240,477 negative amounts read as errors under the rule; a refund code
  in the source would turn them into reversals.

## Questions CEAP asked on dev (milestone 46b)

On 2026-12-18 the question engine asked its questions of the taxi, telco
and card cubes on dev. Each run read 3 or 4 cube queries for about 0.0002
USD. Every number in every answer is in the answer's numbers, from the
cube SQL the card shows; the key numbers were also read from the raw
tables in Athena.

| Family, role | Top questions and answers | Raw-table check |
|---|---|---|
| NYC Yellow, operator | 1. Did rides change after the fare per mile change in 2012-09? Fare per mile went from 3.50 USD (2012-08) to 4.13 USD (2012-09), +18.1%; rides in the 4 months from 2012-09 were -3.7% against a year earlier, inside the band of -10.2% to +8.4% over the 8 months before: "No change in rides larger than 10.2% found" (estimated from a change). 4. The improvement surcharge starts in 2015-01 (94.4% of rides): rides -9.3%, outside the band of -7.5% to +8.7%, and 11 of the 12 months before moved the same way, so CEAP "cannot separate" it. 9. A peak-hour fee for weekday 16:00 to 19:59: `extra` is above 0 at those hours on weekdays, not at weekends, in 72 of 72 months; "in force the whole range", effect unknown, needs a test; the regulator sets fares, so actionability is 0.3 for an operator | fare per mile 3.4986 and 4.1313 USD on the clean rows; 13,464,997 rides in 2011-01 and every other month as in the cube; the surcharge on 94.4% of 2015-01 rides; in 2016, `extra` above 0 on 95.8% of weekday 16:00 to 19:59 rides and 4.1% of weekend ones |
| IBM telco churn, retention lead | 1. Churn by tenure band: 47.68% at 1 to 12 months (1,037 of 2,175). 2. By contract: month-to-month 42.71% (1,655 of 3,875), one year 11.27%, two year 2.83%. 8. Month-to-month at tenure 1 to 12 holds 1,024 of 1,869 churners (54.8%). 9. A holdout test of an offer to those customers needs a new version: this copy is one snapshot. 10. Churners hold 139,131 of 456,117 in monthly charges, 68,954 of it at tenure 1 to 12 | the same counts and sums from `ds_ibm_telco_churn` |
| Card, risk lead | 1. Fraud by `use_chip`: online 2.31% (66,983 of 2,897,650), swipe 0.18%, chip 0.17%. 3. Fraud by amount band. 4. The month with the highest fraud rate. The 1,240,477 negative amounts (5.0%) are a clean rule of their own on Quality: "likely a refund or reversal, not an error" | the same counts from `ds_card_history`; 1,240,477 negative amounts of 24,937,300 |

What each cannot answer is said plainly, for example "No rider id: CEAP
cannot follow a rider across trips" and "One snapshot with no time column:
CEAP cannot see when a customer left". Gender, age, partner and dependents
are never a segment. Screenshots at 1280 and 390 px show the Actions page
of each family.

The taxi cube now keeps digests on its month rollup only and runs on Glue
Flex: one build took 308 s and 6,179 DPU-seconds, about 0.50 USD, against
2.19 USD before.

## Outside data and the model rung on dev (milestone 46c)

On 2026-12-18 the question engine proposed four outside sources for NYC
Yellow, each because a ranked question needed it. Each was loaded through
`POST /datasets/nyc_yellow/enrichments/{source}` and joined on the cube.
The cube was built again for its new day grain: 387 s, 6,361 DPU-seconds on
Glue Flex, about 0.51 USD.

| Source | Load | Question, before and after | Raw-table check |
|---|---|---|---|
| Central Park weather, GHCN-Daily `USW00094728`, public domain | S3 open bucket import, 16.3 MB, 466,034 rows; the join reads 2011-01-01 to 2016-12-31 | "Do rides and trip speed change on rain and snow days?" went from needs enrichment (rank 2, "The data holds no weather") to ready (rank 1): the weather joins on 2,192 days; on the 156 weekdays with 10 mm of rain or more, rides were -0.2% and trip speed -4.2% against the dry weekdays of the same month; on the 39 weekdays with 25 mm of snow or more, rides were -9.8% and trip speed -2.5% (observed) | daily ride counts from `ds_nyc_yellow` equal the cube's day grain on all 2,192 days; the same rule over those counts and the station table gives 156 days at -0.2% and 39 days at -9.8% |
| TLC zone lookup, City terms of use | URL import, 265 rows | "Which boroughs hold the weekday rides?" went from needs enrichment to ready: Manhattan 90.7%, Queens 5.3%, Unknown 1.9%, Brooklyn 1.8%, N/A 0.2%; slowest by day Manhattan at 10.1 mph. The zone answers name their zones, for example "186 (Penn Station/Madison Sq West, Manhattan) at 8.7 mph" | weekday rides by borough from the raw trips joined to the lookup: Manhattan 624,461,476 of 688,286,527 (90.7%), Queens 36,333,433 (5.3%) |
| TLC zone polygons, City terms of use | read in the api Lambda from `taxi_zones.zip`: 263 zones, 651 pairs that touch, 16.6 s | the guidance test went from needs enrichment to needs a test: of the 105 pairs of the 15 busiest zones, 77 do not touch | zone 186 touches 68, 90, 100, 164 and 234; zone 1 (Newark airport) touches none |
| TLC for-hire trips 2015-01 to 2016-12, City terms of use | URL import of 24 files, 778.6 MB, 195,502,615 rows | "What share of pickups in the busiest zones went to for-hire vehicles?" went from needs enrichment to ready: 195,502,615 for-hire and 277,171,036 yellow pickups; 29.2% of for-hire pickups name no zone; zone 237 16.9%, zone 161 24.5%, zone 236 16.8% | the same counts from `ds_fhv_trips` and `ds_nyc_yellow`, for example zone 161: 3,171,897 for-hire and 9,750,036 yellow pickups |

The need check reads "pu_location_id holds a zone id in 72 of 72 months
(100.0% of rides), so no point-to-zone join is needed", so CEAP proposes
no point-to-zone lookup. The TLC page, read the same day, lists for-hire
files from 2015-01 and high-volume app files from 2019-02, so the for-hire
records overlap 24 of the 72 months. The NYC Open Data export of the zone
polygons was refused by the copier: its ETag changes between the check
and the copy. The TLC zip is static and is used instead.

The model rung asks a question of each model that passed its judge. On NYC
Yellow the taxi tip model ranks card rides by the chance of a tip of 20% of
the fare or more: AUC 0.58 on 105,097,379 held-out rides against 0.53 for
the rule, "use it for ranking only". On PaySim the fraud model scores AUC
1.00 on 1,293,523 held-out transactions against 0.50, on synthetic data.

## Business actions on dev (milestone 46d)

On 2026-12-18 the Actions page of NYC Yellow leads with three business
actions under the operator's goal "more rides per hour". The data request
"Write status columns" now sits below them.

| Rank | Action | Who | Expected effect |
|---|---|---|---|
| 1 | Send "busy here now" guidance by zone and hour to your dispatch system: weekdays 7:00 to 18:59, 15 treated zones, 15 held out | the operator | Effect unknown, needs a test |
| 2 | Ask the regulator to test a peak-hour fee | the regulator | Estimated from a change: the 2012-09 fare per mile rise of 18.1% moved rides by no more than the noise band |
| 3 | Give drivers a where-to-wait list of the zones that hold the weekday rides | the fleet owner | Effect unknown, needs a test |

- **Guidance plan.** The cube's new `place_day` grain holds 1,291,224
  rows whose rides sum to 962,681,221. The 30 busiest zones of the 20
  weeks from 2016-07-11 (holiday weeks left out) pair into 15 pairs. None
  of the 15 is among the 651 pairs of zones that touch. Weekly rides of
  zones 161 and 237 for 2016-06-06 to 2016-07-03 match the raw trips on
  all 8 cells.
- **Power check.** The A/A read on the last 8 weeks gives a minimum
  detectable effect of 4.2% in 4 weeks, under the 5% target, so the test
  may start. Before holiday weeks were left out and the base was the weeks
  right before, the same check refused the test (5.9%, then 9.8%).
- **Replay, not a test.** Pairs picked on 2016-01 to 2016-05 and 2016-06
  read as after: mean per-pair difference -0.5 points, 95% interval -4.0 to
  +3.0, over 15 pairs and 4 weeks. No guidance was sent, so the interval
  holds 0, as it should.
- **Ask check.** "This data has no rider id. CEAP cannot message or follow
  one rider." Telco names each customer by `customer_id` with no contact
  column, so its actions go through Route.
- **Models.** The taxi tip model (AUC 0.58) reads "weak: use for ranking
  only" and "No action uses these scores": its 2,632,534 alerts are the
  top 0.5% of 525,461,703 scored rides and reach nobody. The PaySim fraud
  model (AUC 1.00, synthetic) leads the action "Review the transactions
  the model ranks highest, within the daily alert budget": 1,548 alerts,
  the top 0.5% of 306,921 scored rows.
- **Holidays.** The 59 federal holidays of 2011-2016 load from the law's
  rules. On weekday holidays rides were -22.9% and trip speed +31.7%
  against the other weekdays of the same month; Christmas Day 2012 fell
  most, -52.7%.

## Proof on six families (46.P)

On 2026-12-18 all six families show a story in their own grain and at
least 3 questions on dev. Taxi and telco also show the top 5 questions with
strength labels and one business action each. Every number below was read
again from the raw table in Athena and matched.

| Family | Story, as the Summary tells it | Questions and business actions |
|---|---|---|
| NYC Yellow (`nyc_yellow` v2, trip) | Rides fell 25.9% from 2011 (176,887,259) to 2016 (131,131,805); 19:00 holds 44,594,522 of 688,286,527 weekday rides; the top 15 of 265 zones hold 322,792,943 of them (46.9%) | 17 questions; the top 5 are observed, estimated from a change, observed, observed, observed. Action 1: "Send busy here now guidance by zone and hour to your dispatch system", weekdays 7:00 to 18:59, 15 treated zones, 15 held out |
| IBM telco churn (v1, snapshot) | Churn 42.7% for month-to-month contracts (1,655 of 3,875); 47.7% at tenure 1-12 (1,037 of 2,175); churners hold 139,131 of 456,117 in monthly charges | 10 questions, all observed; 9 ready and 1 that needs a test. Action 1: "Reach the customers in the highest-rate segment with a retention offer", where: the customers at tenure 1-12, 47.68% (1,037 of 2,175) |
| Card (`card_history` v8, transaction) | is_fraud on 105,740 of 24,937,300 rows; online 2.3% of 2,897,650; average amount 51.87 on 23,696,823 clean rows | 4 questions; 3 actions, the first on chip usage Online Transaction, 2.31% |
| Fin (`fin_trans` v2, transaction) | Transactions grew 11.4 times from 1993 (28,205) to 1998 (322,277); VYDAJ holds 634,571 of 1,056,320 rows, PRIJEM 51.6% of the amount | 3 questions: amount band (10,000 to 100,000 holds 70.6% of the amount), type, busiest month (1998-01, 42,940 rows) |
| PaySim (`paysim_full` v7, transaction by hour index) | is_fraud on 8,213 of 6,362,620 rows; TRANSFER 0.77% (4,097 of 532,909); day 0 is the busiest, 571,039 rows | 5 questions, led by the fraud model; day 2 peaks at 4.53% (306 of 6,749) |
| HDFS (`hdfs_1b` v1, log) | "The data repeats: 9 copies of one 10.6-day window" (9 x 111,756,290 = 1,005,806,610 lines); INFO 973,155,240, WARN 32,651,370 | 3 questions: lines by level; template t15 holds 32,058,630 WARN lines (98.2% of all WARN); 13:00 has 5,937,930 WARN of 8,440,380 lines (70.4%) |

What the proof found and fixed:

- **First read after a change.** The engine ran inside the request and
  took over 29 s, so API Gateway returned 503. A stale run now starts in
  the background; the page reads "CEAP is asking the questions of this data
  now" and polls every 5 s. The first read now returns 200 in 1 to 16 s.
- **Where lines.** Telco and card actions said "the segment the answer
  names". Each answer now carries its own where, for example "the contract
  Month-to-month customers at tenure 1-12: 1,024 with churn, 54.8% of all
  with churn".
- **Model name.** `label-paysim_full-is_fraud` now reads "the fraud model".
- **Fin and HDFS.** Each had 1 question. A transaction table with no
  outcome now asks by amount band and by month; a log asks where its rarest
  level gathers, by hour and by template.
- **Wording.** A rate by a Yes or No value keeps its template words: the
  phrasing had read "No online security" as "with online security". The
  amount band answer shows every band, so no phrasing can call a shown
  band the smallest. A phrasing that says a fall twice ("drop by -0.7%")
  keeps the template words. Review titles name their time unit (months,
  days), and growth past ten times reads as times (1100.2 times, not
  109916.2%).
- **Pack line.** PaySim read "6,362,620 transactions from 6,362,620 sender
  accounts": the profile's distinct count is an estimate (6,392,165)
  clamped to the rows, and the raw count is 6,353,307. It now reads "from
  nearly as many sender accounts", and other counts read "about" with 3
  figures.
- **Average amount.** The card story divided the clean sum by every row
  (49.29); it now divides by the clean count (51.87, as the raw table).
- **Score count.** The PaySim score of the full version counted 6,362,714
  rows for 6,362,620: 47 keys (`step`, `name_orig`) name 2 rows each, and
  the features join paired them 4 ways. A key that names two rows now
  scores neither.
- **HDFS schema.** `hdfs_1b` waited for a schema confirm, so its data home
  read 404. It was confirmed with time column `event_time`.

The full card and PaySim data are the current versions again. They were
written by Athena from the stored full versions (card v2, PaySim v2) into
a scratch prefix, registered as sources and imported as card v8 and
PaySim v7 through the normal import, ingest and confirm.

## Telco pack on a dated fixture and the IBM churn table (milestone 39c2)

- **IBM churn table:** IBM Telco Customer Churn, `data/Telco-Customer-Churn.csv`
  from [IBM/telco-customer-churn-on-icp4d](https://github.com/IBM/telco-customer-churn-on-icp4d)
  commit `d5371f5d83a446ad5673cbcca3b814b926491f8a` (Apache 2.0), 7,043 rows,
  imported by a 43 URL source with its sha256 (970,457 bytes). CEAP suggests
  the telco pack ("9 of 21 columns match the telco pack"). With it confirmed,
  churn reads "Cannot test fairly": the table says who left, never when.
  Network complaint needs a network event table.
- **Dated fixture:** `python -m ceap_jobs.data telco` (seed 42) writes 5,000
  subscribers (8% with a churn date), 3 plans, 200,000 sessions over 2025, 40
  cells, 1,273 complaints and 59,572 RFC 5424 network event lines. The CSV
  tables went in by upload; the log went to the proof bucket from the
  `logs-repeat` job, on AWS, and in through a `logs` source and the log job
  (`telco_network`, 59,572 event rows with `j_cell` and `event_type`). With
  the six tables linked to `telco_subscribers` and the telco pack confirmed,
  network complaint reads "Can learn" and churn reads "learned on
  subscribers in milestone 39b".
- **A finding on the IBM table:** the 39a personal data check hashed
  `PhoneService` and `SeniorCitizen`, two Yes or No columns, because their
  names contain "phone" and "citizen". The values are not personal.


## Flows and pictures on dev (milestone 45)

On 2026-12-19 dev draws the flows and the "What CEAP understood" picture
for every proof family from live state. ARNs below are placeholders.

| Family | What CEAP understood | Flows CEAP runs |
|---|---|---|
| NYC Yellow | Taxi rides 2011-2016; Zone and hour summary; 6 statements, 17 questions asked; 5 outside sources; Taxi-tip model (weak) | When new data lands; Imports (typical 29 s); proposed status columns at 0.02 USD a run (estimate) |
| Card | Episodes 1995-2020 and Card payments 1994-2020, linked by card; Type and day summary; Fraud label and Fraud model | First model on settle, last run 21 min, 0.42 USD, waiting for you to accept; When new data lands |
| PaySim | Transactions, 743 hours; Type and hour summary; Fraud label | First model on settle, typical 4 min, 0.05 USD a run; When new data lands, typical 17 min, 0.18 USD a run |
| IBM telco churn | Subscribers, one row each; Segment summary; Churn label, marked AI (not confirmed) | Imports; When new data lands; proposed status columns |
| Fin | 8 tables, such as Accounts 1993-1997 and Transactions 1993-1998; Type and day summary | When new data lands; proposed data request "Ask the source owner to fill 3 columns" |
| HDFS logs (`hdfs_1b`) | Template and hour summary built from 1,005,806,610 rows; 1 finding blocks an answer | Log runs, typical 48 min; When new data lands, 1.36 USD a run |
| Olist shop | | 10 flows: a weekly campaign that waits for approval, a dry run with "Keep to the limits" and "Send the ask" skipped, status columns (typical 2 min, 0.02 USD a run), relearn every Monday 03:00 UTC (typical 5 min), the health check with "Run the automatic repairs" waiting for you, and 3 proposed flows with 3 more in Proposals and Actions |

- **Read-only.** A failed log run read with `includeExecutionData` false
  still gives `DynamoDB.AmazonDynamoDBException` and its cause on the
  failed task. The history also returns the task `parameters`; CEAP reads
  only state names, times and error codes. Quotas on this account:
  `GetExecutionHistory` 20 a second, `ListExecutions` 5 a second,
  `DescribeStateMachine` 20 a second.
- **Speed.** A read within 10 seconds of the last one takes 0.2 to
  0.4 s. A read after that takes, over 12 reads 11 s apart, 0.84 to
  3.4 s for the shop family's 10 flows, median 1.2 s, and 0.8 to 3.3 s
  for taxi, median 1.3 s. The first read after a deploy took 10.8 s.
  The slow reads are the ones that read the family's facts again, once
  a minute. Spec 45 asks for under 1 s at p95, so this is not met yet.
- **Engineer view.** The admin sees each step's machine and states, such
  as `ceap-dev-run: ReadRun, GateGaps, GapJob`, and an AWS console link
  per run, for example
  `arn:aws:states:REGION:ACCOUNT:execution:ceap-dev-ingest:EXAMPLE`.
