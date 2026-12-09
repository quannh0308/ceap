WITH products AS (
  SELECT
    {{subject}} AS subject,
    max(trim(description)) AS description,
    max(invoice_date) AS last_sold
  FROM {{dataset}}
  GROUP BY {{subject}}
)
SELECT
  subject,
  'description' AS field,
  'the description is missing or blank' AS detail,
  last_sold < date_add('day', -365, date '{{run_day}}') AS discontinued
FROM products
WHERE description IS NULL OR description = ''
