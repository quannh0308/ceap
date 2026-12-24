# Design: Learn from any kind of data

## Overview

CEAP gets one training and serving layer with two backends, Glue and
SageMaker. The model recipe of spec 50 stays the one object a person
reads. Its train block gains a backend setting, and a general rule fills
it from the data.

```mermaid
flowchart LR
  P[Profile<br/>input kind per column] --> R[Backend rule<br/>kinds, rows, bytes]
  R -->|all tabular, fits| G[xgboost on Glue<br/>today's path]
  R -->|all tabular, too big| SX[xgboost on SageMaker<br/>distributed, exports trees.json]
  R -->|text, image or video| C[Candidates<br/>xgboost on tabular only<br/>embed_xgboost<br/>finetune on GPU]
  G --> J[Judge<br/>same gate, same test rows]
  SX --> J
  C --> J
  J --> A[Accept<br/>MODEL# plus model package]
  A --> S[Serve<br/>trees: Go scorer, batch job<br/>networks: Batch Transform,<br/>endpoint, async]
```

Today: one learner (XGBoost), one backend (Glue), one artifact
(`trees.json`), one server (Go scorer). Proposed: three learners, two
backends, three artifact types and three servers, all under the same
blocks, gate, registry and card.

The four choices that shape the design are compared in "Designs
compared". Cost is noted in every table and never decides; the owner
said so on 2026-12-24.

## What CEAP has today, and what each part reuses

| Part | Today (file) | Milestone 51 |
|---|---|---|
| Windows and sample | `brain/outcome.py` `find_cuts`, `draw_sample`, `add_weights` | reused for every learner; the target block writes the windows to S3 for SageMaker |
| Learner | `learn.py` `train_xgboost` | kept; `embed_xgboost` calls it on embedding columns; `finetune` is new |
| Gate | `trust/bins.py` `judge_cells`, `decide`; `flag_too_good` | reused unchanged for every candidate |
| Rule baseline | `brain/outcome.py` `build_rule` (flag, card, given, category; "no rule" scores 0) | reused; the label's source columns stay leakage, so a folder column that defines the label is never the rule |
| Versions | `modelrecipe/store.go` `MODEL#`, `LIVE`, moves | kept as the source of truth; `MODEL#` gains fields |
| Files | `models/<recipeId>/<version>/` | kept; adds `model.tar.gz`, `embedding.json`, `card.json` |
| Runner | `runner.go` kinds `lambda`, `glue`, `carried`, `arm`; `recipe-states.ts` `BlockKind` choice | adds kind `sagemaker` and one branch |
| Serving | `services/cmd/scorer`, batch score job | kept for trees; adds Batch Transform, endpoints |
| Apps | `manifest.go` runtime `glue` for blocks | adds `sagemaker` (train) and `sagemaker-endpoint` (score) |
| Self-checks | `platform/api/selfcheck_issues.go` | adds model issues from one new file |

## Designs compared

Rows are the same for every option: what it can learn, quality,
effort in agent days (estimates), ops burden, and cost (noted only).

### Choice 1: the layer

| | A. Two backends under one recipe, picked by a rule (preferred) | B. SageMaker for every model | C. Glue only, Bedrock embeddings + XGBoost | D. Bedrock only (prompt a model to classify) |
|---|---|---|---|---|
| What it can learn | tabular, text, image, video; small and huge tables | same as A | tabular; text, image and video only through frozen embeddings | text and images by zero-shot prompts; no learned weights |
| Quality | best of both: each candidate judged, the better wins | same as A on media; risks the parity of today's Glue models | good on text when the label is close to general meaning; weak on fine visual or motion labels | no calibration; varies with prompt; often loses to a trained model |
| Effort (agent days) | 64-96 (tasks.md) | 85-125: moves every proven Glue path and its parity | 20-30 | 12-18 |
| Ops burden | two backends; one rule, one gate, one page | one backend, but rewrites 44c, 48b and 50 train paths | lowest | low, but prompts drift with model versions |
| Cost (noted) | Glue as today plus GPU hours when media runs | higher for small tabular models (instance minimums) | lowest | per-row token cost at every score |
| Verdict | **Preferred** | Not now: breaks proven paths for no gain on tables | Kept inside A as the `embed_xgboost` candidate | Not a learner; may become an app |

