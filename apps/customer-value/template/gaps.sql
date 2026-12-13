SELECT
  name_orig AS subject,
  'win_back' AS field,
  to_json(named_struct(
    'reason', concat('moved the whole balance of ', format_number(CAST(oldbalance_org AS DOUBLE), 2), ' out in one ', lower(type)),
    'tier', 'at_risk'
  )) AS detail
FROM {{dataset}}
WHERE type IN ('TRANSFER', 'CASH_OUT')
  AND CAST(oldbalance_org AS DOUBLE) > 0
  AND CAST(newbalance_orig AS DOUBLE) = 0
