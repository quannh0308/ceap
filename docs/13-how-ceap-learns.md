# How CEAP learns: terms and where they live

This doc defines the learning terms that the other docs use. Each term has one meaning in every CEAP doc. Each entry gives a plain definition, then the CEAP part that does it, with its file path. "Planned" marks a part that is not built yet, with its milestone.

Every CEAP model learns in Glue, with one XGBoost code (`jobs/src/ceap_jobs/learn.py`), and is used only when it passes its gate. There are two kinds of model, and they share the model registry in the state table:

- **Program models (milestone 10, model training):** one model per program that declares `rank.model`, for example `fraud-risk` (the Fraud check app) and `response-propensity` (review requests). A weekly Step Functions workflow (`infra/lib/train-states.ts`) builds point-in-time features, then the Glue train job (`jobs/src/ceap_jobs/train/job.py`) learns the model, judges it and writes the trees the online scorer serves. Since milestone 42 no SageMaker step is left.
- **Brain models (milestone 36, a brain for the data home):** one model per outcome of a dataset family. The Glue brain job (`jobs/src/ceap_jobs/brain/`) learns them.

### The model lifecycle

```mermaid
flowchart LR
  A[Data version] --> B[Learn<br/>label checks, XGBoost in Glue]
  B --> C{Gate<br/>beats the champion or the rule,<br/>calibration error at most 0.05}
  C -- passes --> D[In use<br/>champion]
  C -- fails --> X[Rejected<br/>the champion or the rule decides]
  D --> E[Monitor<br/>drift, labels, shadow challenger]
  E --> F[Fix ladder<br/>rule, recalibrate, threshold, retrain, features, new model]
  F --> G[Retrain<br/>weekly relearn]
  G --> B
```

1. **Data version:** a new version of a table arrives, or the weekly schedule starts.
2. **Learn:** six label checks run first. A version that fails them is recorded and not trained.
3. **Gate:** the new version must beat the champion model (program models) or the rule (brain models) on a time-based test set, with a calibration error of at most 0.05.
4. **In use:** the champion scores records, in a batch job or in the online scorer.
5. **Monitor:** drift, label delay and a challenger scored in shadow (milestone 40b).
6. **Fix ladder:** the cheapest repair whose trigger holds (milestone 40c).
7. **Retrain:** the retrain rung and the weekly relearn start the loop again.

Milestone 38 (training recipe and trust) is built since 2026-12-15. Both kinds now save two records on every new model version. A `Recipe` says how the version was made. A `ModelTrust` says whether its labels support a fair test and how sure its result is. Both kinds share the code in `jobs/src/ceap_jobs/trust/`. The live numbers below come from `GET /datasets/olist_orders_full/brain` on dev at 14:09Z on 2026-12-15, version 9 of each Olist model.

## Data and labels

**Ground truth.** The outcome that really happened, as the data records it. In CEAP: a review score, a written review or a repeat order on the brain path; an answer, a fill or a confirmed payment on the program model path.

**Simulated labels.** Labels that a model or a replay made, not outcomes of real asks. They are not ground truth. In CEAP: the Olist answers of the `review-request` program come from a replay. Every Olist buyer was surveyed, so no ask went to a real person (`docs/01-vision.md`, Simulated holdout; `docs/proof/2026-12-13.md`). The `response-propensity` versions 4 and 5 learned from these replayed labels; both failed the label checks, so it has no champion (2026-12-16).

**Label.** The ground truth of one example, as 1 (the outcome happened) or 0 (it did not). CEAP uses "label" only in this sense. The meaning of a column (key, time, amount) is a **column role**, not a label. In CEAP: `label_outcome` in `jobs/src/ceap_jobs/brain/examples.py` sets the label of each order. A low score is a score of `LOW_SCORE` = 2 or less. A repeat order is one within `REPURCHASE_DAYS` = 180.

**Label time.** The time the label became known. In CEAP: `label_time` in `brain/examples.py` (the review time, or the order time plus 180 days for a repeat order).

**Feature.** One input of a model. In CEAP: the brain path has 13 features, listed in `FEATURES` in `brain/examples.py` (for example `days_to_delivery`, `past_written`). The program model path uses `n_events` and the `avg_` and `days_` columns of the features job (`list_model_features` in `train/job.py`).

**Example.** One row of features plus its label. In CEAP: the Glue job writes the examples of each outcome to an Iceberg table (`example_table` in `brain/examples.py`).

**Base rate.** The share of examples with label 1. A model is useful only when it ranks better than this share. In CEAP: every new version saves it as `baseRate` in its `ModelTrust` (`check_labels` in `jobs/src/ceap_jobs/trust/checks.py`), and the Recipe fold of the model card shows it. Olist version 9: low-score-risk 14.7%, review-writer 41.3%, repurchase 3.0%.

**Class imbalance.** One label value is much rarer than the other, for example fraud or a 1-star review. It is normal for real outcomes. In CEAP: both paths set the XGBoost class weight `scale_pos_weight` to negatives divided by positives in the train split (`weigh_classes` in `trust/recipe.py`). The recipe saves it as `classWeight.scalePosWeight`. Olist version 9: 5.3444 for low-score-risk, 1.3751 for review-writer and 31.4548 for repurchase. CEAP never rejects a version for a base rate far from 50%. The label checks count positives and negatives instead.

**Selection bias.** The examples differ from the records the model scores. In CEAP: the bad-review model trains only on reviewed orders but scores open orders (`label_outcome` and `build_scoring` in `brain/examples.py`). The recipe saves each known bias as `label.bias`, and the model card shows it as "Known selection bias".

**Label checks.** Tests on the labels that must pass before CEAP trains a model, so that the test is fair. CEAP runs six checks on every new version (`check_labels` in `trust/checks.py`):

- `positives` and `negatives`: at least 10 examples of each label value (`MIN_CLASS`) in the train split and in the test set.
- `top10`: a top-10% list of the test set can hold at least 5 positives (`MIN_TOP`).
- `maturity`: every example had its full follow-up time before the data ends. Repurchase needs 180 days (`horizonDays`). The other outcomes are known when the example is made.
- `entities`: no entity key is in both the train split and the test set.
- `leak`: the leak check (see below).

A version that fails any check gets the state `failed_checks` and a reason that names the checks, and CEAP trains no model for it. The checks and their details are saved in `ModelTrust.checks` (`name`, `passed`, `detail`). On the brain path `learn_outcome` in `brain/job.py` runs them. On the program model path the features job runs them (`jobs/src/ceap_jobs/features/job.py`). On a failure the train state machine stops at `FailedChecks` before the Glue train job starts, so no training is paid for. On 2026-12-15 all three Olist version 9 models passed all six checks. The `response-propensity` model (program `olist-review-request`) versions 4 and 5 failed with "negatives (6 in the train split; 2 in the test set; need 10 in each)". Its health page says so and names the fix: train again on real answers, with at least 10 negatives in each split. Its replay labels are 98.65% positive.

## Training and evaluation

**Time-based split.** Train on older examples, test on newer ones, so the test looks like the future. In CEAP: the brain path ranks examples by `label_time` and puts the oldest 80% (`TRAIN_SHARE` = 0.8) in training (`build_examples` in `brain/examples.py`). The program model path tests on the last 28 days (`VALIDATION_DAYS`), or the newest 20% when no example is older (`split_by_time` in `train/job.py`). The recipe saves the split as `split` (`rule`, `cutoff`, and `train`, `calibration` and `test`, each with `rows`, `from` and `to`). For Olist version 9 the test set starts on 2018-06-08 for low-score-risk and review-writer and on 2018-08-18 for repurchase.

**Calibration slice.** The newest 15% of the train split (`CALIBRATION_SHARE` = 0.15). CEAP trains the model on the rest of the train split. It fits the calibration map (see Calibration below) on this slice, so the test set stays unseen. Both paths use it. Olist version 9 low-score-risk: 67,098 train, 11,840 calibration and 19,735 test examples.

**Test set.** The examples kept out of training and used for offline evaluation. On the brain path it is the newest 20% of examples by label time. CEAP never calls the test set a holdout. A holdout is a group of people (see below).

**Prediction time.** The time CEAP scores a record. A feature may use only data known at this time. The label becomes known later, at the label time. In CEAP:

- Brain path, all three outcomes: the score run scores every record as of the newest order time in the data (`now` in `build_scoring` in `brain/examples.py`).
- `low-score-risk`: scores open orders, which have no review yet. Its label is known at the review time.
- `review-writer`: scores orders at the same time. Its label is known at the review time.
- `repurchase`: scores customers at the same time. Its label is known 180 days after the order.
- Program model path: the action time, when the program chooses a record to ask.

**Data leakage.** A feature value that is not known at the prediction time. A model with leakage looks good offline and fails in use. In CEAP: the program model path builds point-in-time features as of the action time, so no event after the prediction time is used. The brain path uses delivery features only when the delivery came before the label time (`gate_delivery` in `brain/examples.py`). The label time is later than the prediction time, so this gate is weaker than the definition. Known limits below names the gap.

**Training-serving skew.** A feature or a rule band means one thing in the training examples and another at prediction time. In CEAP: the bad-review band "not delivered when reviewed" (see Known limits). Since milestone 40b CEAP measures it once per model version, at train time: PSI and missing share between the train split and the reference scoring records. The model health page shows it as "Training-serving skew (known at training)", never as drift.

**Leak check.** A screen for target leakage: it flags any single feature with an AUC above 0.98. It is not a proof. It misses weak leaks and leaks spread over several features, and it cannot show that a feature is point in time. The main guard is the point-in-time feature build, which the Gate B test checks. In CEAP: the label check `leak` on both paths. It scores each feature alone on the train split, and the best single-feature AUC (in either direction) must be at most 0.98 (`MAX_SINGLE_AUC` in `trust/checks.py`). Olist version 9: the best single features scored 0.570 (low-score-risk, `days_to_delivery`), 0.529 (review-writer, `price`) and 0.540 (repurchase, `past_orders`). On the program model path the Gate B test also counts rows with an event at or after the action time and expects 0 (`jobs/tests/train/test_gate_b.py`).

**Rule baseline (the simple rule).** The fixed rule a model must beat. CEAP uses one rule baseline per outcome. In CEAP: `rule_column` in `brain/examples.py`. Delivery days rank bad-review risk, earlier written reviews rank review writers, and recency then earlier orders rank repeat buyers. `RULE_VERSION` = 2 in `brain/job.py` names the current rule.

**Band rates.** The rule baseline splits examples into at most 10 bands. Each band gets the outcome rate measured on its training examples. When the rule decides, a record gets the rate of its band. Band rates are not calibrated chances. In CEAP: `build_bands` and `predict_by_band` in `jobs/src/ceap_jobs/brain/bands.py`. The bad-review rates are measured on reviewed orders only. So the GUI calls them the "bad-review rate of similar reviewed orders (rule band), not a calibrated chance". The Products page marks a risk High at 25% or more and Medium at 12% or more (`describeRisk` in `web/src/pages/data/brainWords.ts`). These cutoffs are chosen defaults, not measured values.

**Predicted probability (chance).** The model or rule output for one record: how likely the outcome is. The GUI calls it the chance. In CEAP: the `chance` column of each score table (`write_scores` in `brain/job.py`). On the brain path a champion model writes calibrated chances, and the rule writes its band rates. CEAP says "chance" for a band rate only in the `chance` column name. The program model path serves raw scores. For a person with several orders, `chance_per_person` in `brain/bands.py` gives the chance of at least one outcome.

**Propensity.** The predicted probability of a response, for example that a person answers an ask. In CEAP: the `response-propensity` model on the program model path.

**AUC (ROC AUC).** The chance that the model ranks a random positive example above a random negative one. 0.5 is a random order and 1.0 is a perfect order. In CEAP: `score_auc_fast` in `jobs/src/ceap_jobs/brain/judge.py`, saved as `auc` and `ruleAuc`.

