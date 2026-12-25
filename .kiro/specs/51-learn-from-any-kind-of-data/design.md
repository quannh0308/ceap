# Design: Learn from any kind of data

## Overview

CEAP gets a SageMaker path beside today's Glue path, for every purpose
and every input kind. The model recipe of spec 50 stays the one object a
person reads. A general rule picks the candidates from the data.

**The Glue path stays exactly as it is** (owner, 2026-12-24 20:25Z).
`brain/outcome.py`, `brain/generic.py`, `learn.py`, `trust/bins.py`, the
Glue train and score jobs, `trees.json`, the Go scorer and today's tree
scoring in the recipe events lane do not change. A recipe whose features
are all tabular, whose label is binary and whose rows fit one Glue driver
runs today's flow, block for block. Everything else is new files, plus
append-only hooks in shared files that leave today's flow as it is.

```mermaid
flowchart LR
  P[Profile<br/>inputKind, event time] --> R[Backend rule]
  R -->|tabular, binary, fits| G[Today's Glue flow<br/>unchanged]
  R -->|anything else| PF[Preflight<br/>quota, role, budget]
  PF --> X[Window export<br/>Glue, new entry]
  X --> M[Candidate Map<br/>SageMaker jobs,<br/>today's Glue learn<br/>for a tabular-only candidate]
  M --> J[Judge step<br/>Glue, new entry,<br/>today's gate code read-only]
  J --> A[Accept<br/>MODEL#, card.json]
  A --> L[LIVE]
  L -.async.-> PK[Package and<br/>endpoint sync]
```

Phase 0 (below) proves the SageMaker path on dev on today's quotas
before any build lane starts.

Cost is noted in every table and never decides (owner, 2026-12-24).

## What revision 2 changed

Revision 2 folds the review of revision 1 (22 findings), the conductor's
10 decisions and the owner's scope change of 20:25Z: the Glue path is
untouched; every purpose is covered; a general split and a multi-class
gate live on the SageMaker path; the video proof moved to MEVA; a new
judge step reads SageMaker scores with today's gate code; a shared
feature step serves SageMaker versions per event; AX's `ModelView` is
the page contract; one role per family and per app install; an
all-compute limit beside today's Glue limit; `HEALTH#` extended; one
owner per file; and phase 0 first.

## What CEAP has today, and what milestone 51 adds beside it

| Part | Today (file), unchanged | Milestone 51 adds (new files) |
|---|---|---|
| Windows | `outcome.find_cuts` (time) | `deep/split.py` (lane J): `time` or `hash`, SageMaker path only |
| Fit and judge | `outcome.learn` | SageMaker jobs fit; `blocks/judge_step.py` judges with today's functions imported read-only |
| Gate | `bins.judge_cells`, `decide`; rank and segment bars | `trust/multiclass.py`; pairwise cells through `judge_cells` |
| Curves | AX's `trust/curves.py` | reused read-only |
| Baseline words | `card_rule` | role-based words shown on the card only |
| Features | `generic.py` `r_ c_ t_ h_`, cap 200 | `e_` features exist only in SageMaker inputs |
| Versions | `MODEL#`, `LIVE`, `move.go` | fields appended; post-move hook for sync |
| Event lane | `recipeevents/lane.go` for tree versions | a branch for `backend = sagemaker` versions to `recipefeatures` |
| Health | `HEALTH#<ref>` / `T#<dataVersion>` | same key; `embedding_share` drift item |
| Budget | `StageGlueUSD` from `limits.dataJobsUsd` | `StageComputeUSD` from `limits.computeUsd` beside it |
| Models page | AX's `ModelView` | the contract; `card.json` stores its parts |

## Designs compared

Rows are the same for every option: what it can learn, quality, effort in
agent days (estimates), ops burden, cost (noted only).

### Choice 1: the layer

