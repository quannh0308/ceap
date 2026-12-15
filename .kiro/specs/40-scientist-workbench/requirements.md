# Requirements Document

## Introduction

After milestone 38 CEAP reads a dataset family, learns outcome models
and shows a model card with a recipe and trust. Two kinds of users still
cannot do their work in CEAP:

- **The applied scientist** works on the company's data every day. The
  scientist runs two loops. Loop 1 (cold start) takes raw data to a
  first model and a decision policy. Loop 2 (production) watches a
  model after the data moves and repairs it. Today the GUI shows the
  results of loop 1 on many separate pages, and it shows almost
  nothing of loop 2. The brain path has no drift check, no model scores
  today's data before it is used, and no part of CEAP says why a model
  got worse or what to do about it.
- **The CTO or head of AI** shows charts, reports and proposals to a
  CEO and to stakeholders. Today this person copies numbers out of CEAP
  into slides by hand, so the numbers lose their source and go stale.

After this milestone CEAP has a **workbench**: a pipeline view that
draws loop 1 for each family, a model health view that draws loop 2 for
each model, new backend parts for the missing steps of loop 2, lineage
from every number back to its pinned SQL, and a stakeholder layer
(decision memos, reports, a model portfolio and an audit trail).

The milestone has four parts. Each part can ship alone:

| Part | Name | Effort (days) | Depends on |
|---|---|---|---|
| 40a | Pipeline view, lineage and the new menu | 4-5 | 37, 38 |
| 40b | Model health and shadow inference | 5-6 | 38, 40a |
| 40c | Slice error analysis and the remedy ladder | 5-6 | 40b |
| 40d | Memos, reports, portfolio and audit trail | 5-6 | 40a (40b for model health in memos) |

Total: 19-23 days. Each part is about 6 days or less, as the plan rule
asks.

Out of scope: per-prediction explanations (SHAP), uplift models, the
gold set and active learning (still planned, no milestone), slide
export (40d designs for it, and does not build it), and real-time
streaming monitors. Online A/B tests for brain models run only where an
action that uses the model already keeps a holdout.

## Glossary

Use the terms of `docs/13-how-ceap-learns.md` exactly. The new terms
below are added to doc 13 in task 40a.6, 40b.6 and 40c.5. The UI may use
the plain form in brackets.

- **Loop 1 (cold start) [How CEAP read your data]:** the eight steps
  from a problem to a decision policy: 0 problem framing, 1 ingest and
  parse, 2 EDA, 3 clean and resolve, 4 insights, 5 label and features,
  6 baseline vs model, 7 decision policy.
- **Loop 2 (production) [Model health]:** the five steps after a model
  is in use: 1 monitor, 2 shadow inference, 3 gap analysis, 4 remedy
  ladder, 5 gate.
- **EDA (exploratory data analysis):** the first look at the data:
  distributions, missing values, distinct counts and time coverage. In
  CEAP it is the profile and Data health.
- **Capability state:** whether CEAP has the code for a step: `built`,
  `partial` or `missing`. The card's left edge shows it: green, amber
  or red.
- **Run state:** what CEAP did for this family or model at a step:
  `done`, `attention`, `not_run`, `failed` or `blocked`.
- **Covariate shift:** the distribution of the features changes, but
  the relation between features and label stays the same. PSI and KS
  measure it.
- **PSI (population stability index):** already in doc 13. One number
  per feature: the sum over 10 bins of (now share minus reference
  share) times the log of their ratio. Under 0.1 is stable, 0.1 to 0.2
  is watch, above 0.2 is drifted. These limits are a common rule of
  thumb, not values CEAP measured.
- **KS statistic (Kolmogorov-Smirnov):** the largest gap between two
  cumulative distributions of one numeric feature, from 0 to 1. CEAP
  flags a feature when the statistic is above 0.1. On large samples the
  p-value is almost always tiny, so CEAP does not use the p-value to
  flag.
- **Prediction drift:** the distribution of the model's chances on
  today's records differs from its chances on the test set. CEAP
  measures it with PSI on the chances.
