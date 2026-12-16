# Design: A brain for the data home

## Overview

The loop is notice, predict, decide, act, learn.

| Step | What runs | Milestone |
|---|---|---|
| Notice | fact mining, quality, rollup | 33, 35 |
| Predict | outcome models per family | 36 |
| Decide | expected-value ranking of actions | 36 |
| Act | campaigns, data requests, status columns | 29, 30, 35 |
| Learn | retrain on new data; store campaign outcomes | 36 (uplift in 34) |

Contract: `GET /datasets/{id}/brain` (`DataBrain`, MCP `data_brain`),
`POST /datasets/{id}/brain/learn`, optional `expectedValue`, `chance`,
`model` and `drivers` on `SuggestedAction`, optional `risk` on
`ProductRow`.

## Labels and features (`jobs/glue/brain.py`, `services/internal/understand/brain`)

`brain.PlanOutcomes(group)` picks the outcomes the family supports from
the column roles (milestones 33 and 35) and writes a job plan. The
Spark job reads each pinned table and writes one example table per
outcome, `brain_<dataset>_<outcome>`, with `entity_key`, `label_time`,
`label`, the features and `split` (train or test by `label_time`).

| Outcome | Entity | Label | Label time | Rule baseline |
|---|---|---|---|---|
| `low-score-risk` | order | score <= 2 | review creation date | days from purchase to delivery |
| `review-writer` | order | review text present | review creation date | the buyer's past written reviews |
| `repurchase` | person's order | next order within 180 days | order date + 180 days | recency then frequency |

Features (only data dated at or before purchase, or before delivery
for low score): days from purchase to delivery, days late against the
estimate, freight share of price, item count, price, category, product
photos, description length, seller and buyer region and whether they
differ, the buyer's past orders and past reviews. A leak test builds
the examples on a fixture where a future column holds the label, and
fails when any feature correlates perfectly with it.

## Training and judging

The existing training workflow (`jobs/src/ceap_jobs/train`, SageMaker
XGBoost, `split_by_time`, `evaluate_candidate`) gets one change: the
judge. `decide_promotion` becomes two checks, AUC gap with a 1,000
draw bootstrap lower bound above 0 and lift at top 10% of at least
0.10, both against the rule baseline scored on the same test rows.
Drivers come from the booster's gain per feature, with direction from
the sign of the mean SHAP-free partial slope (score at the feature's
75th minus 25th percentile, others held at median). Registry versions
store the metrics and drivers under the model name
`<outcome>@<dataset>`.

## Deciding

`home.rankActions` keeps its audience rule (one top action per
audience) and orders by `expectedValue` when present, else by records
reached after all valued actions. Values: one review = 1, one prevented
low score = 1, one repurchase = the family's mean order value divided
by the mean order value (so 1), cost = 0.01 per contact. Scores come
from the score job writing `score_<dataset>_<outcome>` with
`entity_key, chance, model_version`; action counts join it.
New action `watch-late-orders` (by source): orders not yet delivered
with risk in the top 10%. Status columns gain `risk`.

## Learning again

`RefreshHome` after ingest starts `brain learn` when a family table
version changed; an EventBridge rule runs it weekly. A run trains every
supported outcome, scores, and re-ranks. Campaign runs store
`OUTCOME#<action>#<run>` with treated and holdout counts and answers.

## Web

Menu item "What CEAP learned" under the family, page
`/data/:id/brain`: one card per model (what it predicts, "finds 1.8x
more bad reviews in its top 10% than delivery days alone", drivers as a
bar list in plain labels, which actions it ranks, state and reason),
and the loop as five steps with times. The Actions "Why" panel and the
Summary actions show chance and expected value ("about 410 reviews
expected"). Products show a risk column with a tooltip.

## Testing

- Python: label builders per outcome on fixtures, the leak test, the
  time split, the judge with bootstrap, drivers, version pinning.
- Go: outcome planning by roles, expected-value ranking, risk join,
  learn trigger, brain API.
- Web: brain page, Why panel, product risk, states.
- Dev: Olist learn run on account 945304529654, numbers in
  `docs/12-real-data.md`.