| | A. SageMaker path beside an untouched Glue path, picked by a rule (preferred) | B. Move every model to SageMaker | C. Glue only with Bedrock embeddings | D. Bedrock prompts only |
|---|---|---|---|---|
| Learns | every kind and purpose, any size | same as A | media only through frozen embeddings; needs Glue changes | zero-shot labels, no weights |
| Quality | proven Glue numbers kept; new path judged by the same gate code | risks today's Glue parity | weak on fine visual or motion labels | uncalibrated |
| Effort | 89-128 (tasks.md) | 105-150 | 25-35 | 12-18 |
| Ops | two backends, one rule, gate code, page | rewrites proven paths | lowest | prompt drift |
| Cost (noted) | SageMaker hours only when used | instance minimums on small tables | lowest | tokens per score |
| Verdict | **Preferred** | Not now | Breaks the owner's Glue rule | Not a learner |

### Choice 2: learners for text, images and video

| | A. Judge embed_xgboost and finetune, plus tabular-only (preferred) | B. Embeddings + XGBoost only | C. Fine-tune only | D. Customer app only |
|---|---|---|---|---|
| Learns | any label, with other columns | labels near general meaning | any label | the customer's model |
| Quality | the gate keeps the better; media must beat the table alone | misses domain detail | overfits small sets | judged by holdout |
| Effort | inside lanes E, S, J | 8-11 | 14-20 | 6-9 |
| Ops | Bedrock plus SageMaker GPU | Bedrock plus CPU training | GPU | customer's |
| Cost (noted) | both | per token or image | GPU hours | customer's |
| Verdict | **Preferred** | Candidate | Candidate | Allowed beside A |

### Choice 3: the multi-class gate

| | A. One-vs-rest macro AUC gap and log-loss skill bounds, top-label calibration (preferred) | B. Binary gate per class, all must pass | C. Accuracy gap only |
|---|---|---|---|
| Quality | judges ranking and probabilities, like the binary gate | one weak class fails the model | ignores calibration |
| Effort | 3-4 | 2-3 | 1 |
| Verdict | **Preferred** | Too strict on rare classes | Too weak |

### Choice 4: the split for data with no event time (SageMaker path)

| | A. Time when an event-time column exists, else seeded hash on the group key (preferred) | B. Always hash | C. Refuse data with no time |
|---|---|---|---|
| Quality | same time split as Glue when time exists; segments of one object stay together | loses time leak safety | images cannot train |
| Effort | 2-3 | 1 | 0 |
| Verdict | **Preferred** | Leak risk | Fails the platform rule |

### Choice 5: SageMaker roles

| | A. One role per family, made by CEAP under a permissions boundary (preferred) | B. One role per stage | C. One role per run |
|---|---|---|---|
| Quality | a job reads only its family's data | any job reads every family | tightest, IAM delay per run |
| Effort | 3-4 | 1 | 4-5 |
| Verdict | **Preferred** | Fails isolation | Not now |

Registry, event serving and big tables keep revision 1's verdicts: CEAP
`MODEL#` is the truth with model packages mirrored; real-time endpoints
with async for video; SageMaker XGBoost on the full train window,
exported to `trees.json`.

## The SageMaker path in full

### Jobs

Images are AWS-published. Each one is pinned by digest in
`deep/images.json`; phase 0 picks each tag and records its digest.
Registries in us-east-1: `683313688378` (SageMaker XGBoost and
scikit-learn) and `763104351884` (Deep Learning Containers).