- **Concept drift:** the relation between features and label changes,
  so the same features now mean a different outcome. CEAP can measure
  it only on new labels: AUC or calibration error on new labelled
  examples falls outside the test-set interval.
- **Label delay:** the time from prediction time to label time. For
  repurchase it is 180 days. A model health view shows when labels last
  arrived and how many predictions still wait for a label.
- **Reference distribution:** the bins of each feature and of the
  chances on the train split and the test set of one model version.
  Drift is measured against it.
- **Shadow inference:** CEAP scores each new data version with the
  champion model and with the challenger, and stores both scores. No
  action uses the challenger's scores. When labels arrive, CEAP
  compares the two on the same records.
- **Slice:** a subset of examples that share one feature value or one
  bin, for example `customer_state = RJ` or `days_to_delivery` in its
  top bin.
- **Slice error analysis [Where the error comes from]:** CEAP measures
  the model error per slice and ranks the slices by how much of the
  total error they explain.
- **Remedy ladder:** the ordered list of repairs for a model that got
  worse: 1 recalibrate, 2 retune the threshold, 3 retrain on a recent
  window with replay, 4 fix features, 5 a new model. CEAP picks the
  lowest rung whose trigger holds. Each rung has its own gate.
- **Rung gate:** the test a repair must pass before it changes what an
  action uses.
- **Replay (training):** older examples mixed into a training window
  of recent examples, so the model does not forget patterns that are
  rare in the recent window. Not the same as the replayed labels of the
  `review-request` program (doc 13, simulated labels).
- **Pin [the source of a number]:** a stored record of one SQL query,
  the dataset versions and Iceberg snapshot ids it read, its run time
  and its result. Every number in the workbench carries a pin id.
- **Lineage:** the chain from a source table version to features, to a
  model version, to an action and its runs.
- **Decision memo [Memo]:** one page per goal, proposal or model:
  problem, evidence charts, proposal, expected outcome with interval,
  risks and the ask.
- **Report:** an ordered list of pinned blocks (numbers, charts, text)
  that a person builds and exports.
- **Model portfolio [Models]:** one page with every model, the
  business metric it drives, its health and what is at stake.
- **At stake:** the expected outcomes per week of the actions that the
  model ranks. It is not the effect of the actions (doc 13, expected
  outcomes).
- **Audit trail:** the append-only list of decisions: who accepted
  what, when, with which pinned numbers, and what happened after.

## Requirements

### Part 40a: Pipeline view, lineage and the new menu

#### Requirement 1: Pipeline view per family

**User Story:** As an applied scientist, I want to see loop 1 for a
family as one picture, so that I know in one look what CEAP did with my
data and what is missing.

1. WHEN a person opens a family THEN the family menu SHALL show
   **Pipeline** first, and the page SHALL draw the eight loop 1 steps
   as cards in order, with arrows between them.
2. Each card SHALL show the step number and name, one line of what the
   step does, up to 3 live counts, the run state and the CEAP part that
   does it. Its left edge SHALL show the capability state (green
   `built`, amber `partial`, red `missing`) with a text label, so that
   colour is never the only signal.
