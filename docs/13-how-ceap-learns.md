# How CEAP learns: terms and where they live

This doc defines the learning terms that the other docs use. Each term has one meaning in every CEAP doc. Each entry gives a plain definition, then the CEAP part that does it, with its file path. "Planned" marks a part that is not built yet, with its milestone.

CEAP has two training paths. They share the model registry in the state table but use different code:

- **The response model path (milestone 10, model training):** a weekly Step Functions workflow (`infra/lib/train-states.ts`) trains XGBoost on SageMaker for a program that declares `rank.model`. Code: `jobs/src/ceap_jobs/train/job.py`, `services/internal/model/registry.go`.
- **The brain path (milestone 36, a brain for the data home):** a Glue job (`jobs/glue/brain.py`) trains XGBoost inside the job, one model per outcome of a dataset family. Code: `jobs/src/ceap_jobs/brain/`.

## Data and labels

**Ground truth.** The outcome that really happened, as the data records it. In CEAP: a review score, a written review or a repeat order on the brain path; an answer, a fill or a confirmed payment on the response model path.

**Label.** The ground truth of one example, as 1 (the outcome happened) or 0 (it did not). CEAP uses "label" only in this sense. The meaning of a column (key, time, amount) is a **column role**, not a label. In CEAP: `label_outcome` in `jobs/src/ceap_jobs/brain/examples.py` sets the label of each order. A low score is a score of `LOW_SCORE` = 2 or less. A repeat order is one within `REPURCHASE_DAYS` = 180.

**Label time.** The time the label became known. In CEAP: `label_time` in `brain/examples.py` (the review time, or the order time plus 180 days for a repeat order).

**Feature.** One input of a model. In CEAP: the brain path has 13 features, listed in `FEATURES` in `brain/examples.py` (for example `days_to_delivery`, `past_written`). The response model path uses `n_events` and the `avg_` and `days_` columns of the features job (`list_model_features` in `train/job.py`).

**Example.** One row of features plus its label. In CEAP: the Glue job writes the examples of each outcome to an Iceberg table (`example_table` in `brain/examples.py`).

**Base rate.** The share of examples with label 1. A model is useful only when it ranks better than this share. In CEAP: the job counts `examples` and `positives` for each model (`learn_outcome` in `brain/job.py`). The base rate is not shown as its own number yet. Planned (milestone 38, training recipe and trust): CEAP reports it on every new version.

**Class imbalance.** One label value is much rarer than the other, for example fraud or a 1-star review. It is normal for real outcomes. In CEAP: no class weights are set yet. The brain path asks for at least 20 positives (`MIN_POSITIVES`). Planned (milestone 38, training recipe and trust): `scale_pos_weight`, saved in the recipe, and no rejection for a base rate far from 50%.

**Selection bias.** The examples differ from the records the model scores. In CEAP: the bad-review model trains only on reviewed orders but scores open orders (`label_outcome` and `build_scoring` in `brain/examples.py`).

## Training and evaluation

**Time-based split.** Train on older examples, test on newer ones, so the test looks like the future. In CEAP: the brain path ranks examples by `label_time` and puts the oldest 80% (`TRAIN_SHARE` = 0.8) in training (`build_examples` in `brain/examples.py`). The response model path tests on the last 28 days (`VALIDATION_DAYS`), or the newest 20% when no example is older (`split_by_time` in `train/job.py`).

**Test set.** The examples kept out of training and used for offline evaluation. On the brain path it is the newest 20% of examples by label time. CEAP never calls the test set a holdout. A holdout is a group of people (see below).

**Data leakage.** A feature that holds information from after the label time. A model with leakage looks good offline and fails in use. In CEAP: the brain path uses delivery features only when the delivery came before the label time (`gate_delivery` in `brain/examples.py`). The response model path builds point-in-time features, so no event after the action time is used.

**Leak check.** A test that proves no feature comes from after the label time. In CEAP: the Gate B test counts rows with an event at or after the action time and expects 0 (`jobs/tests/train/test_gate_b.py`). The brain path has no separate leak check yet. Planned (milestone 38, training recipe and trust): no single feature may have an AUC above 0.98 on its own.

**Rule baseline (the simple rule).** The fixed rule a model must beat. CEAP uses one rule baseline per outcome. In CEAP: `rule_column` in `brain/examples.py`. Delivery days rank bad-review risk, earlier written reviews rank review writers, and recency then earlier orders rank repeat buyers. `RULE_VERSION` = 2 in `brain/job.py` names the current rule.

