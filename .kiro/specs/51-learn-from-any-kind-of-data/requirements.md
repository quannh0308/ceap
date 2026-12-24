# Requirements Document

## Introduction

Milestone 51, **Learn from any kind of data**, lets CEAP learn from
tables, text, images and video with one training and serving layer. The
layer runs on Glue or on SageMaker. A general rule picks the backend
from the data and the model kind, never from a family name.

The owner's intent (2026-12-24): CEAP is a platform, so it must not
limit itself to small XGBoost trees on Glue. It must learn from text at
least, and also from images and video. Cost is not a deciding factor.
The design must be generic and ready for production, not a temporary or
narrow fix. CEAP notes cost on every page and in every option table,
and never lets cost pick the winner.

This overrides one reason of milestone 42, Requirement 3 ("one training
path ... no SageMaker to pay for"). Milestone 42 removed SageMaker to
save cost and keep one codebase. Milestone 51 keeps one codebase in a
different way: one recipe, one block chain, one gate, one registry and
one page, with two backends under them.

Spec only. Milestone 51 depends on milestones 38 to 50 as built on
`develop` at f844e21f (2026-12-24). A reviewer item grills this spec
before any build lane starts.

### What CEAP has today, checked in code on 2026-12-24

- **One learner, XGBoost on Glue.**
  - The recipe train block (`jobs/src/ceap_jobs/blocks/train.py`)
    routes by purpose: `forecast`, `column` and `event` classify,
    `segment` and `rank` (`run_train`, lines 50-73). A classify train
    calls `brain.outcome.learn` with `train_xgboost`
    (`blocks/train.py:116-146`).
  - `learn` (`brain/outcome.py:453-523`) reads an Iceberg feature table,
    cuts train, calibration and test windows by time, draws a weighted
    sample of at most 5,000,000 rows (`MAX_SAMPLE`, line 31), pulls it
    to the driver with `toPandas`, searches up to 8 XGBoost settings
    (lines 43-50), fits isotonic calibration and judges on the full
    test window.
  - `learn.train_xgboost` (`learn.py:47-60`) is the only trainer.
  - The forecast finder trains XGBoost band models
    (`find/forecast/model.py`). The segment finder uses scikit-learn
    (`SKLEARN = 'scikit-learn==1.5.2'`, `infra/lib/ingest-jobs.ts:43`).
- **Features are numbers, categories, clock and history only.**
  `build_features` (`brain/generic.py:121-137`) keeps `r_` numbers,
  `c_` frequency codes of categories (at most 1,000 values each,
  `MAX_CATEGORY_VALUES`), `t_` hour and weekday, and `h_` history.
  `list_features` (line 140) drops every other column. A text column
  is never a feature. CEAP has no image or video input at all.
- **CEAP already knows a text column when it sees one.** The business
  roles have a `text` role, "free text comment, description or message
  written by people" (`understand/business/roles.go:31`). Pack kinds
  include `text` (`understand/packs/pack.go:15`). Nothing learns from it.
- **One Glue job size.** Recipe jobs are `glueetl`, Glue 5.0, `G.1X`
  workers (`infra/lib/ingest-jobs.ts:218-233`), with an 8 GB driver
  result limit for the sample (`RECIPE_RESULT_SIZE`, line 58). The
  train block reserves 0.50 USD and 30 minutes at the gate
  (`services/cmd/blockrun/train.go:27-28`).
- **The gate.** `trust/bins.py` `judge_cells` (lines 113-137) measures
  the model against the rule baseline on the full test window with
  1,000 multinomial resamples. `decide` (lines 140-158) passes a rare
  outcome (base rate under `RARE_RATE`) when the PR-AUC gap, the recall
  gap and the Brier skill lower bounds are above 0 and calibration is
  within a fifth of the base rate; a common outcome when the AUC gap
  lower bound is above 0, top-10% gain is at least 10% and calibration
  error is at most 0.05. A test AUC of 0.99 or more fails as a leak
  (`flag_too_good`, `brain/outcome.py:526-530`). Program models also
  must beat the champion at budget (`train/job.py` `decide_promotion`,
  lines 121-137).
- **Model storage.** A recipe's models are `MODEL#` items in the state
  table (`modelrecipe/store.go:87-95`: `version`, `recipeVersion`,
  `ref`, `path`, `judgeKey`, `passed`, `trainedAt`). Files live under
  `models/<recipeId>/<version>/` (`modelrecipe/models.go:17-19`):
  `trees.json` and `result.json` (`blocks/train.py:130-131`). The
  `LIVE` item holds the champion pointer (`store.go:68-74`). Versions
  are put-if-absent (`store.go:122`). The data version the model
  learned from is in the data block output (`train.go:111-113`,
  `dataVersion`), not on the `MODEL#` item.
- **The version record.** Spec 38 `trust/recipe.py` records how a
  version was made: data snapshot id (`read_snapshot`, line 40), code
  versions (`list_code_versions`, line 29), settings, seed and judge.
- **Serving.** The Go scorer Lambda reads
  `models/<name>/<version>/trees.json` (`services/cmd/scorer/champion.go:43-44`),
  parses the XGBoost JSON (`models/registry/trees.go`) and walks the
  trees. It has 512 MB and a 10 second timeout (`infra/lib/scorer.ts:50-51`).
  The score block reads scores that the train or score Glue run wrote
  (`services/cmd/blockrun/score.go:277-315`). Only tree models can be
  served.
- **Block runner.** Handlers have kind `lambda`, `glue`, `carried` or
  `arm` (`modelrecipe/runner/runner.go:27-30`). The recipe state
  machine runs Glue blocks with `glue:startJobRun.sync` behind the
  budget gate (`infra/lib/recipe-states.ts:208-250`).
- **Code apps.** An app may fill a block (`provides.blocks`) with
  runtime `glue` only (`platform/app/manifest.go:392`). It runs in the
  block app job `ceap-<stage>-block-app`, `G.1X`, 2 workers
  (`infra/lib/block-app.ts:55-74`), with no internet.
- **Embeddings exist for knowledge only.** The rag-enrich app embeds
  text with Bedrock (`platform/appkit/ragenrich/aws.go:35-61`), and
  `amazon.titan-embed-text-v2` has a price
  (`platform/prices/prices.go:45`). No model uses embeddings.
- **Self-checks.** CEAP records its own issues as quality issues with
  `FixBy: "ceap"` (`platform/api/selfcheck_issues.go:14-24`).
- **SageMaker is gone from CEAP.** Since milestone 42 no training,
  endpoint or role exists for it (`docs/13-how-ceap-learns.md:7`).

### What the dev account allows, read on 2026-12-24

Read with `service-quotas list-service-quotas` and
`bedrock list-foundation-models` on the dev account, us-east-1:

- SageMaker training: `ml.g5.xlarge` 1, `ml.g4dn.xlarge` 1,
  `ml.g4dn.2xlarge` 1, `ml.m5.xlarge` 15.
- SageMaker batch transform: `ml.g5.xlarge` 0, `ml.g4dn.xlarge` 0,
  `ml.m5.xlarge` 4, `ml.c5.xlarge` 8.
- SageMaker endpoints: `ml.g5.xlarge` 2, `ml.g4dn.xlarge` 2,
  `ml.m5.xlarge` 30; serverless total concurrency 10.
- SageMaker processing on GPU: 0.
- Bedrock embedding models: `amazon.titan-embed-text-v2:0` (text),
  `amazon.titan-embed-image-v1` (text, image), `cohere.embed-v4:0`
  (text, image), `amazon.nova-2-multimodal-embeddings-v1:0` (text,
  image, audio, video), `twelvelabs.marengo-embed-3-0-v1:0` (text,
  image, speech, video).

So GPU batch scoring needs a quota raise, and the owner must ask for it
(Requirement 14.4).

### Glossary

- **Input kind:** what one model input holds: `tabular` (numbers,
  categories, times), `text`, `image` or `video`. A recipe's inputs may
  mix kinds.
- **Model kind:** the input kinds a model reads, as one value:
  `tabular`, `text`, `image`, `video` or `mixed`. The Models page reads
  it to pick the chart.
- **Learner:** one way to train a model: `xgboost`, `embed_xgboost`
  (frozen embeddings as features, then XGBoost), `finetune` (a
  pre-trained network trained further on the labels) or `app` (a
  customer's own code or endpoint).
- **Backend:** where a learner runs: `glue` or `sagemaker`.
- **Backend rule:** the general rule that picks learners and backends
  from the input kinds, the row count, the sample size and the bytes of
  objects.
- **Candidate:** one learner on one backend that a train run tries.
  Every candidate is judged by the same gate on the same test rows.
- **Object set:** a set of image or video files in S3, listed by a
  manifest, that CEAP loads as a table with one row per object.
- **Manifest:** a CSV or JSON Lines file that lists objects with their
  S3 key and any columns the owner has for them (label, time, key to
  another table).
- **Embedding:** a fixed-length list of numbers that a pre-trained
  model writes for one text, image or clip.
- **Model artifact:** the files of one model version: `trees.json`,
  a SageMaker `model.tar.gz`, an embedding spec, or an app reference.
- **Serving mode:** how a live model scores: `batch` (on a schedule
  over many rows) or `event` (one row when it arrives).
- **Model package:** a SageMaker Model Registry entry for one version.
- **Lineage:** the chain from a model version back to its data version,
  Iceberg snapshot, object manifest, code version and training job.

## Requirements

### Requirement 1: Input kinds are found from the data

**User Story:** As a data owner, I want CEAP to see which of my columns
and files hold text, images or video, so that it can learn from them
without my help.

#### Acceptance Criteria

1. THE profile SHALL tag each column with one input kind. A string
   column SHALL be `text` WHEN its business role is `text`
   (`roles.go:31`) OR all of these hold on the profiled rows: median
   length at least 40 characters, at least 50% distinct values, and at
   least 3 words per value on average. The numbers are chosen
   defaults, stored as settings, and tested on families they were not
   tuned on (Requirement 13).
2. A column that holds S3 URIs or keys of objects SHALL be tagged
   `image` or `video` from the content type and magic bytes of a
   sample of at most 200 objects, never from the column name.
3. AN object set (Requirement 2) SHALL load as a table whose object
   column has kind `image` or `video` the same way.
4. THE input kind SHALL be shown on the Columns tab and stored in the
   profile, and every later rule SHALL read it from there.
5. A column whose kind check reads too few values (under 100 non-empty
   values) SHALL stay `tabular` and the profile SHALL say why.

### Requirement 2: Load images and video as an object set

**User Story:** As a data owner, I want to point CEAP at a folder of
images or clips with a list of what they show, so that they become data
like my tables.

#### Acceptance Criteria

1. THE import (spec 43) SHALL take an S3 prefix plus a manifest. The
   manifest SHALL be CSV or JSON Lines with one row per object and a
   required `key` (S3 key relative to the prefix or a full S3 URI). Any
   other manifest column SHALL load as a normal column.
2. WHEN no manifest is given, CEAP SHALL list the prefix and write a
   manifest with `key`, `bytes`, `modified` and one `folder_1` ..
   `folder_n` column per folder level below the prefix. CEAP SHALL
   NOT treat a folder as a label; the profile and the owner decide what
   a column means, as for any table.
3. THE load SHALL write one Iceberg table per object set with one row
   per object: the manifest columns, `object_uri`, `content_type`,
   `bytes`, and for images `width` and `height`, for video
   `duration_seconds`, `frames_per_second`, `width` and `height`.
4. CEAP SHALL NOT copy the objects. It SHALL read them in place with
   the import role, and refuse a prefix it cannot read with the S3
   error in words.
5. THE load SHALL skip an object it cannot open, count it, and list up
   to 20 skipped keys with the reason on the load card.
6. AN object set SHALL get a data version like a table. A new manifest
   or new objects make a new version. The version SHALL store the
   manifest's SHA-256 and the object count.
7. A manifest key that appears twice SHALL refuse the load with the
   first duplicate key named.

### Requirement 3: Understand text, images and video without tuning

**User Story:** As a reader of the Summary, I want CEAP's brief to say
what my text and media hold, so that I know what it can learn from.

#### Acceptance Criteria

1. FOR a `text` column, the profile SHALL record language share (top 3
   languages), length percentiles (p10, p50, p90), empty share, and
   the share of rows with a near-duplicate value (same embedding within
   cosine 0.02).
2. FOR an `image` or `video` column, the profile SHALL record count,
   format share, size and duration percentiles, and the share of
   objects that failed to open.
3. FOR each non-tabular column, CEAP SHALL embed a sample of at most
   5,000 values (a chosen cap), cluster the embeddings into at most 8
   groups, and ask Bedrock to name each group from at most 5 example
   values of that group. Code SHALL write every number; Bedrock SHALL
   only name groups, as in spec 49.
4. THE brief SHALL name the largest groups of a column only when the
   groups pass a stability check (spec 48c) on two samples. Otherwise
   it SHALL say the column has no clear groups.
5. THE profile SHALL flag a column whose embeddings predict a label
   with AUC 0.99 or more on the sample as a likely leak, using the same
   too-good rule as the gate (`TOO_GOOD_AUC = 0.99`, `brain/outcome.py:34`).
6. NO rule SHALL name a dataset, family, recipe, column or question.

### Requirement 4: One recipe for every input kind

**User Story:** As a data owner, I want a text or image model to be a
recipe like any other, so that I read, change and run it the same way.

#### Acceptance Criteria

1. THE model recipe (spec 50) SHALL accept features of any input kind.
   A feature SHALL name its column and its kind; the kind SHALL come
   from the profile.
2. THE recipe SHALL NOT name a learner or a backend unless the owner
   pins one (Requirement 5.6). The train flow SHALL choose them.
3. THE block chain SHALL stay `data`, `features`, `target`, `train`,
   `judge`, `accept` for train and `score`, `store`, `monitor`,
   `filter`, `select`, `arm`, `send`, `measure` for score. No new block
   SHALL be inserted in the order a person sees; the backend is a
   setting of the train and score blocks.
4. THE recipe page SHALL show in plain words which learners ran, on
   which backend, how each did against the baseline, and which one won.
5. THE purposes SHALL stay `forecast`, `rank`, `classify`, `segment`.
   Milestone 51 SHALL support non-tabular inputs for `classify`,
   `rank` and `segment`. A `forecast` recipe SHALL accept a text input
   only as embedding features; image and video inputs SHALL be refused
   for `forecast` with that reason.

### Requirement 5: The backend rule

**User Story:** As an operator, I want CEAP to pick where a model trains
by one rule I can read, so that the same data always gets the same
choice.

#### Acceptance Criteria

1. THE backend rule SHALL be one function over: the input kinds of the
   features, the labelled row count, the bytes of the weighted sample,
   and the total bytes of objects. It SHALL NOT read a family, dataset,
   recipe or column name.
2. WHEN every feature is `tabular` AND the sample fits one Glue driver
   (at most 5,000,000 rows and at most 2 GB as Arrow, a chosen cap
   below the 8 GB result limit), the rule SHALL pick `xgboost` on
   `glue`, the path of today.
3. WHEN every feature is `tabular` AND the sample does not fit, the
   rule SHALL pick `xgboost` on `sagemaker` with distributed training
   over Parquet in S3, and the run SHALL export the booster to the same
   `trees.json` format, so the scorer does not change.
4. WHEN any feature is `text`, `image` or `video`, the rule SHALL pick
   two candidates: `embed_xgboost` (embeddings from a Bedrock model,
   then XGBoost on Glue or SageMaker by clauses 2 and 3) and `finetune`
   on `sagemaker` with a GPU instance. Both SHALL be judged; the gate
   SHALL pick the winner (Requirement 7). WHEN the recipe also has
   `tabular` features, a third candidate SHALL be `xgboost` on those
   features alone, so a text or media model must beat the same data
   without its text or media.
5. THE rule SHALL write its inputs, its choice and one sentence of why
   into the train block output, and the recipe page SHALL show it.
6. AN owner SHALL be able to pin a learner or a backend in the recipe.
   A pin that the data cannot support (for example `xgboost` alone on
   an `image` feature, or `glue` for `finetune`) SHALL be refused on
   save with the reason.
7. THE rule SHALL refuse a run before any spend WHEN a needed resource
   is missing: a quota of 0 for the instance type, no access to the
   embedding model, or no container image. The reason SHALL name the
   resource and the fix (Requirement 12).
8. COST SHALL be estimated for each candidate and shown, and SHALL NOT
   change which candidates run or which one wins.

### Requirement 6: Training on SageMaker

**User Story:** As an operator, I want SageMaker runs to be part of the
recipe flow, so that they are gated, recorded and stoppable like Glue
runs.

#### Acceptance Criteria

1. THE recipe state machine SHALL run a SageMaker block with
   `sagemaker:createTrainingJob.sync` behind the same budget gate
   reserve and settle as Glue blocks.
2. THE train data SHALL be the same train, calibration and test windows
   as today (`find_cuts`), written by the target block to S3 as Parquet
   (tabular and text) or as a manifest of object URIs per window
   (image and video). The test window SHALL never be sampled.
3. A SageMaker job SHALL run in CEAP's VPC with no internet, read only
   its run's input prefix and the object set's prefix, and write only
   `models/<recipeId>/<version>/`. Its role SHALL be one per stage.
4. CONTAINERS SHALL be AWS Deep Learning Containers or the SageMaker
   built-in XGBoost image, pinned by digest in code. CEAP SHALL NOT
   build or host its own training image in milestone 51.
5. THE training code SHALL be CEAP's own Python, in `jobs/`, packaged as
   a source bundle at deploy and passed to the container as the entry
   point. The same code SHALL run in a local test with a tiny model.
6. A fine-tune run SHALL use a pre-trained model from a pinned source
   (model id plus revision), cached in CEAP's artifacts bucket at
   deploy, so the job needs no internet.
7. EVERY SageMaker job SHALL have a stopping condition from the block
   estimate (at most twice the estimate) and use managed spot training
   with checkpoints when the instance type allows it.
8. THE train block SHALL score the calibration and test windows with
   the trained model inside the same job, and write raw scores per row
   to `executions/<runId>/train/scores/`. The judge SHALL read those,
   so every learner is judged by the same Python code.

### Requirement 7: The same gate for every learner

**User Story:** As a data owner, I want a deep model to pass the same
bar as a tree model, so that a bigger model is used only when it is
better.

#### Acceptance Criteria

1. EVERY candidate SHALL be judged by `trust/bins.py` `judge_cells` and
   `decide` against the rule baseline on the same test rows, with the
   same calibration fit on the calibration window.
2. A candidate SHALL pass only when `decide` passes and the too-good
   rule does not fire.
3. AMONG passed candidates, the winner SHALL be the one with the
   highest main measure. A candidate wins over a cheaper or simpler
   one only when its gap over that one has a 95% lower bound above 0
   on the same resamples. Otherwise the simpler candidate wins, in the
   order `xgboost`, `embed_xgboost`, `finetune`. Simpler means fewer
   moving parts to serve, not lower cost.
4. THE judge output SHALL keep the numbers of every candidate, passed
   or not, and the reason each one lost.
5. WHEN no candidate passes, the champion SHALL stay, and the recipe
   page SHALL say each candidate's failed checks in words.
6. A challenger SHALL beat the champion as today (spec 50 judge bars)
   whatever its learner. A champion of one learner MAY be replaced by
   a challenger of another learner.

### Requirement 8: Serving every model kind

**User Story:** As an operator, I want any live model to score my data
on a schedule and, when I need it, per event.

#### Acceptance Criteria

1. A model whose artifact is `trees.json` SHALL be served as today by
   the batch score job and the Go scorer, including an `embed_xgboost`
   model, whose score step SHALL first embed the new rows with the
   same embedding model and settings stored with the version.
2. A `finetune` model SHALL score in batch with SageMaker Batch
   Transform over the score flow's input, writing per-row scores to the
   same score table shape as today.
3. A recipe with a reactive lane (spec 50 Requirement 17) and a model
   that the Go scorer cannot serve SHALL get a SageMaker real-time
   endpoint, named `ceap-<stage>-<recipeId>`, with the champion's model
   package. The online scorer SHALL call the endpoint for that recipe
   and keep its own dedup, opt-out and arbiter steps.
4. A real-time endpoint SHALL exist only while its recipe has a live
   champion and a reactive lane. Retire, pause or a lane removal SHALL
   delete it. A move of the live pointer SHALL update it with a
   blue/green deployment and roll back when its alarm fires.
5. VIDEO inputs SHALL score per event with SageMaker asynchronous
   inference, because one clip can take longer than a real-time call.
6. THE endpoint SHALL scale between 1 and a chosen maximum of 4
   instances on invocations per instance, and SHALL have alarms on
   errors, latency p99 and model latency.
7. THE batch and event paths SHALL give the same score for the same row
   and version within 1e-5 (tree models) or 1e-3 (networks on GPU),
   proved by a test in each proof.

### Requirement 9: One model registry for both backends

**User Story:** As a reviewer, I want one list of every model version
with how it was made, whichever backend made it.

#### Acceptance Criteria

1. CEAP's `MODEL#` items and the `LIVE` pointer SHALL stay the source of
   truth for versions, champions, moves and rollback.
2. EVERY `MODEL#` item SHALL add: `kind` (model kind), `learner`,
   `backend`, `artifacts` (keys and types), `dataVersion`,
   `snapshotId`, `manifestSha256` for object sets, `codeVersion`,
   `jobArn`, `embedding` (model id and settings, when used),
   `servingModes`, and `packageArn` for SageMaker-served versions.
   Older items SHALL still read, with absent fields shown as "not
   recorded".
3. EVERY version served by SageMaker SHALL also be a SageMaker model
   package in the group `ceap-<stage>-<recipeId>`. Its approval status
   SHALL follow CEAP's moves: `Approved` for the champion, `Rejected`
   for a failed version, `PendingManualApproval` for a passed
   non-champion. Only CEAP's move code SHALL change it.
4. A SageMaker console change to an approval status SHALL be detected
   on the next run and reverted, and the revert SHALL be recorded as a
   self-check issue (Requirement 12).
5. LINEAGE SHALL be readable both ways: from a version to its data
   version, snapshot, manifest, code and job; and from a data version
   to every model version that learned from it.

### Requirement 10: What the Models page reads

**User Story:** As the builder of the Models page (fix round AX), I want
every model kind to record the same fields, so that one page shows any
model without special cases.

#### Acceptance Criteria

1. THE judge and accept blocks SHALL write a `card` for every model
   version, for every kind and learner, with these fields:
   - `purpose` and `kind`;
   - `baseline`: the rule in words, its main measure and the verdict
     (`beats`, `ties`, `loses`) with the gap and its 95% bounds;
   - `evaluation`: a typed object whose `chart` field names its shape:
     `roc_pr` (classify and rank: ROC and PR points, calibration bins),
     `confusion` (classify with more than two classes),
     `backtest` (forecast: actual and forecast per fold),
     `stability` (segment);
   - `explanations`: for tree models the top drivers
     (`rank_drivers`); for text models the top tokens or phrases by
     attribution; for image and video models at most 6 examples with
     a saliency map stored as an image; each with a sentence in words;
   - `examples`: at most 10 test rows or objects, from the highest,
     lowest and wrongest scores, with their label and score, with
     personal values masked as on every page;
   - `gate`: each check, its number, its bar and passed or not;
   - `candidates`: every learner tried, with its gate result;
   - `lineage` (Requirement 9.5);
   - `cost`: Glue, SageMaker and Bedrock USD of the run, as numbers.
2. THE monitor block SHALL append one health point per score run to
   `HEALTH#<recipeId>#<version>`: drift share, score mean, row count
   and, when labels arrive, the live main measure. For text and media
   inputs, drift SHALL be measured on embedding cluster shares
   (Requirement 3.3).
3. THE card SHALL have a JSON schema in
   `services/internal/models/modelrecipe/contracts/` and Python SHALL
   validate it as other block outputs.
4. THE Models page SHALL be named as the consumer of these fields.
   Milestone 51 SHALL NOT redesign that page.

### Requirement 11: A customer's own model as a code app

**User Story:** As a data owner with my own SageMaker model, I want
CEAP to use it in a recipe, so that I keep my model and get CEAP's
gate, arms and measure.

#### Acceptance Criteria

1. AN app MAY fill the `train` block with runtime `sagemaker` (a
   training image and entry the app names) or fill the `score` block
   with runtime `sagemaker-endpoint` (an endpoint name in the same
   account).
2. AN endpoint app SHALL declare its input columns and output field. On
   install CEAP SHALL call the endpoint once with a contract-test row
   and refuse the app when the reply does not match.
3. AN endpoint app SHALL be judged by the experiment flow's holdout
   test on the same later window as CEAP's own model (spec 50,
   "Code apps for blocks"), and SHALL be used only when it passes.
4. CEAP SHALL call an app endpoint only with the block's declared input
   columns, with the `__h` hashed key for person units, never a raw
   personal value.
5. CEAP SHALL NOT create, update or delete an app's endpoint.

### Requirement 12: CEAP checks itself

**User Story:** As an operator, I want CEAP to tell me by itself when it
picked the wrong backend, kept a model that lost, or misses a resource.

#### Acceptance Criteria

1. AFTER each train run, CEAP SHALL recompute the backend rule from the
   run's measured inputs and record a quality issue (`FixBy: "ceap"`)
   WHEN the recorded choice differs, WHEN a text, image or video
   feature was dropped by any step, or WHEN a Glue sample hit the
   driver cap.
2. CEAP SHALL record a quality issue WHEN a live champion's last gate
   result is not `beats` against the baseline, WHEN a `finetune` model
   is champion while an `embed_xgboost` candidate on the same run had
   a gap not separated from it (Requirement 7.3), or WHEN the live
   measure from labels falls below the baseline for 2 score runs.
3. A daily check SHALL list every resource a live recipe needs (quota,
   embedding model access, container digest, role, endpoint, model
   package) and record a quality issue for each missing or drifted one,
   with the resource and the fix in words.
4. EACH self-check SHALL have a test that plants the fault on a fixture
   and sees the issue, and a dev check that plants it live.

### Requirement 13: Proofs on data the work is not tuned on

**User Story:** As the owner, I want each new kind proven on public
data nobody tuned for, so that I trust it on my customers' data.

#### Acceptance Criteria

1. THREE proof families SHALL be loaded on dev through the normal
   import, with no code or rule written for them:
   - text: the public consumer complaint database of the US Consumer
     Financial Protection Bureau (public domain), with its narrative
     text column;
   - image: EuroSAT RGB (MIT licence, 27,000 labelled 64x64 images, 10
     land-use classes);
   - video: HMDB51 (6,766 clips, 51 actions; licence to confirm before
     load, see design "Proof datasets").
2. FOR each family, one recipe SHALL be made from the owner's words
   (spec 50 prompt to recipe), SHALL train both candidates, pass its
   gate against the baseline, score in batch, and show its card on the
   recipe page and the Models page.
3. AT least one proof SHALL also run per event through an endpoint and
   show the same score as batch (Requirement 8.7).
4. THE thresholds of Requirement 1 and the backend rule SHALL be fixed
   before any proof family is loaded, and SHALL NOT change during the
   proofs. A change after that SHALL be proven again on a fourth family.
5. THE proof report SHALL give the measured numbers per family, the
   cost of each run, and the wall time.
6. ONE tabular family that runs today SHALL be trained again after the
   change and SHALL keep its backend (`glue`) and its numbers within
   0.01 of the last run.

### Requirement 14: Limits and safety

**User Story:** As an operator, I want the new paths to be safe to run
in a customer's own account.

#### Acceptance Criteria

1. EVERY Bedrock and SageMaker call SHALL be recorded in the cost
   ledger with its family, as Bedrock calls are today
   (`platform/llm/metered.go`).
2. A text value SHALL pass the personal-data guard before it is sent to
   Bedrock or a training job; a column the guard tags as personal SHALL
   not be embedded or trained on. The guard is Go today
   (`platform/llm/guard.go`, `personal.FindInText`); the jobs SHALL use
   the same patterns, read from one shared file, not a second copy.
3. NO new path SHALL send data out of the account.
4. A needed quota that is 0 SHALL be named on the Settings page with
   the exact quota name and value to ask for. CEAP SHALL NOT ask for a
   quota raise by itself.
5. AT most 2 SageMaker training jobs and 1 transform job per account
   SHALL run at once by default (a setting).

### Requirement 15: Docs in every push

**User Story:** As a reader of the repo, I want the docs to say what is
built, so that the README and docs never lag the code.

#### Acceptance Criteria

1. EACH lane SHALL update, in the same push as its code, the README
   where it states what CEAP does, `docs/13-how-ceap-learns.md` (the
   lifecycle and terms), `docs/02-hld.md` (architecture),
   `docs/04-implementation-plan.md` (the milestone row's state) and
   this spec's `tasks.md` check box.
2. EACH lane's done check SHALL include that the docs it names are
   changed and that the doc link check passes. `make check` has no doc
   link check today (`Makefile:39`, `scripts/check-files.sh`); the
   integrator SHALL add one that fails on a relative link to a missing
   file in `README.md`, `docs/` or `.kiro/specs/`.
3. THE spec push SHALL list milestone 51 as planned in the README docs
   map and in `docs/04-implementation-plan.md`.

### Requirement 16: Public repo rules

1. CODE, docs and commits SHALL carry no personal information, no
   company or work terms, and no credentials, and SHALL use the
   personal git identity.
2. NO code or rule SHALL name a proof dataset or family.
