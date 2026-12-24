# Implementation Plan: Learn from any kind of data

Effort is in focused days, estimated conservatively, with agent time
and owner time apart. **Total: 64-96 agent days and 8-12 owner hours.**
It counts no wait for review, for a quota raise or for a licence reply.
Owner time is the GPU quota request, the video licence check, reading
the proposed recipes, the Accept clicks of the proofs and the walk of
the recipe and Models pages.

The risks that would double a part: the fine-tune code needs a custom
container because a DLC lacks a library for video decoding (51s, about
5-8 more days); Bedrock batch inference limits or slowness force a
second embedding path for mid-size sets (51e, about 3-5 more days); or
blue/green endpoint updates fail on GPU instances with quota 2 and need
a stop-start update path (51v, about 3-4 more days).

| Part | Agent days | Owner hours |
|---|---|---|
| 51a Integrator: recipe feature kind and pins, contracts (card, train, backend), runner kind `sagemaker` and the state machine branch with Map over candidates, `MODEL#` fields and lineage items, app runtimes in the manifest, the self-check hook, every API route, the doc link check | 8-12 | 0.5-1 |
| 51k Input kinds and object sets: kind check, object import, manifest or listing, image and video probes, data versions with manifest hash | 7-10 | 0.5-1 |
| 51e Embeddings and understanding: embed job with InvokeModel and batch inference, guarded text, embedding tables and cache, groups with stability, brief facts, embedding drift | 7-10 | 0.5 |
| 51s SageMaker training: role, VPC endpoints, pinned images, source bundle, cached pre-trained bases, xgboost distributed with export, finetune for text, image and video, in-job scoring, spot and checkpoints, preflight | 12-18 | 1 |
| 51j Backend rule, candidates, winner rule, card writer, explanations | 6-9 | 0.5 |
| 51v Serving: Batch Transform path, embedding at score time, endpoint lifecycle Lambda, blue/green, async for video, online scorer call, parity test | 8-12 | 0.5 |
| 51r Registry sync and health: model packages, approval sync and revert, `HEALTH#` points, lineage both ways | 4-6 | 0.5 |
| 51c Code apps: `sagemaker` train runtime, `sagemaker-endpoint` score runtime, endpoint role, contract test, holdout test | 4-6 | 0.5 |
| 51q Self-checks: backend drift, dropped input, champion not ahead, complex winner not separated, daily resource and package checks | 3-5 | 0.5 |
| 51.P Proofs (text, image, video, one tabular regression) and the proof report | 5-8 | 3-5 |
| Total | 64-96 | 8-12 |

These are estimates, not measurements.

Calendar if the lanes run at once: 51a first (8-12 days). Then K, E, S,
J, R and C side by side; the longest is S at 12-18. V starts when S
writes its first `model.tar.gz` (about day 6 of S) and ends about 4-6
days after S. Q starts after J and R. 51.P starts after K, E, S, J, V
and R, and takes 5-8 days. So about 29-44 working days to the end of
the proofs. Heavy builds and deploys still run one at a time on the
host (`ceap-heavy.lock`).

## Parallel build split

- **Integrator, first:** 51a and every shared file: `api/openapi.yaml`
  with every route and the generated clients and handler stubs,
  `modelrecipe/recipe.go` and `check.go` (feature kind, learner and
  backend pins), `modelrecipe/contracts/*.json`,
  `jobs/src/ceap_jobs/blocks/contract.py`, `modelrecipe/runner/runner.go`,
  `infra/lib/recipe-states.ts`, `services/cmd/blockrun/dispatch.go`,
  `modelrecipe/store.go` (`MODEL#` fields), `platform/app/manifest.go`,
  the one-line hook in `platform/api/selfcheck_issues.go`, and
  `infra/lib/lake-tables.ts`. Lanes fill handler bodies in their own
  files and never edit these. No lane starts before 51a's done check
  passes.
- **Lane K (kinds and objects):** 51k.
- **Lane E (embeddings):** 51e. Reads 51k's kinds through the profile
  contract; uses a fixture profile until 51k lands.
- **Lane S (SageMaker training):** 51s.
- **Lane J (rule, judge, card):** 51j. Owns `blocks/train.py` changes.
- **Lane V (serving):** 51v, after S's first artifact.
- **Lane R (registry):** 51r.
- **Lane A (apps):** 51c.
- **Lane Q (self-checks):** 51q, after J and R.
- **Proof:** 51.P, after K, E, S, J, V and R. The proofs use no code
  app, so A does not hold them.