**Band rates.** The rule baseline splits examples into at most 10 bands. Each band gets the outcome rate measured on its training examples. When the rule decides, a record gets the rate of its band. Band rates are not model calibration. In CEAP: `build_bands` and `predict_by_band` in `jobs/src/ceap_jobs/brain/bands.py`.

**Predicted probability (chance).** The model or rule output for one record: how likely the outcome is. The GUI calls it the chance. In CEAP: the `chance` column of each score table (`write_scores` in `brain/job.py`). For a person with several orders, `chance_per_person` in `brain/bands.py` gives the chance of at least one outcome.

**Propensity.** The predicted probability of a response, for example that a person answers an ask. In CEAP: the `response-propensity` model on the response model path.

**AUC (ROC AUC).** The chance that the model ranks a random positive example above a random negative one. 0.5 is a random order and 1.0 is a perfect order. In CEAP: `score_auc_fast` in `jobs/src/ceap_jobs/brain/judge.py`, saved as `auc` and `ruleAuc`.

**AUC gap lower bound.** The 2.5% point of the model AUC minus the rule AUC over 1,000 bootstrap draws of the test set. In CEAP: `bootstrap_gap_low` in `brain/judge.py`, saved as `gapLow`.

**Top-10% gain over the rule.** How many more positives the model puts in its top 10% than the rule puts in its top 10%, as a share. The GUI calls it "Top 10% lift over the rule". In CEAP: `lift_at_top` in `brain/judge.py`, saved as `liftAtTop`. The brain path needs at least 0.10 (`MIN_LIFT`).

**Lift at top k.** The standard term: the positive rate in the top k against the base rate. CEAP does not report it. `liftAtTop` compares with the rule baseline, not with the base rate, so the two numbers differ.

**Value at budget (response model path).** The positive rate of the top k records, where k is the program's daily budget. The response model path compares a new version with the champion model at the same k and saves the relative gain as `lift` (`evaluate_candidate` in `train/job.py`). A new version needs at least the program's `minLift` (job default 0.02).

**Calibration.** A model is well calibrated when its predicted probabilities match observed rates. Of the records with a chance of 0.3, about 30% should have the outcome.

**Calibration error (ECE, 10 bins).** The mean gap between the mean predicted probability and the observed rate, over 10 equal-size bins. In CEAP: `measure_calibration` in `brain/judge.py`, saved as `calibration`. The promotion rule does not use it yet. Planned (milestone 38, training recipe and trust): a calibration map (isotonic regression, or Platt scaling below 1,000 test examples), and a champion model needs a calibration error of at most 0.05 after calibration. Expected values use the chances as they are, so a poorly calibrated model makes them too high or too low.

**Brier score.** The mean squared gap between predicted probability and label. Lower is better. In CEAP: planned (milestone 38, training recipe and trust), before and after calibration on the test set.

**Reliability table.** Predicted probability against observed rate per bin, the data behind a reliability diagram. In CEAP: planned (milestone 38, training recipe and trust).

**Explainability and feature importance.** Which features move the model. CEAP shows global feature importance: each feature's share of XGBoost total gain, plus a direction (up, down or mixed) from a Spearman rank correlation. It does not explain one prediction (no per-prediction SHAP). In CEAP: `rank_drivers` and `find_direction` in `brain/judge.py`, top 8 features. The GUI shows them as "What moves the chance".

**Provenance.** The record of what produced a model: input versions, code, settings. In CEAP: a brain model version saves `ruleVersion`. The family state saves the version of each input dataset (`build_state` in `brain/job.py`), and the next run overwrites it. Each run records the version of every dataset it read.

**Training recipe (recipe).** Everything needed to train a model again: the label definition, the split, the features, the settings and the seed. In CEAP: in progress (milestone 38, training recipe and trust). Today the brain path fixes its settings in code: `max_depth` 4, `eta` 0.1, `subsample` 0.8, 200 rounds, seed 7 (`train_xgboost` in `brain/job.py`).

**Champion model.** The model version in use for one decision. In CEAP: the `CHAMPION` pointer in the state table. Model statuses are `candidate`, `champion`, `rejected`, `retired` (`services/internal/model/registry.go`) and `no_labels` on the brain path (`learn_outcome` in `brain/job.py`).

**Challenger.** A new model version or method that competes with the champion. In CEAP: a brain path version becomes the champion model only when its AUC gap lower bound is above 0 and its top-10% gain over the rule is at least 0.10 (`judge_challenger` in `brain/judge.py`). Otherwise its status is `rejected`, and the rule decides when no champion model exists. A champion model is `retired` when the rule baseline changes (`settle_champion` in `brain/job.py`). For fill methods, a challenger runs live on 20% of treated gaps (milestone 23, evaluation).

