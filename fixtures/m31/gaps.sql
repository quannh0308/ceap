SELECT o.order_id AS subject, 'review' AS field, c.customer_id AS detail
FROM {{dataset}} o
JOIN {{dataset:customers}} c ON c.customer_id = o.customer_id
LEFT JOIN {{dataset:reviews}} r ON r.order_id = o.order_id
WHERE o.status = 'delivered'
  AND r.order_id IS NULL
  AND coalesce(c.email, '') <> ''