| Step | API | Image | Instance (default, then fallback) | Quota it needs | Reads | Writes |
|---|---|---|---|---|---|---|
| Window export | `glue:startJobRun.sync` | recipe job, new entry `deep/export.py` | `G.1X`, 2 workers | Glue | the target block's Iceberg feature table (written by today's code), joined on the entity key to the text and object columns of the source table, which today's feature code drops | `sagemaker/<familyId>/<runId>/target/window=<w>/*.parquet` (w is train, calibration or test), `manifest.json` |
| Embeddings | Bedrock `InvokeModel`, batch, async | none | none | Bedrock model access | export output | `e_` columns beside the export |
| xgboost (tabular, multi-class, `embed_xgboost`) | `createTrainingJob.sync`; 8 settings as a tuning job | `sagemaker-xgboost` 1.7-1, code as a CDK asset zip in a `code` channel started by `ContainerEntrypoint` (no script mode, as phase 0 ran it), entry `deep/xgb.py` | smallest of `ml.m5.xlarge` to `ml.r6i.32xlarge` that holds the measured rows and columns | training `ml.m5.*` (15 for xlarge) | export | `models/<recipeId>/<version>/trees.json`, scores |
| finetune | `createTrainingJob.sync` | `pytorch-training` GPU DLC, same code channel, entry `deep/text.py` (phase 0) and its image and video heads | text, image `ml.g5.xlarge` then `ml.g4dn.xlarge`; video `ml.g5.2xlarge` | GPU training, 1 per type | export plus objects in place | `model.tar.gz`, scores, checkpoints |
| embed_kmeans | `createTrainingJob.sync` | `sagemaker-scikit-learn` 1.2-1 CPU, entry `deep/segments.py` | `ml.m5.xlarge` | training `ml.m5.xlarge` | export | groups, ARI numbers |
| Judge step | `glue:startJobRun.sync` | recipe job, new entry `blocks/judge_step.py` | `G.1X`, 2 workers | Glue | scores, export test window, Glue candidate's `trees.json` | train output with every candidate |
| Batch scoring of networks | `createTransformJob` | `pytorch-inference` CPU DLC (GPU after the raise), `deep/infer.py` | `ml.m5.xlarge`; `ml.g4dn.xlarge` after the raise | transform `ml.m5.xlarge` 4; GPU transform 0 today | score input JSONL | today's score table shape |
| Batch scoring of SageMaker trees | today's score job | unchanged | unchanged | Glue | `trees.json` | unchanged |
| Endpoint | `CreateModel`, `CreateEndpointConfig`, `CreateEndpoint` | `pytorch-inference` GPU DLC, `deep/infer.py` | `ml.g5.xlarge`, then `ml.m5.xlarge` | endpoints `ml.g5.xlarge` 1-2, `ml.m5.xlarge` 30 | `model.tar.gz` | scores per call |
| Async (video) | endpoint with `AsyncInferenceConfig` | as endpoint | as endpoint | as endpoint | request in S3 | `sagemaker/<familyId>/async/`, SNS |
| Video probe | `createProcessingJob` | `pytorch-training` CPU DLC with FFmpeg (checked in phase 0; else a pinned static `ffprobe` in the bundle) | `ml.m5.xlarge` | CPU processing | objects | probe columns |

Every training job: `VpcConfig` with private subnets, `EnableNetworkIsolation`
false for CEAP's own code (it writes scores to S3 through the gateway) and
true for apps, `StoppingCondition.MaxRuntimeInSeconds` at twice the
estimate, managed spot with `CheckpointS3Uri` when the spot quota is above
0, and tags `ceap:stage`, `ceap:family`, `ceap:recipe`, `ceap:run`.

### Data flow and how scores come back

```mermaid
flowchart LR
  F[Iceberg feature<br/>or object table] --> X[Export, Glue]
  X --> T[target/ train,<br/>calibration, test]
  T --> J1[Training job]
  O[Objects in place] --> J1
  J1 --> SC[scores/ calibration,<br/>test, row_id, raw]
  J1 --> MD[models/recipe/version/]
  SC --> JS[Judge step, Glue]
  T --> JS
  JS --> TO[train output<br/>measured per candidate]
```

- Every exported row has a `row_id` (SHA-256 of the entity key, label time
  and span). A job writes `scores/{calibration,test}.parquet` with
  `row_id` and one raw score per class. An app job with network isolation
  writes the same files to `/opt/ml/output/data`; the judge reads them from
  `output.tar.gz`.
- The judge step joins scores to the exported test window on `row_id`. A
  missing or extra row, or a score that is not a finite number, fails the
  candidate with the counts ("scored 39,812 of 40,000 test rows").

### How the gate judges them

- Per candidate: `fit_isotonic` on the calibration scores (per class for
  multi-class), the rule from `build_rule` on the exported train window,
  `apply_rule` on the test window, `build_cells`, then `judge_cells` and
  `decide` (binary), `trust/multiclass.py` (multi-class), today's rank
  measures and bar (`gainAtBudget` at least 0.02, calibration error at most
  0.05), or ARI at least 0.8 (segment). All imported from today's modules,
  which do not change.
- A tabular-only candidate that fits Glue is today's `learn` run as is;
  the judge re-scores its test window with today's `score_rows` from its
  `trees.json` and calibrator, so every candidate is compared on the same
  rows.
