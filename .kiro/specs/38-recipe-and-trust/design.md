# Design: Training recipe and trust

## Overview

One shared Python package, `ceap_jobs/trust`, holds the recipe, the
label checks, calibration and the bootstrap intervals. Both training
paths call it, so a model card reads the same fields for every model.

| Part | Module | Path 1 (SageMaker) | Path 2 (brain) |
|---|---|---|---|
| Recipe | `trust/recipe.py` | features job + evaluate job | `brain/job.py` |
| Label checks | `trust/checks.py` | features job, before SageMaker | `learn_outcome`, before XGBoost |
| Calibration | `trust/calibrate.py` | evaluate job | `learn_outcome` |
| Intervals | `trust/intervals.py` | evaluate job | `judge.py` |

Each path keeps its own promotion measure. Path 1 compares value at
budget with the champion model or the action order (`lift`, at least
0.02). Path 2 compares the top-10% gain over the rule (`liftAtTop`, at
least 0.10) and the AUC gap. `recipe.judge` names the measure and its
thresholds. Both paths add the same calibration gate: calibration error
at most 0.05 after calibration.

## Recipe

Saved as a JSON string `recipe` on the `MODEL#<name>` / `VERSION#n`
item, and as an object on each brain model in `BRAIN#<dataset>/LATEST`.

| Field | Meaning |
|---|---|
| `path` | `sagemaker` or `brain` |
| `data[]` | `dataset`, `version`, `snapshot` (Iceberg snapshot id, when read) |
| `features[]` | feature names in model order |
| `label` | `definition`, `thresholds` (e.g. `LOW_SCORE 2`), `horizonDays`, `bias` |
| `split` | `rule`, `cutoff`, `train` / `test` / `calibration` with `rows`, `from`, `to` |
| `hyperparameters`, `seed` | the training settings |
| `classWeight.scalePosWeight` | negatives over positives in the fit rows |
| `rule` | `name`, `version` of the rule baseline (path 1: champion model or action order) |
| `judge` | the promotion measure and thresholds |
| `code` | `gitSha`, `xgboost`, `python`, `numpy` |

The git SHA reaches the jobs as `--code_version`, set by CDK from the
`version` context. A version written before this milestone has no
recipe; the API leaves it out and the card says "Recipe not recorded".

## Label checks

`check_labels` takes the train and test labels, entity keys, label
times, the data end and the feature matrix, and returns the base rate
and a list of `{name, passed, detail}`.

| Check | Fails when |
|---|---|
| `positives` / `negatives` | fewer than 10 of a class in the train split or the test set |
| `top10` | `min(test positives, 10% of test rows)` is under 5 |
| `maturity` | an example's follow-up window ends after the data end |
| `entities` | an entity key is in both the train split and the test set |
| `leak` | one feature alone has an AUC (or 1 - AUC) above 0.98 on train |

There is no gate on the base rate. Class imbalance gets
`scale_pos_weight`. The milestone 36 minimum (200 examples, 20
positives) and path 1 `MIN_LABELS 500` still give `no_labels`; any
other failed check gives `failed_checks` with a reason that names the
failed checks.

Path 1 runs the checks in the features job. On a failure it writes the
manifest and no training files; the state machine reads
`manifest.json`, and a `Checks` choice writes the version with the
failed state and stops before SageMaker.

## Calibration

The newest 15% of the train split (by label time) is the calibration
slice; the model trains on the rest. The slice gets an isotonic map
(pool adjacent violators), or a Platt map when the test set has fewer
than 1,000 examples. On the test set CEAP reports the Brier score and
the calibration error (ECE, 10 equal-count bins) before and after, and a
reliability table (`predicted`, `observed`, `examples` per bin).

The brain applies the map to every chance it writes, so the score
tables, watch counts and expected values use calibrated chances. AUC
and the top-10% gain are measured on the raw scores, because isotonic
ties would change the order. Path 1 records and gates on calibration
but serves raw scores: it only ranks within a budget, and a monotone
map does not change that order.

Path 1 exports `score/validation.csv` and `score/calibration.csv`; the
transform job scores the `score/` prefix.

## Intervals

One bootstrap (1,000 draws, seed 7) over the test set gives the 2.5%
and 97.5% quantiles of the AUC, the AUC gap over the rule baseline and
the top-10% gain over the rule. `gapLow` stays and equals the low end
of the AUC gap interval.

## Reproducibility

Examples are sorted by label time and entity key before the split and
training. `retrain_from_recipe(recipe, rows)` trains with the recipe's
hyperparameters and seed. A test shuffles fixture rows, trains twice and
compares the metrics within 1e-6.

## Contract

All optional; nothing renamed.

- `LearnedModel.recipe` (`Recipe`), `LearnedModel.trust` (`ModelTrust`),
  `failed_checks` added to the `LearnedModel.state` pattern.
- `ModelVersion.recipe`, `ModelVersion.trust`, `ModelVersion.reason`,
  `failed_checks` added to `ModelVersion.status`.
- `ModelTrust`: `baseRate`, `checks[]`, `calibrationMethod`,
  `calibrationBefore`, `calibrationAfter`, `brierBefore`, `brierAfter`,
  `reliability[]`, `intervals` (`auc`, `aucGap`, `liftAtTop`, each
  `low` and `high`).
- `LearnedModel.calibration` is now the calibration error after
  calibration, the error of the chances CEAP uses.

## Model card

Order on both cards: the trust line, the numbers with intervals, the
reliability table, then a closed "Recipe" fold. The trust line is one
of:

- "Trust: passed all label checks; chances are calibrated (error 0.02)."
- "Not trusted: <failed checks>." for `failed_checks` and `no_labels`.
- "Recipe not recorded." for versions from before this milestone.