**AUC gap lower bound.** The 2.5% point of the model AUC minus the rule AUC over 1,000 bootstrap draws of the test set. In CEAP: `bootstrap_gap_low` in `brain/judge.py`, saved as `gapLow`, and the low end of `intervals.aucGap` (see Bootstrap 95% interval below).

**Top-10% gain over the rule.** How many more positives the model puts in its top 10% than the rule puts in its top 10%, as a share. The GUI uses the same words. In CEAP: `gain_at_top` in `brain/judge.py`, saved as `gainAtTop`. The brain path needs at least 0.10 (`MIN_GAIN_AT_TOP`).

**Lift at top k.** The standard term: the positive rate in the top k against the base rate. CEAP does not report it and uses no code name with "lift". `gainAtTop` compares with the rule baseline, not with the base rate, so the two numbers differ.

**Value at budget (program model path).** The positive rate of the top k records, where k is the program's daily budget. In CEAP: `value_at_budget` in `train/job.py`.

**Gain at budget over the champion.** The relative gain of a new version's value at budget over the champion model's at the same k. With no champion model, CEAP compares with the action order. In CEAP: `evaluate_candidate` in `train/job.py`, saved as `gainAtBudget`. A new version needs at least the program's `rank.min_gain_at_budget` (job default 0.02). It also needs a calibration error of at most 0.05 after calibration (`decide_promotion` in `train/job.py`). The reason string reads, for example, "gain at budget over the champion 0.0150 < 0.02".

**Calibration.** A model is well calibrated when its predicted probabilities match observed rates. Of the records with a chance of 0.3, about 30% should have the outcome. A **calibration map** turns raw model scores into calibrated chances. In CEAP: both paths fit the map on the calibration slice with isotonic regression (`fit_isotonic` in `trust/calibrate.py`). Isotonic regression is a step function that never puts a higher score below a lower one. When the test set has fewer than 1,000 examples, CEAP uses Platt scaling, a logistic fit on the score, instead (`fit_calibration`). The choice depends on the test set size, not on the size of the calibration slice that the map is fitted on (see Known limits). The method is saved as `calibrationMethod`. All three Olist version 9 models use isotonic regression.

**Calibration error (ECE, 10 bins).** The expected calibration error: the mean gap between the mean predicted probability and the observed rate, over 10 equal-size bins of the test set. In CEAP: `measure_calibration` in `brain/judge.py` and `measure_ece` in `train/job.py`. Each version saves `calibrationBefore` (raw scores) and `calibrationAfter` (calibrated chances) in its `ModelTrust`. The `calibration` field of a learned model is the error after calibration. A challenger becomes the champion model only when its calibration error after calibration is at most 0.05 (`MAX_CALIBRATION`), on both paths. Olist version 9, before and after calibration: low-score-risk 0.2389 to 0.0207, review-writer 0.1023 to 0.0173, repurchase 0.3541 to 0.0062.

**Brier score.** The mean squared gap between predicted probability and label. Lower is better. In CEAP: `measure_brier` in `trust/calibrate.py`, saved as `brierBefore` and `brierAfter` on the test set. Olist version 9, before and after calibration: low-score-risk 0.1584 to 0.0915, review-writer 0.2440 to 0.2334, repurchase 0.1697 to 0.0258.

**Reliability table.** Predicted probability against observed rate per bin, the data behind a reliability diagram. In CEAP: `build_reliability` in `trust/calibrate.py` writes 10 equal-size bins of the test set after calibration, saved as `reliability` (`predicted`, `observed`, `examples`). The model card shows it as "Reliability table on the test set, after calibration".

**Bootstrap 95% interval.** The 95% bootstrap interval over test-set resampling. It shows how much a measure moves when the test set is drawn again. It does not cover the change from training again. CEAP draws the test set again with replacement 1,000 times (seed 7), measures each draw and keeps the 2.5% and 97.5% points. In CEAP: `bootstrap_intervals` in `trust/intervals.py`, saved as `intervals` with `auc`, `aucGap` and `gainAtTop`, each with `low` and `high`. On the program model path the gap and the gain compare with the champion model, or with the action order for a first model. Olist version 9:

| Model | AUC | AUC gap over the rule | Top-10% gain over the rule |
|---|---|---|---|
| low-score-risk | 0.7086 to 0.7336 | 0.044 to 0.0679 | +0.66% to +5.82% |
| review-writer | 0.568 to 0.5847 | 0.0577 to 0.0742 | +18.1% to +32.1% |
| repurchase | 0.5341 to 0.5939 | -0.0151 to 0.0432 | -32.5% to +10.7% |

**Explainability and feature importance.** Which features move the model. CEAP shows global feature importance: each feature's share of XGBoost total gain, plus a direction (up, down or mixed) from a Spearman rank correlation. It does not explain one prediction (no per-prediction SHAP). In CEAP: `rank_drivers` and `find_direction` in `brain/judge.py`, top 8 features. The GUI shows them as "What moves the chance".

**Provenance.** The record of what produced a model: input versions, code, settings. In CEAP: the recipe of each version (below). It names every dataset read with its version and Iceberg snapshot id (`data`, the snapshot as text) and the code (`code`: `gitSha`, `xgboost`, `python`, `numpy`). Each brain version also saves `ruleVersion`.

**Training recipe (how this version was made).** Everything needed to train a model again: the data read, the features, the label definition, the split, the settings, the seed and the bar it was judged against. In CEAP: the `Recipe` record on every new version, on both paths (`path` is `brain` or `program`, and older program versions read `sagemaker`; `jobs/src/ceap_jobs/trust/recipe.py`). Its fields are `data`, `features`, `label` (`definition`, `thresholds`, `horizonDays`, `bias`), `split`, `hyperparameters`, `seed`, `classWeight`, `rule` (`name`, `version`), `judge` (`measure`, `minGainAtTop`, `minGainAtBudget`, `minGapLow`, `maxCalibration`, `budget`, `draws`) and `code`. The brain path trains with `max_depth` 4, `eta` 0.1, `subsample` 0.8, `colsample_bytree` 0.8, `min_child_weight` 5, 200 rounds and seed 7 (`HYPERPARAMETERS` in `brain/job.py`). The program model path passes seed 7, `scale_pos_weight`, the exact tree method and a base score of 0.5 to the Glue train job (`infra/lib/train-states.ts`). Olist versions 8 and 9 gave the same metrics, so a rerun from the same recipe reproduces the result. The model card shows the record in its **How this version was made** fold; pages use that name so it is not mixed up with a model recipe (milestone 50, below). A version saved before milestone 38 has no record, and its card says "How this version was made is not recorded".

**Model card.** The GUI card for one model version. In CEAP: the cards on **What CEAP learned** (brain path) and on the program page and Settings, Models (program model path). Each card shows a trust line, the 95% intervals, the reliability table and the Recipe fold (`web/src/pages/Trust.tsx`). The trust line says "Not trusted" and names each failed check. Otherwise, on the brain path, it says that the chances are calibrated, with the calibration error. On the program model path it says that scores are ranked raw, and that the calibration error after calibration is used only to promote.

**Champion model.** The model version in use for one decision. In CEAP: the `CHAMPION` pointer in the state table. Model statuses are `candidate`, `champion`, `rejected`, `retired`, `failed_checks` (`services/internal/models/registry/registry.go`) and `no_labels`. Both paths write `failed_checks` and `no_labels`. "Champion" alone always means a champion model, a champion prompt or a champion method.

**Champion method.** The fill method in use for one program. In CEAP: the first fill method of the program spec, until a challenger method is promoted (milestone 23, evaluation; `services/internal/models/candidate/gate.go`).

**Challenger.** A new model version or method that competes with the champion. In CEAP: a brain path version becomes the champion model only when it meets the promotion bar (`judge_challenger` and `find_failure` in `brain/judge.py`). Its AUC gap lower bound must be above 0. Its top-10% gain over the rule must be at least 0.10. Its calibration error after calibration must be at most 0.05. Otherwise its status is `rejected`, and the rule decides when no champion model exists. A champion model is `retired` when the rule baseline changes (`settle_champion` in `brain/job.py`). For fill methods, a challenger runs live on 20% of treated gaps (milestone 23, evaluation). Olist version 9: review-writer is the champion model (top-10% gain +20%, calibration error 0.017). low-score-risk is `rejected` with "lift < 0.10" (top-10% gain 2.8%). New versions write this reason as "top-10% gain < 10%". repurchase is `rejected` with "gap not above 0".

**No labels.** The status of a brain path model with fewer than 200 examples (`MIN_EXAMPLES`) or fewer than 20 positives. The model card shows it as "Needs more data", the same words the Summary uses for a pack template that lacks a table. On the program model path a version gets `no_labels` below 500 labelled rows (`MIN_LABELS` in `train/job.py`), and the train state machine stops before the Glue train job starts.

## Trust

**Human-in-the-loop.** A person decides before an automatic step acts. In CEAP: a person approves the first live run of each program version (`services/internal/act/gap/live.go`), accepts or rejects each proposed check and confirms each schema proposal.

**Guardrails.** Fixed limits that hold whatever a model or language model says. In CEAP: budgets on every action (`services/internal/act/arbiter/budget.go`), masking of personal data before any language model call (`services/internal/platform/llm/prompt.go`), the number guard and the meaning guard.

**Drift and PSI.** Drift is a change between the data a model trained on and the data it scores now. PSI (population stability index) measures it per feature: the sum over the bins of (now share minus reference share) times the log of their ratio, with a floor of 0.0001 per share. Under 0.1 is stable, 0.1 to 0.2 is watch, above 0.2 is drifted; these limits are a common rule of thumb, not values CEAP measured. In CEAP: both paths. The program model path keeps its weekly check in `jobs/src/ceap_jobs/score/online.py` (`DRIFT#<program>`, `ModelDrifted` above 0.2, the Candidates tab) and now also writes the shared health record. The brain path runs the monitor on each new data version (Model health, below).

**Anomaly detection.** Finding rows that differ from most rows. In CEAP: an isolation forest in `jobs/src/ceap_jobs/anomaly/model.py`.

**Gold set.** A fixed set of examples with labels that people checked, used to test a model or a prompt. In CEAP: planned, no milestone yet. Milestone 23 (evaluation) uses hidden known values instead: it hides filled values and checks the fill.

**Active learning.** The model picks the examples a person should label next. In CEAP: planned, no milestone yet.

## Experiments and decisions

**Holdout (control group).** People or records that CEAP keeps out of an action on purpose, to measure what the action changed. The GUI calls it the control group. In CEAP: each program sets `holdout` (from 0.01 to 0.5), and `services/internal/act/chooser/holdout.go` assigns the arm. A campaign keeps at least 10%. The readout compares treated with holdout (`services/internal/prove/readout`).

**Uplift (treated minus holdout).** The extra outcome an action causes: the treated rate minus the holdout rate. An uplift model predicts it per person. In CEAP: the readout computes it with a 95% interval (`computeLift` in `services/internal/prove/readout/readout.go`, field `lift`). A fill-method arm uses the same difference: its rate minus the holdout rate (`services/internal/models/candidate/gate.go`). Each campaign run also saves its treated and holdout counts and answers (`CampaignOutcome` in `services/internal/models/brain/outcome.go`). An uplift model is planned, no milestone yet.

**Expected outcomes (treated × chance).** The number of treated records that should have the outcome: treated records times the chance. It is not the effect of the action. The chance includes outcomes that happen anyway, without the action. The effect needs uplift, and an uplift model is planned. In CEAP: `valueAction` in `services/internal/understand/home/predict.go`, saved under the code name `expectedValue`. Treated records are the reach minus the holdout. Actions rank by expected outcomes when CEAP has learned the outcome, otherwise by reach. On the brain path the chance is calibrated when a champion model sets it, and a band rate when the rule sets it.

**Expected value (action chooser).** A different number, for one gap: the chance that an action fixes the gap times the value of a fix, minus its cost. In CEAP: `expectedValue` in `services/internal/act/chooser/chooser.go`. The chooser picks the option with the highest one.

