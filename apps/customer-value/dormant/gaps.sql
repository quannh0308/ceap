SELECT
  name_orig AS subject,
  'wake_up' AS field,
  to_json(named_struct(
    'reason', concat('no payment in the last 7 days of the data; last one at hour ', CAST(max(CAST(step AS INT)) AS STRING)),
    'tier', 'dormant'
  )) AS detail
FROM {{dataset}}
GROUP BY name_orig
HAVING max(CAST(step AS INT)) < (SELECT max(CAST(step AS INT)) - 168 FROM {{dataset}})
