SELECT
  o.order_id AS subject,
  'review_score' AS field,
  'the delivered order has no review' AS detail,
  coalesce(o.order_delivered_customer_date > date '{{run_day}}' - INTERVAL '7' DAY, TRUE) AS too_recent
FROM {{dataset}} o
JOIN {{dataset:customers}} c ON c.customer_id = o.customer_id
LEFT JOIN {{dataset:reviews}} r ON r.order_id = o.order_id
WHERE o.order_status = 'delivered'
  AND r.order_id IS NULL
