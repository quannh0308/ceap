SELECT
  {{subject}} AS subject,
  customer_id,
  order_status,
  order_purchase_timestamp AS event_time,
  order_delivered_customer_date,
  review_score
FROM {{dataset}}