Every lane updates the docs it changes in the same push (Requirement
15): the README where it says what CEAP learns from, its own section
of `docs/13-how-ceap-learns.md` and `docs/02-hld.md`, the milestone 51
row of `docs/04-implementation-plan.md`, and its check box below. Two
lanes that touch one doc edit only their own sections and rebase on
`origin/develop` before each push.

## Tasks

- [ ] 51a. Integrator: shared files and stubs
  - Recipe: each feature names `column` and `kind`; optional `learner`
    and `backend` pins; save refuses a pin the kinds cannot support,
    with the field and reason.
  - Contracts: `card.json` (Requirement 10.1), `train.json` with
    `candidates[]`, `backend.json` (design, "The backend rule").
  - Runner: `KindSageMaker`; `recipe-states.ts` branch with gate,
    `createTrainingJob.sync`, `Collect`; a Map state over candidates
    with at most 2 SageMaker jobs at once.
  - `MODEL#` fields (design, "Registry, lineage and the card") with
    old items read as "not recorded"; `LINEAGE#` and `HEALTH#` items.
  - Manifest runtimes `sagemaker` and `sagemaker-endpoint`.
  - `scripts/check-docs.sh` in `make check`: fails on a relative link to
    a missing file in `README.md`, `docs/` or `.kiro/specs/`.
  - Docs: `docs/13-how-ceap-learns.md` names the four learners and two
    backends as "milestone 51, in build"; README docs map links spec 51.
  - Done when, on dev: a fixture recipe with a stub `sagemaker` block
    runs end to end through the new branch, reserves and settles at the
    gate, and its stub output passes the contract; an old `MODEL#` item
    reads with every new field "not recorded"; a pin `xgboost` on an
    `image` feature is refused with its reason; the doc link check
    fails on a planted broken link and passes after; docs updated.
  - _Requirements: 4, 5.6, 6.1, 9.2, 10.3, 15_

- [ ] 51k. Input kinds and object sets
  - Kind check per column with thresholds in `kinds.json`; magic-byte
    sample of at most 200 objects; fewer than 100 values stays
    `tabular` with the reason.
  - `objects` import: prefix plus manifest, or a listing with
    `folder_1..n`; Iceberg table with probe columns; skipped keys on
    the load card; duplicate key refusal; data version with
    `manifestSha256` and `objectCount`.
  - Video probe as a SageMaker Processing job (CPU) with FFmpeg.
  - Docs: `docs/12-real-data.md` and `docs/13-how-ceap-learns.md` say
    how to load an object set; `docs/02-hld.md` gets the object path.
  - Done when, on dev: a planted prefix of 50 images and 10 clips loads
    with and without a manifest; the profile tags a review-like text
    column of a family it was not tuned on as `text` and a short code
    column as `tabular`; a duplicate key is refused with its key; an
    unreadable object is skipped and listed; docs updated.
  - _Requirements: 1, 2, 15_

- [ ] 51e. Embeddings and understanding
  - Embed job: guard first, `InvokeModel` under 50,000 values, batch
    inference at or above; tables keyed by content hash; model id as a
    stage setting; cost in the ledger.
  - Groups with k from 2 to 8, two-seed stability, names from Bedrock;
    brief facts written by code; embedding drift in the monitor.
  - Leak flag at sample AUC 0.99 or more.
  - Docs: `docs/13-how-ceap-learns.md` "Embedding" and "Groups";
    `docs/09-reliability-and-ai.md` on what Bedrock writes.
  - Done when, on dev: a 60,000-value text column embeds through batch
    inference and a 2,000-value one through `InvokeModel`, and a second
    run embeds 0 new values; a planted personal value is skipped and
    counted; the brief names groups only when stable; docs updated.
  - _Requirements: 3, 14.1, 14.2, 15_

- [ ] 51s. SageMaker training
  - Role `ceap-<stage>-sagemaker-<region>`, VPC endpoints, denies on
    landing, the personal store and other recipes' prefixes.
  - Pinned DLC and built-in XGBoost digests; source bundle from
    `jobs/src/ceap_jobs/deep/`; pre-trained bases cached at deploy with
    their licences recorded.
  - xgboost on SageMaker with the 8-setting tuning job and export to
    `trees.json` that `learn.load_predictor` and the Go scorer read.
  - finetune for text, image and video: encoder plus numeric head,
    early stop on calibration loss, scores for calibration and test
    in the job, spot with checkpoints, stop at twice the estimate.
  - Preflight of quota, image digest and role before the gate.
  - Docs: `docs/02-hld.md` SageMaker path; `docs/07-install-on-aws.md`
    quotas to ask for; `docs/13-how-ceap-learns.md` learners.
  - Done when, on dev: a tabular fixture of 6,000,000 sampled rows
    trains on SageMaker and its `trees.json` scores the same as the
    booster within 1e-5 in the Go scorer; a text fixture fine-tunes on
    `ml.g5.xlarge` and writes scores per row; a run with a quota of 0
    is refused before any spend with the quota named; a spot
    interruption resumes from a checkpoint; docs updated.
  - _Requirements: 5.3, 5.7, 6, 14.5, 15_

