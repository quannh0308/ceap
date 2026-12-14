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
- The written story for customers says the most common state is "AA".
  The language model wrote it; the most common state is SP (41,746
  customers). The counts in the story come from the profile and are
  right.

The next step is one combined program from milestone 31, for example a
review request that reads orders, customers and reviews together.
