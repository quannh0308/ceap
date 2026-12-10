WITH products AS (
  SELECT
    {{subject}} AS subject,
    max(CASE WHEN description IS NULL OR trim(description) = '' THEN 1 ELSE 0 END) AS has_blank,
    max(invoice_date) AS last_sold
  FROM {{dataset}}
  GROUP BY {{subject}}
),
horizon AS (
  SELECT max(last_sold) AS latest_sale FROM products
)
SELECT
  p.subject,
  'description' AS field,
  'the description is missing or blank on at least one row' AS detail,
  p.last_sold < h.latest_sale - INTERVAL '365' DAY AS discontinued
FROM products p
CROSS JOIN horizon h
WHERE p.has_blank = 1