- Pairwise winner: `build_cells` with candidate A as the model and B as the
  rule, then `judge_cells`; the complex one wins only with the main gap's
  lower bound above 0. Order: `xgboost`, `embed_xgboost`, `finetune`;
  tabular k-means, `embed_kmeans` (20 split seeds for the ARI gap).
- Too-good for media: a metadata-only XGBoost on the object's own columns;
  at or above `LEAK_AUC` the candidate fails as a leak.
- The judge writes `measured` with `kind: "candidates"`; `judge.go` gains a
  branch for that kind and keeps its other branches as they are.

### IAM roles

| Role | Who uses it | Can do | Cannot do |
|---|---|---|---|
| `ceap-<stage>-sm-boundary` (permissions boundary) | every family and app role | the most any SageMaker role may do: read lake and owner object prefixes, write `sagemaker/` and `models/`, pull ECR, write logs and metrics, KMS decrypt through grants | IAM, other buckets, internet |
| `ceap-<stage>-sm-broker` (Lambda) | creates and updates family roles | `iam:CreateRole`, `PutRolePolicy`, `DeleteRole` only on `role/ceap/<stage>/sm/*` with `iam:PermissionsBoundary` set to the boundary; KMS `CreateGrant` for those roles | any other IAM path; pass a role |
| `/ceap/<stage>/sm/<familyId>` | jobs of one family | read `sagemaker/<familyId>/*` and the family's object prefixes; write `sagemaker/<familyId>/*` and `models/<recipeId>/*` of the family's recipes | another family's data |
| `/ceap/<stage>/app/<installId>` | one app install's jobs | read and write that install's run prefixes only, through channels | everything else; network (isolation) |
| Recipe state machine role (changed) | starts jobs | `sagemaker:CreateTrainingJob`, `Describe*`, `Stop*` on `ceap-<stage>-*`; `iam:PassRole` on `role/ceap/<stage>/sm/*` and `app/*` with `iam:PassedToService` `sagemaker.amazonaws.com` | other jobs, other roles |
| `ceap-<stage>-endpoints` (Lambda) | endpoint lifecycle | create, update, delete `endpoint/ceap-<stage>-*`; PassRole as above; Application Auto Scaling | other endpoints |
| Recipe events lane (changed) | per-event calls | `sagemaker:InvokeEndpoint` on `endpoint/ceap-<stage>-*` | anything else |
| `ceap-<stage>-bedrock-batch` | Bedrock batch jobs | read and write `embed/` | other prefixes |

Family roles trust `sagemaker.amazonaws.com` with `aws:SourceAccount`. The
broker reconciles each family's role when a recipe or object prefix is
added and once a day. CDK assertion tests check the boundary, the broker's
path and boundary conditions, and PassRole's service condition.

### Serving and registry

- SageMaker tree versions: `trees.json`, served by today's jobs and Go
  scorer, unchanged.
- Networks and `embed_xgboost`: Batch Transform on CPU `ml.m5.xlarge`
  until a GPU transform quota exists; one `deep/infer.py` (with the
  calibrator) runs in the training job, in `model.tar.gz` and on the
  endpoint, so the three paths share code.
- Per event: `recipeevents/lane.go` gains one branch. For a `sagemaker`
  version it calls `services/internal/models/recipefeatures/` (codes,
  clock, history from online feature items, embedding, calibrator), then
  Go trees for a SageMaker tree version or the endpoint for a network.
  Glue tree versions keep today's code path.
- Endpoints sync from `MOVE#` after the move, tagged with the version. With
  endpoint quota 1-2 the update is rolling, blue/green only when the quota
  holds a copy; alarms on errors, latency p99 and model latency roll back.
  The lane refuses when the tag differs from `LIVE`.
- Model packages in `ceap-<stage>-<recipeId>` sync from `MOVE#`
  asynchronously; a daily check reverts drift.

### Failure modes