**No labels.** The status of a brain path model with fewer than 200 examples (`MIN_EXAMPLES`) or fewer than 20 positives. The response model path stops with `not_enough_labels` below 500 labelled rows (`MIN_LABELS` in `train/job.py`).

## Trust

**Human-in-the-loop.** A person decides before an automatic step acts. In CEAP: a person approves the first live run of each program version (`services/internal/gap/live.go`), accepts or rejects each proposed check and confirms each schema proposal.

**Guardrails.** Fixed limits that hold whatever a model or language model says. In CEAP: budgets on every action (`services/internal/arbiter/budget.go`), masking of personal data before any language model call (`services/internal/llm/prompt.go`), the number guard and the meaning guard.

**Drift and PSI.** Drift is a change between the data a model trained on and the data it scores now. PSI (population stability index) measures it per feature. In CEAP: only on the response model path. A weekly check writes `DRIFT#<program>` and raises `ModelDrifted` when any PSI is above 0.2 (`services/internal/candidate/drift.go`, `jobs/src/ceap_jobs/score/job.py`). The brain path has no drift check.

**Anomaly detection.** Finding rows that differ from most rows. In CEAP: an isolation forest in `jobs/src/ceap_jobs/anomaly/model.py`.

**Gold set.** A fixed set of examples with labels that people checked, used to test a model or a prompt. In CEAP: planned, no milestone yet. Milestone 23 (evaluation) uses hidden known values instead: it hides filled values and checks the fill.

**Active learning.** The model picks the examples a person should label next. In CEAP: planned, no milestone yet.

## Experiments and decisions

**Holdout (control group).** People or records that CEAP keeps out of an action on purpose, to measure what the action changed. The GUI calls it the control group. In CEAP: each program sets `holdout` (from 0.01 to 0.5), and `services/internal/chooser/holdout.go` assigns the arm. A campaign keeps at least 10%. The readout compares treated with holdout (`services/internal/readout`).

**Uplift.** The extra outcome an action causes: the treated rate minus the holdout rate. An uplift model predicts it per person. In CEAP: each campaign run saves its treated and holdout counts and answers (`CampaignOutcome` in `services/internal/brain/outcome.go`), and the readout shows the difference. An uplift model is planned, no milestone yet.

**Expected value.** The outcomes an action should bring: treated records times the chance. In CEAP: `valueAction` in `services/internal/home/predict.go`. Treated records are the reach minus the holdout. Actions rank by expected value when CEAP has learned the outcome, otherwise by reach.

**Contextual bandit and Thompson sampling.** A contextual bandit learns which option to show from feedback and context, and still tries new options. Thompson sampling picks each option by a draw from its estimated reward. In CEAP: planned (milestone 34, learned ranking), for the question order.

**RFM segmentation.** Groups people by recency, frequency and monetary value, each scored in fifths. CEAP's RFM segment names are Champions, Loyal, New, At risk and Dormant. Always say "RFM segment" with these names, because "champion" alone means the champion model. In CEAP: `services/internal/business/rfm.go`. The customer-value templates use **value tiers** instead (top 5% by spend, dormant, at risk, new, growing), which the checks job computes by rules.

## Language models and retrieval

**Embeddings.** Number vectors that place texts with similar meaning close together. In CEAP: Titan embeddings, cached as `EMBED#<hash>`, give column roles under 0.8 rule confidence (`services/internal/business/roles.go`). They also rank grounding passages for grounded Enrich and question wording.

**RAG (retrieval-augmented generation).** The language model gets retrieved passages from your own data and writes only from them. In CEAP: grounded Enrich (`services/internal/appkit/ragenrich/`) and question wording (`Retrieve` in `services/internal/business/wording.go`).

**Number guard.** Model text is kept only when every number and quoted value in it appears in the facts that CEAP computed. Otherwise CEAP shows its own facts. In CEAP: `GroundStory` in `services/internal/dataset/facts.go` for the dataset story, and `IsWordingGrounded` in `services/internal/business/wording.go` for questions.

**Meaning guard.** A worded question is kept only when its column words belong to the fact's columns, their roles or a short synonym list. In CEAP: `services/internal/business/meaning.go`.

## Terms CEAP does not use

- **Pre-training:** CEAP trains small XGBoost models on your own data and uses hosted language models as they are. It trains no model from scratch on a large corpus.
- **RLHF (reinforcement learning from human feedback):** CEAP does not tune a language model. People approve runs and checks, but their answers train no model.
- **Reward model:** CEAP has no model that scores language model output. The number guard and the meaning guard are fixed rules.
