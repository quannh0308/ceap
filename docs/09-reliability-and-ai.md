# CEAP: reliability, AI actions and model serving

**Status:** draft for review, 2026-12-11. Milestone 19 is built
(2026-12-13): every app call carries an idempotency key, the first-party
apps keep keys in their own keys table, and `slack-ask` has a rate limit of
1 message per second. Milestone 20 is built (2026-12-13): connector runs
go through the SQS queue `ceap-<stage>-work` and a worker Lambda with a
10-minute app call, a dead-letter queue and an alarm; on dev the full
1,067,371-row Online Retail II file went through `csv-url-connector` to
READY in 6 min 17 s. Milestone 21 is built (2026-12-13): X-Ray active
tracing on every Lambda and state machine, JSON logs with `traceId`,
`runId` and `actionId`, the `X-Ceap-Trace` header to apps, one stage
dashboard `ceap-<stage>`, the `appkit/contracttest` kit run in CI on all
three first-party Lambda apps, and installs of Lambda apps as the saga
`ceap-<stage>-install`. Milestones 22-25 are
specified. Milestone 38 (training recipe and trust) is built
(2026-12-15); section 6 describes it. Read doc 02,
high-level design, and doc 08, App Store, first.

**Summary:** Seven milestones (19-25) after the GUI redesign. Milestones
19-21 make the distributed parts safe: one side effect per action, long
work off the API path, and one trace across every service. Milestones
22-23 add a grounded Enrich action (retrieval augmented generation) and one
evaluation harness for models, prompts and fill methods. Milestone 24 adds
an operations agent that proposes fixes for a person to approve. Milestone
25 serves any champion model online and watches it for drift. Effort:
about 22-30 focused days, with Gate C after milestone 23.

## 1. What is the problem?

- **Retries can repeat side effects.** The executor stores one result per
  action, but an app that times out and is retried can post the same Slack
  message twice. Before milestone 19, only `github-route` was idempotent,
  through a GitHub issue label.
- **Long work runs on the API path.** A connector run must finish inside
  the API Lambda's 29 seconds, so only small files work.
- **One request crosses many services** (API, executor, app Lambda,
  Scheduler, Step Functions, Glue) and no trace joins them. The
  Scheduler-to-connector path was never seen end to end.
- **Enrich has no real source.** Doc 01 leaves the first Enrich source
  open, and catalog-fill fills only from exact matching rows.
- **Evaluation is split.** Models have a promotion gate and backtests;
  prompts and fill methods have none, and nothing compares them on the
  same yardsticks.
- **People triage alone.** Failed runs, disabled connections and stuck
  installs wait until a person reads them.
- **Online scoring exists only for fraud.** Other programs score once a
  day, and no job watches a model's inputs drift.

## 2. What is the solution?