| Failure | What CEAP does | What the person sees |
|---|---|---|
| Quota 0 or too low | preflight refuses before spend | "GPU training quota for ml.g5.xlarge is 0; ask for 1" on the recipe and Settings |
| `ResourceLimitExceeded` at start | the Map retries at 30 s, 2 min, 8 min, then fails the candidate | the candidate failed to start, others judged |
| Slot taken | waits on `SMSLOT#` up to 30 min, then fails the candidate | "waited for a SageMaker slot" |
| Spot interruption | SageMaker resumes from the checkpoint | the run's spot interruptions on the card |
| Over `MaxRuntimeInSeconds` | the job stops; the candidate fails | "stopped at twice its estimate" |
| Image pull or digest missing | preflight checks the digest; a pull error fails the candidate | the image named |
| `AccessDenied` on S3 or KMS | the candidate fails; a self-check records it | the role and prefix named |
| Missing rows or non-finite scores | the judge fails the candidate | the counts |
| No candidate passes | the champion stays | each failed check in words |
| Endpoint update fails | rollback; `LIVE` keeps the new version, the lane refuses until the tag matches; self-check after 30 min | "the endpoint still serves version N" |
| Budget would pass | preflight refuses | the limit and what is left |
| Bedrock throttling | backoff, then batch inference | wall time only |

### Cost lines (noted, not deciding)

Recorded per run from billable seconds and the price list read at build:
training instance hours (spot savings shown), tuning jobs, Batch Transform
hours, endpoint hours per day while it exists, processing hours, Bedrock
tokens, images and video seconds, Glue export and judge DPU hours, S3
storage of exports and checkpoints, CloudWatch logs, and the interface VPC
endpoints, which bill per hour per zone whether or not a job runs (eight
endpoints in two zones; about 0.01 USD an hour each, an estimate).

## Phase 0: prove SageMaker works on dev

**Status: passed on dev on 2026-12-24**, every bar below, results in
[docs/proof/51-phase0.md](../../../docs/proof/51-phase0.md). Two findings
change the lanes: CPU Batch Transform of the text model ran at about 8
rows a second per `ml.m5.xlarge`, and phase 0 jobs ran without
`VpcConfig`, reaching Hugging Face, NHTSA and PyPI over the internet.

Phase 0 runs before 51i. It changes no Glue code and no Lambda scorer
behaviour. Its code is new files under `jobs/src/ceap_jobs/deep/`, which
lane S keeps; its stack is a separate CDK stack `ceap-<stage>-sm-phase0`
with one temporary family role under the boundary, removed at the end. It
fits today's quotas.

Data no phase 0 code is tuned on: one existing dev tabular family with a
passed Glue classify model, chosen by the phase 0 worker and named only in
the report; and for text, the NHTSA vehicle complaints file (a US
government work; field names, row count and licence checked at load), with
its narrative column and its crash flag as the label. Neither is a 51p
proof family.

| Step | What runs | Quota | Fallback | Pass bar |
|---|---|---|---|---|
| P0.1 tabular XGBoost | export of the Glue model's own windows (same cuts and feature names from its run output), then `sagemaker-xgboost` on `ml.m5.xlarge`, full train window, scoring calibration and test in the job | training `ml.m5.xlarge` (15) | none needed | test AUC within 0.01 of the Glue model's on the same test rows; `trees.json` read by today's Go registry code in a test gives the booster's scores within 1e-5 on 1,000 rows; every test row scored |
| P0.2 text fine-tune | `pytorch-training` GPU DLC, a pinned base of about 100M parameters with a commercial licence, cached in the artifacts bucket; time split on the complaint date; scoring in the job; judged by today's `judge_cells` in the new judge entry | GPU training `ml.g5.xlarge` (1) | `ml.g4dn.xlarge` (1) | completes under 3 hours; every test row scored; the judge runs and its AUC gap lower bound over the category rule is above 0 |
| P0.3 batch scoring | CPU Batch Transform of 20,000 new rows with `deep/infer.py` | transform `ml.m5.xlarge` (4) | scoring inside a training job in `score` mode (GPU or CPU training quota) | scores of 1,000 rows shared with the job within 1e-3 of the in-job scores; today's score table shape |
| P0.4 endpoint | real-time endpoint with the P0.2 model; 200 calls | endpoints `ml.g5.xlarge` (1-2) | `ml.m5.xlarge` (30) | scores within 1e-3 of in-job scores; latency p50 and p99 recorded, p99 under 1 s on GPU; endpoint, config and model deleted and `DescribeEndpoint` returns not found |
| P0.5 isolation | `iam simulate-principal-policy` for the temporary family role on another family's prefix, and a live read from a 1-minute job | none | none | denied in both |