### Choice 2: the text learner

| | A. Judge three candidates: tabular-only xgboost, embed_xgboost, finetune (preferred) | B. Bedrock embeddings + XGBoost on Glue only | C. Fine-tune on SageMaker only | D. A customer's own SageMaker endpoint as a code app |
|---|---|---|---|---|
| What it can learn | any label, from text with or without other columns | labels close to general meaning | any label from text; other columns need a joint head | whatever the customer's model does |
| Quality | the gate keeps the better one; text must beat the same data without text | good baseline; misses domain words | best on large labelled text; may overfit small sets | unknown until judged by the holdout test |
| Effort (agent days) | 14-21 (in lanes E, S, J) | 6-9 | 10-15 | 4-6 (lane A) |
| Ops burden | Bedrock plus SageMaker | Bedrock only | SageMaker GPU only | none for CEAP's model; the customer runs it |
| Cost (noted) | sum of B and C per run | about 0.02 USD per 1M input tokens with Titan v2 (`prices.go:45`) | GPU hours (estimate per proof in "Cost") | customer's endpoint |
| Verdict | **Preferred** | Kept as candidate 2 | Kept as candidate 3 | Always allowed beside A; never the default |

### Choice 3: the image and video learner

| | A. Judge embed_xgboost and finetune (preferred) | B. Multimodal embeddings + XGBoost only | C. Fine-tune only | D. A customer's own endpoint as a code app |
|---|---|---|---|---|
| What it can learn | any label on images or clips, with other columns | labels near general visual meaning | any label; motion with a video network | the customer's model |
| Quality | the gate picks | strong for scene and object labels; weak for fine detail and motion | best with enough labels; slow to train | judged by the holdout test |
| Effort (agent days) | 16-24 (lanes E, S, J, V) | 7-10 | 12-18 | as Choice 2 D |
| Ops burden | GPU quota for train and batch | Bedrock only | GPU quota | none for CEAP |
| Cost (noted) | GPU hours plus embedding calls | per-image and per-second video embedding price (read from the price list at build) | GPU hours | customer's |
| Verdict | **Preferred** | Candidate 2 | Candidate 3 | Allowed beside A |

Embedding models (from `bedrock list-foundation-models`, 2026-12-24):
text uses `amazon.titan-embed-text-v2:0`; images use
`amazon.titan-embed-image-v1`; video uses
`amazon.nova-2-multimodal-embeddings-v1:0`. The model id is a stage
setting, stored on each version, so a later model is a new version, not
a code change.

Fine-tune bases (pinned id and revision, cached at deploy): a small
multilingual text encoder (about 100M parameters), an image encoder of
the ViT-B or ConvNeXt-T size, and a video encoder of the VideoMAE-B size.
The exact ids are fixed in lane S's first commit with their licences;
each must allow commercial use.

### Choice 4: the model registry