3. A `built` or `partial` step SHALL say what was done, with numbers
   (for example step 1: "5 tables READY, 443,707 rows"). A `missing`
   step, or the missing half of a `partial` step, SHALL name the
   milestone that adds it (for example step 7: "Uplift: planned, no
   milestone yet").
4. Each card SHALL link to the page that holds its detail (step 2 to
   Quality and Tables and links, step 6 to What CEAP learned).
5. The capability states SHALL come from one table in code, so that a
   new milestone changes one row. The run states and counts SHALL come
   from the API, never from the web app.
6. At 390 px the cards SHALL stack in one column with a vertical line
   between them, and no page SHALL scroll sideways.

#### Requirement 2: Pins and lineage

**User Story:** As a head of AI, I want every number to link to the SQL
that made it, so that I can defend each number in front of a CEO.

1. Every number that the workbench shows (pipeline counts, model
   health, portfolio, memos, reports) SHALL carry a pin id.
2. A pin SHALL store the SQL text, the dataset ids, versions and
   Iceberg snapshot ids it read, the run time, the result and the
   query id. A pin SHALL never change after it is stored.
3. Clicking a number SHALL open a **Source** panel with the SQL, the
   versions, the run time and a "Run again" button that runs the same
   SQL read-only on the same snapshots and shows whether the result is
   the same.
4. A **Lineage** strip SHALL show source table versions, then the
   features (from the recipe), then the model version, then each action
   that uses it and its last run. Each node SHALL link to its page.
5. Numbers that a person types SHALL be marked "typed, not pinned".

#### Requirement 3: A new top-level menu

**User Story:** As a new user, I want the menu to follow the work, so
that I find data, models, decisions and reports without a tour.

1. The rail SHALL have six places: **Home**, **Data**, **Models**,
   **Programs**, **Reports** and **Apps**. Settings stays on the gear.
2. Each place SHALL show a badge only when something needs a person:
   Models the count of models in `attention`, Programs the count of
   open proposals and runs waiting for approval, Reports the count of
   memos waiting for a decision.
3. A **Go to** search (keyboard `/` or Ctrl+K, and a search button on
   the phone) SHALL find datasets, models, programs, memos and reports
   by name.
4. Home SHALL have a **View as** switch, Scientist or Leader. Scientist
   shows what needs attention in loop 1 and loop 2. Leader shows the
   portfolio summary and the open memos. The browser keeps the choice;
   CEAP never sends it anywhere.
5. Old links SHALL keep working: `/settings/models` redirects to
   `/models`.
6. At 390 px the bottom bar SHALL show Home, Data, Models, Programs and
   More (Reports, Apps, Settings).

### Part 40b: Model health and shadow inference

#### Requirement 4: Monitor every model in use

**User Story:** As an applied scientist, I want CEAP to tell me when
today's data has moved away from the data a model learned on, so that I
act before the decisions get worse.

1. WHEN a model version is trained on either path THEN CEAP SHALL save
   its reference distribution: 10 quantile bins per numeric feature
   from the train split, the top 20 values plus "other" per categorical
   feature, and 10 bins of the chances on the test set.
2. WHEN a new data version of a family is READY THEN CEAP SHALL run the
   monitor for every model of the family that has a champion model or
   a rule that decides. It SHALL compute PSI per feature, the KS
   statistic per numeric feature, PSI of the chances (prediction drift)
   and the missing share per feature.
3. The monitor SHALL mark a feature `stable`, `watch` or `drifted` by
   the PSI limits in the glossary, and SHALL also mark it `drifted`
   when its KS statistic is above 0.1 or its missing share moved by
   more than 10 points.
4. The monitor SHALL record label delay per outcome: the newest label
   time, the count of predictions that still wait for a label, and the
   horizon (for example 180 days for repurchase).
5. WHEN new labels arrive for scored records THEN the monitor SHALL
   compute AUC, top-10% gain over the rule and calibration error on
   them, with 95% bootstrap intervals, and SHALL mark concept drift
   when the AUC interval is fully below the test-set AUC interval or
   the calibration error is above 0.05.
6. The response model path SHALL keep its weekly PSI check and SHALL
   write the same health record, so that both paths show one view.
7. The brain path SHALL raise `ModelDrifted` on the same bus event as
   the response model path.

#### Requirement 5: Shadow inference

**User Story:** As an applied scientist, I want the challenger to score
today's data next to the champion, so that I see which one is right
before I switch.

1. WHEN a new data version is READY THEN CEAP SHALL score the open
   records with the champion (or the rule) and with the challenger: the
   newest version of the outcome that passed the label checks and is not
   the champion.
2. CEAP SHALL write both scores to one Iceberg table per family and
   outcome, partitioned by data version, with the model versions and
   the pin of the scoring query.
3. No action SHALL read the challenger's scores. A test SHALL check
   this.
4. WHEN labels arrive for shadow-scored records THEN CEAP SHALL store a
   point of champion vs challenger over time: AUC and top-10% gain on
   the same records, with intervals.
5. The cost of each shadow run SHALL be recorded. Shadow runs SHALL
   stop for a family when its monthly shadow cost reaches its cap
   (default $5.00), and the model health view SHALL say so.

#### Requirement 6: Model health view

**User Story:** As an applied scientist, I want one page per model that
draws loop 2, so that I see the state of each step and the next action.

1. Each model SHALL have a page **Models > <model>** that draws the five
   loop 2 steps as cards, with the same edge colours and run states as
   the pipeline view.
2. The page SHALL show: data drift per feature (PSI and KS, sorted,
   with the feature's importance), prediction drift, when labels last
   arrived and how many wait, champion vs challenger over time, and the
   current remedy step.
3. Every chart and number SHALL carry its pin (Requirement 2).
4. A model with no monitor run yet SHALL say "Not monitored yet: the
   first check runs on the next data version" and show the reference
   date.
5. The model card on What CEAP learned SHALL link to its model health
   page, and the model health page SHALL link back.

### Part 40c: Slice error analysis and the remedy ladder

#### Requirement 7: Slice error analysis

**User Story:** As an applied scientist, I want CEAP to say which
segment or feature the error comes from, so that I fix the cause and
not the symptom.

1. WHEN the monitor marks drift or concept drift THEN CEAP SHALL run
   slice error analysis on the newest labelled examples, or on the test
   set when no new labels exist, and SHALL say which one it used.
2. Slices SHALL be each top value of each categorical feature, each of
   5 quantile bins of each numeric feature, and the family's RFM
   segments when the family has people.
3. For each slice CEAP SHALL compute the example count, the positive
   count, the AUC, the calibration gap (mean chance minus observed
   rate) and the share of the total error it explains, with a 95%
   bootstrap interval.
4. CEAP SHALL skip slices with fewer than 200 examples or fewer than 20
   positives, and SHALL count them as "too small".
5. CEAP SHALL also rank features by drift impact: the feature's share
   of importance times its PSI.
6. The page **Where the error comes from** SHALL show the top 5 slices
   and the top 5 features, each with its interval and its pin.

#### Requirement 8: The remedy ladder

**User Story:** As a head of AI, I want CEAP to repair a model in a
fixed order, cheapest first, and never spend or change more than I
allowed, so that I can trust automatic repairs.

1. CEAP SHALL pick the lowest rung whose trigger holds:
   1. **Recalibrate:** calibration error above 0.05 on new labels, and
      the AUC interval overlaps the test-set AUC interval.
   2. **Retune the threshold:** calibration holds, and the positive
      rate of the action's top k on new labels moved by more than a
      third, or the action's budget changed.
   3. **Retrain on a recent window with replay:** concept drift, or a
      feature in the top 3 by importance is `drifted`.
   4. **Fix features:** rung 3 failed its gate, or slice error analysis
      names one feature with drift impact above half of the total.
   5. **New model:** rung 3 and rung 4 failed, or the rule baseline
      beats the champion on new labels.
2. Each rung SHALL have its own gate:
   1. Recalibrate: the new calibration map's error is at most 0.05 on
      the newest 30% of the new labels, which the map did not see.
   2. Retune: the expected outcomes at the budget are not lower than
      today at their lower 95% bound.
   3. Retrain: the existing champion bar against the rule, plus an AUC
      gap over the current champion with its lower 95% bound above 0
      on the newest labelled window.
   4. Fix features and 5 New model: a person reviews and accepts.
3. Only rungs 1 to 3 MAY run without a person, and only when the
   model's remedy mode is `auto`. The modes are `off`, `propose`
   (default) and `auto`.
4. Each automatic rung SHALL run within a cost cap per model per month:
   recalibrate $0.10, retune $0.05, retrain $2.00 and at most one
   retrain per model per week. A rung that would pass its cap SHALL
   become a proposal.
5. A rung that passes its gate SHALL change the champion pointer, the
   calibration map or the threshold with a new version, and SHALL keep
   the old one for **Roll back**. CEAP SHALL roll back on its own when
   the shadow comparison over the next 14 days shows the old version
   better, with the lower 95% bound of the gap above 0.
6. Rungs 4 and 5 SHALL make a proposal with the evidence from slice
   error analysis. They never change a model.
7. Every rung run, gate result, cost and roll back SHALL be written to
   the audit trail (Requirement 12).

### Part 40d: Memos, reports, portfolio and audit trail

#### Requirement 9: Decision memo

**User Story:** As a head of AI, I want one page per goal or proposal
that I can send to my CEO, so that a decision takes one read.

1. A person SHALL make a memo from a goal, a proposal or a model.
2. The memo SHALL have six parts in this order: Problem, Evidence (at
   most 3 charts), Proposal, Expected outcome with interval, Risks, Ask.
3. Every number SHALL be a pin. The language model SHALL only word the
   text, and its text SHALL pass the number guard over the memo's pins.
   When it fails, CEAP SHALL use its own text from the facts.
4. The expected outcome SHALL be expected outcomes (treated × chance)
   with a range from the reliability table, and SHALL say that it is
   not the effect of the action. When a readout exists, the memo SHALL
   show the uplift with its 95% interval instead.
5. A memo SHALL freeze its pins. **Refresh** SHALL make a new version
   and show which numbers changed.
6. The memo SHALL fit one A4 or Letter page when printed.

#### Requirement 10: Charts and reports

**User Story:** As a head of AI, I want to build a report from CEAP's
own numbers and charts, so that my slides never drift from the data.

1. Each chart and number in the workbench SHALL have **Pin to report**.
2. A report SHALL be an ordered list of blocks: heading, text, number,
   chart and memo. A person SHALL reorder, edit and remove blocks.
3. Text that the language model words SHALL pass the number guard.
   Numbers a person types SHALL be marked "typed, not pinned".
4. **Export PDF** SHALL print the report with each pin id, data version
   and run time in a footer line per block.
5. The report format SHALL map one block to one slide (16:9 layout
   hints), so that a later slide export needs no new data.

#### Requirement 11: Model portfolio

**User Story:** As a head of AI, I want one page with every model, so
that I see where value and risk are.

1. **Models** SHALL list every model of both paths: name, family or
   program, what decides (champion model or rule), the business metric,
   health, the current remedy step and what is at stake.
2. The business metric SHALL be the action the model ranks and its
   expected outcomes, or the readout uplift when one exists.
3. Health SHALL be one of `healthy`, `watch`, `attention` and
   `not_monitored`, with the reason.
4. Models with untrusted labels (failed checks, simulated labels) SHALL
   say so in the row.

#### Requirement 12: Audit trail

**User Story:** As a head of AI, I want to see who accepted what and
what happened after, so that the team learns from its decisions.

1. CEAP SHALL write one append-only entry per decision: accept, edit or
   reject a proposal; start or stop an action; approve a live run;
   promote, roll back or retire a model; each remedy rung; share or
   export a memo or report.
2. Each entry SHALL store who, when, what, the pins shown at that time
   and a link to the object.
3. Each entry SHALL show **What happened after** once it exists: the
   readout uplift, the model health after 14 days or the run results.
4. The trail SHALL never be edited or deleted through the API.
5. Existing decision histories (proposal decisions, run approvals,
   champion changes) SHALL be copied in once, marked "from before the
   audit trail".

### Requirement 13: Proof and docs (each part)

1. Each part SHALL have a dev proof on `olist_orders_full` with its
   numbers in `docs/12-real-data.md`. 40b and 40c SHALL use replayed
   versions: the last 6 months of Olist loaded as 6 monthly data
   versions. The labels are real; only the arrival of versions is
   replayed, and the docs SHALL say so.
2. Each part SHALL have a no-context usability review of its pages at
   1280 px light and 390 px dark.
3. Docs 02, 04, 06, 13 and the README SHALL be updated; new terms SHALL
   be defined once in doc 13.