Phase 0 measures and reports: wall time and billable seconds per job,
cost per job from the price list, AUC parity with Glue, score parity of
trees, transform and endpoint, endpoint latency and cold start, spot
quota and interruptions, the exact quota names used, the image digests,
and the cleanup proof. Report: `docs/proof/51-phase0.md`.

Estimated cost (list prices to read at run time; estimates): P0.1 under
0.5 USD (about 0.5 hour of `ml.m5.xlarge` plus a Glue export); P0.2 2-5 USD
(2-3 hours of `ml.g5.xlarge` on demand, less on spot); P0.3 about 0.3 USD;
P0.4 1-2 USD (about 1 hour of `ml.g5.xlarge`); judge, logs and S3 under
1 USD. **About 5-9 USD, up to 15 USD with one rerun of each step.** Dev has
spent 43.62 USD this month against its 20 USD alert budget, so phase 0 runs
only after the owner sets the dev compute limit.

## Input kinds, object sets and embeddings

As revision 1, with these folds:

- Lane K: `profile/kinds.py`, `kinds.json`, the event-time column
  (Requirement 1.6: the profile counts days over labelled rows when it is
  given the label column, and over all non-empty rows, said in words, when no
  label is set yet; lane J's split counts them again on labelled rows) and segment rows (Requirement 2.2). An object is kept only when the
  whole file is present and readable: its kind's facts are read (width and
  height of an image; length, frame rate, width and height of a clip) and its
  body checks out against what its header declares (end markers, checksums,
  sizes, offsets inside the file) and decodes (every image in full with Pillow,
  HEIF/HEIC through pillow-heif, an image over `wholeImagePixels` refused before any decoder, a
  JPEG also with FFmpeg's strict mjpeg decoder; a clip's first 8 frames and 3
  spread frames with PyAV); otherwise it is skipped with the reason. Bytes
  that every decoder reads as a valid picture can be kept (raw BMP or TIFF
  pixels, random WebP VP8 data, valid-code changes inside JPEG scan data,
  random bytes inside HEIF tile data). `profile/job.py`
  gets an append-only call; it is the profile job, not Glue training.
- Lane E: video spans of at most 30 seconds go to `InvokeModel` on the
  multimodal model, longer ones to `StartAsyncInvoke` with segmentation,
  averaged (Nova embeddings user guide, read 2026-12-24). One patterns file
  `ingest/personal/patterns.json` is read by `ingest/personal/text.go` and
  `personal/detect.py`; a matched value is masked and the rest embedded.
  Language detection: `lingua-language-detector` (Apache-2.0), pinned.

## The backend rule

Lane J owns `modelrecipe/backend.go`.

```text
rows   = labelled rows in train + calibration, before any sampling
bytes  = rows x (tabular columns + embedding dims) x 8
glueFit = rows <= 5,000,000 and bytes <= 2 GB

if pinned: check the pin, refuse with reason
if kinds == {tabular} and label binary and glueFit: today's Glue flow
if kinds == {tabular}: [xgboost/sagemaker]
else by purpose:
  classify, event, rank: [xgboost on tabular only: glue if glueFit else sagemaker]
                         + [embed_xgboost/sagemaker] + [finetune/sagemaker GPU]
  segment:   [today's k-means on tabular only] + [embed_kmeans/sagemaker]
  forecast:  [embed_xgboost/sagemaker]   (image, video refused)
```

## Registry, health and the card

Lane R. `MODEL#` fields as Requirement 9.2. `card.json` = AX's `ModelView`
parts plus the 51 fields (Requirement 10.1); chart kinds `confusion`,
`saliency`, `clip_frames` join AX's list. The `ModelView` builder reads the
card first and AX's recorded outputs second. Glue versions get a card too,
built by reading their existing outputs; nothing in the Glue jobs writes
it. Health: the existing `HEALTH#<ref>` record, with `embedding_share`
items in `Drift.Features`.

## Budget gate

