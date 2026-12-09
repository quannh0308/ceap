WITH products AS (
  SELECT
    {{subject}} AS subject,
    max(CASE WHEN description IS NULL OR trim(description) = '' THEN 1 ELSE 0 END) AS has_blank,
    max(invoice_date) AS last_sold
  FROM {{dataset}}
  GROUP BY {{subject}}
)
SELECT
  subject,
  'description' AS field,
  'the description is missing or blank on at least one row' AS detail,
  last_sold < date '{{run_day}}' - INTERVAL '365' DAY AS discontinued
FROM products
WHERE has_blank = 1