| | A. CEAP's `MODEL#` is the truth; SageMaker-served versions are mirrored as model packages (preferred) | B. SageMaker Model Registry for every version | C. CEAP's `MODEL#` only | D. MLflow on SageMaker |
|---|---|---|---|---|
| What it records | every version, any backend; packages give SageMaker deploy and lineage | every version, but Glue tree models need a fake container entry | every version | runs, params, metrics, artifacts |
| Quality of the record | one writer (CEAP's move code), rollback proven in spec 50 | two writers (console and CEAP) | one writer, but endpoints need a second record anyway | good for experiments, not a live pointer |
| Effort (agent days) | 4-6 | 10-14: rewires moves, rollback and the card | 1-2, plus ad hoc endpoint state | 8-12 plus a tracking server |
| Ops burden | sync job and drift check | console edits change live models | none | a server to keep up |
| Cost (noted) | none extra | none extra | none | tracking server hours |
| Verdict | **Preferred** | Not now: spec 50's pointer would lose its single writer | Too thin for endpoints | Not now |

### Choice 5: per-event serving of networks

| | A. Real-time endpoint for text and image, async for video (preferred) | B. Serverless inference | C. Lambda container with ONNX | D. Batch only |
|---|---|---|---|---|
| What it serves | any network, GPU when needed | CPU only, 6 GB memory cap | small CPU networks only | nothing per event |
| Quality | same model as batch, parity test | cold starts | export drift risk | no event lane |
| Effort | 5-7 | 3-4 | 6-9 | 0 |
| Ops burden | scaling, alarms, blue/green | low | image builds | none |
| Cost (noted) | instance hours while the lane is on | per request | per request | none |
| Verdict | **Preferred** | Allowed later as a setting for small CPU text models | Not now | Does not meet Requirement 8.3 |

### Choice 6: tabular data too big for one Glue driver

| | A. SageMaker built-in XGBoost, distributed, export to trees.json (preferred) | B. A bigger Glue driver (G.8X) | C. Distributed XGBoost on Spark in Glue (`xgboost.spark`) |
|---|---|---|---|
| What it can learn | full train window, no 5M cap | about 4x more rows | full window |
| Quality | same trees format, served by today's scorer | same | same, but untested in Glue 5.0 with CEAP's weights |
| Effort | 3-5 | 1-2 | 5-8 |
| Ops burden | SageMaker job like other candidates | none new, still a cap | Spark tuning per size |
| Cost (noted) | instance hours | Glue DPU hours | Glue DPU hours |
| Verdict | **Preferred** | Stopgap, rejected: still a cap | Not now |

## Input kinds

Lane K owns `jobs/src/ceap_jobs/profile/kinds.py` (new) and the profile
fields.

- The kind check runs in the profile job on the profiled sample. Its
  thresholds (Requirement 1.1) live in one settings file,
  `jobs/src/ceap_jobs/profile/kinds.json`, read by the Go side too.
- Object columns: a sample of at most 200 keys is read with ranged GETs
  of the first 64 KB. The kind comes from magic bytes (JPEG, PNG,
  WebP, GIF, TIFF; MP4, MOV, WebM, MKV, AVI) with the content type as a
  tie-break.
- The profile stores `inputKind` per column. The Columns tab and the
  backend rule read it. No other step guesses a kind.

## Object sets

Lane K owns the import change.

```mermaid
flowchart LR
  O[S3 prefix<br/>owner's bucket] --> L[ceap-stage-objects-list<br/>Glue: list and probe]
  M[Manifest CSV or JSONL<br/>optional] --> L
  L --> T[Iceberg table<br/>one row per object]
  T --> PR[Profile job<br/>kinds, sizes, groups]
  L -.video probe.-> SP[SageMaker Processing<br/>ffprobe, CPU]
```

- A new import source kind, `objects`, takes `prefix` and an optional
  `manifest` key. The import role gets read on the prefix only, as for
  a URL import (spec 43).
- Image probing (size, format) runs in Glue with Pillow. Video probing
  (duration, frame rate) needs `ffprobe`, which Glue does not ship; it
  runs as a SageMaker Processing job on a CPU instance with a pinned
  public DLC image that has FFmpeg. The Glue job writes the list; the
  processing job writes the probe columns; the import joins them.
- The data version stores `manifestSha256` and `objectCount`.

## Understanding non-tabular columns

Lane E owns `jobs/src/ceap_jobs/embed/` (new) and the brief inputs.

- **Embedding step.** One shared job, `embed/job.py`, writes an
  embedding table per column, model and data version:
  `__emb_<columnHash>_<modelHash>_v<dataVersion>`. Rows are keyed by
  the SHA-256 of the value (text) or of the object's ETag (media), so a
  value is embedded once across versions and recipes.
- Under 50,000 values it calls `InvokeModel` with at most 8 calls in
  flight. At or above it, it submits a Bedrock batch inference job
  (`CreateModelInvocationJob`) with JSONL in S3 and waits.
- Each text value passes the personal guard first. A value that holds
  a personal value is not sent and counts as skipped.
- **Groups.** k-means on a 5,000-value sample, k from 2 to 8 by
  silhouette, two seeds; stable when the two runs agree on at least 80%
  of pairs (spec 48c's check). Bedrock (temperature 0) names each group
  from at most 5 values, through the guarded client. Images and clips
  are named from their image or a middle frame.
- **Brief lines.** The brief reads the groups as facts. Code writes the
  counts and shares; Bedrock writes only the group names.
- **Drift.** The monitor reads the share of new rows per group against
  the train window's shares, by the same population stability index as
  tabular drift.

## The backend rule

Lane J owns `services/internal/models/modelrecipe/backend.go` (new). Go
computes it in the data block; Python reads the result.

```text
kinds   = input kinds of the recipe's features (from the profile)
rows    = labelled rows in train + calibration (from the target block)
sample  = estimated Arrow bytes of the weighted sample
objects = total bytes of objects in the train window

if pinned: check the pin against the table below, refuse with reason
if kinds == {tabular}:
    if rows_sampled <= 5,000,000 and sample <= 2 GB: [xgboost/glue]
    else:                                             [xgboost/sagemaker]
else:
    cands = []
    if tabular in kinds: cands += [xgboost/<by size>]  on tabular features only
    cands += [embed_xgboost/<by size of tabular + embedding columns>]
    cands += [finetune/sagemaker, instance by kind and objects]
```

Instances for `finetune` (a table in code, by kind):

| Kind | Default | When objects or rows are large |
|---|---|---|
| text | `ml.g5.xlarge` | over 2,000,000 rows: `ml.g5.2xlarge` |
| image | `ml.g5.xlarge` | over 50 GB: `ml.g5.2xlarge` |
| video | `ml.g5.2xlarge` | over 200 GB: `ml.g5.4xlarge` |

These sizes are chosen defaults, not measured; the proofs record the
wall time of each run so the table can be checked. The dev account has
quota 1 for `ml.g5.xlarge` training (read 2026-12-24); the quotas for
`ml.g5.2xlarge` and `ml.g5.4xlarge` training were not read, and lane S
reads them first. The preflight (Requirement 5.7) refuses a run when
the quota is 0.

The output, in the data block, is:

```json
{
  "backend": {
    "inputs": {"kinds": ["tabular", "text"], "rows": 812345, "sampleBytes": 412000000, "objectBytes": 0},
    "candidates": [
      {"learner": "xgboost", "backend": "glue", "features": "tabular"},
      {"learner": "embed_xgboost", "backend": "glue", "embedding": "amazon.titan-embed-text-v2:0"},
      {"learner": "finetune", "backend": "sagemaker", "instance": "ml.g5.xlarge"}
    ],
    "why": "The features hold text, so CEAP tries the table alone, text embeddings with trees, and a fine-tuned text model."
  }
}
```

The numbers in this example are invented.

## Training

### Runner and state machine

- `runner.go` gains `KindSageMaker = "sagemaker"`. A handler of that
  kind returns a `CreateTrainingJob` request, its USD and minutes for
  the gate.
- `recipe-states.ts` `BlockKind` gains one branch: `$prep.kind =
  'sagemaker'` goes to a gate, then `arn:aws:states:::sagemaker:createTrainingJob.sync`,
  then `Collect`, the same shape as `RunGlue` (`recipe-states.ts:233-250`).
- A train block with several candidates runs them as a Map state over
  `$prep.candidates`, each its own Glue or SageMaker task with its own
  gate reserve. At most 2 SageMaker jobs run at once (a setting).
- `Collect` reads each candidate's output and writes one train block
  output with every candidate.

### Inputs written by the target block

- Tabular and text: `executions/<runId>/target/{train,calibration,test}/*.parquet`
  with `entity_key`, `label_time`, `label`, `weight`, `rule`, the
  feature columns and the text columns.
- Image and video: the same files with `object_uri` instead of the
  object. The job reads objects from the owner's prefix.
- The test window is never sampled (today's rule).

### Learners

- **xgboost on Glue:** today's `column_train`, unchanged.
- **xgboost on SageMaker:** the built-in XGBoost image, pinned by digest,
  with `tree_method` `hist`, the same 8-setting search run as a
  hyperparameter tuning job picked on the weighted calibration log
  loss, then a small CEAP step in the same job loads the booster and
  writes `trees.json` with `save_model` JSON, read by
  `learn.load_predictor` as today.
- **embed_xgboost:** the embedding step fills the columns; the feature
  table gains `e_<column>_<i>` columns (Titan v2 at 256 dimensions, a
  setting); `list_features` adds the `e_` prefix; then xgboost on the
  backend the size picks. The version stores `embedding.json` (model
  id, dimensions, normalise, input rules).
- **finetune:** CEAP code in `jobs/src/ceap_jobs/deep/` on the PyTorch
  DLC: a pre-trained encoder plus a small head that also takes the
  numeric features. It trains on the train window, stops early on the
  calibration window's loss, then scores calibration and test and
  writes raw scores per row. Video samples 16 frames per clip evenly.
  Mixed precision on GPU; checkpoints to S3 for spot.
- **app:** an app's own training image and entry (Requirement 11).

### Judge

Every candidate's scores go through the same `judge_cells` path:
calibration by `fit_isotonic` on calibration scores, cells from test
scores, rule from `build_rule`. The winner rule (Requirement 7.3) runs a
paired bootstrap on the same 1,000 resamples of the test cells for each
pair of passed candidates, in the order `xgboost`, `embed_xgboost`,
`finetune`, and keeps the simpler one unless the more complex one's gap
lower bound is above 0.

## Serving

```mermaid
flowchart LR
  L[LIVE pointer] --> K{artifact}
  K -->|trees.json| BS[Batch score job<br/>Glue] & GO[Go scorer Lambda]
  K -->|trees.json + embedding.json| EM[Embed new rows] --> BS
  K -->|model.tar.gz| BT[Batch Transform] 
  K -->|model.tar.gz, event lane| EP[Real-time endpoint<br/>or async for video]
  GO --> OS[Online scorer<br/>dedup, opt-out, arbiter]
  EP --> OS
```

- The score block reads the champion's `artifacts` and picks the path.
  A `finetune` model's batch path is `CreateTransformJob` with the
  score input written as JSONL, one record per row.
- **Endpoint lifecycle** is owned by `services/cmd/endpoints` (new):
  it reacts to `MOVE#` writes and recipe changes, and creates, updates
  (blue/green with `AutoRollbackConfiguration` on the endpoint's alarm)
  or deletes `ceap-<stage>-<recipeId>`. The online scorer gets the
  endpoint name from the `LIVE` item.
- **Async** for video writes the result to
  `executions/<runId>/score/async/` and notifies an SNS topic that the
  recipe events Lambda reads.
- **Parity:** each proof scores 200 rows by both paths and compares
  (Requirement 8.7).

## Registry, lineage and the card

### `MODEL#` fields

```go
type Model struct {
    // today's fields stay
    Kind         string            // tabular, text, image, video, mixed
    Learner      string            // xgboost, embed_xgboost, finetune, app
    Backend      string            // glue, sagemaker
    Artifacts    []Artifact        // {Key, Type: trees|tar|embedding|card|app}
    DataVersion  int
    SnapshotID   string
    ManifestSHA  string
    CodeVersion  string
    JobARN       string
    Embedding    *EmbeddingSpec
    ServingModes []string          // batch, event
    PackageARN   string
}
```

Every read of an older item fills absent fields with zero values, and
the card shows "not recorded". Writes stay put-if-absent.

### Model packages

- One model package group per recipe, `ceap-<stage>-<recipeId>`, made
  on the first SageMaker-served version.
- The accept block registers the package with the container digest,
  `model.tar.gz`, and the metrics file (`card.json`) as model metrics.
- `move.go` sets the approval status after each move. A daily check
  compares each package's status with CEAP's state and reverts a
  difference.
- SageMaker lineage is used through the package: training job to
  package. CEAP's own `LINEAGE#data#<dataset>#<version>` items index
  the other direction (data version to model versions).

### The card (read by the Models page)

The judge block writes `models/<recipeId>/<version>/card.json` and its
schema `contracts/card.json`. Fields are as Requirement 10.1. The
`evaluation.chart` value tells the Models page (owned by fix round AX)
which chart to draw; milestone 51 adds no page code beyond the recipe
page sentence. Kind-specific parts:

| Kind | `explanations` | `examples` |
|---|---|---|
| tabular | top 8 drivers by gain (`rank_drivers`) | rows with masked personal values |
| text | top 20 tokens or phrases by integrated gradients (finetune) or by gain on embedding groups (embed_xgboost) | text cut to 280 characters, guarded |
| image | 6 saliency maps (Grad-CAM) stored as PNG | object keys with a thumbnail URL signed for 15 minutes |
| video | 6 clips with the frames that drove the score | object keys with frame thumbnails |

`HEALTH#<recipeId>#<version>` gets one point per score run from the
monitor block.

## Code apps

- `manifest.go` adds runtimes `sagemaker` (train block: `image`, `entry`,
  `instance`) and `sagemaker-endpoint` (score block: `endpoint`,
  `inputs`, `output`).
- A `sagemaker` app trains in CEAP's SageMaker role and VPC with no
  internet, as a CEAP candidate, and is judged by the same gate.
- An endpoint app is called by the score block through the
  `ceap-<stage>-block-endpoint-<region>` role, which may only
  `sagemaker:InvokeEndpoint` on the endpoint named in the installed
  manifest. The install calls it once with a contract-test row.

## Self-checks

`services/internal/platform/api/selfcheck_models.go` (new) adds issues
to `selfIssues` through one line in `selfcheck_issues.go`
(integrator).

| Check | When | Issue label (example) |
|---|---|---|
| backend drift | after a train run | "CEAP trained on Glue but the rule now picks SageMaker: the sample hit the driver cap" |
| dropped input | after a train run | "A text column was in the recipe but no candidate read it" |
| champion not ahead | after accept and each score run | "The live model no longer beats the baseline" |
| complex winner not separated | after accept | "A fine-tuned model is live though trees on embeddings were as good" |
| resource missing | daily | "GPU quota for ml.g5.xlarge training is 0; ask for 1" |
| package drift | daily | "A model package's approval was changed outside CEAP and was set back" |

## AWS resources each new path adds (for the Pipeline diagram)

| Path | Resources (standard AWS icon) |
|---|---|
| Object sets | AWS Glue job `ceap-<stage>-objects-list`; Amazon SageMaker Processing job (video probe); Amazon S3 (owner's prefix, read only); S3 Tables (object table) |
| Embeddings | AWS Glue job `ceap-<stage>-embed`; Amazon Bedrock (`InvokeModel`, batch inference job); IAM role `ceap-<stage>-bedrock-batch`; Amazon S3 prefix `embed/` |
| SageMaker training | Amazon SageMaker training job and hyperparameter tuning job; IAM role `ceap-<stage>-sagemaker-<region>`; VPC private subnets, security group, VPC endpoints `sagemaker.api`, `sagemaker.runtime`, `ecr.api`, `ecr.dkr`, `sts`, `logs`, `bedrock-runtime` (S3 gateway exists); Amazon ECR images (AWS DLC, pulled, not hosted); AWS Step Functions branch in `ceap-<stage>-recipe` |
| Registry | SageMaker Model Registry model package groups; Amazon DynamoDB items `MODEL#`, `LINEAGE#`, `HEALTH#` |
| Batch serving | SageMaker Batch Transform job; SageMaker model |
| Event serving | SageMaker real-time endpoint and endpoint config; Application Auto Scaling target and policy; SageMaker async inference with Amazon SNS topic `ceap-<stage>-async-scores`; AWS Lambda `ceap-<stage>-endpoints`; Amazon CloudWatch alarms per endpoint |
| Apps | IAM role `ceap-<stage>-block-endpoint-<region>` |
| Self-checks | Amazon EventBridge Scheduler daily rule for the resource check |

## Proof datasets

| Kind | Dataset | Licence | Size | Recipe from the owner's words (example) |
|---|---|---|---|---|
| Text | Consumer Complaint Database, US Consumer Financial Protection Bureau | US government work, public domain | several million rows; the exact count is measured at load and written in the proof report | "Which complaints end with relief for the consumer?" |
| Image | EuroSAT RGB (Helber et al., 2019) | MIT (stated in the dataset's repository README) | 27,000 JPEG images, 64x64, 10 classes | "Which images show a residential area?" |
| Video | HMDB51 (Kuehne et al., 2011) | to confirm before load; the proof stops with `question` if it does not allow this use | 6,766 clips, 51 actions, about 2 GB (estimate) | "Which clips show a person riding a bike?" |

Nobody tunes for them: the rule settings are frozen before the first
load (Requirement 13.4). The proofs keep `classify` binary, because the
gate is binary today; a multi-class gate is an open question.

## Cost (noted, not deciding)

Estimates for one proof run each, from list prices to read again at
build: text fine-tune about 1-3 GPU hours on `ml.g5.xlarge`; image about
1-2; video about 3-6. Embeddings: text at Titan v2's 0.02 USD per 1M
tokens (`prices.go:45`); images and video at the price list's rate,
read at build. An endpoint costs while the event lane is on. The proof
report records the measured cost per run.

## Correctness properties

1. The backend rule is a pure function of kinds, rows and bytes; the
   same inputs give the same candidates (property test).
2. The rule never reads a name: a test renames every family, table and
   column of a fixture and gets the same output.
3. Every candidate's judge numbers come from `judge_cells` on the same
   test cells (one code path, a test that fails on a second judge).
4. A passed complex candidate wins only with a separated gap (property
   test on synthetic scores).
5. The `LIVE` pointer stays the only writer of package approval
   (test: a console change is reverted and recorded).
6. Batch and event scores agree within the tolerance (each proof).
7. No new job role can write outside its prefixes (CDK assertion tests).

## Risks

- GPU batch transform quota is 0 on dev today; the image and video
  proofs need a raise before 51.P (owner action, Requirement 14.4).
- Fine-tuning on 27,000 small images or 6,766 clips may not beat the
  embedding candidate; that is a valid result, and the proof still
  passes when one candidate passes the gate.
- Bedrock batch inference has a minimum record count per job; small
  sets use `InvokeModel`, so both paths need tests.
- The existing `card_rule` (`brain/outcome.py:302-315`) names domain
  columns in its words; it predates this milestone and is out of scope,
  but lane J must not copy it.

## Files and owners

| Area | Files (new unless marked) | Lane |
|---|---|---|
| Shared contracts and schema | `api/openapi.yaml` (changed), `modelrecipe/recipe.go`, `check.go` (changed: feature kind, pins), `modelrecipe/contracts/{card,train,backend}.json`, `jobs/src/ceap_jobs/blocks/contract.py` (changed) | Integrator |
| Runner and state machine | `modelrecipe/runner/runner.go` (changed: `KindSageMaker`), `infra/lib/recipe-states.ts` (changed), `services/cmd/blockrun/dispatch.go` (changed) | Integrator |
| Model record | `modelrecipe/store.go` (changed: fields), `modelrecipe/lineage.go` | Integrator |
| App runtimes | `platform/app/manifest.go` (changed) | Integrator |
| Self-check hook, doc link check | `platform/api/selfcheck_issues.go` (one line), `scripts/check-docs.sh`, `Makefile` (changed) | Integrator |
| Input kinds, object sets | `jobs/src/ceap_jobs/profile/kinds.py`, `kinds.json`, `jobs/src/ceap_jobs/ingest/objects.py`, `infra/lib/objects-import.ts` | K |
| Embeddings, groups, brief facts | `jobs/src/ceap_jobs/embed/`, `infra/lib/embed-job.ts`, `understand/writeup/media.go` | E |
| SageMaker training | `jobs/src/ceap_jobs/deep/`, `jobs/src/ceap_jobs/blocks/sagemaker.py`, `services/cmd/blockrun/sagemaker.go`, `infra/lib/sagemaker-train.ts` | S |
| Backend rule, candidates, judge, card | `modelrecipe/backend.go`, `jobs/src/ceap_jobs/blocks/candidates.py`, `jobs/src/ceap_jobs/blocks/card.py`, `jobs/src/ceap_jobs/blocks/train.py` (changed) | J |
| Serving | `services/cmd/endpoints/`, `services/cmd/blockrun/transform.go`, `services/cmd/scorer/online.go` (changed), `infra/lib/endpoints.ts` | V |
| Registry sync, health | `modelrecipe/packages.go`, `services/cmd/blockrun/monitor.go` (changed) | R |
| Apps | `services/cmd/blockrun/apps_endpoint.go`, `apps_sagemaker.go`, `infra/lib/block-endpoint-role.ts` | A |
| Self-checks | `platform/api/selfcheck_models.go`, `services/cmd/resourcecheck/` | C |
| Docs | `README.md`, `docs/02-hld.md`, `docs/13-how-ceap-learns.md`, `docs/04-implementation-plan.md` (each lane changes its own sections) | every lane |
