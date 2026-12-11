WITH days AS (
  SELECT explode(sequence(date '{{run_day}}' - 20, date '{{run_day}}', interval 1 day)) AS partition_day
),
counts AS (
  SELECT d.partition_day, count(t.partition_day) AS rows
  FROM days d LEFT JOIN {{dataset}} t ON t.partition_day = d.partition_day
  GROUP BY d.partition_day
),
medians AS (
  SELECT partition_day, rows,
    CAST(percentile_approx(rows, 0.5, 10000)
      OVER (ORDER BY partition_day ROWS BETWEEN 7 PRECEDING AND 1 PRECEDING) AS BIGINT) AS expected_rows
  FROM counts
)
SELECT
  CAST(partition_day AS STRING) AS subject,
  'partition' AS field,
  CASE WHEN rows = 0 THEN 'missing' ELSE 'short' END AS reason,
  rows,
  expected_rows,
  to_json(named_struct(
    'reason', CASE WHEN rows = 0 THEN 'missing' ELSE 'short' END,
    'rows', CAST(rows AS STRING),
    'expected_rows', CAST(expected_rows AS STRING)
  )) AS detail
FROM medians
WHERE partition_day >= date '{{run_day}}' - 13
  AND (rows = 0 OR rows < expected_rows * 0.5)
