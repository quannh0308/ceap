# CEAP: implementation plan

**Status:** draft for review, 2026-12-11.

**Summary:** CEAP is built in 30 milestones. Each one is a feature a user
can see, with its own Kiro spec in `.kiro/specs/`. Milestones 1-8 build the
core loop for Auto-fill and Ask and end at Gate A. Milestones 9-13 add
agents, models, Hold, Fix and Route, and the full GUI. Milestones 14-17 add
the App Store (`docs/08-app-store.md`). Milestone 18 redesigns the GUI
for people with no engineering background. Milestones 19-25 make the
distributed parts safe and add grounded Enrich, one evaluation harness, an
operations agent and online scoring (`docs/09-reliability-and-ai.md`).
Milestone 26 proves the scale and availability targets
(`docs/10-scale-and-availability.md`). Milestone 27 teaches CEAP to explain
any dataset, find what is wrong with it and propose the fix; it is built
right after 18. Total effort: about 78-104 focused
days, tests included.

## 1. How we build

- **One milestone = one spec folder** with `requirements.md`, `design.md`
  and `tasks.md`. Tasks cite requirement numbers.
- **Every task ships with tests** in the same commit, and `make check` must
  be green before it is pushed. Rules are in
  `.kiro/steering/code-standards.md`.
- **Tools enforce quality,** not long reviews: lint fails at more than 4
  levels of nesting, long functions and wrong import direction. CI fails
  below 80% line coverage.
- **Each milestone ends with a checkpoint:** `make check` green, a
  `make smoke` scenario when the milestone touches AWS, and one short
  self-review against the code standards.
- **Gates stop the plan.** If a gate fails, we fix the cause before the next
  milestone starts.

## 2. Milestones

