SELECT
  {{subject}} AS subject,
  'review_score' AS field,
  'the order has no review' AS detail,
  order_status <> 'delivered' AS not_delivered,
  coalesce(order_delivered_customer_date > date '{{run_day}}' - INTERVAL '7' DAY, TRUE) AS too_recent
FROM {{dataset}}
WHERE review_score IS NULL
