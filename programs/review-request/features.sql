SELECT
  {{subject}} AS subject,
  order_delivered_customer_date AS event_time,
  CAST(datediff(order_delivered_customer_date, order_purchase_timestamp) AS DOUBLE) AS delay_days,
  CAST(hour(order_purchase_timestamp) AS DOUBLE) AS purchase_hour,
  CAST(dayofweek(order_purchase_timestamp) AS DOUBLE) AS purchase_weekday
FROM {{dataset}}
WHERE order_delivered_customer_date IS NOT NULL