Integrator. `org.Limiter` gains `StageComputeUSD`, read from
`CEAP_COMPUTE_USD`, from the stage config `limits.computeUsd`. Every task
reserves its estimate against it; Glue tasks also keep today's
`StageGlueUSD` check, unchanged. The endpoints Lambda reserves each
endpoint's next-day hours at 00:00 UTC and settles. Preflight refuses a
run that would pass what is left. With no `computeUsd` set, no SageMaker or
Bedrock batch task starts. The owner sets the figure; the spec chooses none.

## Self-checks

Lane Q, as Requirement 12, including a read-only measure of today's tree
event path against batch on sampled rows, shown as a quality issue when
the gap passes 1e-5, with no change to that path.

## Proof datasets

Checked 2026-12-24.

| Kind | Dataset | Licence (checked) | Size | Recipes from the owner's words (examples) |
|---|---|---|---|---|
| Text | CFPB Consumer Complaint Database | US government work, public domain | measured at load | binary "Which complaints end with relief?"; rank "Which to review first?"; event on new complaints |
| Image | EuroSAT RGB (Helber et al., 2019) | MIT, from the repository README; Copernicus Sentinel data terms apply | 27,000 images, 10 classes of 2,000-3,000 | multi-class "Which land use does each image show?"; segment "Which groups of images look alike?" |
| Video | MEVA, Known Facility 1 (Kitware, IARPA) | CC BY 4.0, from `mevadata.org/resources/MEVA-data-license.txt`; actors signed consent forms (MEVA paper, arXiv 2012.00914) | 1,443 annotated 5-minute videos, 201 GB, in `s3://mevadata-public-01/drops-123-r13/`; 35,174 activity spans in the `kitware-meva-training` annotations; 16 activity types with at least 834 spans | multi-class "Which activity does each segment show?" |

- HMDB51 is out: its clips come from films and web video, so the lab's
  CC BY 4.0 notice cannot cover them, and at about 133 clips per class no
  class passes the minimums.
- With the split at 0.6 and 0.8, a class needs about 834 spans for 500 in
  train and 100 in test (estimate; the run measures it). The other types
  fold into `other`.
- The MEVA manifest (key, span, activity) is made from the public
  annotation YAML by the data owner's one-off step, written in the proof
  report; it is input data, not CEAP code. MEVA uses the `time` split;
  EuroSAT, with no time, uses `hash`.

## Correctness properties

1. The backend rule and the split are pure functions (property tests).
2. No rule reads a name: a renamed fixture gives the same output.
3. Every SageMaker candidate's numbers come from the judge step, which
   calls today's gate functions (a test fails on a second judge path).
4. A complex candidate wins only with a separated gap.
5. The registry sync is the only writer of package approval.
6. SageMaker versions agree batch and event within the tolerance.
7. No role can read or write outside its prefixes (CDK assertion tests).
8. **The Glue path is unchanged:** a golden test trains, judges and scores
   a fixed tabular fixture before and after each lane's push and compares
   the outputs byte for byte (except timestamps); `git diff` of the frozen
   Glue files (listed in tasks.md) is empty at every lane's done check.

## Risks

- GPU transform and processing quota is 0 on dev; networks score in batch
  on CPU until the raise (pending since 2026-12-24).
- A DLC may lack a video span decoder (51s, 5-8 more days for a custom
  image).
- EuroSAT may trip the media too-good check if file size alone predicts
  the class; the proof reports it rather than changing the rule.
- MEVA spans near a time cut may share frames with spans across it; the
  report measures how many.
- Interface VPC endpoints bill all month (cost line above).

## Files and owners

Each file has one lane. Shared files belong to the integrator, who adds
append-only stubs. **Frozen (no lane edits them):** `brain/outcome.py`,
`brain/generic.py`, `learn.py`, `trust/bins.py`, `trust/curves.py`,
`blocks/train.py`, `blocks/rank.py`, `blocks/segment.py`,
`blocks/forecast.py`, the score jobs under `score/`, `models/registry/`,
`services/cmd/scorer/`.

