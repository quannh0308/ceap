# Implementation Plan: Learn from any kind of data

Effort is in focused days, estimated conservatively, with agent time and
owner time apart. **Total: 89-128 agent days and 11-15 owner hours.** It
counts no wait for review or for a quota raise. Owner time is the GPU
quota request, the stage compute limit (`limits.computeUsd`) for phase 0 and the build, reading the proposed
recipes, the Accept clicks of the proofs, and the walk of the recipe and
Models pages.

The risks that would double a part: the DLC lacks a video span decoder
and a custom image is needed (51s, 5-8 more days); Bedrock batch or async
limits force a second embedding path (51e, 3-5 more days); rolling
updates fail on GPU endpoints with quota 2 (51v, 3-4 more days).

| Lane | Part | Agent days | Owner hours |
|---|---|---|---|
| 0 | 51-0 Phase 0: prove SageMaker on dev (design "Phase 0") | 4-6 | 1 |
| I | 51i Integrator: shared files, append-only stubs, compute limit, Glue freeze check, doc link check | 9-13 | 1 |
| K | 51k Input kinds, event time, object sets with segment rows | 8-11 | 0.5 |
| E | 51e Embeddings, shared personal patterns, groups, drift | 7-10 | 0.5 |
| S | 51s SageMaker training, `deep/infer.py`, family roles, slots | 14-20 | 1 |
| J | 51j Backend rule, split, judge step, multi-class gate, card | 10-14 | 0.5 |
| V | 51v Serving SageMaker versions, shared feature step | 10-14 | 0.5 |
| R | 51r Registry sync, health, `ModelView` builder | 5-7 | 0.5 |
| A | 51a Customer SageMaker apps with per-install roles | 6-9 | 0.5 |
| Q | 51q Self-checks | 4-6 | 0.5 |
| W | 51w Web pages | 4-6 | 1 |
| P | 51p Proofs and the proof report | 7-10 | 4-6 |
| | Total | 89-128 | 11-15 |

These are estimates, not measurements.