**Confidence.** CEAP uses the word in three places, and only one is a probability:

- **Fill confidence:** a score from 0 to 1 that a filled value is right, for example 0.97. A program skips fills under its `min_confidence`. Same-key fill divides the rows with the top value by the matching rows plus one (`ScoreCandidate` in `services/internal/act/executor/autofill/score.go`). Grounded Enrich takes the language model's own number. Neither is a calibrated probability.
- **Role confidence:** how sure the name and type rules are about a column role. Under 0.8, CEAP asks the embeddings (`services/internal/understand/business/roles.go`). It is a score, not a probability.
- **95% interval:** the 95% of a bootstrap interval. It is a coverage level, not the chance of one result.

**Contextual bandit and Thompson sampling.** A contextual bandit learns which option to show from feedback and context, and still tries new options. Thompson sampling picks each option by a draw from its estimated reward. In CEAP: planned (milestone 34, learned ranking), for the question order.

**RFM segmentation.** Groups people by recency, frequency and monetary value, each scored in fifths. CEAP's RFM segment names are Champions, Loyal, New, At risk and Dormant. Always say "RFM segment" with these names, because "champion" alone means the champion model. In CEAP: `services/internal/understand/business/rfm.go`. The customer-value templates use **value tiers** instead (top 5% by spend, dormant, at risk, new, growing), which the checks job computes by rules.

## Language models and retrieval

**Embeddings.** Number vectors that place texts with similar meaning close together. In CEAP: Titan embeddings, cached as `EMBED#<hash>`, give column roles under 0.8 rule confidence (`services/internal/understand/business/roles.go`). They also rank grounding passages for grounded Enrich and question wording.

**RAG (retrieval-augmented generation).** The language model gets retrieved passages from your own data and writes only from them. In CEAP: grounded Enrich (`services/internal/platform/appkit/ragenrich/`) and question wording (`Retrieve` in `services/internal/understand/business/wording.go`).

**Number guard.** Model text is kept only when every number and quoted value in it appears in the facts that CEAP computed. Otherwise CEAP shows its own facts. In CEAP: `GroundStory` in `services/internal/understand/story/facts.go` for the dataset story, and `IsWordingGrounded` in `services/internal/understand/business/wording.go` for questions.

**Meaning guard.** A worded question is kept only when its column words belong to the fact's columns, their roles or a short synonym list. In CEAP: `services/internal/understand/business/meaning.go`.

## Briefs and proposals

**Brief.** Free text from a person about a dataset family: what the data means, the goals and the limits. Without one, CEAP runs in data-only mode. In CEAP: `BRIEF#<family>` keeps every version (`services/internal/understand/brief`).

**Claim.** One statement the stage model took from a brief: a definition, a goal or a limit, with the sentence it came from. The model only proposes claims. `ValidateClaims` drops one whose sentence is not in the brief or that names a table or column the family lacks.

**Check (of a claim).** A version-pinned query that confirms, contradicts or cannot test a definition. The model picks the template and its columns; code writes the SQL. In CEAP: the identity template compares distinct counts and the rule template counts the rows where a condition breaks (`BuildCheckSQL`). On Olist, "customer_id is one person" is contradicted: 99,441 `customer_id` values belong to 96,096 `customer_unique_id` values.

**Goal.** A measurable aim with the outcome it is judged by. It comes from the brief, from the data or from both. In CEAP: a built-in brain outcome, or a goal label: an order counts when a row of a table matches a condition within the horizon. `CheckLabel` runs the rule validator, the version pin test and a leak screen before the brain learns it.

**Proposal.** One goal with what CEAP saw, the actions it would run, the expected outcomes and who ranks the records, the risks and at most 3 open questions. A person accepts, edits or rejects it; accept starts the actions with the brief's limits.

## The workbench (milestone 40a)

**Loop 1 (cold start) [How CEAP read your data].** The eight steps from a problem to a decision policy: 0 problem framing, 1 ingest and parse, 2 EDA, 3 clean and resolve, 4 insights, 5 label and features, 6 baseline vs model, 7 decision policy. In CEAP: the step table `services/internal/models/pipeline/steps.go`, read by `GET /families/{id}/pipeline` and drawn on a family's Pipeline page.

**Loop 2 (production) [Model health].** The five steps after a model is in use: 1 monitor, 2 shadow inference, 3 gap analysis, 4 remedy ladder, 5 gate. Since 40b the monitor and shadow inference run on each new data version; gap analysis and the remedy ladder come in 40c, and the weekly relearn stays the retrain step.

**EDA (exploratory data analysis).** The first look at the data: distributions, missing values, distinct counts and time coverage. In CEAP: the profile and Data health.

**Run state.** What CEAP did for this family at a step: `done`, `attention` (it ran and found a problem), `not_run`, `failed` (the last job failed), `blocked` (an earlier step failed) or `routed` (an app learns the step's outcome, or CEAP refused it, so the step is not CEAP's to run; the card names the app). Users see it as the card's left edge and its text label.

**Capability state.** Whether CEAP has the code for a step: `built`, `partial` or `missing`, with what is planned. It is builder information: users see it only in the What CEAP can do fold and in Settings > About, never on a card. `GET /about/capabilities` returns the step table.

**Pin [the source of a number].** A write-once record of where one number comes from, `PIN#<sha256>` / `V#1` in the state table. Kind `sql`: the SQL, the dataset versions and Iceberg snapshots it read, the Athena query id and the result. Kind `job`: the job, its run id, its output name, its value and inputs; the value is part of the id, so a job that writes a new value under the same run name makes a new pin. Kind `derived`: a formula and its input pins. A pin stores aggregates only: the writer refuses SQL that names a personal column outside `count()` or `approx_distinct()`, and SQL that reads the clock or a random number. A result over 32 KB goes to `pins/<id>.json` in the artifacts bucket. **Run again** reruns a `sql` pin read-only with `FOR VERSION AS OF` each snapshot. In CEAP: `services/internal/prove/pin`, `GET /pins/{id}`, `POST /pins/{id}/rerun`. S3 Tables expires snapshots after 120 hours by default; the ingest workflow turns that off on each dataset table (`KeepSnapshots`), so a pinned snapshot stays readable.

**Pin placeholder.** `{pin:<id>}` in text a language model writes; CEAP puts the pinned number in its place. The model writes no digits: when its text holds a digit, or a pin id that is not in the memo, CEAP uses its own text (`memo.CheckWords` in `services/internal/prove/memo/words.go`).

**Lineage.** The chain from source table versions (from the recipe) to features, to a model version, to each action that uses it. In CEAP: `GET /lineage?model=<name>@<family>` and the strip on the Pipeline page.

## Memos, reports and the audit trail (milestone 40d)

**Decision memo [Memo].** One page per goal, proposal or model, in six parts: problem, evidence (at most 3 charts), proposal, expected outcome, risks and the ask. Every number in it is a pin, frozen when the memo is made; **Refresh** makes a new version and lists the numbers that changed. The stage model may word the problem and the one-line summary through the guarded client, with placeholders only. In CEAP: `services/internal/prove/memo`, `GET/POST /memos`, `GET/PUT /memos/{id}` and the Memo page under Reports. Print gives one page.

**Predictive interval.** The range that the count of outcomes in the treated records falls in, 95% of the time. CEAP draws the rate from Beta(k + 1, n − k + 1) of the band or bin the chance comes from, then a binomial count of the treated records at that rate, 10,000 times (seed 7), and keeps the 2.5th and 97.5th percentiles. It adds the binomial spread of the records to the uncertainty of the rate. For 52 open orders at the band "not delivered when reviewed" (5,572 of 9,315 reviewed orders, 59.8%) it gives about 31, range 24 to 38. A Wilson interval on the rate alone gives 30 to 32, which hides the spread of 52 orders. The interval is three `derived` pins (expected, low, high). When a readout exists, the memo shows the uplift with its 95% interval instead. In CEAP: `memo.Predict` in `services/internal/prove/memo/interval.go`.

**Likely too high.** When the band behind a chance is named in Known limits, the expected outcome leads with "This count is likely too high" and why (`memo.KnownLimits`), then gives the count as "if the rate holds".

**Cautious case.** Beside a count that is likely too high, the memo gives a second count for the same treated records at the rate of the highest other rule band (on Olist, "delivered in 21 to 70 days", 15.8%), with its own predictive interval. Both cases are `derived` pins. The cautious case is a lower bound to compare with at week four, not a measured result.

**Memo period.** The line under the memo title: the data period, and for the watch what "open" means (placed in the 60 days before the last order date in the data and not delivered then). The expected count says the same "open as of" date, and the portfolio's At stake uses the same 60-day window.

**Outcome pin.** The expected outcome as one `derived` pin whose note keeps the range, the records treated and the caveat; Pin to report under Expected outcome adds it as one block, rounded as the memo shows it.

**Decided.** A memo shows the newest decision on it or on its proposal from the audit trail: what, when, who (the email when CEAP can read it) and the memo version that was newest then, with a link to the entry. Approve and Reject go away once a decision exists.

**Simulated answers.** Answers that CEAP replays from the data to test a program before real answers exist (see Simulated labels). Every uplift or model built on them says "simulated answers" where it shows: Home, the program page, the memo, the audit trail and pinned uplift numbers.

**Report.** An ordered list of blocks: heading, text, number, chart and memo. A number or chart block keeps its pin; a number a person types, or text with a digit outside a placeholder, is marked "typed, not pinned", on screen and in print. **Export PDF** is the browser print, with a footer per block: the pin id, the data versions (for a `derived` pin, the versions its inputs read) and the run time. A number block keeps the note of its pin (range, records treated, caveat). **Delete** takes a report off the list after a confirm; its stored versions stay and the delete is an audit entry. Each block has a layout hint (`full`, `half`, `title`) so that a later slide export can map one block to one 16:9 slide from the same JSON; that export is not built, and the page does not show it. In CEAP: `services/internal/prove/report`, `GET/POST /reports`, `GET/PUT/DELETE /reports/{id}`.

**Model portfolio [Models].** One row per model of both training paths and every kind: what it predicts and for whom, its kind, its verdict against its baseline as a state (`beats`, `even`, `loses`, `no_baseline`, `not_trained`) and as the row's first sentence, then what decides, the action it drives, what is at stake per week, its health and how many things use it. Models of hidden or test recipes come last with `folded` and why; a model a recipe's flows trained that no one accepted is listed as not live. Health comes from the newest model health record (below); a model with none is `not_monitored`, and a model whose newest version failed its label checks counts as `attention`. In CEAP: `services/internal/prove/portfolio`, `GET /models`, `services/internal/platform/api/workbench.go`.