| # | Milestone | A user can now... | Effort (days) | Depends on |
|---|---|---|---|---|
| 1 | Deploy an empty CEAP | deploy CEAP to an AWS account and sign in | 2-3 | |
| 2 | Bring your data | upload a file and see it as a profiled table | 2-3 | 1 |
| 3 | Understand the data | confirm keys, time and PII columns, with LLM help | 2 | 2 |
| 4 | Describe a goal | write or draft a program spec and have it validated | 2 | 3 |
| 5 | See the gaps | run a dry run from the CLI or API and see the gaps and proposed actions | 3 | 4 |
| 6 | Fill gaps automatically | fill gaps from existing data, with a measured accuracy | 2-3 | 5 |
| 7 | Ask the right person | send asks within budgets and capture the answers | 3-4 | 5 |
| 8 | Prove it worked | read a readout against the holdout (control group) per program | 2-3 | 6, 7 |
| | **Gate A** | catalog fill shows its masked accuracy, and review request shows a holdout readout | | 8 |
| 9 | Let agents help | ask an AI agent about data, gaps and results | 1-2 | 8 |
| 10 | Learn from results | train, compare and promote a model per program | 3-4 | 8 |
| | **Gate B** (met only on replayed labels: the `review-request` champion `response-propensity` v7 learned from simulated answers, not real asks) | the response model beats the rule baseline at the same ask budget | | 10 |
| 11 | Stop fraud while checking | hold risky payments and ask the account holder | 3 | 10 |
| 12 | Fix broken data | rerun a broken job, or route the gap to its owner | 2-3 | 8 |
| 13 | Run it from the GUI | do every step in the GUI, and approve from an agent with a token | 3-4 | 9, 11, 12 |
| 14 | Apps as packages | list apps from a catalog, install declarative apps, and draft from app templates | 3-4 | 13 |
| 15 | Apps that act | Ask by Slack and Route to GitHub through app channels with their own stacks | 4-5 | 14 |
| 16 | Apps that bring data | pull a CSV from an HTTPS URL on a schedule into the normal ingest | 2-3 | 15 |
| 17 | The App Store page | browse, install, configure, enable and uninstall apps in the GUI | 3-4 | 16 |
| 18 | A GUI people understand | one navigation, a home that answers "is it working?", one page per program, a guided setup flow, Material 3 look | 5-7 | 17 |
| 19 | One side effect per action | trust that a retried action never asks twice, and that no channel goes over its rate limit | 3-4 | 18 |
| 20 | Long work off the API path | pull a file of any size; long app calls run from a queue with a dead-letter queue | 2-3 | 19 |
| 21 | One trace and safe installs | follow one action through every service, test an app against the contract, and have a failed install undo itself | 3-4 | 20 |
| 22 | Grounded Enrich | fill a gap from reference text with citations (retrieval augmented generation) | 4-5 | 21 |
| 23 | One evaluation harness (built) | compare models, prompts and fill methods offline, then live against the holdout | 3-4 | 22 |
| | **Gate C** (met 2026-12-14 on dev, practice run of `catalog-fill-grounded` on `online_retail`, run `01M9T1B1T11T89ES2P3GCG8S77`: grounded Enrich 195 of 200 hidden descriptions right, 97.5%, 95% interval 95.0-99.5%; exact match 28.0%, interval 25.1-30.9%, on 1,000 hidden values, so the lower bound 95.0% is above 30.9%. Grounded Enrich costs $0.0002 per fill and $0.00021 per correct fill; at the run's 57 eligible gaps a day that is $0.0117 a day against the program's $2.00 cap. The run spent $0.00444 on Bedrock fills and $0.0002 on embeddings. Grounded Enrich is stored as `offline_passed`. The first check on 2026-12-13 scored 20 of 20, too few rows for an interval, under the old rule "at the same or lower cost per fill", which a $0 champion makes impossible to pass) | grounded Enrich beats exact-match fill on masked accuracy (its lower 95% bound is above exact match's upper bound), and its cost per correct fill times the expected daily fills fits within the program's daily spend cap | | 23 |
| 24 | An operations agent (built; log and trace tools open) | get an explained proposal for every failed run or stuck item, and accept or dismiss it | 4-6 | 21, 23 |
| 25 | Online scoring for any program (built, with the drift view on the Candidates tab and the cost in the preview) | score a record when it arrives, in shadow first, with a drift watch | 3-4 | 23 |
| 26 | Proven under load | run 10 million rows, hold the API latency target, and see SLO alarms and game day results | 3-4 | 21 |
| 27 | Know your data | see what a dataset is, what is wrong with it (built-in, proposed and learned checks) and the proposed fix, with default-installed chart and check apps; GUI bug sweep | 6-8 | 18 |
| 28 | A story people buy | understand in 30 seconds what CEAP does for a bank, a shop or a marketplace: one story in the README and GUI, a welcome page with a demo, use case packs, a bank walkthrough | 3-4 | 27 |
| 29 | Lists for your campaigns (partly built: hand-off, receipts, outcome query, schedules, the Schedule card and receipt counts; the Hand off card, the result sentence and the tier pack left) | have CEAP pick, every week, the customers to reward or win back, hand the list to your campaign tool, read what was sent, and prove the extra spend against a control group | 5-6 | 28 |
| 30 | Ask for the data you need (built; send by Route or Ask, model effects and the 30-day reminder open) | see which data your tables lack, why it matters and what it would unlock, and ask the owner for it | 3-4 | 27 |
| 31 | Combine datasets (built; the train workflow does not pass joins to the features job yet) | let one program read up to 4 more datasets in its gap SQL, record every version a run read, and count rows with no match in each joined dataset | 2-3 | 27 |
| 32 | Real data with several tables (imported and measured; the combined program run open) | see CEAP work on a real public dataset made of related tables (Olist orders, customers, reviews, order lines and products), each READY with its meaning, with the key overlaps measured (`docs/12-real-data.md`) | 1-2 | 31 |
| 33 | Answer business questions across combined data (built; Olist numbers on dev in `docs/12-real-data.md`) | see the questions CEAP asks itself from the roles of a dataset group (top items, active people, trust signals, who to ask for a review), each answered with version-pinned SQL, a chart and a suggested action | 3-4 | 31, 32 |
| 34 | Learn what matters (learned ranking; specified, not built) | see the questions your team acts on first, learned per account with a contextual bandit (Thompson sampling) that still tries new kinds, and ask lists ordered by who is likely to answer, measured against random order and a holdout | 4-5 | 23, 25, 33 |
| | **Gate D** (not met; the ranking half needs real users) | the learned question order raises the share of questions acted on over the milestone 33 order, lower 95% bound above 0, over at least 800 sessions per arm and 14 days; and the propensity-ordered ask list beats random order on answer rate at the same budget, lower 95% bound above 0, over at least 500 asks per arm. Replayed or simulated data alone does not meet it | | 34 |
| 35 | Data home, products and actions (done; Olist numbers on dev in `docs/12-real-data.md`) | open a dataset family and see on one screen what it contains, how good it is and what to do; browse every product with its sales, reviews and photos; start a daily or weekly campaign asking customers for reviews, questions or photos, ask the source owner for missing data, or let CEAP write status columns on every record | 3-4 | 29, 30, 31, 33 |
| 36 | A brain for the data home (done; Olist numbers on dev in `docs/12-real-data.md`) | see what CEAP learned from your own history: which orders are about to get a bad review, who writes reviews, who comes back; every action ranked by expected outcomes (treated records × chance, not the effect of the action), with each model judged against the rule baseline it replaces | 3-4 | 23, 33, 35 |
| 37 | Brief and proposals (built 2026-12-15; proof on dev in `docs/12-real-data.md`) | give CEAP data alone, or data plus a short brief with what the data means, your goals and your limits; CEAP checks every claim against the data, learns each goal, and hands you one proposal per goal to accept, edit or reject | 3-4 | 27, 35, 36 |
| 38 | Training recipe and trust (built 2026-12-15; Olist numbers on dev in `docs/13-how-ceap-learns.md`) | see how each model was made (its recipe), whether its labels support a fair test, and how sure its result is: calibrated chances and 95% intervals | | 36 |
| 39a | Bank meaning and personal data (built 2026-12-15; proof on dev in `docs/15-company-data.md`) | turn on the bank pack so CEAP reads roles, facts and outcomes in bank words, see the top facts and what your data can answer first on the Summary, see only the outcomes your data supports, and know that a separate personal store and a prompt guard keep raw personal values away from mining and every language model call | 7.5-9 | 33, 35, 36, 37 |
| 39b | Shared entities and the data map (specified) | link the same client or account across systems by key overlap or record matching with your confirm, learn account outcomes such as dormant accounts, and see one page with your systems, shared entities, completeness, personal data and what each table can answer | 8-10 | 31, 37, 39a |
| 39c1 | Logs at scale (built 2026-12-17; left: the S3 Inventory first listing, template naming by a model, the per-run sketches in the profile) | name a 43 S3 source of log files and see them grouped into event types with stable ids in one growing dataset; each run reads only new files, adds its rows as a run of the same version, learns templates once and updates them, and matches every line on Glue executors under the ingest role; IP addresses and emails are hashed, and a model only sees template text | 7.5-9.5 (estimate) | 16, 20, 39a, 43a, 43b, 43c |
| 39c2 | Accuracy, telco pack and the billion-line proof (built on dev 2026-12-17; proof in `docs/12-real-data.md`; the Loghub benchmark misses its target, churn on subscribers waits on 39b) | see grouping accuracy on a labelled fixture, turn on the telco pack for subscribers, sessions and network events, and see about 1 billion log lines (HDFS v1 repeated with shifted days) processed in 9 incremental runs into one dataset | 4-6.5 (estimate) | 39c1, 39b |
| 40a | Pipeline view, lineage and the new menu (built 2026-12-15; proof on dev in `docs/12-real-data.md`; memos and pin placeholders come with 40d) | open a family and see loop 1 (problem framing to decision policy) as eight cards with live counts and run states; click any number to see its pin (SQL, job run or formula) and run it again; follow a model from source tables to features to actions; find pages in a menu of Home, Data, Models, Programs, Reports and Apps | 6-7 (estimate) | 37, 38, 39a groups 0-3 |
| 40b | Model health and shadow inference (built 2026-12-16; proof on dev in `docs/12-real-data.md`) | see per model the data drift per feature (PSI, KS, judged against noise for the set size), prediction drift, training-serving skew, when labels last arrived, and champion vs challenger on each new data version, with the challenger scored in shadow and never used by an action | 7-8 (estimate) | 40a |
| 40c | Slice error analysis, then the remedy ladder (built 2026-12-16; proof on dev in `docs/12-real-data.md`) | see which slice or feature the error comes from, confirmed on held-out examples; then have CEAP pick the cheapest repair (the rule decides, recalibrate, retune the threshold, retrain on a recent window with replay, fix features, new model), each with its own gate on records it did not see; the weekly relearn becomes the retrain rung; only the first four run on their own, within a cost cap, with roll back | 6-7 (estimate) | 40b |
| 40d | Memos, reports, portfolio and audit trail (built 2026-12-15; proof on dev in `docs/12-real-data.md`; the health column came with 40b) | make a one-page decision memo per goal or proposal with a predictive interval, build a report from pinned numbers and charts and export it to PDF, see every model with a verdict and what is at stake per week, and read who accepted what and what happened after; 40b adds the health column | 6-7 (estimate) | 40a |
| 41a | Units, members and the move to a root unit (built 2026-12-16; proof on dev in `docs/15-company-data.md`) | draw the company as one tree of units of any depth, give each person one role on a unit that holds on its whole subtree, and move a running deployment into a root unit with a dry run and a count check; access checks start in `log` mode and refuse nothing yet | 5.5-6.5 (estimate) | 40d |
| 41b1 | One guard for every caller (built 2026-12-16; dev in mode `on`, proof in `docs/15-company-data.md`) | every API operation, MCP tool and agent call checks reach and right through one generated guard: 404 outside reach, 403 inside reach without the right | 3.5-4.5 (estimate) | 41a |
| 41b2 | Reach inside lists, mining and responses (built 2026-12-16; proof in `docs/15-company-data.md`) | lists, search, question mining and link discovery show only what a person may see, and grant holders get dataset responses without personal fields | 4-5 (estimate) | 41b1 |
| 41c | Jobs and personal data by unit (built 2026-12-16; proof in `docs/15-company-data.md`) | every job carries its owning unit, and each reader of raw personal values reads only the table of the one dataset it works on | 4.5-5.5 (estimate) | 41b1, 39a |
| 41d | Ownership, sharing, data requests and limits (built 2026-12-16; proof in `docs/15-company-data.md`) | each dataset names its owning team and steward, a team shares an object read-only or for use, data requests reach the approvers of the owning unit, and budgets and contact rules add up the tree | 5.5-6.5 (estimate) | 41b1 |
| 41e | Unit picker, rollups and audit by unit (built 2026-12-16; proof in `docs/15-company-data.md`; the no-context usability review is left for a separate review) | pick the unit you work in, see counts, costs and results by unit, and read the audit trail of one subtree | 4.5-5.5 (estimate) | 41b2, 41d, 40a, 40d |
| 42 | Clear and easy to use (built 2026-12-16; live on dev) | see the whole flow and where its code lives on one README screen, have every model learn in Glue with no SageMaker, read one word per idea, and see a dataset's verdict, top issues and next action on one or two screens | 3-4 (estimate) | 41e |
| 43a | Import from S3 and URLs (built 2026-12-16 on dev: open S3 and https URL imports to READY; `bucket-policy` mode not proven on a second account; the URL connector hand-off for files over 1 GiB is left; the SHA-256 verify Lambda came with 43b) | name an S3 bucket and prefix (your own, through one bucket policy statement, or an AWS Open Data bucket) or a public URL, and have CEAP copy it server side into the lake with no byte through the API or your machine, from accounts and buckets the owner lists at deploy time | 5.5-8 (estimate) | 41d, 39a |
| 43b | Cost before spend, the gate on every job, and no rows in the API (built 2026-12-17 on dev: a gate state before every Glue job and copy map in five workflows, the stage limit, the heavy workgroup and runner, one Athena runner, at most 100 rows; a pin over 1 GiB as a heavy job with a confirm is left) | see the cost of every copy, Glue job and large query before it starts, have your team's budget (or the stage default limit when there are no units) refuse it before any spend, for jobs started by any workflow, and know the GUI and API never return more than 100 rows | 4-5.5 (estimate) | 43a.0, 41d |
| 43c | Big ingest and profiling (built on dev 2026-12-17; 962,681,221 TLC rows to READY and checked in 72 minutes for about 1.8 USD; left: append mode, sizing of score, outcomes and replay, and the rerun, 412 and day-9 proofs) | bring about 1 billion rows to READY with workers, timeouts and partitions sized from the data, a profile from table metadata, one Spark pass and a sample, the counts that matter computed exactly, and every later job sized or run on the sample, with a skipped step shown | 7.5-9.5 (estimate) | 43a, 43b |
| 43d | Multipart upload (built 2026-12-17 on dev: a generated 6 GiB CSV went up in 97 parts in 86 s from a test Lambda and loaded to READY; a cancelled upload left no parts) | upload a file over 1 GiB from the CLI or the GUI in parallel parts straight to S3, with retry per part, resume and abort | 3-5 (estimate) | 43a.0 |
| 44a | True numbers (built 2026-12-17 with 44b.1.1 and 44b.1.4; specified 2026-12-17, revised after review) | open any family and see every number name its table and denominator, family totals that add up the tables, the whole family and its pack choice from whichever table you open, and no false gaps for columns not collected or empty by meaning, with discovery probes gated; the Summary says how long the first and the latest load took, per step, with rows, cost and the estimate (amended 2026-12-17) | 6.5-10 (estimate) | 43c; built with 44b in one worktree, 44a.2 after 44b.1 |
| 44b | Meaning from the data (built 2026-12-18; specified 2026-12-17, revised after review) | see roles, row nouns, packs, next steps and words that follow what the data is, with general as the only default pack and every stored result mined again, and a label column such as `is_fraud` offered as a suggested action, never shop defaults on non-shop data | 6.5-9 (estimate) | 39a, 37 |
| 44c | Learn any outcome (built 2026-12-18 on dev; specified 2026-12-17, revised after review, amended 2026-12-17) | see a capped first model (at most 0.50 USD, run by itself on a new version with 500 train and 100 test positives) and its measured numbers on the proposal card, with nothing scored before Accept and an off switch in Settings; accept a suggested outcome after seeing its class balance per window and cost, have brain learn run gated and sized, get a rules baseline and a model on a weighted sample of the train and calibration windows judged on the full test window by PR-AUC and recall at an alert budget, then every new version scored in batch in Glue with drift watched and relearning; the Fraud check app stays as it is; proven on 962,681,221 taxi trips; no SageMaker | 21.5-25.5 (estimate) | 44b, 43c, 40b |
| 44d | Stage slots (built 2026-12-18 on dev: on PaySim fraud the `features-sql` app beat the default stage, PR-AUC 0.994 against 0.953, and became champion; `fraud-check-features` and `logistic-model` were judged and not promoted; the probe app was refused on all 9 forbidden reads, writes and the outside host; left: scoring a new version through a slot champion; specified 2026-12-17, revised after review) | replace the feature stage or the model stage of one outcome with an app through a fixed contract, under a slot role with no raw personal columns, no egress and no test labels, judged by the same gates against the default | 8-11 (estimate) | 44c (two non-shop champions: card and PaySim fraud, or PaySim fraud and the taxi tip), 14-17 |
| 45 | See your pipelines (built 2026-12-19 on dev with the drawing app; specified 2026-12-17, revised after review, amended 2026-12-18) | open a dataset's Pipeline tab and see each flow CEAP runs for it, and at most 3 flows a proposal would run (dashed, "Proposed"), left to right in plain words with its trigger, approval, last and next run, cost per run and per month, the running step, a failed step's reason and next action, and the steps waiting for you; the flows replace the Model health loop, so each piece of work shows once; an engineer view with AWS icons and console links for holders of the `administer` right; every flow read live from the schedules, rules, state machines and runs, never a drawn copy; each flow's last and typical duration, linked to the Summary for one version's steps (amended 2026-12-17); a default drawings app that draws what CEAP understood about each family and the flows in the README card style, from live state, with titles from what the data means such as "Taxi rides 2011-2016", in place of the Summary's "What it contains" card (amended 2026-12-18, revised after review) | 27-35.5 (estimate) | 40a, 41c, 43b, 44a.5, 44c, 46 with its proof; 44c and 39c are built |
| 46 | Insight a data owner can act on (specified 2026-12-18; 46a built 2026-12-18 on dev: the cube step in the ingest workflow, clean rules as data, a grain per shape, the data story on the Summary, clean rules, outliers and field starts on Quality, and "No owner set"; taxi cube of 962,681,221 rows in 516 s for about 1.26 USD; 46b built 2026-12-18 on dev: three roles per shape, a question grammar per shape over the cube, the change test with its noise band, ranking by value, confidence and actionability, grounded phrasing, and Questions CEAP asked on the Actions page; the taxi cube on Glue Flex costs about 0.50 USD; 46c built 2026-12-18 on dev: the model rung, source records with a license check, proposals only when a ranked question rises in readiness, Central Park weather, the zone lookup, the zones that touch and the for-hire trips joined on the cube, and the need check; 46d built 2026-12-18 on dev: business actions under the goal above the data requests, the ask check, the guidance program on the route executor with 15 pairs of zones that do not touch, an A/A power check and a labelled replay, models that end in an action, and the US federal holidays; the proof on six datasets is left) | open a dataset's Summary and read a short data story from full-data aggregates (volume over time, hours, places, price per unit, payment mix), with impossible values on the Quality tab and fields that start later named instead of flagged as fills; see ranked questions for your goal and role, each answered as far as the data allows (aggregate, natural experiment, model, holdout test) and labelled observed, estimated from a change or proven by test; get enrichment proposals with licenses, and business actions such as zone guidance measured against held-out zones | 39-57.5 (estimate) | 44a, 44b, 44c; the fix round before 46b; the build starts after 44d and before 45 |
| 47 | Ask CEAP in your own words (built 2026-12-19; the frozen set of 60 asks waits for the owner's reviewer) | ask a free-text question about a family in the GUI or through the MCP tool `ask_ceap`, and get how CEAP read it, a number, its strength label, the SQL and the data date; a Bedrock knowledge base on S3 Vectors holds only CEAP's understanding, never raw rows (meanings, keys, personal flags, stories, findings, questions and answers, proposals, outside sources), tagged by version and by the datasets each number came from; the model picks a typed query plan on the cube, code checks it, Athena runs the SQL under a new `athena` budget kind, and code writes every number phrase; an earlier answer with the same plan, version, cube build, clean rules and sources is reused; 180 test asks, 3 phrasings by 3 runs, give 0 confident wrong answers | 27-36 (estimate) | 41c, 43b, 44b, 46a, 46b, 46c, 45.11; the build starts after 45 |
| 49 | The written brief (specified 2026-12-19) | open a dataset's Summary and read CEAP's brief first: what it analysed, 3 things it learnt, what it built (tables in S3 Tables with sizes, landing files, models, knowledge entries, records in its state table), what runs on its own with the last and next run, the quiet-day and 14-day cost as estimates, and 3 suggested actions; every number written by code, Bedrock only links them; the domain named from a closed list ("New York city taxi trips") only when the columns have meanings and practices from a cited playbook checked against the data, each with its state; new actions ask by place and hour, and a price test that is a letter to the regulator when the owner does not set the price; the Summary stays within 475 words | 39.5-58.25 (estimate, revised after review) | 44b, 44c, 45, 46, 47, 48; fix round B merged |
| 51 | Learn from any kind of data (being built, one row per lane below; specified 2026-12-24, revised 2026-12-24 after review, [spec](../.kiro/specs/51-learn-from-any-kind-of-data/requirements.md); phase 0 passed on dev 2026-12-24: SageMaker XGBoost matches the Glue model on the same test rows, a text fine-tune beats the category rule, and batch scoring, an endpoint and the family isolation check pass, [results](proof/51-phase0.md)) | after a phase 0 that proves SageMaker on dev on today's quotas, load text columns and image and video files with a manifest (video segments too), and get models for every purpose (classify, including multi-class; event; rank; segment) that learn from them: a general rule keeps today's Glue path, unchanged, for tabular binary models that fit one job, and adds a SageMaker path beside it: XGBoost for bigger or multi-class tables, and for text, images and video tries trees on Bedrock embeddings and a fine-tuned network on SageMaker GPU; one judge step and gate per purpose against the baseline; one registry with lineage; batch scoring and endpoints per event with batch and event parity; the Models page shows every kind; proven on public text, image and video data nobody tuned for | 89-128 (estimate) | 50; fix round AX (Models page) |
| 51i | Integrator: shared files, stubs, compute limit, Glue freeze and doc link checks (built 2026-12-24 on dev; dev compute budget 150 USD) | a recipe with a SageMaker candidate runs a preflight, a candidate Map that reserves and settles each fit at the gate, and a judge step; today's Glue train runs as before; an old model version reads "not recorded" | 9-13 (estimate) | 51-0 |
| 51k | Input kinds, event time and object sets (built 2026-12-25 on dev) | load images and video with or without a manifest; text columns found as text | 8-11 (estimate) | 51i |
| 51e | Embeddings and understanding (built 2026-12-25; On dev 2026-12-25 with public NHTSA complaints (a family the lane was not tuned on): 2,000 values through InvokeModel, 60,000 through one Bedrock batch job (10 m 45 s, 0 failed), a second run of each embedded 0 new values, a 40-second clip and a 20-second span of it through async segmentation, and a planted phone and email reached Bedrock as `[phone]` and `[email]` with the rest of the text) | text, images and video embedded once by content hash, personal values masked | 7-10 (estimate) | 51i |
| 51s | SageMaker training (built 2026-12-25 on dev: 6,010,145 rows on sagemaker-xgboost 3.0-5 with Go trees parity 3.8e-9, a text fine-tune on ml.g5.xlarge, the cross-family read denied in a live job) | XGBoost and fine-tunes on SageMaker in a private network, one role per family | 14-20 (estimate) | 51i |
| 51j | Backend rule, split, judge step, multi-class gate and card (built 2026-12-25) | every candidate judged by today's gate code on the same rows | 10-14 (estimate) | 51i |
| 51v | Serving SageMaker versions (built on develop 2026-12-25; the dev proof follows the integrator wiring) | batch scoring and endpoints with batch and event parity | 10-14 (estimate) | 51s |
| 51r | Registry, health and the ModelView builder (built 2026-12-25 on dev at 6163e26a) | model packages that follow CEAP's moves, lineage both ways, embedding drift | 5-7 (estimate) | 51i |
| 51a | Customer SageMaker apps (built 2026-12-25 on dev; a training app trained beside CEAP's candidate and the judge picked it) | your own SageMaker training job or endpoint as a candidate | 6-9 (estimate) | 51i |
| 51q | Self-checks (planned) | CEAP finds a wrong backend, an unseparated winner or a missing resource | 4-6 (estimate) | 51j, 51r |
| 51w | Web pages (built 2026-12-25 on dev; the pages read the API fields as the integrator adds them, and draw real cards once lanes J and R record them) | the recipe page names the rule, split, candidates and winner; Settings shows quotas and the compute budget; Columns shows each column's kind of input; the model page draws confusion, saliency and clip frames charts | 4-6 (estimate) | 51i |
| 51p | Proofs (planned) | text, image and video proofs on public data nobody tuned for | 7-10 (estimate) | 51k, 51e, 51s, 51j, 51v, 51r, 51w |
| 51 recipe check | A recipe that saves runs (built 2026-12-25 on dev) | a recipe that saves is never refused or crashed later by a check the save could make: block versions stored on save, a data version that is not current, a missing time column or column refused on save in words, an S3 access denial in plain words, every column checked for its table and type and every required setting at any depth, and no raw job error shown, and stored recipes that cannot run named in their checks | 1 (estimate) | 51i |

Milestone 27 is built next, before 19; the specs keep their numbers.

Milestone 6 owns live runs and approval; milestone 7 adds approvers and
reject. Milestones 9 and 12 do not wait for Gate B. Importing an existing S3
prefix or a URL of any size is milestone 43; streaming ingest is not in any
milestone yet.

## 3. What each milestone proves

- **1-2:** the account setup works from a clean clone, and data lands in
  Iceberg with a profile.
- **3-4:** the LLM helps without seeing raw data, and a program is plain
  YAML that the platform validates.
- **5:** the preview shows the real size of a gap before anything runs.
  This is the first moment of value for a customer.
- **6-8:** the core claim: CEAP picks between filling and asking, respects
  budgets, and measures the result against a holdout.
- **9-13:** the design holds for new action kinds and faces without new
  core code.
- **14-18:** others can extend CEAP with apps, and a person with no
  engineering background can use it.
- **19-21:** the distributed parts are safe: no repeated side effects, no
  work bound to a request timeout, one trace across services.
- **22-25:** AI actions are grounded and measured the same way as models,
  and an agent helps operators without acting on its own.
- **26:** the scale and availability targets in doc 10 are measured.
  Done on dev 2026-12-13: results and gaps are in doc 10, section 7.
- **31:** a gap that only shows when tables are read together (a delivered
  order with no review, from a customer we can reach) is found by one
  program, and the run can be replayed on the same dataset versions.

## 4. Test plan per milestone

| # | Unit tests | Property tests | Integration or smoke |
|---|---|---|---|
| 1 | config loading, health handler | | stacks pass `cdk-nag`; `make smoke` calls `/health` with a token |
| 2 | upload URL, ingest mapping, profile stats | profile counts add up to row count | upload the fixture and read its profile |
| 3 | key and time detection, masking, prompt building | masking never leaks a PII value | LLM call replaced by a fake; one real call in smoke |
| 4 | YAML parsing, validation errors | a valid spec survives a round trip | create and fetch a program |
| 5 | gap SQL runner, eligibility, preview totals | the same day gives the same gaps | dry run on the catalog fixture |
| 6 | lookup fill, confidence, fall-through | a fill below the threshold is never written | masked accuracy on the fixture |
| 7 | chooser, arbiter, Ask executor, result capture | budgets never exceed caps | send to the SES mailbox simulator |
| 8 | holdout assignment, outcome join, readout | holdout share stays within 1 point of target | readout for both programs |
| 9 | each MCP tool maps to one API handler | | an MCP client lists tools and calls them |
| 10 | features, evaluation, promotion rule | no feature uses data after the action time | one training job on the fixture |
| 11 | Hold executor, scorer, priority rules | a held item is never released without a result | fraud program on PaySim fixture |
| 12 | Fix and Route executors, MCP client | a rerun is idempotent | rerun a failed fixture job; route to a test webhook |
| 13 | GUI components, approval flow | | GUI end to end on the dev stage |
| 14 | manifest rules, catalog, registry, app routes | a manifest survives a round trip | list and read apps on dev |
| 15 | signing, dispatch, app stack | a retried action gives one result | Ask by Slack, Route to GitHub on test accounts |
| 16 | connector trigger, lock, schedule | one connector run per dataset at a time | a fixture CSV from a URL reaches READY |
| 17 | App Store pages, enable routes, MCP tools | | install, enable and uninstall on dev |
| 18 | M3 design system, app shell, program page, setup flow, data pages | axe checks, Playwright at 1280 and 390 px | the UX review walk on dev |
| 19 | key derivation, appkit key flow, token bucket | at most one outside call per action under retries and timeouts | two calls with one key to a fake Slack give one message |
| 20 | worker, routes, DLQ handler | a message delivered twice gives one dataset version | the full UCI file through the connector |
| 21 | log handler, contract test kit, saga steps | after any failed step nothing is left | one traced live run; install and uninstall |
| 22 | chunking, retrieval, citation check, cost cap | every citation is a retrieved passage; no PII reaches a prompt | masked accuracy of grounded fills on the UCI fixture |
| 23 | sets, bootstrap, arm assignment, promotion | holdout share stays within 1 point with a challenger | scorecards for two fill methods (Gate C) |
| 24 | agent loop with a fake model, limits, proposals | no write tool except propose_change | a seeded failing run gets a proposal |
| 25 | scorer, reload, split features, drift | online and batch features are equal | one day of shadow scores |
| 26 | batches, fair share, alarms | each action has at most one result across batch retries | 10 million row run, k6 API test, four game days |
| 27 | histograms, checks SQL, rule validation, anomaly scan, fit | bucket counts add up; a proposed rule never touches another table | findings on `online_retail_full` |
| 32 | quoted line breaks in CSV, confirm with no time column | | five Olist tables READY on dev; key overlaps from Athena |
| 34 | priors, rewards, decay, exploration guard, replay weights, ask-list arms | every arm with a fact is shown within 20 sessions; a person's arm never depends on the score | replay scorecard on the simulated click model; Olist ask list ranked vs random vs holdout on replay |
| 35 | family roles, home numbers, product rollup, customer counts, action rules and ranking, start idempotency, status columns | every number is version-pinned; starting twice makes one program; a campaign without a contact column is blocked | Olist Summary, Products and Actions on dev against Athena; no-context usability review |
| 38 | label checks (a replay with 98.7% positives fails the negatives check), isotonic and Platt calibration, calibration error, Brier score, reliability table, bootstrap intervals, recipe fields | the fast top-10% count equals the plain count for any scores | Olist learn on dev saves a recipe and trust on every version; `response-propensity` stops at `FailedChecks` before SageMaker |
| 40 | step table, pin kinds and refusals, rerun, lineage, PSI and KS with null quantiles, the scoring-record reference, label delay, shadow scores, slice confirmation, ladder decisions per path and gates on unseen records, caps, roll back, memo placeholders and predictive interval, report blocks, audit write-once | equal samples give PSI 0; 52 records with no shift flag nothing; no action reads a shadow table; a memo text with a digit falls back; no route edits the audit trail | Olist March to August 2018 as 6 replayed versions plus one planted-shift version on dev; a memo and a report exported; no-context review at 1280 and 390 px |

## 5. Risks

- **The plan runs long.** Milestones 9-13 can ship one by one after Gate A;
  each is useful alone.
- **Fast building lowers quality.** The lint rules, the coverage floor and
  the per-milestone review are the guard. If a milestone ends below the bar,
  the next one does not start.
- **AI features cost per call.** Grounded Enrich and the agent have
  daily cost caps, and the preview shows their estimate before a run.
- **AWS cost during development.** Every stack scales to zero, the Budgets
  alarm is in milestone 1, and `make destroy` removes a stage.
