SELECT
  concat_ws('-', CAST(step AS STRING), name_orig, CAST(CAST(round(amount * 100) AS BIGINT) AS STRING)) AS subject,
  'fraud_decision' AS field,
  'the payment has no fraud decision yet' AS detail
FROM {{dataset}}
WHERE type IN ('TRANSFER', 'CASH_OUT')
  AND to_date(timestamp '2026-01-01 00:00:00' + make_interval(0, 0, 0, 0, CAST(step AS INT), 0, 0)) = date '{{run_day}}'
  AND concat_ws('-', CAST(step AS STRING), name_orig, CAST(CAST(round(amount * 100) AS BIGINT) AS STRING))
    NOT IN (SELECT subject FROM {{online_decisions}})