**Model page [Models > model page].** One model of any kind as a page, built only from recorded outputs: its verdict against its baseline (`verdictOfMeasure`: beats when its gate passed, loses when its measure is no better than the baseline's, even otherwise), the chart its kind records, its drivers with columns in words, counts per score group, its versions with their gate words, health with the last training and scoring runs, lineage and uses. A block with no record is listed in `absent` with why, never drawn from nothing. Training records what the page draws: `curves` (gains, ROC and precision points of the model and its rule at 14 shares of the test rows, `jobs/src/ceap_jobs/trust/curves.py`, in the brain trust record and in every judge), `groups` (test rows per chance bin, counts only, `chance_groups` in `trust/bins.py`), the judge's `drivers`, a forecast band's backtest `path` (`blocks/forecast.py`) and a group model's `groups` with what sets each apart (`blocks/segment.py`). In CEAP: `services/internal/platform/api/models_view.go`, `GET /models/{name}/view` (it reads only models on the caller's Models list), MCP `get_model_view`, the page `web/src/pages/work/ModelViewPage.tsx`.

**Model page checks.** CEAP checks every listed model's page and row when the Models list is read, and records the hits under the family as a Quality issue "Model page": a page with no verdict against a baseline, a verdict with no baseline that does not say why, a chart with no recorded points, a model that lost to its baseline while its row does not carry the loss, and a row that does not say how the model does against its baseline. The Models surface check also records a model a recipe's flows trained that no list shows. In CEAP: `services/internal/platform/api/models_view_check.go`, `livemodels.go`.

**At stake.** The expected outcomes of the action that the model ranks, over the window the action covers, with the same count per week (divided by the window in days, times 7). The watch on open orders covers the orders open now, which are the orders of the last 60 days, so it reads "about 31 ... in the 52 orders open now, one 60-day window (about 3.6 a week)" and opens the same pin as the memo; a weekly campaign covers 7 days and shows a `derived` per-week pin. A blocked action gives 0 and the reason; a model no action uses says "None: no action uses it". It is not the effect of the action.

**Audit trail.** The append-only list of decisions: accept, edit or reject a proposal; start an action; approve or reject a live run; a model made champion or retired by a learn run; share, export or decide a memo; export a report; enable an app. Each entry stores who, when, what, the pins shown at that time (the "N pinned" button lists them with their values), a link to the object and a `unit`: the unit that owned the object at the time of the decision (since milestone 41e; `u_root` before). Each entry has an audit index item under that unit, so the trail of one unit's subtree reads without a scan. Items are `AUDIT#<account>` / `T#<time>#<id>`, written with `attribute_not_exists(pk)`. The API role has no `UpdateItem` or `DeleteItem` on `AUDIT#` items (an IAM deny), and the API has no route that changes an entry. A DynamoDB stream copies each new or overwritten entry to `s3://ceap-<stage>-audit-<account>/<account>/<time>-<id>.json`, a bucket with Object Lock in governance mode for 400 days, so an overwrite shows as a second object version. **What happened after** is read at view time: a readout uplift against a control group, the outcomes only for an action with no holdout ("they cannot show the effect"), a before-and-after readout worded "before and after, not a test", or model health after 14 days. Older histories (proposal decisions, run approvals, champions and app enables) are copied in once by `services/cmd/auditcopy`, marked "from before the audit trail".

## Model health (milestone 40b)

**Covariate shift.** The distribution of the features changes. PSI and KS measure only the change of each feature; they cannot show whether the relation between the features and the label stays the same. Only new labels can show that (concept drift).

**KS statistic (Kolmogorov-Smirnov).** The largest gap between two cumulative distributions of one continuous feature, from 0 to 1. CEAP uses it as an effect size, not as a test, and never reads its p-value. KS is not valid on features with many ties, so CEAP runs it only on the continuous features (`monitor/kinds.py`). Watch above 0.1, drifted above 0.2 (defaults, not measured).

**Null quantile.** The 95th percentile of PSI (or KS) that noise alone gives for a set of the same size: 500 draws of n records from the reference sample (seed 7). A feature is flagged only when its value is above the limit and above this quantile, or when its missing share moved by more than 10 points. With fewer than 500 scoring records CEAP marks no feature and says "Too few records to judge (n, need 500)". In CEAP: `draw_null` in `jobs/src/ceap_jobs/monitor/stats.py`.

**Reference distribution.** The bins of each feature and of the chances on the scoring records of the data version the model trained on: `build_scoring` on that version, the orders of its last 60 days. CEAP compares scoring records with scoring records; the labelled train split differs from open orders, so it would raise a false alarm. Continuous features get 10 quantile bins with duplicate edges removed, count features one bin per value 0 to 5 and "6 or more", the raw `category` and `region` strings their top 20 values and "other". It is saved as `REF#<version>` under the model, with a sample of at most 20,000 records and the saved booster in `s3://<artifacts>/models/brain/<model>/v<version>/`. In CEAP: `monitor.drift.build_reference`, called from `brain/job.py`.

**Prediction drift.** The model's chances on today's scoring records differ from its chances on the reference scoring records. CEAP measures it with PSI on 10 bins of the reference chances.

**Concept drift.** The relation between the features and the label changes. CEAP measures it only on new labels: examples rebuilt as for training whose label time is after the version's test set end. It bootstraps the AUC difference to the test set (1,000 draws) and marks concept drift when the upper 95% bound is below 0, or the lower bound of the calibration error is above 0.05. It needs 200 new labels with 20 positives; after a relearn the new test set covers the newest labels, so it reads "not measured yet" until later labels arrive. In CEAP: `monitor/concept.py`.

**Label delay.** The time from prediction to label. The health record keeps the newest label time, the predictions of the last 60 days that still wait for a label and the horizon (180 days for repurchase).

**Model health.** One record per model and data version, `HEALTH#<model>` / `T#<version>`: the drift per feature, prediction drift, skew, labels, concept drift and the shadow scores, each number a `job` pin of the monitor run. The state is `healthy`, `watch` (a flag on this version only, a feature in watch, or labels older than the horizon), `attention` (the same flag on 2 data versions in a row, or failed label checks) or `not_monitored`. CEAP raises `ModelDrifted` once per change of state (`HEALTHSTATE#<model>`), not once per version. In CEAP: `jobs/src/ceap_jobs/monitor/`, `GET /models/{name}/health`, `GET /models/{name}/drift`, MCP `get_model_health` and the page Models > model.

**Monitor gate.** The ingest sends `DatasetReady` after `MarkReady`. The gate state machine `ceap-<stage>-monitor-gate` waits 15 minutes; a later load of the same family restarts the wait, so a load of 5 tables starts one run. It then checks the caps before any Glue job starts: at most 2 monitor runs per family per day and USD 5.00 a month (`MONITORCOST#<family>`). At a cap it starts nothing and the model health page says why.

**Shadow inference.** On each monitored version CEAP scores the records of the last 60 days with what decides now (the champion, or the rule band rate) and with the challenger, and writes both to `shadow_<family>_<outcome>` (Iceberg, partitioned by data version). No action and no program reads a `shadow_` table. When labels arrive, CEAP stores a point of champion vs challenger: AUC on the same records with a 95% interval. It compares the two only with each other, never with the test set, because open records differ from reviewed ones.

**Challenger.** The previous champion (`PREV#`, written by `settle_champion` each time the pointer moves), else the newest version that passed the label checks and is not the champion, else none. The health page names which one it is. The monitor compares each model with the reference of the champion in use, else with its newest reference. On a replayed data version it uses only references learned on replayed data, so it can measure another version than the champion; every page names the champion from the one champion pointer (`MODEL#<model>` / `CHAMPION`, with `PREV#` as the version kept for roll back), and the health page says which version the check measured and why.

**Replayed data versions.** For the proof, CEAP replays Olist orders March to August 2018 as 6 monthly versions: each version sees only the orders, deliveries and reviews up to its month end. A seventh version, 107, plants a shift of +5 days on delivery for orders in RJ, and an eighth, 108, the same shift for orders in SP. The monitor flagged SP (PSI 0.390 on days from purchase to delivery) and missed RJ: RJ orders are a small share of all records, so the shift moved the whole distribution only to a PSI under the 0.1 watch line. The health page says this next to version 107. The labels are real; only the arrival of versions is replayed, and the planted version is labelled planted. The 6 months give few new repurchase labels, because the horizon is 180 days.

## Slice error analysis and the remedy ladder (milestone 40c)

**Slice.** A subset of examples that share one feature value or one bin. Continuous features get 5 quantile bins, count features one slice per value 0 to 5 and "6 or more", and `category` and `region` their top 20 raw values. Each feature also has an **other** slice (other values and missing ones), so its slices cover every example once. In CEAP: `build_slices` in `jobs/src/ceap_jobs/remedy/slices.py`. RFM segments are not sliced yet.

**Excess log loss.** The mean log loss of the model in a slice minus the mean log loss of a constant at the slice's own base rate. Log loss is higher where the base rate is near 0.5, even for a good model; the excess removes that effect. Above 0 means the model does worse in the slice than knowing only its base rate.

**Slice error analysis [Where the error comes from].** When the monitor flags drift or concept drift, CEAP measures the excess log loss of every slice. It uses the new labelled examples when there are at least 200 with 20 positives, else the test set, and says which one. It splits the examples into two random halves (seed 7), ranks all slices on half A and confirms only the top 10 on half B: a slice is shown when the lower bound of its excess on half B is above 0 at the 99.5% level (Bonferroni over 10, 2,000 bootstrap draws). Slices under 200 examples or 20 positives are skipped and counted. A lower bound that rounds to 0.000 does not count as above 0 (`MIN_LOW`, 0.0005). The slices score the chances of the version the monitor measured (the rule's band rates when the rule decides), with the features of the checked data version, so on a planted version a slice the shift moved shows a large calibration gap while What CEAP learned shows each version's own test set without the shift. With 0 examples the analysis reads "Not run" with the reason, never "no slice holds more error"; a goal model has no examples yet, because the monitor does not build goal labels. Slices that hold the same examples show as one row. For each shown slice CEAP gives the examples, positives, AUC, calibration gap (mean chance minus observed rate), excess with its interval, error share and row share. Error shares add up to 1 only within one feature's slices. It also ranks features by **drift impact**: the feature's weight in the model times its PSI, for features above their noise limit, as a share of all such features. In CEAP: `GAPS#<model>` / `T#<data version>`, `GET /models/{name}/gaps`, MCP `get_model_gaps`, the page Where the error comes from.

**Remedy ladder [Remedies].** The fixed order of repairs for a model that got worse, cheapest first: 0 the rule decides, 1 recalibrate, 2 retune the threshold, 3 retrain on a recent window with replay, 4 fix features, 5 a new model. CEAP picks the lowest rung whose trigger holds and that applies on the path: rungs 0 and 1 apply only on the brain path while a model decides. The pure function is `remedy.Decide` in `services/internal/models/remedy/ladder.go`; the API calls it on each health record (the `ModelChecked` event) and the weekly learn run gets its answer in the plan. The rung it picks is the model's next step on Models, on the health page and on Remedies.

**Remedy mode.** `off` runs nothing and the weekly relearn trains nothing for the outcome. `propose` (the default) lets rung 0 run on its own, because the rule is the baseline every model must beat; every other passed gate waits for a person. `auto` also lets rungs 1 to 3 run on their own, each within its cap per model per month: recalibrate USD 0.10, retune USD 0.05, retrain USD 2.00 and one retrain a week. A rung that would pass a cap becomes a proposal. Rungs 4 and 5 always wait for a person and change no model.

**Rung gate.** The test a repair must pass, on records the repair did not see, before it changes what an action uses. New labels are split by label time: the oldest 70% to fit, the newest 30% to judge. Rung 0: the lower 95% bound of (rule minus champion) top-10% gain is above 0. Rung 1: a new isotonic map has calibration error at most 0.05 on the newest 30%, and the lower 95% bound of (current error minus new error) is above 0. Rung 2: a risk cut picked on the oldest 70% does not lower the positive rate above the cut on the newest 30% (lower 95% bound at least 0). Rung 3: the champion bar against the rule, plus an AUC gain over the current champion with its lower 95% bound above 0, both on the retrain's own test split. In CEAP: `jobs/src/ceap_jobs/remedy/gates.py` (rungs 0 to 2, in the monitor) and `remedy/retrain.py` (rung 3, in the learn run).

**Replay (training).** Older examples mixed into a training window of recent ones, so the model does not forget patterns that are rare in the window. Rung 3 trains on the newest 180 days of examples by label time (repurchase: 365 days) plus a 30% sample of the older examples (seed 7). Its test split is the newest 20% of the window, so it shares no example with the training window or the replay sample; a test checks this. This is not the replayed labels of the `review-request` program (Simulated labels) and not the replayed data versions of the proof.

**The weekly relearn is rung 3.** The Monday 03:00 UTC relearn of each family is the retrain rung for every outcome with a champion. In `propose` mode a passed gate saves the new version as `proposed` with a `PROPOSAL#3` record, and the champion stays; in `auto` mode it becomes the champion and the old one is kept in `PREV#`. An outcome with no champion yet is loop 1 and promotes by the champion bar, as before.

**Roll back.** A passed rung writes a new version: the champion pointer for rung 3, or an override (`REMEDYSTATE#<model>`, with its own version) for rungs 0 to 2. Roll back moves the pointer back to `PREV#` and keeps the version it left there, or restores the previous override, and writes an audit entry. CEAP rolls back a retrain on its own when the previous champion, now the challenger, beats it on AUC with the lower 95% bound of the gap above 0, on at least 500 newly labelled shadow records within 3 data versions; with fewer it says "Not judged yet". Repurchase labels arrive after 180 days, so a person rolls repurchase back.

## Who may run and read the learning (milestone 41b1)

The learning parts above act on objects that a unit owns (`docs/05-entities.md`, Organize). Since milestone 41b1 every call that acts for a person passes one guard first.

**Right.** What a role allows on an object: `read`, `analyse`, `build`, `approve` or `administer`. Training and relearning a model (`POST /models/{name}/train`, `POST /datasets/{id}/brain/learn`) need `build`; reading a model card, its health or its drift needs `read`. In CEAP: `services/internal/platform/org/model.go`.

**Guard.** The generated layer in front of the API handlers: it reads the person from `sub`, decides each declared object with `access.Decide`, then calls the handler or answers 404, 403 or 409. The web app, the MCP tools, the ops agent and the scorer all call it; scheduled events run as the system on their own path. In CEAP: `services/internal/platform/access/guard_gen.go`, written by `services/internal/platform/access/gen` from `api/openapi.yaml`.

**Shadow refusal.** In stage mode `log` the guard logs what mode `on` would refuse (`access_denied_shadow`, with the operation, person, object, right and status) and answers as before. In mode `on` it refuses and logs `access_denied`.

**Run approval rule.** A live run of a program, and an approval token for it, needs `approve` on the program's owning unit, or a place on the program's run approver list with `build` there. A token is checked again at each use, so it stops within 60 seconds of its granter losing the right. In CEAP: `access.Guard.RunApprovers` in `services/internal/platform/access/rules.go`.

**Unit reach (milestone 41b2).** Mining a family's questions, finding its links, refreshing its data home and relearning its brain run for the unit that owns the family's main dataset. They read only datasets in that unit's reach, so mining `olist_*` in Orders and delivery never finds `paysim` in Fraud. A dataset of another unit joins the family only through a `use` grant, and on a hashed personal key (`__h`) only when the grant has `joinHashed`. In CEAP: `access.Decider.ObjectReach` and `Reach.Linkable` in `services/internal/platform/access/reach.go`, used by `admitIn` in `services/internal/platform/api/reach.go`.

## Learn any outcome (milestone 44c)

Since milestone 44c the brain learns any label column, not only the shop outcomes. Every run goes through one gated workflow, and nothing scores or acts before a person accepts.

**Outcome spec.** The outcome to learn: the label table and condition (`is_fraud = 1`), the entity key and time, an optional population (`payment_type = 1`), the history key, the leakage columns and the rule. A label column the miner finds becomes a spec by itself; a person may also name one with `POST /datasets/{id}/brain/learn` and a body. Checks run before any spend: the columns exist, the conditions pass the condition grammar, no leakage column is a feature, and the table has a time column. In CEAP: `services/internal/models/brain/spec.go`.

**Default features.** The row's own numbers; categories with at most 1,000 values as their share of the train window; the hour and weekday; and per history key the count, sum, mean and largest amount, the exact distinct merchants and categories, over 1, 7, 30 and 90 days, plus the days since the key's previous row. Every window ends strictly before the row, so rows at the same time never see each other. Keys, ids, `__h` columns and raw times are never features. The pass runs once over all rows before any sampling; at most 200 features are kept, ranked by variance on the train sample. In CEAP: `jobs/src/ceap_jobs/brain/generic.py`.

**Windows, sample and training.** Train is the oldest 60% of rows by time, calibration the next 20%, test the newest 20%. Train and calibration keep every positive (up to 1,000,000) and up to 20 negatives per positive (5 for a first model), at most 5,000,000 rows, each weighted by its inverse sampling rate. The test window is never sampled. XGBoost (`hist`) trains in Glue with the weights and no `scale_pos_weight`; a search of up to 8 settings is picked on the weighted calibration window, and isotonic calibration is fit there. The bar: 500 positives and 500 negatives in train, and 100 positives in test. In CEAP: `jobs/src/ceap_jobs/brain/outcome.py`, `jobs/src/ceap_jobs/learn.py`.

**Judge.** The model and the rule score every test row in Spark. Scores go into 10,000 bins, half at row quantiles and half at the positives' quantiles (44c.0.4 measured a PR-AUC error of 0.0000 this way, against 0.0026 for equal bins). PR-AUC, recall in the top 0.5%, AUC, calibration error over 20 chance bins and the Brier skill score come from the bins, and their 95% bounds from 1,000 multinomial resamples of the bin counts. A rare outcome (under 5%) passes when the lower bounds of the PR-AUC gap and the recall gap are above 0, the calibration error is at most a fifth of the test base rate, and the Brier skill lower bound is above 0. Other outcomes keep the AUC gap, the top-10% gain of 10% and a calibration error of at most 0.05. A feature whose AUC alone passes 0.98 on the train sample is left out as suspected leakage. In CEAP: `jobs/src/ceap_jobs/trust/bins.py`.

**Rules baseline.** The source's own flag when the family has one (`is_flagged_fraud` on PaySim); for card payments the rank average of the amount against the card's 90-day mean, the merchant code's fraud rate in the train window and the distinct merchants in the last day; else the label rate of the strongest category in the train window.

**Capped first model.** When a version settles and a label has at least 600 positives, CEAP claims `FIRST#<outcome>#<version>` and runs one Flex Glue step with a 0.50 USD cap that the gate enforces on the step's largest cost. It writes only `trees.json` under `models/<outcome>/first-<version>/` and its card. Accept on a passed card makes it the champion with no retrain; otherwise Accept starts the gated run. The team switch `autoTrainFirstModel` in Settings > Organization > Limits turns it off. In CEAP: `services/internal/models/brain/first.go`.

**Workflows.** `ceap-<stage>-brainlearn` routes a shop plan, a first model, or a gated features step then a learn step on G.2X; each step is sized from the rows by the measured 44c.0 rates and reserved through the 43b gate. `ceap-<stage>-outcomescore` rebuilds the features of a new version and scores it with the champion, writing `ceap.ds_<id>__score_<outcome>` (key, chance, band, alert flag at the 0.5% budget, model run). The API starts the score once per version (`SCORE#` claim) after each settled version. In CEAP: `infra/lib/brain-states.ts`, `jobs/src/ceap_jobs/score/outcome.py`.

**Drift.** Each scored version writes a 40b health record: the PSI of the chance and of the top 20 features against the champion's test window, counted in Spark. A flag starts one challenger per version (`DRIFT#` claim); it replaces the champion only through the same gate. In CEAP: `jobs/src/ceap_jobs/monitor/outcome_drift.py`.

## Stage slots (milestone 44d)

Since milestone 44d an app may replace one stage of one accepted outcome: its features, or its model with the scorer. Clean and tune are not slots. Every stage keeps its default, and an app becomes the stage only as champion.

**Manifest.** A stage app declares `provides.stages`: the stage (`features` or `model`), the outcome kinds it serves, the runtime (`glue`), its entry file in its own `features/` or `model/` folder, its cost rate in rows per worker second, the numbers it reports, and for a model its output (`trees` or `scores`). A stage app provides nothing else and may not name a host. In CEAP: `services/internal/platform/app/manifest.go`. The catalog ships `features-sql` (your SQL over the slot input), `fraud-check-features` (a copy of the Fraud check app's `features.sql`; the Fraud check app itself is unchanged), `logistic-model` (a weighted logistic regression that writes scores) and `slot-probe` (a test app that tries each forbidden read).

**Run.** `POST /datasets/{id}/brain/slots` with the outcome, an installed app and the stage starts `ceap-<stage>-slotrun`. The outcome needs a champion. The run uses the data version the champion learned from. Three gated Glue steps follow, each sized from the rows and the app's rate: the brain job writes the slot input, the slot job runs the app, and the brain job checks and judges the output. On every path the workflow then deletes the run's slot tables. The card is `SLOT#<outcome>#<app>`; the Brain page shows it beside the outcome. In CEAP: `services/internal/models/brain/slot.go`, `infra/lib/slot-states.ts`.

**Slot input.** It lives in its own table bucket, `ceap-<stage>-slot`, namespace `ceap_slot`, tables `run_<id>_*`. A features app gets the version's rows with `entity_key` and `label_time` first; the label columns, the leakage columns, CEAP's own `_` columns and every raw column that has an `__h` twin are left out. A model app gets `run_<id>_fit` (the weighted train and calibration sample with labels) and `run_<id>_test` (the test window with no label column). The test labels stay in the CEAP namespace. In CEAP: `jobs/src/ceap_jobs/slot/inputs.py`.

**Slot role.** `ceap-<stage>-slot-<region>` runs the slot job, one run at a time. It reads and writes only the slot table bucket, reads and writes only `slot-models/` in the artifacts bucket, and reads its app's code. It has explicit denies on landing (`uploads/`, `imports/`), on `models/`, on the lake table bucket and its catalog, and on the personal store. The job runs in a Glue connection on a private subnet with no internet or NAT gateway; S3 goes through a gateway endpoint, and Glue, S3 Tables, Lake Formation, STS and Logs through interface endpoints. So an app cannot install packages or reach a host. In CEAP: `infra/lib/slot-role.ts`.

**Checks.** A features app returns one row per input row, keyed by `entity_key` and `label_time`, with number or text columns only. CEAP then runs the leak check: the app also ran on three cut inputs, each with every row at or after a cut time removed, at the 25th, 50th and 75th percentiles of the test window. For a sample of 10,000 keys before each cut, every feature must equal the full run's. The single-feature AUC guard of the default stage then drops any feature whose AUC alone passes 0.98. In CEAP: `jobs/src/ceap_jobs/slot/judge.py`.

**Judge.** In the same run the default stage learns on the same version, windows and test rows. The app's features (or its scores, calibrated by CEAP on the calibration window) are judged by the same gate against the rule, and the app's test scores against the default's on the same rows. The app becomes the champion when it passes the gate and the lower bound of its gap over the default (PR-AUC for a rare outcome, else AUC) is above 0. What the app reports about itself is shown beside CEAP's numbers and never used. A scores-only model app is judged but never promoted, because CEAP cannot score a new version without it.

**Proof on dev (2026-12-18).** PaySim `is_fraud`, data version 2: 6,362,620 rows, 1,293,535 test rows with a unique key, rule `is_flagged_fraud` at PR-AUC 0.006. Each run took 12 to 17 minutes and 0.14 to 0.31 USD of Glue.

| App | Stage | PR-AUC | Default PR-AUC | Gap over default, 95% | Result |
|---|---|---|---|---|---|
| `features-sql` (balance errors and empty-account flags) | features | 0.994 | 0.953 | +0.037 to +0.045 | passed; leak check 30,000 rows at cuts 377, 398 and 479; champion |
| `fraud-check-features` | features | 0.960 | 0.953 | +0.005 to +0.010 | failed: calibration error 0.00066 is over a fifth of the base rate |
| `logistic-model` | model | 0.142 | 0.953 | -0.821 to -0.799 | failed the gate and lost to the default |

The `slot-probe` app was refused on all nine tries: landing `uploads/` and `imports/`, a read and a write under `models/`, the lake table and its catalog entry, the other tables of the lake catalog, the outcome's feature table, and `https://example.com` ("Network is unreachable").

**Scoring through a features-app champion.** When a features app becomes champion, CEAP keeps the app, its config and its cost rate on the champion. A new version then scores with no person action: the home refresh starts a slot run in score mode, which copies the new version's rows once (no cuts), runs the app under the slot role, checks its output against the same contract as a judged run, copies the app's features beside CEAP's labels and scores them with the champion. The slot tables are dropped as in any slot run. A champion promoted before its config was kept cannot run its app; its score record says so and asks for the app to be judged again.

## Models as a rung of the question engine (milestone 46c)

A model that passed its judge also answers a question on the Actions page:
which rows it ranks highest for its outcome, its AUC on held-out rows
against the best one-column rule, and the drivers that go with a high
score. Drivers that follow from the label definition are left out. The
answer is *observed*, never a cause. Its confidence is 0.3 times
(AUC - 0.5) / 0.25, capped at 1, and under AUC 0.65 it says "use it for
ranking only". The numbers come from the model card, not from a cube
query. On dev: the taxi tip model, AUC 0.58 against 0.53 on 105,097,379
held-out rides, and PaySim fraud, AUC 1.00 on synthetic data.

## Models that end in an action (milestone 46d)

A champion either feeds a business action or says why none reads its
scores. A transaction or customer model leads its own action, such as a
review queue within the alert budget. A trip or log model names nobody to
act on, so it reads "No action uses these scores" with the reason. The
model card gives its alert count as a share of the scored rows and the
budget it came from (the top 0.5%). Under AUC 0.65 the card and the action
read "weak: use for ranking only". A guidance test is measured by matched
zone pairs, not by a model: its effect is *proven by test* only after its
stated duration on rows dated inside its window, and a replay of past data
is labelled "replay, not a test".

## Questions asked in the background (46.P)

A question run that is not stored for the current cube, role, goals,
outside data and models starts in the background. The read says
`asking`, and the page polls until the run is stored. A run that fails
keeps its reason for 3 minutes, then the next read starts it again. Each
answer names its own where: the segment, band, type, month or zone it
ranks first, so a business action never says "the segment the answer
names". A model learned from a label column reads by its outcome ("the
fraud model"). The phrasing keeps the template words when a value reads
right only beside its column name (Yes or No) and for a pair of counts.
In a score, CEAP's rows and the features app's rows pair only on keys
that name one row on each side.

## Model recipes (milestone 50)

A **model recipe** says what a model is for and how its picks reach people or places: the purpose (`forecast`, `classify`, `rank`, `segment`, or the finders `anomaly` and `changes`), the unit it picks (a zone-hour, a customer, a card and so on), one setting block per step, the control-group kind, the approve mode and a rate limit. The recipe store is `services/internal/models/modelrecipe`; the JSON shape is in `modelrecipe/testdata/recipes/`. A recipe compiles to the model specs CEAP already ran: a brain spec for a column label, a shop plan outcome for an event label such as "an invoice in the 90 days after the as-of day", a program for a ranked model, forecast settings or segment settings. Every saved version is stored once and never changes (`VERSION#`), and so is every trained model (`MODEL#`).

**Units (fix round AZ).** The unit comes from what the key names, for any data: a key whose column words name a known entity (zone or place, subscriber, card, account, order or invoice, trip, customer, client, buyer, shopper or user) picks that entity, and a key that names none, such as `row_id` or `shipment_id`, picks the rows of the recipe's own table (`row`, `modelrecipe.unitOf`). A row unit is counted by the table's own row noun, so a fraud label on `card_history` reads "Predict which · card payments" and its lists count card payments (`recipes_noun.go`). A row is not a person: opt-outs, events and online serving stay with person units. Its list may still name people, so like a list of orders it shows counts only, takes no code send (a save that names one is refused, `checkCode`) and holds back a salted share (`Recipe.NamesPeople`). The family gives the row unit its key from the first column that names one row of its table (`check.NamesItsRow`), else the key CEAP read for the table. CEAP's own recipe page check flags any recipe whose unit names an entity its key does not name, for example "The recipe calls what it picks customers, but its key row_id names no customer" (`modelrecipe.UnitMismatch`). The hourly sweep corrects such a recipe when CEAP made its newest version (filed, migrated, remedied or corrected before): it writes a new version with the kind the key names (made how `unit`, by CEAP), and moves a live pointer that held the old version onto it with the same model (`Store.CorrectUnit`). A version a person made keeps its unit, and the page check keeps saying so. The Recipes list gets each recipe's `unitKind`, so a classify recipe on people reads "Predict who" and any other "Predict which".

**Flows and blocks.** Each recipe runs as three Step Functions flows, `ceap-<stage>-recipe-train`, `-score` and `-experiment`. Each flow is a chain of blocks:

| Flow | Blocks |
|---|---|
| Train | data, features, target, train, judge, accept |
| Score | score, store, monitor, filter, select, arm, send, measure |
| Experiment | setup, trial, compare, promote |

Each block writes one checked output, `executions/<run>/<block>/output.json`, with its counts, cost, a sentence in words and its data; the contracts are in `modelrecipe/contracts/` and are shared with Python (`jobs/src/ceap_jobs/blocks/contract.py`). A block reads only the output before it and the side inputs its contract declares; any other read fails it. Target, train and trial run on Glue and pass the budget gate first; the other blocks run in the `blockrun` Lambda (`services/cmd/blockrun`). The flow is checked before the first block, so a swapped block that does not fit is refused before any spend. A save runs the same checks the run makes (`modelrecipe.RunProblems`): every block version it names is stored, every data version a block names is its table's current one, every column a block names is in its table with the type its setting needs and every required setting is set at any depth (`modelrecipe.ColumnProblems`, driven by each settings field's `col` tag), the recipe compiles, and a column label names a time column and columns its table has; a recipe that fails one is refused on save with the reason in words, and a stored recipe that fails one shows "Its next run would be refused" in its checks. Only words CEAP wrote reach the owner: a failure with CEAP's mark (`permanent:`, `BlockError:`, `refused:`) keeps its words, an access denial says which data could not be read and that it is an access problem, and any other text reads as an unexpected error of the step that stopped, with the raw text written to the stage's log first, once, with the run and block; no ARN, account id, path or request id is shown, a clause of SDK text inside CEAP's words reads by its kind, and every API reply (block outputs, candidate reasons, judge sentences, errors) passes through the same read rule, so stored runs read the same way. At most 4 recipe flows run at once per account, and a scheduled flow that fails 3 times in a row pauses its schedule. Every block publishes `Runs`, `Failures`, `DurationSeconds`, `RowsIn`, `RowsOut` and `Rejected` in the `CEAP/Recipes` namespace. Train schedules default to weekly for models and to each new data version for finders; a 15-minute tick starts them.

**Live pointer.** One item per recipe, `LIVE`, names the live recipe version and its champion model. Only the recipe store moves it, by one of four moves: `accept` (a person accepts a version), `auto_promote` (a train run on the live, unchanged version passed, or a recalibration), `rollback` and `retire`. Each move writes a backup and a `MOVE#` item first, and the old champion items become read copies of `LIVE`, so there is one writer. The first train run of a new recipe stops at accept and waits for your **Accept**; the page and `POST /families/{id}/recipes/{rid}/accept` do the same. A failed judge keeps the champion. For a zone-hour recipe Accept first matches zone pairs (`PAIRS#`), and the pointer moves only after that passes.

**Judge.** Each purpose has its bar. A forecast must gain at least 10% WAPE over the same hour a week earlier, in both bands (days 1-7 and 8-14), over 8 folds, on its main measure; the gains of every measure are kept. A classify model uses the gate of "Learn any outcome" above (AUC gap, top-10% gain at least 10%, calibration error at most 0.05), on a later time window than it trained on. A segment must reach an ARI of 0.8, and a rank model must gain at budget.

**Filter.** The filter block runs on every scored unit, in this order: eligibility (the exclude list and cool-down days), opt-out, quality (a missing or out-of-range score), trust (a person the anomaly finder flagged), then the recipe's own rules such as `rides >= 50`. Each rejected unit keeps one reason, and kept plus rejected equals scored. The rejects go to `ds_<family>__rejects_<recipe>`, and person lists sit in the personal table bucket.

**Select, arm and send.** Select picks by one rule: `top_n`, `top_n_per_group`, `bottom_n`, `bottom_n_per_group`, `score_at_least`, `score_at_most`, `peak`, `segment_in` or `program`. The arm block, the only one that reads the arm secret, marks the control group: `pairs` (each picked zone-hour has a held twin zone at the same hour), `salted` (a hashed share of the people, 20% in the retail proof) or `program`. The list goes to `ds_<family>__targets_<recipe>`. Send delivers through the arbiter's day budgets (one action per person a day, 10 per zone a day) with the approve mode: `every_run`, `first_run` or `accepted_version`. `list_only` writes the list and sends nothing.

**Measure.** A real list reads "measuring, N of M days" until its window ends, then the effect against the control group with its 95% interval. A practice run has no interval: it compares the picks with a simple pick of the same size on the rows after the origin, for example the same hour last week for zone-hours, or a random pick of the buyers known on the as-of day.

**Practice mode.** A practice run reads the data up to a past origin and sends nothing ("Practice: nothing was sent."). A practice train run writes what its own model forecasts or scores at that origin: a forecast to `ds_<family>__find_forecast_replay` under run id `<recipe>-m<model>`, and buyer scores of every order up to the as-of day to `score_<dataset>_recipe_<recipe>` (`write_practice_forecast` in `blocks/forecast.py`, `write_practice_scores` in `blocks/event.py`). The practice score flow on the same origin reads these, so its list comes from the recipe's model. The shown forecast does not change. A run-mode score still reads the finder's forecast or the outcome job's score table.

**First proofs (dev, 2026-12-22, practice mode).** Three recipes ran one train run, one score run and a practice measure each on a past origin, and the owner accepted each on its recipe page. Nothing was sent.

| Recipe | Judge | Target list | Practice measure | Cost and run time |
|---|---|---|---|---|
| NYC yellow busy zone-hours (`forecast`, rides and speed, origin 2016-06-02) | rides WAPE 0.112 against 0.138 for the same hour a week earlier (gain 18.6% days 1-7, 18.9% days 8-14); speed gain 25.4% and 25.7% | 10 zone-hours by the peak rule, 7-9 June 2016 in zones 236 and 237, each with its held twin (161, 186) | +1.1% more rides than the zone-hours the same hour last week would pick | train 0.12 USD, 12.9 min; score 39 s |
| NYC yellow slow zone-hours (`forecast`, speed first) | speed gain 25.4% and 25.7% | 10 slowest zone-hours a day with at least 50 rides, 3-16 June 2016: 140 treated, 140 held | +10.7% speed against the slowest hours of the same hour last week, so these picks were faster, not slower | train 0.12 USD, 13.3 min; score 48 s |
| Online Retail repeat buyers (`classify`, repurchase in 90 days, as-of 2011-09-01) | AUC 0.792 against 0.722 for days since the last order (gap +0.057 to +0.083), top-10% gain 12%, calibration error 0.034 | top 500 of 5,239 kept buyers: 391 treated, 109 held out | picks ordered again 43.3 points more often than a random pick of the same size | train 0.04 USD, 7.0 min; score 19 s |

The slow-hour result shows the limit of a speed forecast: the forecast's slowest hours were not the slowest hours that happened, so a practice run tells you this before any send.

**Block apps.** The features, score, select and send blocks can run your own code; see [the App Store](08-app-store.md#block-apps-milestone-50).

## Learn from any kind of data (milestone 51, being built)

Milestone 51 lets a recipe learn from text, images and video as well as tables, on SageMaker beside today's Glue path,
which does not change ([spec](../.kiro/specs/51-learn-from-any-kind-of-data/requirements.md)). Each lane writes only
its own subsection below.

### Inputs, learners and backends (lane I, built 2026-12-24)

- **Input kind.** A recipe's features block may list its inputs, each a column with its `inputKind`: `tabular`,
  `text`, `image` or `video`. A recipe that lists none is tabular, as every recipe was before.
- **Learner and backend.** A recipe names no learner or backend. An owner may pin one on the train block
  (`learner`: `xgboost`, `embed_xgboost`, `finetune`, `kmeans`, `embed_kmeans` or `app`; `backend`: `glue` or
  `sagemaker`), and a pin the data cannot support is refused on save with the reason. For example, an `xgboost` pin on
  a recipe with an image input reads "the xgboost learner reads tabular columns only, and this recipe reads image,
  tabular inputs".
- **Candidates.** When the rule picks more than today's Glue flow, every candidate is fit, kept with its numbers and
  its reason, and judged by one judge step on the same test rows. The winner is the model of that version. When no
  candidate passes, the champion stays.
- **Budget.** Every SageMaker, Bedrock batch and endpoint task reserves against the stage compute budget an owner
  sets (`limits.computeUsd`); a run whose estimate would pass what is left is refused before anything starts.
- **How a version was made.** Each model version records its input kind, learner, backend, split, data version and
  job; a version trained before milestone 51 reads "not recorded" for each of them.

### Input kinds and object sets (lane K)

- **What kind each column holds.** The profile reads the values, never the names. Long, varied, many-word strings
  are text; short codes and labels stay tabular; S3 URIs whose objects start with image or video bytes are images or
  videos. Every column says why, for example "free text: median length 53 characters, 89% distinct, 11.7 words per
  value". Recipe inputs and the backend rule read these kinds from the profile.
- **When things happened.** A table has an event time when one of its time columns spans at least 20 distinct days.
  Once a label is known, only labelled rows count. An image folder has none, so its split is by hash; a dated table
  keeps today's time split.
- **Images and video as data.** Point CEAP at a folder. With a manifest, its columns (labels, captions, segments of
  a clip) become normal columns; without one, CEAP lists the folder. Objects stay where they are. Each row carries the
  object's type, size, image size or clip length and frame rate. CEAP keeps a file only when the whole file is there
  and decodes: every image is decoded in full (a JPEG by two decoders, one of them strict; HEIF/HEIC and AVIF
  photos too), and a clip's first
  frames and three frames spread through it are decoded. A cut file, a header with no body or a body that does not
  decode is skipped and named with the reason, and so is an image that declares more than 89,478,485 pixels,
  before any decoder reads it. Limits: WebM, MPEG and FLV clips are skipped; bytes that every decoder reads as a valid picture can be kept (raw
  pixels in a BMP or an uncompressed TIFF, random VP8 data in a WebP, a change inside JPEG scan data that still
  forms valid codes, random bytes inside a HEIF photo's tile data).

### Embeddings (lane E)

**Embedding.** A list of 1024 numbers that places values with similar meaning close together. CEAP embeds a text
with Titan Text Embeddings V2 and an image or a video span with Nova Multimodal Embeddings, once per distinct value:
the cache key is the model plus the masked text, or the object, its version and the span.

**Masking.** Before a text is embedded, every personal value found by the shared patterns (`patterns.json`) is
replaced by its kind in brackets, such as `[email]`. The rest of the text is still used. A phone is found by how
it is written, in any country: `+` or `00` and an international length, a trunk `0` and a national length, 9 to 12
digits in groups, or 9 to 12 plain digits. A phone word just before it (tel, call and their forms in many languages)
widens this; an ID word (isbn, order, sku) or an ID token (a hash) rules it out. Dates, decimals, IP addresses and
counts are never phones. Brackets around a phone, or around the sentence that holds it, never hide or split it. An international prefix (`+49`, `0049`, `011 49`) is part of the phone whatever separator follows it, and is masked with it. No list of countries is used.

**Groups.** CEAP clusters up to 5,000 embeddings of a column into 2 to 8 groups. It names them (Bedrock, from 5
examples) only when two halves of the sample agree on the groups with an adjusted Rand index of 0.8 or more; code
writes every number.

**`embedding_share` drift.** The share of today's values that fall nearest each training group, compared with the
training shares by PSI. A move larger than chance (the 95th percentile of PSI on random draws from the training
shares) and above 0.2 reads as drifted.

### SageMaker training (lane S)

- **Where it learns.** A SageMaker candidate trains in CEAP's own private network, which has no route to the
  internet. Its code, its pinned image and its fine-tune base all come from inside the account.
- **What it learns from.** One export of the run's train, calibration and test windows, made once per run and read by
  every candidate, so each candidate learns and is judged on the same rows.
- **Trees.** XGBoost on SageMaker trains on the whole train window, binary or multi-class, tries today's eight search
  settings and keeps the best on the calibration window. Its trees are saved as `trees.json`, the file today's Go
  scorer reads.
- **Fine-tunes.** A text base is fine-tuned with a binary, multi-class or rank head on the text columns of the
  recipe. Images and video are not fine-tuned yet.
- **Isolation.** Each family has its own SageMaker role. A job of one family cannot read another family's data.
- **A machine that fits the data.** CEAP picks the training machine from the size of the data it measured: its rows
  and columns. A small table trains on a 16 GB machine, a table of tens of millions of rows on a larger one, up to
  1 TB. Data no allowed machine holds is refused before anything starts, with its size and the limit. The job checks
  again on the rows it reads; if they still do not fit, it learns from a share of the train rows that does, and the
  share is recorded with the run. A job that still runs out of memory says so in plain words on the run.
- **Before any spend.** CEAP reads the quota of each instance type; a type whose quota is 0 is refused with the quota
  to ask for, and a run waits for a free slot rather than starting past the quota.
- **Interrupted jobs.** Jobs save their progress; a spot interruption or a stop resumes from the last save.

### The backend rule, split and judge step (lane J)

- **How rows are split.** A table with an event time splits by time, oldest 60% to train, as today. A table with
  no time, such as a folder of images, splits by a seeded hash of each object, so all segments of one image or
  clip stay in one window and no test object was seen in training. The card says which split ran.
- **Where a model trains.** One rule picks it from the data alone: tabular data with a yes or no label that fits
  one Glue job trains as today. Bigger tabular data, a label with three or more values, or a text, image or video
  input trains on SageMaker, where several learners compete, simplest first.
- **How the candidates are judged.** One judge step compares every candidate on the same test rows with the same
  gate code Glue models pass. A label with many values keeps the classes with enough rows and folds the rest into
  `other`; with fewer than two classes left the run is refused and says the counts. A media model that looks
  perfect fails when a small model of the file's own size, format and name finds the label too, because the label
  then leaks through the file. A more complex model wins only when it is clearly better than a simpler one.
- **A test set of any size.** When the export holds more than 20,000,000 cells (rows times columns, over the three
  windows; `CELL_CAP` in `jobs/src/ceap_jobs/blocks/judge_step.py`), the judge keeps every window and score file in
  Spark (`blocks/judge_big.py`) and the driver gets only summaries whose size does not grow with the rows. Below the
  cap it reads the windows whole, as before. Above the cap, per measure:
  - Exact on every row: the score checks (missing, extra, repeated, not finite), the split check, the class counts
    and folding, the rule, the WAPE gain, the log loss, the confusion counts, the value at budget, the AUCs (from one
    sorted pass over the distinct scores) and the ROC, gains and precision curves. Rows tied at the budget cut or at
    an equal-count calibration bin edge break by row id, as on the per-row path.
  - The gate's cells: the same `build_cells` and `judge_cells` that judge a Glue model on its full test window.
  - Isotonic calibration: the 1,000 block edges are Spark quantiles, each within 0.01% of the rows of its exact
    rank; the block sums and the merge are exact. The top-label calibration error uses the same quantile edges.
  - Resampled bounds of a multi-class gap, a log-loss skill and a WAPE gain: 1,000 Poisson resamples of 500 buckets
    of rows (a seeded hash of the row id) instead of single rows. A class's AUC inside a resample uses 200 score
    bins, and the draws are shifted so the full-data value is the exact AUC gap.
  - The metadata-only leak model trains on a seeded sample of at most 1,000,000 train rows and is measured on every
    test row.
  - The run log prints the driver's peak memory (`judgeMemory`) and the cell count.
  - On both paths an export in which a row id repeats is refused with the count, because every candidate's scores
    are matched to the rows by that id.
- **The same inputs give the same card.** Spark reads files, splits rows into partitions and merges partial results
  in an order that can change from run to run. So on both paths the judge first puts the rows in a fixed order: the
  per-row path sorts each window by row id after the read, and ties at any cut, rank or equal-count bin break by row
  id. Every Spark quantile sketch (the gate's bins, the rule's ranks, the calibration blocks) and every cell build
  reads one partition in that fixed order, and the Spark-path sums are exact decimals. Two judge runs on the same
  export and scores therefore write the same numbers to the card, digit for digit
  (`test_shuffled_rows_give_the_same_card_numbers` shuffles the rows and their partitions and checks this for
  every purpose).
- **The card.** Every version, Glue or SageMaker, gets a card with the verdict, each gate check with its number
  and bar, every candidate and why it lost, the split, and the cost. The baseline is described by what the columns
  are, never by their names.

### Serving SageMaker versions (lane V)

- **Batch scores.** When the live model was trained on SageMaker, the score block runs the serve job, an entry of the
  recipe Glue job. It builds every population row with today's feature code and the version's own frequency codes,
  then scores it. Trees are scored in the job by the same rules as the Go event scorer. A fine-tuned network scores
  on SageMaker Batch Transform on CPU (`ml.m5.xlarge`), until a GPU transform quota exists. The scores go to
  `ds_<family>__serve_<recipe>`, and the score block reads them as it reads a Glue version's.
- **The batch score per event, or a refusal.** The serve job also writes what the event lane needs: the version's
  serving file (its features, codes, clock column, history rules and calibrator), each history key's earlier rows
  and, for features no event column gives, each scored row's own stored features. For a SageMaker version, the
  event lane builds the row from the event with that one shared step (`recipefeatures`). A row built from the
  record and history gets the `score` and calibrated `chance` batch wrote for it. Stored features describe one
  scored row (an order), not its unit (a customer with many orders), so they are read only for the row the event
  names, by an `entityKey` field or by the data's own key columns (an `invoice`, or a table's key columns). An event
  that names no scored row, or a row batch did not score, is refused in words and nothing is scored. A version trained on Glue keeps today's event path, unchanged.
- **Endpoints.** A network that is the live model of a recipe whose score block serves online gets one endpoint,
  `ceap-<stage>-<recipe>`, with one production variant per version (`v<N>`), so every reply names the version
  that answered. A move writes LIVE first; the endpoint follows at once after the move, even when a write after LIVE
  fails, and the 15-minute check repairs a missed one. An update
  is blue/green when the quota holds a second fleet, else rolling. Alarms on server errors, model latency and overall
  latency roll it back. The endpoint scales from 1 to the smaller of 4 and the quota left. When the recipe has no live
  network or stops serving online, the endpoint and its configs, models, alarms and scaling target are deleted. The
  15-minute check also finds every config, model or alarm with this stage's name prefix (`ceap-<stage>-`) that is
  tagged with a recipe that has no live model, and deletes it whatever the rest of its name. A tagged resource
  without the prefix is left alone, so a check never deletes another stage's or anyone else's resources. The same check writes back a champion read copy that a failed write after a move left
  missing or stale, and deletes a copy no live champion holds.
- **A version mismatch is refused.** When the endpoint, or the serving file, still holds another version than LIVE,
  the event is refused with both versions in words and nothing is scored, stored or sent. The event can be sent
  again.
- **Budget.** The serve job reserves its Glue hours and a network's transform hours at the gate. An endpoint
  reserves its hours for the rest of each UTC day before it starts and again each day, and settles at the hours it
  ran. It asks the gate with kind `endpoint`, which is held against the stage compute budget, so the stored
  `RESERVE#` item reads kind `compute`.

### Registry and health (lane R)

- **One registry.** CEAP's own model versions stay the truth. A version SageMaker serves is also a SageMaker model
  package; the live one is approved and the others are not. If someone changes an approval in the SageMaker
  console, CEAP sets it back on its next check and says so on the Quality tab.
- **Where a model came from.** A model version names the data version, snapshot, code and job it learned from, and
  a data version lists every model that learned from it.
- **Health for every kind.** A recipe model's health is checked on each new data version, like every other model's.
  For text, images and video it also watches how the rows spread over embedding groups compared with the train
  window, and flags a move bigger than sampling noise.

### Customer SageMaker apps (lane A)

You can bring your own model. A training image you name runs as one more candidate: it gets the same exported
train, calibration and test windows as CEAP's own candidates, through input channels only, with no network. It writes
`scores/{calibration,test}.parquet` to `/opt/ml/output/data`, and the judge compares it with every other candidate on
the same rows. It wins only if it beats them by the gate's rule. An endpoint you run can score a recipe instead of
CEAP's champion: CEAP sends it hashed keys and the declared feature columns, checks its reply, and uses it only after
it beats the live score block in the holdout trial. Details: [App Store](08-app-store.md#sagemaker-apps-milestone-51).

### Self-checks (lane Q)

Lane Q fills this.

### Web pages (lane W, built 2026-12-25)

- **Kind of input on Columns and checks.** Once the profile has read each column's `inputKind`, the tab names the
  columns read as free text, images or video, with the profile's reason, and counts the rest as table values. The
  meanings form gains a Kind of input column. A profile that records no kind for any column, such as one read
  before milestone 51, shows "Kind of input: not recorded" with that reason, so a reader can tell a kind not yet
  recorded from a missing feature (`web/src/pages/DatasetColumns.tsx`, `InputKinds`).
- **How it learns, on the recipe page.** From the recipe's `backend` (the backend rule's answer for the last train
  run), a card says why the rule chose what it did, the split, each candidate in words (its learner, the trainer it
  ran on, its result, its reason, how it did against the baseline and its cost) and which won, or that the live model
  stays when none won. A refused run says why. With no `backend` the card still shows, as "Not recorded yet" when
  the recipe has not trained and "Not recorded" when its last train run kept no training choice; a finder recipe,
  which trains nothing, shows no card. Learners and trainers read in words, for example "a fine-tuned network
  on a managed training job", so no service name shows on the page (`TrainingChoice` in
  `web/src/pages/data/RecipePage.tsx`).
- **Compute in Settings.** Settings > Compute shows the stage compute budget the owner set (`limits.computeUsd`, from
  `GET /settings/compute`), or that with none set no SageMaker, Bedrock batch or endpoint task starts, and each quota
  line with what the account has, what CEAP needs and what to ask for. It is an owner setting: the page shows it and
  never changes it.
- **Charts for any kind on the model page.** The chart switch in `web/src/pages/work/ModelViewPage.tsx` draws, from
  the recorded `chart.kind`: `gains` and `roc_gains` (the same recorded curve), `forecast`, `segments`, and since
  milestone 51 `confusion` (actual class against named class, the share of each row shaded, with the share named right
  and the most common mistake in words), `saliency` (up to six images, each with its heat map, which a switch hides)
  and `clip_frames` (up to six clips, each frame with its time and its share of the score, the top frame marked). The
  components live in `web/src/components/charts/`. A model may record more charts in `charts`, drawn in the same card.
  A chart of any kind that arrives with no data for that kind draws nothing and names no source. It says "Not
  recorded: this chart has no recorded points behind it", and the page lists other absent blocks as before. The
  builder fills `confusion`, `images` and `clips` from the version's card once the schema has them (lane R).

### CEAP proposes its own recipes (recipe filer, built 2026-12-25)

- **Rule.** Every family CEAP understood gets recipe version 1 for each model its own reading supports, filed as a
  proposal: no live pointer, no run, nothing sent. Only a person makes one live. A family that already has a recipe,
  from a person, a prompt, an app, the migration or an earlier filing, is never touched.
- **What it files.** `(*Server).proposals` (`platform/api/recipes_filer.go`) builds each candidate from what CEAP read,
  never from a dataset name: each outcome `brain.PlanOutcomes` says the family can learn (`FromPlanOutcome`), each label
  column with enough positives (`brain.LabelSpec`, `FromBrainSpec`), and each finder whose newest run on the family's
  story table succeeded and passed its judge (`modelrecipe.FinderRecipe`). A finder recipe's unit is the zone-hour when
  `cube.BuildPlan` reads that table as trips between places, else the whole dataset (`modelrecipe.FinderUnit`); a group
  finder on other data groups the first person, order or trip unit CEAP's reading names whose key is in the table
  (`entityUnit`), a trip forecast counts rides per zone-hour, and a proposal that scores units gets a `top_n` select of a
  tenth of its table's rows, at most 10,000. The migration's `zoneTables` list stays the migration's own record of the
  old account. Each candidate goes through the
  same save checks as a person's recipe (`checkRecipe`, `RunProblems`), is stored with `madeBy: CEAP`,
  `madeHow: filer`, and its block versions are stored. A refused candidate is kept with its reason.
- **When.** The `ceap-<stage>-recipe-filer` schedule sends `{"fileRecipes":"hourly"}` to the API function every hour,
  with 3 retries that Scheduler spaces out, so a throttled invoke (the account allows 10 concurrent Lambda runs) is
  tried again; nothing reserves concurrency. The moment a version is first understood (`closeUnderstood`), the same
  filer runs on that family in the same call.
- **Once only.** A run claims a family with one conditional write (`RECIPES#<family>/FILER`, `ClaimFiling`): it wins only
  when no filing exists, the last finished filing read other data versions, or an unfinished one's 15-minute lease ran
  out. It reads the recipe list again after the claim. Recipe ids are fixed per outcome and family, and version 1 is a
  conditional put, so two runs never store a second version 1. The filing names the filer's rules (`filerRules`) beside
  the data versions, so a family that got nothing is tried again when the rules or its data change.
- **Approve.** The recipe list shows proposals under "Proposed by CEAP" with when and why, and an Approve button. Approve
  is `POST .../accept {"recipeVersion":1}` and then, for any purpose that trains, `POST .../runs {"flow":"train"}`; a
  finder that only finds (anomaly, changes) runs on its next data version. Accept makes zone-hour pairs only for a
  recipe that selects and sends; one that only finds holds nothing back, so it needs no guidance window. The filer does not propose a zone-hour
  recipe that selects while its family has no guidance window, since Accept would refuse it (`acceptRefusal`). Through the API a customer makes the same
  two calls.
- **Self-check.** The Quality page of a family understood more than two hours ago (`FilerWindow`) with no listed recipe
  shows the issue `recipes-unfiled`, fixed by CEAP, with the filer's own reason: it never ran, it did not finish, or the
  save checks refused every proposal (each named).
- **One train gate for Go and Python (fix round AY).** The counts a classify train step needs live in one file,
  `services/internal/models/modelrecipe/contracts/gates/train.json`: the window cuts (0.6 and 0.8), 500 positives and
  500 negatives in the train window, and 100 positives in the test window. `trust/multiclass.py` reads it through
  `ceap_jobs.blocks.contract.TRAIN_GATES`. The Glue train step (`brain/outcome.py`) is frozen for milestone 51, so it
  keeps its own constants, and `jobs/tests/blocks/test_train_gates.py` fails the build when they differ from the file. The Go side reads it through the
  package `modelrecipe/contracts/gates`: `business.Label.Learnable` and `Unlearnable` ask whether each window is expected
  to reach the gate when the rows spread over time as the windows cut them. So the filer never proposes a label that
  the train step must refuse, and every surface that says a label can or cannot be learned gives the same reason, for
  example "400 positives of 5,000 rows: its train window would hold about 240 positives and 2,760 negatives, and
  training needs 500 of each". Before this round the Go gate was 50 positives in all.
- **A recipe reads only data its job can reach (fix round AY).** A group recipe on table columns reads its table's
  entity profiles (`modelrecipe.ReadsProfiles`). A table whose entities are people keeps its profiles in the personal
  store (`finders.PersonalProfiles`, the same rule the finders' pick uses), and the recipe job reads the shared lake
  only, by design. `modelrecipe.ProfileProblems` refuses such a recipe with that reason, on the filer's path
  (`fileOne`) and in the recipe page check, so the filer files it as refused and a live one shows on Quality. A
  person's save does not call it yet: `runProblems` sits in `recipes.go`, which the spec 51 recipe-check lane is editing. The groups finder still shows the groups.
- **A live recipe that the save checks now refuse (fix round AY).** The recipe page check (`refusedLiveHits`) runs the
  save checks again on a live recipe and records a Quality issue when they refuse it, so a rule learned after a recipe
  was filed reaches that recipe too. The same page check records a live recipe whose label the train gate refuses.

### Proofs (lane P)

Lane P fills this.

## Known limits (milestone 38)

- **Training-serving skew in the bad-review rule.** The band "not delivered when reviewed" (59.8% on Olist, `docs/12-real-data.md`) uses the delivery state at the review time. At prediction time an open order has no review, so its review time is unknown. Open orders get this band rate, which comes from reviewed orders that may differ from them. The bad-review features have the same gap (`gate_delivery`).
- **The calibration method depends on the test set size.** Platt scaling replaces isotonic regression when the test set has fewer than 1,000 examples. The calibration slice is what the map is fitted on, so its size would be the better key.
- **`response-propensity` learned from simulated labels.** Its Olist answers are replayed, not real (see Simulated labels). Gate B is met only on these replayed labels.
- **The program model path serves raw scores.** CEAP records its calibration and uses the calibration error in the promotion bar. It does not apply the calibration map when it serves scores, because that path only ranks records inside a budget.
- **Older versions have no recipe.** A version saved before milestone 38 has no `Recipe` or `ModelTrust`. A brain version saved before git `93db8ca` stored the snapshot id as a number, and the API drops that recipe. The card then shows "Recipe not recorded".
- **Covariate shift only, between relearns.** The monitor sees a change of the features. Only new labels show whether the relation between features and label changed (concept drift), and repurchase labels arrive 180 days late.
- **The monitor cost is an estimate.** The job counts its own run time plus 90 s of Glue start-up at 2 DPU and USD 0.44 per DPU-hour.
- **A remedy changes the score tables at the next learn run.** A passed rung moves the pointer or writes an override at once; the learn run reads them when it writes the score tables, so actions see the change after the next learn run (40c).
- **Rungs 1 and 2 roll back by a person only.** The shadow comparison compares model versions, not calibration maps or cuts (40c).
- **The `fraud-risk` move to the Glue train job is not proven yet (milestone 42).** Its parity run had 746 validation rows with only 6 positives, and both paths scored AUC 1.0 and PR-AUC 1.0. With so few positives the 0.01 bar cannot fail. Run the parity check again once `fraud-risk` has at least 50 positives in its validation split (a chosen bar, not a measured one). The `response-propensity` run (118 rows, AUC 0.6164 on both paths, score difference 0.0) is the evidence for the move today.
- **One unpinned read.** The `olist-review-request` program reads `olist_orders_full` without a pinned version, so its recipe shows the data as v0.

## Code names

Some API fields and code names keep older words. The GUI and the docs use the terms on the right. Since milestone 42 every lift term has one code name: `uplift` (treated minus holdout), `gainAtBudget` and `gainAtTop`. Records stored before it still read with their old keys.

| Code name | Where | Term |
|---|---|---|
| `expectedValue`, `valueAction` | actions API, `services/internal/understand/home/predict.go` | expected outcomes (treated × chance) |
| `chance` column | brain score tables | predicted probability, or a band rate when the rule decides |
| `approve_run` | `x-ceap-right` in `api/openapi.yaml`, `access.ApproveRun` | run approval rule |
| `access_denied_shadow`, `access_denied` | API and MCP logs, `services/internal/platform/access/guard.go` | shadow refusal, refusal |
| `id_taken` | API error code | the id is used by an object outside your reach |

## Terms CEAP does not use

- **Pre-training:** CEAP trains small XGBoost models on your own data and uses hosted language models as they are. It trains no model from scratch on a large corpus.
- **RLHF (reinforcement learning from human feedback):** CEAP does not tune a language model. People approve runs and checks, but their answers train no model.
- **Reward model:** CEAP has no model that scores language model output. The number guard and the meaning guard are fixed rules.
