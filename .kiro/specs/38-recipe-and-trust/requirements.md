# Requirements Document

## Introduction

After milestone 36 CEAP trains outcome models on a family's own labels
and keeps a model only when it beats the rule baseline. A reader of the
model card still cannot answer three questions: how was this model
made, can the labels be trusted, and how sure is the result.

After this milestone every new model version carries its **recipe**:
the data it read, the features, the label definition, the split, the
settings and the code versions. Training stops with a plain reason when
the labels cannot support a fair test. Chances are calibrated before
any expected value uses them, and the card shows 95% intervals.

Both training paths get the same recipe and the same label checks:
path 1 (SageMaker, milestone 10, program models such as
`response-propensity`) and path 2 (the brain, milestone 36). The two
paths keep their own promotion measure; the recipe names it.

Out of scope: uplift, the contextual bandit (Thompson sampling), the
gold set and active learning (planned, not built). Drift (PSI) stays on
path 1 only.

## Glossary

Use these words exactly. The UI may use the plain form in brackets.

- **holdout (control group):** people kept out of an action to measure
  its effect. Never used for offline evaluation rows.
- **test set:** the newest 20% of examples by label time, used for
  offline evaluation. **time-based split:** train on older examples,
  test on newer ones.
- **label (ground truth):** the observed outcome of one example. A
  column meaning is a column role, not a label.
- **feature:** a model input. **example:** one row of features plus its
  label.
- **rule baseline [the simple rule]:** the fixed rule a model must beat.
- **band rates:** the rule baseline's chance per band, measured on
  training examples. Band rates are not calibrated.
- **predicted probability [chance]:** the model or rule output for one
  record. **propensity:** the predicted probability of a response.
- **AUC (ROC AUC).** **top-10% gain over the rule [finds N% more in its
  top 10%]:** the field `liftAtTop`. It is not "lift at top k", which is
  measured against the base rate.
- **base rate:** the share of positive labels. **class imbalance:** a
  base rate far from 50%.
- **calibration:** making predicted probabilities match observed rates.
  **calibration error (ECE, 10 bins)**, **Brier score**, **reliability
  table**.
- **champion model, challenger, rejected, retired, no labels, failed
  checks:** model statuses. RFM segment names (Champions, Loyal, At
  risk) always say "RFM segment".
- **data leakage**, **leak check**.
- **recipe:** everything needed to train the same model again.

## Requirements

### Requirement 1: A recipe on every new version

1. WHEN either path writes a new model version THEN CEAP SHALL save one
   `Recipe` on it with: the data versions read and the Iceberg snapshot
   ids where the reader has them, the feature list, the label
   definition with its thresholds and horizon and any known selection
   bias, the split rule with its cutoff time, the train and test row
   counts and date ranges, the hyperparameters, the seed, the class
   weighting, the rule baseline name and version, the judge
   thresholds, the code version (git SHA) and the XGBoost and library
   versions.
2. The low-score-risk recipe SHALL state its selection bias: it trains
   on reviewed orders and scores open orders.
3. WHEN a version has no recipe THEN the API SHALL leave the field out
   and the model card SHALL show "Recipe not recorded" and SHALL NOT
   fail.
4. WHEN a model is trained again from a saved recipe on the same
   examples, in any row order, THEN its AUC, top-10% gain over the rule,
   Brier score and calibration error SHALL match within 1e-6.

### Requirement 2: Label checks before training

1. Before training, CEAP SHALL check on both paths:
   - at least the minimum positives AND the minimum negatives in each
     split (train and test);
   - enough positives for a top-10% list on the test set;
   - label maturity: every example has its full follow-up window (for
     repurchase, 180 days);
   - no entity in both the train split and the test set;
   - a leak check: no single feature has an AUC above 0.98 on its own.
2. CEAP SHALL report the base rate. CEAP SHALL NOT reject a model for a
   base rate far from 50%; class imbalance is handled with
   `scale_pos_weight` and saved in the recipe.
3. WHEN a check fails THEN the run SHALL stop for that model, and the
   version SHALL be saved with state `failed_checks` (or `no_labels`
   when there are too few labels), a plain reason and the check list.
4. A replay with 98.7% positives SHALL fail the negatives check.

### Requirement 3: Calibration used, not only shown

1. CEAP SHALL fit a calibration map on a held-out slice of the train
   split: isotonic regression, or Platt scaling when the test set has
   fewer than 1,000 examples.
2. CEAP SHALL report on the test set the Brier score and the
   calibration error (ECE, 10 bins) before and after calibration, and a
   10-bin reliability table after calibration.
3. A challenger SHALL become champion model only when it also has a
   calibration error of at most 0.05 after calibration.
4. Scores and expected values SHALL use calibrated chances.

### Requirement 4: Uncertainty

1. CEAP SHALL save bootstrap 95% intervals for the AUC, the AUC gap over
   the rule baseline and the top-10% gain over the rule, and the model
   card SHALL show them.

### Requirement 5: Contract and model card

1. The API SHALL add only optional fields, with patterns instead of
   enums for new values, and SHALL rename nothing.
2. The "What CEAP learned" card and the program model card SHALL show a
   plain trust line first, then the intervals, the reliability table and
   a "Recipe" fold, all worded with the glossary.
