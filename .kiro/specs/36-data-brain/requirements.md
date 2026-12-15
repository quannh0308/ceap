# Requirements Document

## Introduction

After milestone 35 CEAP suggests actions from measured facts, but it
picks and ranks them with fixed rules: a review campaign is ranked by
how many people it reaches, not by how many reviews it would bring.

After this milestone CEAP has a **brain**: a loop that notices facts
in the data, predicts outcomes with models trained on the family's own
history, decides which actions are worth the most, acts, and learns
from what happened. On Olist it learns which orders are about to get a
1 or 2 star review, which buyers write a review with text, and which
buyers come back, and ranks every action by its expected value.

Out of scope here (milestone 34): causal uplift from real sends and the
bandit over question opens. This milestone predicts who acts; it does
not claim that CEAP's ask caused the act.

## Glossary

- **Outcome model:** a gradient-boosted tree model that predicts one
  outcome for one entity (order, person) from features of the family.
- **Rule baseline:** the ordering CEAP used before the model for the
  same decision. A model replaces it only when it beats it.
- **Expected value:** reach x mean predicted chance x value of one
  outcome, minus cost. It ranks actions.
- **Driver:** a feature with its share of the model's gain and the
  direction it moves the prediction.

## Requirements

### Requirement 1: Labels from the family's own history

1. CEAP SHALL build labels and features from the pinned tables of a
   family, with every feature taken from data known before the label's
   time (no leakage). A test SHALL fail when a feature reads a column
   dated after the label time.
2. CEAP SHALL support three outcomes when the family has the roles:
   low score (an order gets a score of 2 or less), written review (a
   review has text), and repurchase (a person orders again within 180
   days, people with less than 180 days of history excluded).
3. A family without the roles SHALL show which role is missing.

### Requirement 2: Train and judge against the rule

1. CEAP SHALL split by time (train on the older 80%, test on the
   newest 20%) and train with the existing training workflow.
2. A model SHALL become champion only when its test AUC beats the rule
   baseline's AUC with the lower 95% bootstrap bound of the gap above
   0, and its top 10% holds at least 10% more true outcomes than the
   rule's top 10%. Otherwise it is rejected with the numbers.
3. CEAP SHALL store AUC, rule AUC, lift at top 10%, calibration,
   examples, positives and the top 8 drivers per version.
4. One learn run SHALL cost at most $2 (estimate shown before the run).

### Requirement 3: Decide by expected value

1. Actions covered by a champion SHALL carry chance, expected value,
   the model and the top 3 drivers, and SHALL rank by expected value.
   Actions without a champion keep the rule rank and say so.
2. A champion low-score model SHALL add an action that lists orders not
   yet delivered with the highest predicted risk, so the source owner
   can act before the review. Status columns SHALL carry each order's
   risk.
3. Products SHALL show the mean risk of their open orders.

### Requirement 4: Learn again

1. CEAP SHALL learn again after each ingest of a family table and
   weekly, and keep the champion until a challenger wins.
2. Campaign outcomes and their holdout SHALL be stored per action so
   milestone 34 can learn uplift from them.

### Requirement 5: Show the brain

1. A "What CEAP learned" page per family SHALL show each model in plain
   words: what it predicts, how much better than the rule, what drives
   it, and which actions it ranks; and the loop with the last time of
   each step.
2. The "Why" panel of an action SHALL show its chance, expected value
   and drivers.

### Requirement 6: Proof

1. On Olist on dev, at least the low-score model SHALL become champion,
   or the report SHALL show why with the numbers.
2. A no-context reviewer SHALL say in plain words what CEAP learned and
   why the top action is first.