| # | Milestone | What changes |
|---|---|---|
| 19 | One side effect per action | every app call carries an idempotency key; apps keep seen keys; each channel has a rate limit |
| 20 | Long work off the API path | connector runs and other long app calls go through SQS to a worker Lambda with a dead-letter queue; the API answers 202 |
| 21 | One trace and safe installs | X-Ray tracing and one trace id in every log and app call; contract tests for every app; install runs as a saga with undo steps |
| 22 | Grounded Enrich | the `rag-enrich` app indexes reference text in S3 Vectors and fills a gap only from retrieved passages, with a citation |
| 23 | One evaluation harness | models, prompt versions and fill methods are candidates scored on frozen evaluation sets and then on the holdout (built: registry, frozen sets, scorecards, offline gate, challenger arm in live runs, three-arm readout with the live promotion rule, Candidates tab and MCP tools; Gate C met: grounded Enrich 195 of 200 (95% interval 95.0-99.5%) against exact match 28.0%, at $0.00021 per correct fill within the daily cap) |
| | **Gate C** | grounded Enrich beats exact-match fill on masked accuracy (its lower 95% bound is above exact match's upper bound), and its cost per correct fill times the expected daily fills fits within the program's daily spend cap |
| 24 | An operations agent | a Bedrock tool-use agent reads attention items through CEAP's MCP tools and files proposals a person approves |
| 25 | Online scoring for any program | the champion of any program can serve from a Lambda scorer, in shadow first, with a weekly drift check |

Milestone 30 adds one more proposal from the same schema call: up to 5
columns a dataset usually has but lacks. Like proposed checks, each one
waits for a person to accept or reject it, and no extra model call is made.

The safety model stays the same: budgets, approvals, the holdout (control group) and
the audit log apply to every new path. The agent can only propose; a
person or an approval token decides.

## 3. What are the alternatives?

| Choice | Preferred | Alternative 1 | Alternative 2 |
|---|---|---|---|
| Duplicate side effects | idempotency key per action, stored by the app (19) | exactly-once through a transactional outbox in the state table | accept duplicates and document them |
| Long app calls | SQS and a worker Lambda (20) | Step Functions per run | raise the API timeout (capped at 29 s by API Gateway) |
| Vector store for Enrich | S3 Vectors, scales to zero (22) | OpenSearch Serverless (hourly minimum cost) | pgvector on Aurora (always on) |
| Agent runtime | Lambda with Bedrock Converse tool use (24) | Bedrock Agents | an outside agent framework on containers |
| Online scoring | Lambda scorer for tree models (25) | always-on SageMaker endpoints | batch only |

Same criteria for each choice: cost when idle, failure modes, effort, and
how much new infrastructure a reader must learn.

## 4. What are the trade-offs?

- **Idempotency keys need app work.** Every app must keep keys for the
  retry window. The appkit does it for first-party apps; external apps get
  the key in the contract and a test kit.
- **Async runs need a status.** The GUI polls a run status instead of
  waiting on one call. That is more states to show and to test.
- **Tracing costs a little.** X-Ray bills per trace; sampling keeps it in
  cents for a dev stage.
- **RAG adds a new failure.** A fill can cite a wrong passage. Retrieval
  is limited to the subject's own passages, a citation of another subject
  is rejected, and the masked accuracy, the confidence threshold and the
  holdout are the guardrails; every fill keeps its citation for audit. On dev
  the masked check went from 0 of 20 (unscoped retrieval) to 13 of 20
  (scoped, but the model copied the whole entry) to 20 of 20 once the
  prompt asked for the value only, for $0.00044 of model calls. With 200
  hidden values (2026-12-14) it scored 195 of 200, 97.5%, interval
  95.0-99.5%, for $0.00444.
- **An agent can be wrong and costly.** It has a daily call and cost
  budget, read tools plus propose tools only, and an evaluation set of
  past incidents with expected findings.
- **Online scores can disagree with batch (training-serving skew).** Shadow mode compares the two
  before the online score is used. Built in milestone 25: shadow scores,
  a daily agreement record and a weekly PSI check per feature.

## 5. Learn what matters (milestone 34, planned)

Milestone 34 (learned ranking) is specified, not built: no bandit code
exists yet. Milestone 33 orders questions by a fixed interestingness
score. That score says what is unusual, not what a team acts on.
Milestone 34 will add two learned orders. Each will be a milestone 23
(evaluation) candidate and must beat the order it replaces against a
holdout.

- **Question ranking.** CEAP will record when a person opens, expands,
  acts on or dismisses a question, with no question text or row values.
  A contextual bandit with Thompson sampling, over question kind and
  dataset role, will reorder the questions. It starts from the
  interestingness score and is stored per account. An exploration guard
  shows a new kind in 1 of 5 sessions and every kind at least once in
  20. A replay test with inverse-propensity weights checks a policy on
  logged or simulated sessions first.
- **Ask lists.** When a question says "ask these people" (for example
  the 135 Olist customers who own products with no review), the
  champion `response-propensity` model will order them. The milestone 8
  holdout is drawn before ranking, and 20% of the daily budget goes to
  people in random order, so the gain of the model over random order is
  measured at the same budget.
- **Gate D.** The learned order must raise the share of questions acted
  on, over at least 800 sessions per arm and 14 days; the ranked list
  must beat random order on answer rate over at least 500 asks per arm.
  Both need the lower 95% bound of the difference above 0.
- **What needs real users.** One person on a dev stage cannot reach 800
  sessions per arm, so dev proves only the plumbing and the replay. The
  Olist answers are replayed from real reviews, so a ranked-vs-random
  result there shows that the model orders people, not that a real ask
  is answered.

Spec: `.kiro/specs/34-learned-ranking`.

## 6. Trust in every model (milestone 38, built)

Milestone 38 is built (2026-12-15): every new model version on both
training paths saves how it was made and how far to trust it. The terms
and field names are in [how CEAP learns](13-how-ceap-learns.md).

- **Label checks before training.** Six checks run first: `positives`
  and `negatives` (at least 10 of each in the train split and the test
  set), `top10` (a top-10% list can hold 5 positives), `maturity` (every
  example had its full follow-up time), `entities` (no entity in both
  splits) and `leak` (no single feature has an AUC above 0.98). A failure
  sets the state `failed_checks`. On the program model path the state
  machine then stops before the train job, so no training is paid for.
- **Calibrated chances.** An isotonic calibration map is fitted on the
  calibration slice, the newest 15% of the train split. Platt scaling
  replaces it when the test set has fewer than 1,000 examples. Each
  version saves its calibration error (ECE, 10 bins) and Brier score
  before and after calibration, and a reliability table.
- **A stricter promotion bar.** A challenger also needs a calibration
  error of at most 0.05 after calibration. On the brain path the full bar
  is a top-10% gain over the rule of at least 10%, an AUC gap whose low
  end is above 0, and that calibration error.
- **How sure the result is.** Bootstrap 95% intervals (1,000 draws) of
  the AUC, the AUC gap and the top-10% gain are saved and shown on each
  model card.
- **A recipe on every version.** Data with versions and snapshot ids,
  features, label, split, settings, seed, class weight
  (`scale_pos_weight`), rule, promotion bar and code versions.

Live results on dev, 2026-12-15, Olist version 9 (`GET
/datasets/olist_orders_full/brain`):

| Model | State | Calibration error before and after | Top-10% gain, 95% interval |
|---|---|---|---|
| review-writer | champion model | 0.1023 to 0.0173 | +18.1% to +32.1% |
| low-score-risk | rejected: "top-10% gain < 10%" | 0.2389 to 0.0207 | +0.66% to +5.82% |
| repurchase | rejected: "gap not above 0" | 0.3541 to 0.0062 | -32.5% to +10.7% |

The `response-propensity` model of `olist-review-request` (version 4)
has state `failed_checks`: its replay labels are 98.65% positive, so the
train split holds 6 negatives and the test set 2, under the 10 needed.

**Limits.** The program model path serves raw scores: its calibration
gates promotion only. Versions saved before milestone 38 show "Recipe
not recorded". The brain path has no drift check yet.

## 7. Ask in your own words (milestone 47, built)

A free-text ask can sound right and be wrong. Milestone 47 guards
against that in five ways:

- The Bedrock knowledge base holds what CEAP understood, never rows.
  Every entry passes the personal-value guard first.
- The model writes a query plan, not SQL text. Code refuses keys,
  personal columns, cells under 20 rows and more than 100 rows, then
  runs the SQL under the cost check.
- Every number in the answer text must be in the answer's numbers,
  which come from the SQL result. A new answer is never labelled
  stronger than *observed*.
- Every number the question names, such as a year, must be a filter
  value or the limit of the plan, else the plan goes back to the model.
  "CEAP read this as: ..." shows the question CEAP answered.
- A descriptive answer, to a question about what the data is, covers,
  means or can be used for, quotes the brief line, column meaning or
  knowledge entry it stands on. Code refuses a quote that is not in its
  source, a name the source and question do not hold, a number spelled
  in words, and a number that is not in a checked source and its quote.
  The plan model sends only questions it reads as `describe` there, so
  a question it plans or declines keeps the checked Athena path. CEAP's
  Quality page lists a kept descriptive answer whose quote is not in its
  source as CEAP's own issue.
- A test set of 130 asks over six datasets covers ten traps, among
  them a sign slip, a changed denominator, a unit mix-up, an injected
  instruction, a near-duplicate answer and a cause asked of a
  correlation. On dev, 130 test asks over six datasets, 3 phrasings by 3 runs (1,170 runs), gave 0 confident wrong answers; 57 of the 918 runs that have a true answer were declined or asked to clarify (6.2%). A free ask took 2.0 s at the median and 3.7 s at p95, and cost about 0.008 USD. The fake-model replays of the other traps (no
  grain, a planted wrong entry, swapped placeholders, a stale version,
  a changed clean rule, a joined dataset out of reach) run in
  `make check`.

See `.kiro/specs/47-ask-ceap-in-your-own-words/`.

## 7a. The written brief (milestone 49, planned)

A summary that reads well can still carry a wrong number or a claim
from the world that the data does not support. Milestone 49 guards
against both:

- Bedrock writes only linking words with placeholders. Code writes
  every number and its direction, and checks the rendered text: no
  other digit or direction word, `CheckClaims`, `doubleSign`, the
  source's keep-words, no id, no cause word below *proven by test*, no
  fee word in rider-facing text, one source fact per item.
- Industry practices come from cited files in the repo, reviewed by a
  person, with a monthly link check. Bedrock cannot add one.
- Each practice is checked on the data and labelled with a pair (in
  force, agrees, against or not checked; you or not you set it), from
  a precedence table with one test per row. A change estimate that is
  not about the practice says nothing about it.
- Without column meanings CEAP does not guess a domain.
- Costs come from CEAP's own ledger, labelled estimates with "close"
  or "rough" per part, with what is not counted named.

See `.kiro/specs/49-the-written-brief/`.

## 8. Plan

| # | Effort (days) | Depends on |
|---|---|---|
| 19 | 3-4 | 18 |
| 20 | 2-3 | 19 |
| 21 | 3-4 | 20 |
| 22 | 4-5 | 21 |
| 23 | 3-4 | 22 |
| 24 | 4-6 | 21, 23 |
| 25 | 3-4 | 23 |
| 34 | 4-5 | 23, 25, 33 |
| 47 | 27-36 (built 2026-12-19) | 41c, 43b, 44b, 46a, 46b, 45 |
| 49 | 39.5-58.25 | 44b, 44c, 45, 46, 47, 48 |

Specs are in `.kiro/specs/19-*` to `.kiro/specs/25-*` and `.kiro/specs/34-*`; milestone 38 is in `.kiro/specs/38-recipe-and-trust`.

**Risks:** S3 Vectors and Bedrock model choices may change; the specs name
the role (embedding model, small text model) and pin the model id in
config. The agent milestone is the most open; it ships behind its own
enable switch and starts with read-only proposals.

## 9. Open decisions

1. **Reference text for Enrich:** public product descriptions from the UCI
   data, or an outside public catalog.
2. **Agent model:** decided for now: Amazon Nova Lite. On the 16-incident
   evaluation set it found 13 expected causes for $0.0058 in total.