| Lane | Files (new unless marked) |
|---|---|
| 0, phase 0 | `deep/common.py`, `deep/images.json`, `deep/infer.py`, `deep/probe.py`, `deep/text.py`, `deep/xgb.py`, `infra/lib/sm-phase0-stack.ts`, `proofs/phase0/`, `docs/proof/51-phase0.md`; lane S takes the `deep/` files after (phase 0 exported through Athena, so no `deep/export.py` exists) |
| I, integrator | `api/openapi.yaml` (append) and every file generated from it, `modelrecipe/{recipe,check,store,move,settings}.go` (append), `modelrecipe/store_lineage.go`, `modelrecipe/contracts/train.json` (append), `modelrecipe/contracts/files/{backend,candidates,card,kinds,scores}.json`, `modelrecipe/testdata/kinds/`, `blocks/contract.py` and `blocks/run.py` (append), `runner/{runner,block}.go` (append), `infra/lib/recipe-states.ts` (new branch; today's path as is), `infra/lib/candidate-states.ts`, `services/cmd/blockrun/{dispatch,main,train,judge,accept,score,candidates,fixture}.go` (append), `platform/app/manifest.go` (append), `platform/org/limits.go` and `platform/gate/gate.go` (append), `platform/prices/prices.go` (append), `services/cmd/gate/main.go`, `infra/lib/stage-config.ts`, `infra/lib/gate-state.ts` (append), `platform/api/selfcheck_issues.go` (one line), `platform/api/recipe_model.go`, `infra/lib/lake-tables.ts` (append), the stack wiring in `infra/lib/{ml-stack,data-stack,control-stack,app}.ts` and `infra/lib/recipe-events.ts` for this milestone, `infra/lib/sm-network.ts` (stub that S fills), the empty lane constructs and `cmd` stubs, `scripts/check-docs.sh`, `scripts/check-glue-frozen.sh`, `jobs/tests/golden/`, `Makefile` |
| K, kinds and objects | `profile/kinds.py`, `profile/kinds.json`, `profile/job.py` (append), `ingest/objects.py`, `infra/lib/objects-import.ts` |
| E, embeddings | `embed/`, `infra/lib/embed-job.ts`, `services/cmd/blockrun/embed.go`, `understand/writeup/media.go`, `ingest/personal/patterns.json`, `ingest/personal/text.go` (reads the file), `personal/detect.py` (reads the file) |
| S, SageMaker training | `deep/` (from phase 0, plus `segments.py` and `export.py`, the window export), `infra/lib/sm-network.ts` (fills the stub), the image and model cache build (off the host), `blocks/sagemaker.py`, `services/cmd/blockrun/sagemaker.go`, `services/cmd/smroles/`, `services/internal/models/smslot/`, `infra/lib/sagemaker-train.ts`, `infra/lib/sagemaker-roles.ts` |
| J, rule, judge, card | `modelrecipe/backend.go`, `deep/split.py` (S imports it), `blocks/judge_step.py`, `blocks/candidates.py`, `blocks/card.py`, `trust/multiclass.py` |
| V, serving | `services/internal/models/recipefeatures/`, `recipeevents/lane.go` (one branch), `services/cmd/endpoints/`, `services/cmd/blockrun/transform.go`, `infra/lib/endpoints.ts` |
| R, registry and health | `modelrecipe/packages.go`, `modelrecipe/lineage.go`, `services/cmd/registrysync/`, `services/cmd/blockrun/monitor.go` (append), `monitor/health.py` (append), `models/health/health.go` (append), AX's `ModelView` builder (append) |
| A, apps | `services/cmd/blockrun/apps_sagemaker.go`, `apps_endpoint.go`, `infra/lib/app-roles.ts` |
| Q, self-checks | `platform/api/selfcheck_models.go` (stub `modelIssues`), `services/cmd/resourcecheck/` |
| W, web | `web/src/pages/data/RecipePage.tsx`, `DatasetColumns.tsx`, `SettingsPage.tsx` (changed), `web/src/components/charts/{Confusion,Saliency,ClipFrames}.tsx`, AX's Models page chart switch (append) |
| P, proofs | `docs/proof/51-*.md` |

Docs: each lane edits only its own sections of `README.md`,
`docs/02-hld.md`, `docs/13-how-ceap-learns.md` and the 51 row of
`docs/04-implementation-plan.md`, and rebases before each push.
