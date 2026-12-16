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
from every number back to its pin, and a stakeholder layer (decision
memos, reports, a model portfolio and an audit trail).

The milestone has four parts. Each part can ship alone. The build order
is 40a, then 40d, then 40b, then 40c, so that a head of AI gets memos,
reports and the audit trail before the drift work.

| Order | Part | Name | Effort (days, estimate) | Depends on |
|---|---|---|---|---|
| 1 | 40a | Pipeline view, lineage and the new menu | 6-7 | 37, 38, 39a groups 0-3 |
| 2 | 40d | Memos, reports, portfolio and audit trail (no health columns) | 6-7 | 40a |
| 3 | 40b | Model health and shadow inference (adds the portfolio health columns) | 7-8 | 40a |
| 4 | 40c | Slice error analysis first, then the remedy ladder | 6-7 | 40b |

Total: 25-29 days (estimate). The sizes are estimates, not measured
values. 40b is above the plan rule of about 6 days, and the other parts
are at its edge, because the review added work that the first draft
missed: pin kinds
for job outputs and derived numbers, a new `DatasetReady` event, a cost
gate before the monitor job and a fixed drift reference. 40c ships in
two steps: slice error analysis (40c.1, about 3 days) and the remedy
ladder (40c.2 to 40c.5, about 4 days).

Out of scope: per-prediction explanations (SHAP), uplift models, the
gold set and active learning (still planned, no milestone), slide
export (40d designs for it, and does not build it), and real-time
streaming monitors. Online A/B tests for brain models run only where an
action that uses the model already keeps a holdout.

## Glossary

Use the terms of `docs/13-how-ceap-learns.md` exactly. The new terms
below are added to doc 13 in tasks 40a.6, 40b.6 and 40c.6. The UI may
use the plain form in brackets.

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
- **Run state:** what CEAP did for this family or model at a step:
  `done`, `attention`, `not_run`, `failed` or `blocked`. Users see the
  run state.
- **Capability state:** whether CEAP has the code for a step: `built`,
  `partial` or `missing`, with the milestone that adds the missing
  half. It is builder information. Users see it only in the
  **What CEAP can do** fold and in Settings, never on a step card.
- **Covariate shift:** the distribution of the features changes. PSI
  and KS measure the change of each feature. They cannot show whether
  the relation between features and label stays the same; only new
  labels can show that (concept drift).
- **PSI (population stability index):** already in doc 13. One number
  per feature: the sum over the bins of (now share minus reference
  share) times the log of their ratio. Under 0.1 is stable, 0.1 to 0.2
  is watch, above 0.2 is drifted. These limits are a common rule of
  thumb, not values CEAP measured. On small sets noise alone gives a
  high PSI, so CEAP also needs the null quantile (below).
- **KS statistic (Kolmogorov-Smirnov):** the largest gap between two
  cumulative distributions of one continuous feature, from 0 to 1.
  CEAP uses it as an effect size, not as a test: it does not use the
  p-value. KS is not valid on features with many ties, so CEAP runs it
  only on continuous features.
- **Null quantile:** the 95th percentile of PSI (or KS) that noise
  alone gives for a set of the same size, from 500 permutation draws
  of the reference records. A feature is flagged only when its value
  is above the limit and above this quantile.
- **Too few records to judge:** fewer than 500 scoring records in a
  data version. CEAP then marks no feature and says so.
- **Reference distribution:** the bins of each feature and of the
  chances on the **scoring records of the data version that the model
  trained on**. Drift is measured against it, so CEAP compares scoring
  records with scoring records.
- **Training-serving skew:** already in doc 13. CEAP measures it once
  per model version, at train time: the gap between the train split
  and the scoring records of the same data version. It is reported as
  skew, never as drift.
- **Prediction drift:** the distribution of the model's chances on
  today's scoring records differs from its chances on the reference
  scoring records. CEAP measures it with PSI on the chances.
- **Concept drift:** the relation between features and label changes,
  so the same features now mean a different outcome. CEAP can measure
  it only on new labels: examples rebuilt as for training, whose label
  time is after the version's test set end.
- **Label delay:** the time from prediction time to label time. For
  repurchase it is 180 days. A model health view shows when labels last
  arrived and how many predictions still wait for a label.
- **Shadow inference:** CEAP scores each new data version with the
  champion (or the rule) and with the challenger, and stores both
  scores. No action uses the challenger's scores. When labels arrive,
  CEAP compares the two on the same records.
