SELECT
  sha2(concat_ws('|', CAST(step AS STRING), name_orig, CAST(amount AS STRING)), 256) AS subject,
  'fraud_decision' AS field,
  'the payment has no fraud decision yet' AS detail
FROM {{dataset}}
WHERE type IN ('TRANSFER', 'CASH_OUT')