- [ ] 51j. Backend rule, candidates, judge and card
  - `backend.go` as the design's rule; output with inputs, candidates
    and why; refused pins.
  - Candidates run through the Map state; each judged by
    `judge_cells`; the winner rule with paired bootstrap and the order
    `xgboost`, `embed_xgboost`, `finetune`.
  - `card.json` for every kind, with `evaluation.chart`, explanations
    per kind, masked examples, gate, candidates, lineage and cost.
  - Recipe page sentence for the backend and the winner.
  - Docs: `docs/13-how-ceap-learns.md` "Backend rule" and "Winner";
    README line on what CEAP learns from.
  - Done when, on dev: the rule gives the same output for a fixture
    and its renamed copy; a fixture where the complex candidate's gap
    is not separated keeps the simpler one; each kind's card validates
    against the schema; a no-pass run keeps the champion and the page
    names each failed check; docs updated.
  - _Requirements: 4.4, 5, 7, 10.1, 15_

- [ ] 51v. Serving
  - Score block picks the path from `artifacts`; embedding at score
    time with the version's `embedding.json`; Batch Transform for
    `model.tar.gz`.
  - `services/cmd/endpoints`: create, blue/green update with rollback
    on alarm, delete on retire, pause or lane removal; autoscaling 1 to
    4; alarms on errors, latency p99 and model latency.
  - Async inference with an SNS topic for video.
  - Online scorer calls the endpoint and keeps dedup, opt-out and
    arbiter.
  - Docs: `docs/02-hld.md` serving; `docs/10-scale-and-availability.md`
    endpoint scaling.
  - Done when, on dev: a fine-tuned fixture scores in batch and per
    event within 1e-3 on 200 rows; a pointer move updates the endpoint
    and a forced alarm rolls it back; a retire deletes the endpoint; a
    video event returns through async; docs updated.
  - _Requirements: 8, 15_

- [ ] 51r. Registry sync and health
  - Package group per recipe; register on accept; approval from moves;
    daily drift check and revert.
  - `LINEAGE#` both ways; `HEALTH#` points from the monitor.
  - Docs: `docs/13-how-ceap-learns.md` "Model registry" and "Lineage".
  - Done when, on dev: a SageMaker-served champion's package is
    `Approved` and the old one is not; a console approval change is
    reverted on the next check and recorded; a data version lists its
    model versions; docs updated.
  - _Requirements: 9, 10.2, 15_

- [ ] 51c. Code apps
  - `sagemaker` train runtime; `sagemaker-endpoint` score runtime with
    the endpoint role and an install-time contract call; hashed keys
    only; holdout test in the experiment flow.
  - Docs: `docs/08-app-store.md` on both runtimes.
  - Done when, on dev: an endpoint app with a wrong reply shape is
    refused at install; a correct one runs in the experiment flow and
    is used only when it passes; its calls carry no raw personal value;
    docs updated.
  - _Requirements: 11, 15_

- [ ] 51q. Self-checks
  - The six checks of the design with labels in words; daily resource
    check on EventBridge Scheduler.
  - Docs: `docs/09-reliability-and-ai.md` lists the checks.
  - Done when, on dev: each check is planted live (a wrong backend, a
    dropped text input, a champion that loses to the baseline, an
    unseparated complex winner, a missing quota, a changed package
    status) and each shows its issue on the Quality tab; docs updated.
  - _Requirements: 12, 15_

- [ ] 51.P. Proofs and docs
  - Freeze the kind thresholds and the rule settings in one commit
    before any load.
  - Confirm the video licence; if it does not allow this use, stop with
    `question` and a fallback dataset with its licence.
  - Load the three families through the normal import; make each
    recipe from the owner's words; train all candidates; Accept;
    score in batch; one family per event with the parity test.
  - Train one tabular family again: backend stays `glue`, numbers
    within 0.01 of its last run.
  - Proof report in `docs/proof/` with numbers, cost and wall time per
    run; README and `docs/04-implementation-plan.md` updated.
  - Done when: each proof family's champion passes its gate, its card
    shows on the Models page, and the report holds every number with
    its source; docs updated.
  - _Requirements: 13, 15_