- **Challenger:** the previous champion (`PREV#`) when one exists,
  else the newest version that passed the label checks and is not the
  champion, else none.
- **Slice:** a subset of examples that share one feature value or one
  bin, for example `customer_state = RJ` or `days_to_delivery` in its
  top bin. Each feature's slices include an **other** slice, so its
  error shares sum to 1.
- **Excess log loss:** the mean log loss of the model in a slice minus
  the mean log loss of a constant at the slice's own base rate. Above 0
  means the model does worse in the slice than knowing only its base
  rate. CEAP ranks slices by it.
- **Slice error analysis [Where the error comes from]:** CEAP measures
  the excess log loss per slice and shows only slices that are above 0
  at a corrected level (Requirement 7).
- **Remedy ladder:** the ordered list of repairs for a model that got
  worse: 0 the rule decides, 1 recalibrate, 2 retune the threshold,
  3 retrain on a recent window with replay, 4 fix features, 5 a new
  model. CEAP picks the lowest rung whose trigger holds. Each rung has
  its own gate. The weekly brain relearn is rung 3.
- **Rung gate:** the test a repair must pass, on records the repair did
  not see, before it changes what an action uses.
- **Replay (training):** older examples mixed into a training window
  of recent examples, so the model does not forget patterns that are
  rare in the recent window. Not the same as the replayed labels of the
  `review-request` program (doc 13, simulated labels), and not the
  same as replayed data versions (Requirement 13).
- **Pin [the source of a number]:** a write-once record of where one
  number comes from. Kind `sql`: the SQL text, the dataset versions
  and Iceberg snapshot ids it read, its run time and its result. Kind
  `job`: the job run id, its inputs and snapshots, and its output.
  Kind `derived`: a formula and the ids of its input pins. Every number
  in the workbench carries a pin id.
- **Pin placeholder:** `{pin:<id>}` in text that the language model
  writes. CEAP puts the pinned number in its place.
- **Lineage:** the chain from a source table version to features, to a
  model version, to an action and its runs.
- **Decision memo [Memo]:** one page per goal, proposal or model:
  problem, evidence charts, proposal, expected outcome with a
  predictive interval, risks and the ask.
- **Predictive interval:** the range that the count of outcomes in the
  treated records falls in, 95% of the time. It adds the uncertainty
  of the rate and the binomial spread of the records themselves.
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
data and what needs me.

1. WHEN a person opens a family THEN the family menu SHALL show
   **Pipeline** first, and the page SHALL draw the eight loop 1 steps
   as cards in order, with arrows between them.
2. Each card SHALL show the step number and name, one line of what the
   step does, up to 3 live counts and the run state. Its left edge
   SHALL show the run state colour (green `done`, amber `attention`,
   red `failed` or `blocked`, grey `not_run`) with a text label, so
   that colour is never the only signal.
3. A step that ran SHALL say what was done, with numbers (for example
   step 1: "5 tables READY, 443,707 rows"). A step in `attention`,
   `failed` or `blocked` SHALL say what the person can do next.
4. A card SHALL never show a capability state or a milestone number.
   A **What CEAP can do** fold below the loop SHALL list each step with
   its capability state and, for a `partial` or `missing` step, what is
   planned. Settings > About SHALL show the same table.
5. Each card SHALL link to the page that holds its detail (step 2 to
   Quality and Tables and links, step 6 to What CEAP learned).
6. The capability states SHALL come from one table in code, so that a
   new milestone changes one row. The run states and counts SHALL come
   from the API, never from the web app.
7. Steps 5 and 6 SHALL show outcomes that a pack routes elsewhere
   (39a `via` outcomes) and outcomes CEAP refused to learn, with their
   reason, as their own count, not as missing work.
8. At 390 px the cards SHALL stack in one column with a vertical line
   between them, and no page SHALL scroll sideways.

#### Requirement 2: Pins and lineage

**User Story:** As a head of AI, I want every number to link to its
source, so that I can defend each number in front of a CEO.

1. Every number that the workbench shows (pipeline counts, model
   health, portfolio, memos, reports) SHALL carry a pin id of kind
   `sql`, `job` or `derived`.