Calendar if the lanes run at once: phase 0 first (4-6 days, plus the
owner's limit setting), then 51i (9-13 days). Then K, E, S, J, R, A and
W side by side; the longest is S at 14-20. 51v starts
when S writes its first `model.tar.gz` (about day 7 of S) and ends 4-6
days after S. Q starts after J and R. P starts after K, E, S, J, V, R and
W and takes 7-10 days. About 38-54 working days to the end of the proofs.
Heavy steps run one at a time on the host (`ceap-heavy.lock`).

## Rules for every lane

- **The Glue path is frozen.** No lane edits `brain/outcome.py`,
  `brain/generic.py`, `learn.py`, `trust/bins.py`, `trust/curves.py`,
  `blocks/{train,rank,segment,forecast}.py`, `score/`, `models/registry/`
  or `services/cmd/scorer/`. Every done check runs
  `scripts/check-glue-frozen.sh` (empty diff of those files against the
  milestone's base) and the Glue golden test (same outputs byte for byte,
  timestamps aside).
- No lane starts before phase 0's bars pass and 51i's done check passes. A lane edits only the
  files the design gives it ("Files and owners"); a shared file is the
  integrator's, and a lane that needs a change there asks the integrator.
- Nothing names a dataset, family, recipe or question. Each lane's done
  check includes a run on a family it was not tuned on.
- Every lane updates, in the same push, the README where it states what
  CEAP does, its own sections of `docs/02-hld.md` and
  `docs/13-how-ceap-learns.md`, the 51 row of
  `docs/04-implementation-plan.md` and its check box below. Each done
  check says so and that the doc link check passes.
- Cost is noted in each report and never picks an option.

## Tasks

- [ ] 51-0. Phase 0: prove SageMaker works on dev (every bar passed on dev
  on 2026-12-24, [results](../../../docs/proof/51-phase0.md); the phase 0
  stack and its two roles wait for a person to delete them)
  - Steps P0.1-P0.5 of the design: tabular XGBoost against the Glue model
    of an untuned dev family; a text fine-tune on the NHTSA complaints
    file; CPU Batch Transform; one endpoint; the isolation check. Each on
    today's quotas, with the fallbacks named there.
  - Read the spot training quotas and the exact image tags; pin digests in
    `deep/images.json`; check the fine-tune base's licence.
  - Report `docs/proof/51-phase0.md`: wall time, billable seconds and cost
    per step, AUC parity, score parity, endpoint latency, quota names,
    cleanup proof.
  - Done when: every pass bar in the design's phase 0 table holds; the
    phase 0 stack, endpoint, model and role are gone; no Glue file
    changed; docs updated. A failed bar stops the milestone with
    `question` and the numbers.
  - _Requirements: 17, 15_

- [x] 51i. Integrator: shared files and stubs (done 2026-12-25 on dev at dc375ae9: a pinned SageMaker candidate ran Preflight, the Map, reserve, the fixture task, settle and the judge step; the Glue train on another family gave the same numbers as its earlier runs)
  - Recipe feature `inputKind`, learner and backend pins with refusal;
    contracts `card.json` (AX's `ModelView` parts plus the 51 fields),
    `train.json` with `candidates[]`, `backend.json`; `contract.py`.
  - `KindSageMaker`; the Map over candidates with slot, reserve, task,
    settle, retry on `ResourceLimitExceeded`; the judge step after the
    Map. The done check uses a fake Lambda task in place of
    `createTrainingJob.sync`, plus a CDK assertion test of the real
    branch.
  - `recipe-states.ts`: the Map and judge step are a new branch taken only
    when the backend rule picks a SageMaker candidate; today's branch is
    unchanged. `scripts/check-glue-frozen.sh` and the Glue golden test.
  - Append stubs in `train.go`, `judge.go` (`candidates` branch),
    `accept.go`, `score.go` (serving path), `move.go` (post-move hook).
  - `MODEL#` fields; `LINEAGE#` and `SMSLOT#` items; app runtimes in
    `manifest.go`; the self-check hook line.
  - Compute limit: `StageComputeUSD` from `limits.computeUsd` beside
    today's `StageGlueUSD`, which is unchanged; every task kind reserves;
    no figure set means no SageMaker or Bedrock batch task.
  - `scripts/check-docs.sh` in `make check`.
  - Done when, on dev: a fixture recipe runs through the Map with a fake
    SageMaker task and the judge step, reserving and settling at the
    gate; a live tabular recipe runs today's branch with outputs equal to
    the golden test; an old `MODEL#` reads as "not
    recorded"; an `xgboost` pin on an `image` feature is refused; a run
    that would pass a planted low `computeUsd` is refused before spend;
    the doc link check fails on a planted broken link; docs updated.
  - _Requirements: 4, 5.6, 5.7, 6.1, 7.1, 9.2, 10.4, 14.4, 15_
  - Status 2026-12-26 (flow ends, at 8fe8854c, 07fccdbd and 8d39f41e): every end of a recipe flow (succeeded, failed, timed out, aborted) frees its flow slot and its SageMaker leases; a full flow-slot or SageMaker pool frees at once the holders that no longer run; an aborted or timed-out run reads "stopped" with CEAP's sentence and its end time through the API and on the recipe page; every sentence CEAP writes into a run's error carries CEAP's own mark; a truncated scores copy fails and aborts its upload, and the artifacts bucket drops incomplete uploads after 1 day. Proven live on dev (integrator report rounds 7-10).

- [x] 51k. Input kinds, event time and object sets (done 2026-12-25 on dev at 4e729841: a planted prefix of 50 images and 10 clips loaded from a listing, a manifest and segment rows; an untuned review table's message column is text, its short title and id columns tabular, its answer time the event time; the image tables have none; HEIF/HEIC decode and the image pixel cap added at 517e8c99, proven on dev at 090e8ee2 on all three load paths: 4 HEIF, 3 AVIF and 3 JPEG kept with their sizes, 11 broken skipped with reasons)
  - Kind check and `kinds.json`; magic bytes on at most 200 objects;
    under 100 values stays `tabular`; the event-time column.
  - `objects` import with manifest, segment rows or a listing; probes;
    skipped keys; duplicate row-key refusal; data version with hash and
    count.
  - Done when, on dev: a planted prefix of 50 images and 10 clips loads
    with and without a manifest, and with segment rows; a text column of
    an untuned family is `text` and a short code column `tabular`; an
    image table has no event time and a dated table has one; docs
    updated.
  - _Requirements: 1, 2, 15_

- [x] 51e. Embeddings and understanding (done 2026-12-25 on dev: 2,000 values through InvokeModel, 60,000 through Bedrock batch, reruns embed 0 new, a 40-second clip through async, a planted personal value masked; the Map step and brief wiring wait on the integrator)
  - Embed job: `InvokeModel`, batch inference, async invoke for video
    spans over 30 s; cache by content hash; cost in the ledger.
  - One personal patterns file read by Go and Python; mask and embed the
    rest; masked share recorded.
  - Pinned language detector; groups, brief facts, `embedding_share`
    drift numbers for R.
  - Done when, on dev: 60,000 values embed through batch and 2,000
    through `InvokeModel`; a second run embeds 0 new values; a 40-second
    span embeds through async; a planted personal value is masked and
    the rest embedded; Go and Python find the same values in a fixture;
    docs updated.
  - _Requirements: 3, 14.1, 14.2, 14.6, 15_

- [x] 51s. SageMaker training (done 2026-12-25 on dev: 6,010,145 rows and a 24.9M-row flow on sagemaker-xgboost 3.0-5 with Go trees parity 3.8e-9 and 1.2e-7, a text fine-tune on ml.g5.xlarge, a live cross-family denial, a quota-0 refusal, a slot wait and a stop-and-resume; image and video fine-tunes refused as not built)
  - Family role broker under a boundary; VPC endpoints; KMS grants; CDK
    assertion tests.
  - Pinned images; source bundle; cached bases with licences.
  - xgboost on the full train window with export to `trees.json`;
    finetune for text, image, video with binary, multi-class and rank
    heads; `deep/infer.py` with the calibrator, used in the job, in
    `model.tar.gz` and on the endpoint; spot and checkpoints.
  - Slot count and preflight of quotas (on-demand and spot), digests,
    roles.
  - Done when, on dev: a tabular fixture of 6,000,000 labelled rows
    trains on SageMaker and its `trees.json` scores the booster's numbers
    within 1e-5 in the Go scorer; a text fixture fine-tunes on
    `ml.g5.xlarge` and writes scores; a job of family A cannot read
    family B's prefix (live denial); a quota of 0 is refused before
    spend; two runs at once wait on one slot; a spot interruption
    resumes; docs updated.
  - Fix (2026-12-25): the window export read the compiled `brain` spec only, so an event label (repurchase, a plan
    outcome or a custom goal) failed with `KeyError: 'brain'`; a column label with no feature columns trained on the
    calendar of its time alone; and repeated entity keys wrote one `row_id` many times. The export now builds its spec
    per label kind, leaves out leakage, label-condition and one-valued features with their rule, refuses a run with no
    feature from the data before training, and writes each `row_id` once. Done when `tests/deep/test_export.py`
    passes and, on dev, a custom-goal run and a column-label run with real features reach the judge.
  - Fix (2026-12-25): an xgboost run on tlc_slice (47,305,026 examples) ran out of memory on `ml.m5.xlarge`, and the
    run showed the job's raw description. Every CPU training job is now sized from the target's rows and the columns
    the features block named (`rows x 160 + values x 32 bytes + 2 GB`, 60% of the machine's listed memory usable, `ml.m5.xlarge` up to
    `ml.r6i.32xlarge`); data no machine holds is refused before spend with its size and the limit; the job checks
    the export it reads, keeps a recorded share of train rows by `row_id` when it still does not fit, and a failed
    job reads in plain words on the candidate and the run, with a link to its own CloudWatch log stream. Done when `smsize_test.go`, `tests/deep/test_size.py`
    and `tests/blocks/test_candidate_reason.py` pass and, on dev, the tlc_slice run completes or is refused before
    start, a second large family it was not tuned on trains on its own sized machine, and a small family keeps
    `ml.m5.xlarge`.
  - Fix 2 (2026-12-25, from the independent check): the window export ran on a fixed 2 G.1X workers and 30 minutes
    and timed out on 77,072,751 rows; the memory rule had no class count (50 classes used 2.7x); a failed train step
    read as a generic error with no log link and as "Not run yet" on the web. The export is now sized from the rows
    and columns (`exportsize.go`), refused before start past 8 hours on 40 workers; the rule adds 32 bytes per row per
    class in both copies, kept equal by a Go test; a step a job stopped reads failed with its cause and its job's log
    link in the API and on the block card. Done when the tests pass and, on dev, a large family that fits completes
    after a sized export, a larger one is refused before start, and a real CEAP SageMaker job failure shows its cause
    and log link through the API and the web at 1280 and 390 px.
  - Fix 3 (2026-12-26, done on dev at d5c8d294): the planner reads the label's class count from the target's own output (2 from positives and negatives, else 50 for a labelled run) and a run with no label (segment, forecast, anomaly, changes) has no class term and no `classes` hyperparameter; proven on dev by an online_retail_full plan with `classes` 2 and a tlc_2024_01 segment plan with none.
  - Takes over phase 0's `deep/` files.
  - _Requirements: 5.3, 6, 14.5, 14.7, 15_

- [x] 51j. Backend rule, split, judge step, gates and card (done 2026-12-25 on dev at 3259b020: 8 Glue judge runs on planted image, text and multi-class exports; the renamed copy judged the same, segments of one object stayed in one window, an unseparated fine-tune lost, a metadata leak failed, small classes folded and one class left was refused, and every purpose wrote a valid card)
  - `backend.go` by purpose; `judge_step.py` for every purpose, importing
    today's gate functions read-only and re-scoring a Glue candidate with
    `score_rows`; pairwise winner rule through `judge_cells`;
    `multiclass.py`; media too-good check; role-based baseline words on
    the card; `card.json` writer (Glue versions get a card built from
    their existing outputs).
  - Done when, on dev: the rule and split give the same output for a
    fixture and its renamed copy; an untuned image table splits by hash
    and keeps segments of one object together; a multi-class fixture
    folds small classes into `other` and refuses with one class left;
    an unseparated complex winner loses; a metadata leak fails; each
    purpose's card validates; docs updated.
  - _Requirements: 4.4, 5, 6.2, 7, 10.1-10.3, 15_
  - Fix (2026-12-25): the judge step ran out of memory (exit 137) on a 4,988,384-row test window. Over 20,000,000
    cells the judge now keeps every window in Spark (`blocks/judge_big.py`); below it, small runs judge as before.
    Done when the card_history run and an untuned family with at least 2M test rows judge on dev with the driver's
    peak memory recorded, and `tests/blocks/test_judge_big.py` passes.

- [x] 51v. Serving SageMaker versions (done on dev 2026-12-26 at b3449843 after the check round: an event-label tree version on bank_orders, many orders per customer, agreed batch and event within 5.6e-17 on 200 rows, 20 customers with orders of different scores; an event naming no scored order, or an unscored one, was refused in words; the fine-tuned s51v-review-text fixture agreed within 6.9e-07; Glue tree s50r-reactive scored 0.6983158626040614 before and after; a move v1 to v2 went blue/green and a forced alarm rolled the next move back; planted serving-file and endpoint mismatches were refused; a retire through the API answered 200 and CEAP deleted the endpoint, configs, models, alarms and scaling target in 2 s; endpoint hours were reserved at the gate and settled. Check round 3 at ae788a3e: the 15-minute check deletes every recipe-tagged leftover with this stage's name prefix (a tagged resource without the prefix is left alone), keeps running past a failed step (live: ListModels denied) and repairs a stale or missing champion read copy (live: both, under a denied write); an event may name its row by the data's key columns. Not built: async endpoints for video)
  - `recipefeatures`: codes, clock, history from online feature items,
    embedding, calibrator; one branch in `lane.go` for `backend =
    sagemaker` versions; Glue tree versions keep today's path.
  - Batch Transform on CPU until a GPU quota exists; endpoints with
    version tags, blue/green or rolling by quota, rollback on alarm;
    async for video; lane refuses on a version mismatch.
  - Done when, on dev: a SageMaker tree version agrees batch and event
    within 1e-5 on 200 rows (`score` and `chance`) and a fine-tuned
    fixture within 1e-3; a Glue tree version's event score is unchanged; a move updates the endpoint and a forced alarm rolls it
    back; a planted version mismatch is refused; a retire deletes the
    endpoint; endpoint hours are reserved at the gate; docs updated.
  - _Requirements: 8, 14.4, 15_

- [x] 51r. Registry, health and the `ModelView` builder (done 2026-12-25 on dev at 6163e26a: SageMaker champion `s51r-olist-sm` model 2's package Approved and model 1's not; a console change set back by the daily check and shown on the Quality tab; a data version lists its models; a recipe model's health shows on its model page)
  - Package groups; async sync from `MOVE#`; daily revert; `LINEAGE#`
    both ways; `HEALTH#<ref>` for recipe models with `embedding_share`;
    the builder reads `card.json` first.
  - Done when, on dev: a SageMaker champion's package is `Approved` and
    the old one not; a console change is reverted and recorded; a data
    version lists its models; a recipe model's health shows on the
    Models page; docs updated.
  - _Requirements: 9, 10.4, 10.5, 15_

- [x] 51a. Customer SageMaker apps (done on dev 2026-12-25; a training app runs as a train candidate beside CEAP's own since the integrator wiring of 2026-12-25)
  - `sagemaker` train runtime with a per-install role, network isolation
    and a KMS grant; `sagemaker-endpoint` score runtime with the
    contract call, hashed keys and the holdout test; CDK assertion tests.
  - Done when, on dev: an app job without network isolation is refused;
    an app role cannot read another install's prefix; a wrong reply
    shape is refused at install; a correct endpoint app is used only
    when it passes; docs (`docs/08-app-store.md`) updated.
  - _Requirements: 11, 15_

- [ ] 51q. Self-checks
  - The checks of Requirement 12 with labels in words; the daily
    resource check; the read-only gap measure of today's tree event path.
  - Done when, on dev: each check is planted live and shows on the
    Quality tab; docs (`docs/09-reliability-and-ai.md`) updated.
  - _Requirements: 12, 15_

- [x] 51w. Web pages (done 2026-12-25 on dev at 19800e9d: Settings, Columns, recipe and model pages load at 1280 and 390 px with no console error, and the confusion, saliency and clip frames charts draw from fixture cards; the API fields they read wait on the integrator)
  - Columns tab `inputKind`; recipe page sentence for rule, split,
    candidates and winner; Settings quota lines and the compute budget
    as an owner setting; chart components `confusion`, `saliency`,
    `clip_frames` in AX's chart switch.
  - Done when, on dev: each page loads at 1280 and 390 px with no console
    error; each chart kind renders from a fixture card; docs updated.
  - _Requirements: 1.4, 4.4, 10.2, 14.8, 15_

- [x] 51 recipe check. A recipe that saves runs (done 2026-12-25 on dev: save, the recipe check and the run's start
  check share `modelrecipe.RunProblems`; every save stores its block versions; a column label with no time column or a
  block on a data version that is not current is refused on save in words; stored recipes that cannot run show why;
  an S3 access denial reads as an access problem; every column a block names is checked against the profile for
  its table and type, every required setting at any depth, and a code send on a list that names people (person,
  order or row units) is refused on save; in Go and Python a failure keeps CEAP's words and the error under them in
  separate fields, the error goes to a log once, an access denial reads as the access sentence; one guard, where
  owner words are stored and returned, turns any fragment not in CEAP's sentence catalogue into CEAP's generic
  sentence; behavioural leak tests fail every failure path the fakes reach (Go and Python) that puts a marked reply
  or error into owner words; every /recipes/{rid} route answers only inside the recipe's family list)
  - _Requirements: 15_

- [x] 51 recipe filer. CEAP proposes recipe version 1 for every understood family with no recipe, from its own
  reading, through the save checks, never live; hourly and on understood; one claim per family; Approve on the list;
  the Quality page reports a family left without (done 2026-12-25; live proof in the filer report)
  - _Requirements: 15_

- [ ] 51p. Proofs
  - Freeze thresholds, split, gates and rule in one commit first.
  - Load CFPB, EuroSAT and MEVA through the normal import; make the six
    recipes of Requirement 13.2 from the owner's words; train, Accept,
    score; text event parity.
  - Retrain one tabular family on the same data version and snapshot.
  - Report in `docs/proof/` with numbers, cost, wall time, split used,
    every candidate's result, and licence attributions.
  - Done when: each proof champion passes its gate and shows on the
    Models page; finetune passes alone in the text and image classify
    proofs; the tabular family keeps `glue` within 0.01; README and
    `docs/04-implementation-plan.md` updated.
  - _Requirements: 13, 15_
