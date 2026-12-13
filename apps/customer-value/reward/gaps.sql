SELECT
  name_orig AS subject,
  'reward' AS field,
  to_json(named_struct(
    'reason', concat('top 5% by amount: paid ', format_number(CAST(amount AS DOUBLE), 2), ' in one ', lower(type)),
    'tier', 'top'
  )) AS detail
FROM {{dataset}}
WHERE CAST(amount AS DOUBLE) >= (SELECT percentile_approx(CAST(amount AS DOUBLE), 0.95) FROM {{dataset}})