2. A `sql` pin SHALL store the SQL text, the dataset ids, versions and
   Iceberg snapshot ids it read, the run time, the result and the query
   id. A `job` pin SHALL store the job name and run id, its input
   versions and snapshots, and the output value. A `derived` pin SHALL
   store the formula and its input pin ids. A pin SHALL never change
   after it is stored.
3. A pin SHALL store aggregates only. The pin writer SHALL refuse SQL
   whose select list names a column that 39a tags as personal outside
   an aggregate function, and SQL that calls `now()`,
   `current_date`, `current_timestamp` or a random function.
4. A pin result SHALL fit 32 KB in the state table. A larger result
   SHALL go to S3 under the account prefix, and the pin SHALL keep its
   key, size and row count.
5. Clicking a number SHALL open a **Source** panel with the source of
   its kind and the versions. A `sql` pin SHALL have **Run again**,
   which runs the same SQL read-only on the same snapshots and shows
   whether the result is the same. A `job` pin SHALL link to its run
   and to "Train again from this recipe" (milestone 38) where one
   exists. A `derived` pin SHALL show its formula with links to its
   inputs.
6. A snapshot that a pin reads SHALL never be expired. A test SHALL
   check this.
7. A **Lineage** strip SHALL show source table versions, then the
   features (from the recipe), then the model version, then each action
   that uses it and its last run. Each node SHALL link to its page.
8. Numbers that a person types SHALL be marked "typed, not pinned".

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
4. Home SHALL have a **View as** switch, Scientist or Leader. The
   browser keeps the choice; CEAP never sends it anywhere.
   1. Scientist SHALL show what needs attention in loop 1 and loop 2,
      by run state.
   2. Leader SHALL lead with a meaning line (the Summary's opening
      sentence) and 4 headline numbers with pins, then the open memos
      and the portfolio verdicts.
5. `/models` SHALL open the portfolio. The existing redirect from
   `/models` to `/settings/models` (`web/src/App.tsx`) SHALL turn
   around: `/settings/models` redirects to `/models`.
6. At 390 px the bottom bar SHALL show Home, Data, Models, Programs and
   More (Reports, Apps, Settings).

### Part 40b: Model health and shadow inference

#### Requirement 4: Monitor every model in use

**User Story:** As an applied scientist, I want CEAP to tell me when
today's data has moved away from the data a model learned on, so that I
act before the decisions get worse.

1. WHEN a model version is trained on either path THEN CEAP SHALL save
   its reference distribution from the scoring records of the training
   data version (`build_scoring` on the brain path): 10 quantile bins
   per continuous feature with duplicate edges removed, the share per
   value for count features with many ties, the top 20 raw values plus
   "other" per categorical feature, the missing share per feature, and
   10 bins of the chances.
2. At the same time CEAP SHALL compute training-serving skew once: PSI
   and missing share between the train split and the reference scoring
   records. The model health view SHALL show it as "Training-serving
   skew (known at training)", never as drift.
3. The monitor SHALL read the raw `category` and `region` strings, not
   `category_code` and `region_code`, which are ranks over the whole
   data version and change when a new value arrives.
4. WHEN a new data version of a family is READY THEN CEAP SHALL run the
   monitor for every model of the family that has a champion model or
   a rule that decides, before any learn run on that version. It SHALL
   compute PSI per feature, the KS statistic per continuous feature,
   PSI of the chances (prediction drift) and the missing share per
   feature.
5. WHEN a data version has fewer than 500 scoring records THEN the
   monitor SHALL mark no feature and SHALL show "Too few records to
   judge (n, need 500)".
6. The monitor SHALL mark a feature `watch` or `drifted` only when its
   PSI is above the glossary limit AND above its null quantile, or its
   KS statistic is above 0.1 AND above its null quantile, or its
   missing share moved by more than 10 points. Else it is `stable`.
7. The monitor SHALL record label delay per outcome: the newest label
   time, the count of predictions that still wait for a label, and the
   horizon (for example 180 days for repurchase).
