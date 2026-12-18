SELECT
  entity_key,
  label_time,
  CAST(amount AS DOUBLE) AS avg_amount,
  CAST(oldbalance_org AS DOUBLE) AS avg_old_balance_orig,
  CAST(newbalance_orig AS DOUBLE) AS avg_new_balance_orig,
  CAST(oldbalance_dest AS DOUBLE) AS avg_old_balance_dest,
  CAST(newbalance_dest AS DOUBLE) AS avg_new_balance_dest,
  CASE WHEN type = 'TRANSFER' THEN 1.0 ELSE 0.0 END AS avg_is_transfer,
  CASE WHEN type = 'CASH_OUT' THEN 1.0 ELSE 0.0 END AS avg_is_cash_out
FROM {{dataset}}