8. WHEN new labels exist (examples rebuilt as for training, whose label
   time is after the version's test set end) THEN the monitor SHALL
   compute AUC, top-10% gain over the rule and calibration error on
   them. It SHALL bootstrap the difference to the test set (1,000
   draws) and mark concept drift when the upper 95% bound of
   (new AUC minus test-set AUC) is below 0, or the lower 95% bound of
   the calibration error is above 0.05.
9. A model SHALL enter `attention` for drift only when the same flag
   holds on 2 data versions in a row.
10. The response model path SHALL keep its weekly PSI check
    (`jobs/src/ceap_jobs/score/online.py`) and SHALL write the same
    health record, so that both paths show one view.
11. CEAP SHALL raise `ModelDrifted` once per change of a model's health
    state (for example `healthy` to `attention`), not once per data
    version.

#### Requirement 5: Shadow inference

**User Story:** As an applied scientist, I want the challenger to score
today's data next to the champion, so that I see which one is right
before I switch.

1. `settle_champion` in `jobs/src/ceap_jobs/brain/job.py` SHALL write
   `PREV#` with the old champion version each time it moves the
   champion pointer.
2. WHEN the monitor runs THEN CEAP SHALL score the open records with
   the champion (or the rule) and with the challenger (glossary). With
   no challenger, the view SHALL say "No challenger".
3. CEAP SHALL write both scores to one Iceberg table per family and
   outcome, partitioned by data version, with the model versions and
   the pin of the scoring run.
4. No action SHALL read the challenger's scores. A test SHALL check
   this.
5. WHEN labels arrive for shadow-scored records THEN CEAP SHALL store a
   point of champion vs challenger over time: AUC and top-10% gain on
   the same records, with intervals. It SHALL compare these two only
   with each other, never with the test-set interval, because open
   records differ from reviewed records.
6. CEAP SHALL check the caps before the monitor job starts, not inside
   it: at most 2 monitor runs per family per day and a monthly monitor
   cost cap per family (default $5.00). At a cap CEAP SHALL skip the
   run and the model health view SHALL say so.

#### Requirement 6: Model health view

**User Story:** As an applied scientist, I want one page per model that
draws loop 2, so that I see the state of each step and the next action.

1. Each model SHALL have a page **Models > <model>** that draws the five
   loop 2 steps as cards, with the same run state edges as the
   pipeline view.
2. The page SHALL show, in this order: the verdict sentence, data drift
   per feature (PSI and KS, sorted, with the feature's importance and
   the null quantile), prediction drift, training-serving skew, when
   labels last arrived and how many wait, and champion vs challenger
   over data versions. Slice error analysis and the remedy ladder have
   their own pages and show here as one line each with a link.
3. Every chart and number SHALL carry its pin (Requirement 2).
4. A model with no monitor run yet SHALL say "Not monitored yet: the
   first check runs on the next data version" and show the reference
   date.
5. The model card on What CEAP learned SHALL link to its model health
   page, and the model health page SHALL link back.
6. The portfolio (Requirement 11) SHALL gain its health column in this
   part.

### Part 40c: Slice error analysis and the remedy ladder

40c ships slice error analysis first (Requirement 7), then the ladder
(Requirement 8).

#### Requirement 7: Slice error analysis

**User Story:** As an applied scientist, I want CEAP to say which
segment or feature the error comes from, so that I fix the cause and
not the symptom.

1. WHEN the monitor marks drift or concept drift THEN CEAP SHALL run
   slice error analysis on the new labelled examples, or on the test
   set when no new labels exist, and SHALL say which one it used.
2. Slices SHALL be each of the top 20 raw values plus "other" of each
   categorical feature, each of 5 quantile bins of each continuous
   feature, each value 0 to 5 of each count feature plus "6 or more",
   and the family's RFM segments when the family has people.
3. CEAP SHALL split the examples into two random halves (seed 7). It
   SHALL rank all slices by excess log loss on half A, and confirm the
   top 10 on half B. A slice SHALL be shown only when the lower bound
   of its excess log loss on half B is above 0 at the 99.5% level
   (Bonferroni over the 10), from 2,000 bootstrap draws.
4. For each shown slice CEAP SHALL give the example count, the positive
   count, the AUC, the calibration gap (mean chance minus observed
   rate), the excess log loss with its interval, and its error share
   and row share. Error shares sum to 1 only within one feature's
   slices, including "other"; the page SHALL say so.
5. CEAP SHALL skip slices with fewer than 200 examples or fewer than 20
   positives, and SHALL count them as "too small".
6. CEAP SHALL also rank features by drift impact: the feature's share
   of importance times its PSI, for features above their null quantile
   only.
7. The page **Where the error comes from** SHALL show the confirmed
   slices (at most 5) and the top 5 features, each with its interval
   and its pin, and SHALL say "No slice holds more error than its base
   rate explains" when none is confirmed.

#### Requirement 8: The remedy ladder

**User Story:** As a head of AI, I want CEAP to repair a model in a
fixed order, cheapest first, and never spend or change more than I
allowed, so that I can trust automatic repairs.

1. One owner SHALL retrain brain models: the ladder. The weekly brain
   relearn (`infra/lib/brain-schedule.ts`) SHALL become rung 3. For an
   outcome with no champion yet, the weekly learn stays loop 1 and
   promotes by the champion bar, as today. On a new data version the
   monitor SHALL run first, then the ladder decides, then any learn.
2. CEAP SHALL pick the lowest rung whose trigger holds:
   0. **The rule decides:** on new labels the rule beats the champion,
      with the lower 95% bound of (rule minus champion) top-10% gain
      above 0.
   1. **Recalibrate:** calibration error above 0.05 on new labels, and
      the AUC shows no concept drift.
   2. **Retune the threshold:** calibration holds, and the positive
      rate of the action's top k on new labels moved by more than a
      third, or the action's budget changed.
   3. **Retrain on a recent window with replay:** concept drift, a
      feature in the top 3 by importance is `drifted`, or the weekly
      schedule.
   4. **Fix features:** rung 3 failed its gate, or slice error analysis
      names one feature with drift impact above half of the total.
   5. **New model:** rungs 3 and 4 failed.
3. Each rung SHALL apply only on the paths in this table:

   | Rung | Brain path, champion model | Brain path, rule decides | Response model path |
   |---|---|---|---|
   | 0 The rule decides | yes | no (already) | no (no rule baseline in use) |
   | 1 Recalibrate | yes | no (band rates) | no (serves raw scores) |
   | 2 Retune the threshold | yes | yes | yes |
   | 3 Retrain with replay | yes | yes (may make a model the champion) | yes (SageMaker train) |
   | 4 Fix features | yes | yes | yes |
   | 5 New model | yes | yes | yes |

4. Each rung SHALL have its own gate, judged on records the repair did
   not see. New labels SHALL be split by label time: the oldest 70% to
   fit, the newest 30% to judge.
   0. The rule decides: the trigger is the gate.
   1. Recalibrate: the new map's calibration error is at most 0.05 on
      the newest 30%, and the lower 95% bound of (current map error
      minus new map error) on the same 30% is above 0.
   2. Retune: the threshold is picked on the oldest 70%. On the newest
      30% the lower 95% bound of (new positives in the top k minus
      today's positives in the top k) is at least 0.
   3. Retrain: the existing champion bar against the rule, plus an AUC
      gap over the current champion with its lower 95% bound above 0,
      both on the retrain's own held-out test split. That split SHALL
      be after the train window, and outside it and outside the replay
      sample. A test SHALL check this.
   4. Fix features and 5 New model: a person reviews and accepts.
5. Rung 0 SHALL run on its own in `propose` and `auto` mode, because
   the rule is the baseline every model must beat. Rungs 1 to 3 MAY run
   without a person only in `auto` mode. The modes are `off`,
   `propose` (default) and `auto`. In `propose` mode a passed rung 3
   gate makes a proposal; the weekly relearn no longer promotes alone.
6. Each automatic rung SHALL run within a cost cap per model per month:
   recalibrate $0.10, retune $0.05, retrain $2.00 and at most one
   retrain per model per week. The weekly relearn counts as that
   retrain. A rung that would pass its cap SHALL become a proposal.
7. A rung that passes its gate SHALL change the decider, the champion
   pointer, the calibration map or the threshold with a new version,
   and SHALL keep the old one in `PREV#` for **Roll back**.
8. CEAP SHALL roll back on its own when the shadow comparison shows
   the old version better, judged by the rung's own metric
   (calibration error for rung 1, positives in the top k for rung 2,
   AUC and top-10% gain for rungs 0 and 3), with the lower 95% bound of
   the gap above 0. The window SHALL be at least 500 newly labelled
   shadow-scored records, within at most 3 data versions. Repurchase
   has no automatic roll back, because its labels arrive after 180
   days; a person rolls it back.
9. Rungs 4 and 5 SHALL make a proposal with the evidence from slice
   error analysis. They never change a model.
10. Every rung run, gate result, cost and roll back SHALL be written to
    the audit trail (Requirement 12).

### Part 40d: Memos, reports, portfolio and audit trail

#### Requirement 9: Decision memo

**User Story:** As a head of AI, I want one page per goal or proposal
that I can send to my CEO, so that a decision takes one read.

1. A person SHALL make a memo from a goal, a proposal or a model.
2. The memo SHALL have six parts in this order: Problem, Evidence (at
   most 3 charts), Proposal, Expected outcome with interval, Risks, Ask.
3. Every number SHALL be a pin. The language model SHALL write text
   with `{pin:<id>}` placeholders and no digits, through the guarded
   client (39a `services/internal/platform/llm/guard.go`). CEAP SHALL put each
   pinned number in place of its placeholder. WHEN the model's text
   holds any digit or a pin id not in the memo THEN CEAP SHALL use its
   own text from the facts.
4. The expected outcome SHALL be expected outcomes (treated × chance)
   with a 95% predictive interval (the rate uncertainty plus the
   binomial spread of the treated records), and SHALL say that it is
   not the effect of the action. WHEN the chance comes from a band in
   doc 13 Known limits THEN the same line SHALL say "likely too high"
   and why. When a readout exists, the memo SHALL show the uplift with
   its 95% interval instead.
5. A readout after a change SHALL be worded "before and after, not a
   test". For an action with no holdout the memo and **What happened
   after** SHALL show only the outcomes, and SHALL say that they
   cannot show the effect.
6. A memo SHALL freeze its pins. **Refresh** SHALL make a new version
   and show which numbers changed.
7. The memo SHALL fit one A4 or Letter page when printed.

#### Requirement 10: Charts and reports

**User Story:** As a head of AI, I want to build a report from CEAP's
own numbers and charts, so that my slides never drift from the data.

1. Each chart and number in the workbench SHALL have **Pin to report**.
2. A report SHALL be an ordered list of blocks: heading, text, number,
   chart and memo. A person SHALL reorder, edit and remove blocks.
3. Text that the language model words SHALL follow Requirement 9.3.
   Numbers a person types SHALL be marked "typed, not pinned".
4. **Export PDF** SHALL print the report with each pin id, data version
   and run time in a footer line per block.
5. The report format SHALL map one block to one slide (16:9 layout
   hints), so that a later slide export needs no new data.

#### Requirement 11: Model portfolio

**User Story:** As a head of AI, I want one page with every model, so
that I see where value and risk are.

1. **Models** SHALL list every model of both paths. Each row SHALL lead
   with a verdict sentence (for example "The rule decides: the model
   is 2.8% better, under the 10% bar"), then the name, family or
   program, what decides, the action it drives, at stake, and health.
2. At stake SHALL use one unit on every row: expected outcomes per
   week of the actions the model ranks, or the readout uplift per week
   when one exists. A model that no running action uses SHALL say
   "None: no action uses it" or the reason the action is blocked.
3. Health SHALL be one of `healthy`, `watch`, `attention` and
   `not_monitored`, with the reason. Health SHALL never show an
   action's state. Before 40b ships every row is `not_monitored`.
4. Models with untrusted labels (failed checks, simulated labels) SHALL
   say so in the verdict, and SHALL count as `attention` when the
   newest version failed its label checks.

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
   readout uplift, the model health after 14 days or the run results,
   worded as in Requirement 9.5.
4. The trail SHALL never be edited or deleted through the API. The API
   role SHALL have no `UpdateItem` or `DeleteItem` on `AUDIT#` items,
   and each entry SHALL also be copied to an S3 bucket with Object
   Lock, so an overwrite is visible.
5. Existing decision histories (proposal decisions, run approvals,
   champion changes) SHALL be copied in once, marked "from before the
   audit trail".

### Requirement 13: Proof and docs (each part)

1. Each part SHALL have a dev proof on `olist_orders_full` with its
   numbers in `docs/12-real-data.md`.
2. 40b and 40c SHALL use replayed data versions: Olist orders from
   March to August 2018, loaded as 6 monthly versions (later months
   have too few orders), plus one version with a planted shift (+5 days
   on `days_to_delivery` for orders in one state). The labels are real;
   only the arrival of versions is replayed and the shift is planted.
   The docs and the GUI SHALL label the planted version as planted. The
   docs SHALL say that the 6 months give few new repurchase labels,
   because the horizon is 180 days.
3. Each part SHALL have a no-context usability review of its pages at
   1280 px light and 390 px dark.
4. Docs 02, 04, 06, 13 and the README SHALL be updated; new terms SHALL
   be defined once in doc 13.
