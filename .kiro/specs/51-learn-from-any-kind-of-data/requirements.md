# Requirements Document

## Introduction

Milestone 51, **Learn from any kind of data**, lets CEAP learn from
tables, text, images and video with one training and serving layer. The
layer runs on Glue or on SageMaker. A general rule picks the backend
from the data and the purpose, never from a family name. Every purpose
(`classify`, `event`, `rank`, `segment`) learns from every input kind;
`forecast` takes text as embedding features only.

The owner's intent (2026-12-24): CEAP is a platform, so it must not
limit itself to small XGBoost trees on Glue. It must learn from text,
images and video. Models are the heart of CEAP. The design is generic
and ready for production. Cost is noted on every page and in every
option table and never picks the winner; the stage budget still holds
as a safety limit that the owner sets.

This overrides one reason of milestone 42, Requirement 3 ("one training
path ... no SageMaker to pay for"). Milestone 51 keeps one codebase in a
different way: one recipe, one block chain, one gate, one registry and
one Models page, with two backends under them.

**The Glue path stays exactly as it is** (owner, 2026-12-24 20:25Z).
Milestone 51 SHALL NOT change Glue training (`brain/outcome.py`,
`brain/generic.py`, `learn.py`, the Glue train and score jobs), the Glue
judge (`trust/bins.py`, `blockrun/judge.go` for today's outputs),
`trees.json` or the behaviour of the Lambda scorers (the Go scorer and
the recipe events lane for tree models). The SageMaker path is added
beside it in new files, and shared files get only append-only hooks. A
recipe whose features are all tabular and fit one Glue driver runs the
same flow as today, with the same numbers.

**Phase 0 comes first** (Requirement 17): SageMaker is proven on dev on
today's quotas before any build lane starts.

Spec only. Milestone 51 depends on milestones 38 to 50 as built on
`develop` at c6cfa1d2 (2026-12-24) and on fix round AX's Models page
(`ModelView`). Revision 2 (2026-12-24) folds the review of revision 1;
the design lists each fold.

### What CEAP has today, checked in code on 2026-12-24

- **One learner, XGBoost on Glue, with judging fused in.**
  - The train block routes by purpose: `forecast`, `column`, `event`,
    `segment`, `rank` (`jobs/src/ceap_jobs/blocks/train.py` `run_train`).
    A classify or event train calls `brain.outcome.learn`.
  - `learn` (`brain/outcome.py:453-523`) does everything in one call:
    windows, counts, frequency codes, sampling (`draw_sample`, capped
    at `MAX_SAMPLE` 5,000,000, lines 109-128), leak search, feature cap,
    XGBoost search, isotonic calibration, rule, test scoring and
    `judge_cells` (line 497). No step judges scores that another
    backend wrote.
  - Windows are cut only on `label_time` quantiles 0.6 and 0.8
    (`find_cuts`, lines 82-83). `check_counts` (lines 98-106) refuses
    a train window with under 500 positives or 500 negatives
    (`MIN_TRAIN`) and a test window with under 100 positives
    (`MIN_TEST_POSITIVES`).
  - The gate is binary: `trust/bins.py` `judge_cells` and `decide`
    (lines 113-158). A test AUC of 0.99 or more fails as a leak
    (`flag_too_good`, `outcome.py:526-530`).
  - Rank trains through `blocks/rank.py` `run_train` and is judged by
    `rankBar` 0.02; segment trains with scikit-learn and is judged by
    ARI between halves, `segmentBar` 0.8 (`services/cmd/blockrun/judge.go:17-21`,
    74-79). The judge block only reads the `measured` numbers that the
    train job wrote (`judge.go:58-69`).
- **Features are numbers, categories, clock and history only.**
  `list_features` keeps `r_`, `c_`, `t_`, `h_` (`brain/generic.py:140-141`);
  `rank_features` keeps the top 200 by variance (`MAX_FEATURES`,
  lines 13, 166-172). A text column is never a feature, though the
  business roles know a `text` role (`understand/business/roles.go:31`).
- **Baseline words name a domain.** `card_rule` writes "the card's
  90-day mean" and "fraud rate" (`outcome.py:302-315`).
- **Budget gate.** The gate's stage limit is `StageGlueUSD`
  (`platform/org/limits.go:364-371`), read from `CEAP_DATA_JOBS_USD`,
  which comes from the stage config `limits.dataJobsUsd` and falls back
  to `monthlyBudgetUsd` (`infra/lib/stage-config.ts:151`). The train
  block reserves 0.50 USD (`services/cmd/blockrun/train.go:27`).
- **Event serving.** The reactive lane scores in
  `services/internal/models/recipeevents/lane.go:169-190`. It keeps only
  numeric record fields (`numbers`, lines 203-215), passes no lookup to
  `registry.MergeFeatures`, builds no `c_` or `h_` features and applies
  no calibrator. Batch scoring applies the calibrator
  (`outcome.py:367-385`). Batch and event scores of one row can differ
  today.
- **Health.** `HEALTH#<ref>` / `T#<dataVersion>` holds one `Record` per
  model and data version with `Drift`, `Labels`, `Ladder` and more
  (`models/health/health.go:22-45`), written by `monitor/health.py:59-64`
  and `score/online.py:173`, read by `platform/store/health.go:45`.
  `Drift.Features` items carry a `Kind` (lines 95-107).
- **Model storage.** `MODEL#` items (`modelrecipe/store.go`) with
  `version`, `ref`, `path`, `judgeKey`, `passed`; files under
  `models/<recipeId>/<version>/`; the `LIVE` pointer; moves in
  `modelrecipe/move.go`.
- **The Models page.** Fix round AX (worktree `fixAX`, not merged on
  2026-12-24) adds `GET /models/{name}/view` returning `ModelView`:
  `kind` (classifier, forecast, segments, ranker, other), `verdict`
  (`beats`, `loses`, `no_baseline`, `not_trained`), `chart`
  (`roc_gains`, `forecast`, `segments`, `none`), `drivers`, `examples`
  (group counts for people), `versions`, `health`, `lineage` (with a
  `split` text) and `absent` blocks. It adds `trust/curves.py`
  `build_curves`.
- **Personal data.** Go finds personal values in text
  (`ingest/personal/text.go`, used by `platform/llm/guard.go`); Python
  tags personal columns (`ceap_jobs/personal/detect.py`). They hold
  separate pattern lists.
- **SageMaker is gone from CEAP** since milestone 42.

### What the dev account allows, read on 2026-12-24

Read live by the owner on 2026-12-24 about 20:25Z (dev, us-east-1):
SageMaker training on GPU 1 per type (`ml.g4dn` and `ml.g5`, `xlarge` to
`16xlarge`); training `ml.m5.xlarge` 15 (revision 1); endpoints 1-2 per
GPU type, `ml.m5.xlarge` 30 (revision 1); batch transform and
processing 0 for every GPU type; batch transform `ml.m5.xlarge` 4. The
owner asked for 1 `ml.g4dn.xlarge` and 1 `ml.g5.xlarge` for transform
and for processing (pending). Not read: spot training quotas (phase 0
reads them). Budget: dev spent 43.62 USD this month against the 20 USD
`ceap-dev-monthly` alert budget; the account `BurnerBudget` is 1000 USD.
Bedrock embedding models:
`amazon.titan-embed-text-v2:0`, `amazon.titan-embed-image-v1`,
`cohere.embed-v4:0`, `amazon.nova-2-multimodal-embeddings-v1:0`.

### Glossary

- **Input kind** (`inputKind`): what one model input holds: `tabular`,
  `text`, `image` or `video`. A recipe may mix kinds. The model's
  `inputKind` is one value: one of these or `mixed`.
- **Model kind** (`kind`): AX's `ModelView.kind`, from the purpose:
  `classifier`, `forecast`, `segments`, `ranker`.
- **Learner:** `xgboost`, `embed_xgboost` (frozen embeddings as
  features, then XGBoost), `finetune` (a pre-trained network trained
  further), `embed_kmeans` (segments on embeddings) or `app`.
- **Backend:** `glue` or `sagemaker`.
- **Candidate:** one learner on one backend that a train run tries.
- **Split:** how rows fall into train, calibration and test windows:
  `time` or `hash`.
- **Object set:** image or video files in S3, listed by a manifest,
  loaded as a table with one row per object or per object segment.
- **Segment row:** a manifest row that names a time span of one video
  object (`start_seconds`, `end_seconds`).
- **Card:** `card.json`, the stored form of the `ModelView` parts of
  one model version.
- **Family role:** the one IAM role that SageMaker jobs of one family
  run with.

## Requirements

### Requirement 1: Input kinds are found from the data

**User Story:** As a data owner, I want CEAP to see which of my columns
and files hold text, images or video, so that it can learn from them
without my help.

#### Acceptance Criteria

1. THE profile SHALL tag each column with one `inputKind`. A string
   column SHALL be `text` WHEN its business role is `text` OR all of
   these hold on the profiled rows: median length at least 40
   characters, at least 50% distinct values, and at least 3 words per
   value on average. The numbers are chosen defaults in one settings
   file, frozen before any proof (Requirement 13.4).
2. A column that holds S3 URIs or keys of objects SHALL be tagged
   `image` or `video` from the magic bytes of a sample of at most 200
   objects, with the content type as a tie-break, never from the name.
3. AN object set SHALL load as a table whose object column is tagged
   the same way.
4. THE profile SHALL store `inputKind`, the Columns tab SHALL show it,
   and every later rule SHALL read it from the profile.
5. A column with under 100 non-empty values SHALL stay `tabular` and
   the profile SHALL say why.
6. THE profile SHALL record whether the table has an event-time column:
   a time column, not the label, with at least 20 distinct days among
   labelled rows. WHEN the profile is given the label column (the job
   argument `--label_column` or the table property `ceap.label_column`),
   it counts only rows with a label. WHEN no label is set yet, it counts
   every non-empty row and says so. The split (Requirement 6.2) reads it,
   SHALL count the days again among labelled rows, and SHALL refuse a
   column derived from the label.

### Requirement 2: Load images and video as an object set

**User Story:** As a data owner, I want to point CEAP at a folder of
images or clips with a list of what they show, so that they become data
like my tables.

#### Acceptance Criteria

1. THE import (spec 43) SHALL take an S3 prefix plus an optional
   manifest, CSV or JSON Lines, with a required `key` (relative to the
   prefix, or a full S3 URI) and any other columns, which load as normal
   columns.
2. A manifest row MAY name `start_seconds` and `end_seconds` of a video
   object. Such a row is a segment row: CEAP reads only that span, and
   the object `key` is its group for the split (Requirement 6.2).
3. WITHOUT a manifest, CEAP SHALL list the prefix and write `key`,
   `bytes`, `modified` and one `folder_1` .. `folder_n` column per
   folder level. A folder is never a label by itself.
4. THE load SHALL write one Iceberg table per object set: the manifest
   columns, `object_uri`, `content_type`, `bytes`, image `width` and
   `height`, video `duration_seconds`, `frames_per_second`, `width`,
   `height`.
5. CEAP SHALL NOT copy objects. It SHALL read them in place with the
   import role and refuse a prefix it cannot read with the S3 error in
   words.
6. THE load SHALL skip an object it cannot open, count it, and list up
   to 20 skipped keys with the reason on the load card.
7. AN object set SHALL get a data version with the manifest's SHA-256
   and the object count. A row key (the `key`, plus the span for segment
   rows) that appears twice SHALL refuse the load and name it.

### Requirement 3: Understand text, images and video without tuning

**User Story:** As a reader of the Summary, I want CEAP's brief to say
what my text and media hold, so that I know what it can learn from.

#### Acceptance Criteria

1. FOR a `text` column, the profile SHALL record the top 3 languages
   and their shares (from a pinned offline detector, Requirement 14.6),
   length percentiles (p10, p50, p90), empty share, and near-duplicate
   share (cosine distance at most 0.02).
2. FOR an `image` or `video` column, the profile SHALL record count,
   format share, size and duration percentiles, and the failed-open
   share.
3. FOR each non-tabular column, CEAP SHALL embed a sample of at most
   5,000 values, cluster them into at most 8 groups, and ask Bedrock to
   name each group from at most 5 examples. Code writes every number;
   Bedrock only names groups.
4. THE brief SHALL name groups only when they pass the stability check
   of spec 48c on two samples.
5. THE profile SHALL flag an embedding column that alone predicts a
   label with AUC 0.98 or more (`LEAK_AUC`) as a likely leak.
6. NO rule SHALL name a dataset, family, recipe, column or question.

### Requirement 4: One recipe for every input kind and purpose

**User Story:** As a data owner, I want a text or image model to be a
recipe like any other, so that I read, change and run it the same way.

#### Acceptance Criteria

1. A recipe feature SHALL name its column and `inputKind`, read from the
   profile.
2. THE recipe SHALL NOT name a learner or backend unless the owner pins
   one (Requirement 5.6).
3. THE block chain SHALL stay as in spec 50. The backend is a setting of
   the train and score blocks, and the judge step after the candidates
   is part of the train block as a person sees it.
4. THE recipe page SHALL say in words which learners ran, on which
   backend and split, how each did against the baseline, and which won.
5. EVERY purpose SHALL accept every input kind: `classify` (binary or
   multi-class, Requirement 7.7), `event`, `rank` and `segment`.
   `forecast` SHALL accept text as embedding features and refuse image
   and video inputs with that reason. Non-tabular inputs and multi-class
   labels train on the SageMaker path only; the Glue path keeps today's
   purposes and inputs.

### Requirement 5: The backend rule

**User Story:** As an operator, I want CEAP to pick where a model trains
by one rule I can read, so that the same data always gets the same
choice.

#### Acceptance Criteria

1. THE backend rule SHALL be one pure function over: the purpose, the
   input kinds, the labelled rows in train and calibration before any
   sampling, the estimated bytes of those rows including embedding
   columns, and the bytes of objects. It SHALL NOT read any name.
2. WHEN every feature is `tabular` AND the labelled rows are at most
   5,000,000 AND their bytes are at most 2 GB AND the label is binary,
   the rule SHALL pick `xgboost` on `glue`, and the recipe SHALL run
   today's flow unchanged (no candidate Map, no judge step).
3. WHEN every feature is `tabular` AND clause 2 fails, the rule SHALL
   pick `xgboost` on `sagemaker`, which trains on the full train window
   with no sampling, and exports the booster to `trees.json`.
4. WHEN any feature is not `tabular`, the candidates SHALL be, by
   purpose:
   - `classify`, `event`, `rank`: `embed_xgboost` on SageMaker and
     `finetune` on SageMaker GPU; plus `xgboost` on the tabular features
     alone WHEN the recipe has any (today's Glue run, unchanged, WHEN
     clause 2 holds for those features, else SageMaker);
   - `segment`: `embed_kmeans` on SageMaker, plus today's k-means on the
     tabular features alone WHEN the recipe has any;
   - `forecast`: `embed_xgboost` on SageMaker only.
   A multi-class label on tabular features SHALL train `xgboost` on
   SageMaker.
5. THE rule SHALL write its inputs, candidates and one sentence of why
   into the train output; the recipe page SHALL show it.
6. AN owner MAY pin a learner or backend. A pin the data cannot support
   SHALL be refused on save with the reason.
7. PREFLIGHT SHALL refuse a run before any spend WHEN a needed resource
   is missing (quota 0, no embedding model access, no image digest, no
   family role) OR WHEN the run's estimate would pass the remaining
   stage compute budget (Requirement 14.4). The reason names the
   resource or the budget and the fix.
8. COST SHALL be estimated per candidate and shown, and SHALL NOT change
   which candidates run or which wins.

### Requirement 6: Training on SageMaker

**User Story:** As an operator, I want SageMaker runs to be part of the
recipe flow, so that they are gated, recorded and stoppable like Glue
runs.

#### Acceptance Criteria

1. THE recipe state machine SHALL run a SageMaker candidate with
   `sagemaker:createTrainingJob.sync` behind the same budget gate
   reserve and settle as Glue blocks, and SHALL take an account-wide
   SageMaker slot (Requirement 14.5) first.
2. ON the SageMaker path, the split SHALL be one general rule: `time`
   (the same `label_time` quantiles 0.6 and 0.8 as Glue) WHEN the profile
   found an event-time column (Requirement 1.6), ELSE `hash`: a seeded
   SHA-256 of the group key (the object `key` for segment rows, else the
   entity key) cut at 0.6 and 0.8. The card SHALL record the split in
   words. The test window is never sampled. The Glue path keeps
   `find_cuts`, so a tabular table with no time is still refused there.
3. A SageMaker job SHALL run in CEAP's VPC with no internet, with the
   role of its family (Requirement 14.7). The role SHALL read only that
   family's object prefixes and run inputs and write only that family's
   model prefixes.
4. IMAGES SHALL be AWS Deep Learning Containers or the built-in XGBoost
   image, pinned by digest in code. CEAP builds no image in milestone 51.
5. THE training and inference code SHALL be CEAP's own Python in
   `jobs/src/ceap_jobs/deep/`, shipped as a source bundle; the same
   `deep/infer.py`, including the calibrator, SHALL score in the
   training job, in `model.tar.gz` for Batch Transform, and on the
   endpoint.
6. A fine-tune SHALL start from a pre-trained base pinned by id and
   revision, with a licence that allows commercial use, cached in CEAP's
   artifacts bucket at deploy.
7. EVERY SageMaker job SHALL stop at twice its estimate and use managed
   spot training with checkpoints when the quota allows it.
8. A SageMaker candidate SHALL write raw scores per row for the
   calibration and test windows to `sagemaker/<familyId>/<runId>/scores/`.

### Requirement 7: The same gate for every learner

**User Story:** As a data owner, I want a deep model to pass the same
bar as a tree model, so that a bigger model is used only when it is
better.

#### Acceptance Criteria

1. WHEN a run has a SageMaker candidate, training SHALL be fit (each
   SageMaker candidate writes raw calibration and test scores) plus one
   judge step, a new Glue job entry after the candidate Map. The judge
   step SHALL import today's `fit_isotonic`, `build_rule`, `apply_rule`,
   `build_cells`, `judge_cells` and `decide` read-only and judge every
   candidate with them: binary classify and event by `judge_cells` and
   `decide`, multi-class by the multi-class gate, rank by today's rank
   measures and bar, segment by ARI. A Glue candidate in the same run
   SHALL be today's `learn`, unchanged; the judge step re-scores its test
   window from its stored `trees.json` and calibrator with today's
   `score_rows` to compare it. `brain/outcome.py` SHALL NOT change.
2. A candidate SHALL pass only when its purpose's gate passes and the
   too-good rule does not fire.
3. AMONG passed candidates, a more complex one SHALL win only when its
   gap over the simpler one has a 95% lower bound above 0 on the same
   resamples; the order is `xgboost`, `embed_xgboost`, `finetune` (and
   tabular k-means, `embed_kmeans`). For classify, the pairwise gap SHALL
   reuse `judge_cells` with candidate A in the model slot and candidate
   B in the rule slot over the same test rows.
4. THE judge output SHALL keep every candidate's numbers and why each
   lost.
5. WHEN no candidate passes, the champion SHALL stay and the recipe page
   SHALL name each failed check.
6. A challenger SHALL beat the champion as in spec 50, whatever its
   learner.
7. A MULTI-CLASS gate SHALL judge a label with 3 to 50 values. Each
   class SHALL meet the binary minimums (500 rows in train, 100 in
   test); classes below them fold into one `other` class, which is kept
   only if it meets them too; at least 2 classes SHALL remain, else the
   run is refused with the counts. The baseline is the rule's class (or
   the train class shares when no rule exists). It passes WHEN, over
   1,000 resamples of test rows, the lower bounds of the macro one-vs-rest
   AUC gap and of the log-loss skill are above 0, AND the top-label
   calibration error is at most 0.05.
8. THE too-good rule SHALL stay. For a model that reads a non-tabular
   input, a test AUC of 0.99 or more SHALL pass only WHEN a metadata-only
   model (the object's own columns: bytes, format, size, duration, key
   text, folders) stays below `LEAK_AUC`; else it fails as a leak.
9. THE card SHALL show baseline words built from column roles, with no
   domain words, for every version. `card_rule` stays as it is; its
   stored words are kept in the run output and are not shown on the card.

### Requirement 8: Serving every model

**User Story:** As an operator, I want any live model to score my data
on a schedule and, when I need it, per event, with the same score.

#### Acceptance Criteria

1. A Glue-trained `trees.json` model SHALL be served as today. A
   SageMaker-trained tabular `xgboost` version SHALL write the same
   `trees.json` format, so today's score job and Go scorer serve it with
   no change.
2. AN `embed_xgboost`, `finetune` or multi-class version SHALL score in
   batch with SageMaker Batch Transform running `deep/infer.py` (embedding
   first when the version uses it), writing today's score table shape.
   Batch Transform SHALL run on CPU `ml.m5.xlarge` until a GPU transform
   quota exists.
3. A SageMaker-trained version served per event SHALL build its
   features through one new shared step: the version's frequency codes,
   clock features, the unit's history from the online feature items,
   embeddings when used, and the version's calibrator, writing `score`
   and `chance` as batch does. The recipe events lane SHALL call it only
   for versions whose `backend` is `sagemaker`, through an append-only
   branch; tree versions trained on Glue keep today's event scoring.
4. TODAY's tree event path is not changed. Its gap to batch (no codes,
   history or calibrator) SHALL be measured on sampled rows by a
   read-only self-check (Requirement 12.3) and shown; fixing it is left
   to the owner. For a SageMaker-trained tree version, batch and event
   SHALL agree within 1e-5, proven before any network is served per
   event.
5. A recipe with a reactive lane and a network champion SHALL get a
   SageMaker real-time endpoint `ceap-<stage>-<recipeId>` (async
   inference for video). It exists only while the recipe has a live
   champion and a reactive lane.
6. A move SHALL write `LIVE` first. The endpoint and the model package
   SHALL then sync from the move, asynchronously. The event lane SHALL
   compare the endpoint's version with `LIVE` and refuse on a mismatch
   with both versions in words.
7. AUTOSCALING SHALL run from 1 to the smaller of 4 and the quota left
   for an update; WHEN the quota cannot hold a blue/green copy, the
   update SHALL be rolling. Alarms on errors, latency p99 and model
   latency SHALL roll an update back.
8. NETWORK parity SHALL hold within 1e-3 between batch and event, proved
   in each proof that serves per event.

### Requirement 9: One model registry for both backends

**User Story:** As a reviewer, I want one list of every model version
with how it was made, whichever backend made it.

#### Acceptance Criteria

1. `MODEL#` and `LIVE` SHALL stay the source of truth.
2. EVERY `MODEL#` item SHALL add `inputKind`, `learner`, `backend`,
   `split`, `artifacts`, `dataVersion`, `snapshotId`, `manifestSha256`,
   `codeVersion`, `jobArn`, `embedding`, `servingModes`, `packageArn`.
   Older items read with absent fields as "not recorded".
3. EVERY SageMaker-served version SHALL also be a model package in
   `ceap-<stage>-<recipeId>`, with approval following CEAP's moves. Only
   the registry sync changes it.
4. A console change to an approval SHALL be reverted on the next check
   and recorded as a self-check issue.
5. LINEAGE SHALL read both ways: version to data version, snapshot,
   manifest, code and job; data version to every model version.

### Requirement 10: The Models page contract

**User Story:** As a reader of the Models page, I want every model of
any input kind to show on the same page, so that models are the centre
of CEAP.

#### Acceptance Criteria

1. AX's `ModelView` SHALL be the Models page contract of record.
   `card.json` SHALL be the stored form of its parts for one version:
   `verdict` (AX's states), `chart`, `drivers`, `examples`, `lineage`
   (with `split`), plus `purpose`, `inputKind`, `learner`, `backend`,
   `candidates` (each with its gate result), `gate` (each check, number,
   bar) and `cost` (Glue, SageMaker, Bedrock USD).
2. `ModelViewChart.kind` SHALL gain `confusion` (multi-class),
   `saliency` (images: up to 6 images with a heat map) and
   `clip_frames` (video: up to 6 clips with the frames that drove the
   score). `roc_gains` SHALL reuse AX's `build_curves`; multi-class adds
   one-vs-rest curves from the same function.
3. `ModelViewExamples` SHALL keep group counts for people rows and gain
   optional `objects` (key, label, score, signed thumbnail) for object
   rows; text is cut to 280 characters and guarded.
4. THE `ModelView` builder SHALL read `card.json` when present and fall
   back to AX's recorded outputs; the card's JSON schema SHALL live in
   `modelrecipe/contracts/` and Python SHALL validate it.
5. HEALTH SHALL extend the existing `HEALTH#<ref>` / `T#<dataVersion>`
   record: the recipe model's `ref`, its `modelVersion`, and for
   non-tabular inputs a `Drift.Features` item of kind `embedding_share`
   (group shares against the train window). No second key family.

### Requirement 11: A customer's own model as a code app

**User Story:** As a data owner with my own SageMaker model or training
code, I want CEAP to use it in a recipe, so that I keep my model and
get CEAP's gate, arms and measure.

#### Acceptance Criteria

1. AN app MAY fill the train block with runtime `sagemaker` (an image
   and entry the app names) or the score block with
   `sagemaker-endpoint` (an endpoint in the same account).
2. EACH app install SHALL get its own role. A `sagemaker` app job SHALL
   run with `EnableNetworkIsolation`, receive data only through its input
   channels. The role SHALL read and write only its install's run prefixes
   in S3, and SHALL use the owner bucket's KMS key only through S3 on that
   bucket (`kms:ViaService`); with S3 Bucket Keys the key sees the bucket,
   so the S3 rights are what keep the role to its prefixes.
3. A `sagemaker` app SHALL be a candidate judged by the same gate.
4. AN endpoint app SHALL pass an install-time contract call and the
   holdout test of spec 50, and SHALL get only declared columns with the
   `__h` hashed key for people.
5. CEAP SHALL NOT create, update or delete an app's endpoint.
6. CDK assertion tests SHALL prove the role scope, network isolation and
   KMS grant.

### Requirement 12: CEAP checks itself

**User Story:** As an operator, I want CEAP to tell me by itself when it
picked the wrong backend, kept a model that lost, or misses a resource.

#### Acceptance Criteria

1. AFTER each train run, CEAP SHALL recompute the backend rule from the
   measured inputs and record a quality issue (`FixBy: "ceap"`) WHEN the
   choice differs, WHEN a non-tabular feature was dropped by any step,
   or WHEN the labelled rows passed the Glue limit but the run trained
   on Glue.
2. CEAP SHALL record an issue WHEN a live champion's verdict is not
   `beats`, WHEN a complex winner was not separated, or WHEN the live
   measure from labels falls below the baseline for 2 score runs.
3. CEAP SHALL record an issue WHEN the endpoint's version differs from
   `LIVE` for over 30 minutes, WHEN batch and event scores of sampled
   rows break the parity tolerance (for today's tree event path too,
   as a read-only measure), or WHEN more than 20% of a text
   column's values had a personal value masked.
4. A daily check SHALL list every resource a live recipe needs (quota,
   model access, image digest, family role, endpoint, package) and
   record each missing or drifted one with the fix in words.
5. EACH check SHALL have a fixture test that plants the fault and a dev
   check that plants it live.

### Requirement 13: Proofs on data the work is not tuned on

**User Story:** As the owner, I want each kind and purpose proven on
public data nobody tuned for, so that I trust it on my customers' data.

#### Acceptance Criteria

1. THREE families SHALL be loaded on dev through the normal import, with
   no code or rule written for them:
   - text: the US CFPB Consumer Complaint Database (public domain), with
     its narrative column;
   - image: EuroSAT RGB (MIT; Copernicus Sentinel data terms apply);
   - video: MEVA activity segments (CC BY 4.0, Kitware and IARPA), from
     the public annotations and videos.
2. THE recipes, made from the owner's words: text `classify` (binary),
   `rank` and `event`; image `classify` (multi-class) and `segment`;
   video `classify` (multi-class). Each SHALL train all its candidates,
   pass its gate, score in batch and show on the Models page.
3. IN the text and image classify proofs, the `finetune` candidate SHALL
   pass the gate on its own; every proof reports each candidate's result
   even when it does not win.
4. THE thresholds of Requirement 1, the split, the gates and the backend
   rule SHALL be frozen in one commit before any proof load. A change
   after that SHALL be proven again on a fourth family.
5. THE text `event` proof SHALL show batch and event parity
   (Requirement 8.8). The split proof SHALL show `time` on the video
   family and `hash` on the image family.
6. ONE tabular family that runs today SHALL be trained again on the same
   data version and Iceberg snapshot, keep `glue`, and keep its numbers
   within 0.01.
7. THE proof report SHALL give numbers, cost and wall time per run, and
   the attribution each licence asks for.

### Requirement 14: Limits and safety

**User Story:** As an operator, I want the new paths to be safe to run
in a customer's own account.

#### Acceptance Criteria

1. EVERY Bedrock and SageMaker call SHALL be recorded in the cost ledger
   with its family.
2. A text value SHALL pass the personal-data guard before it is embedded
   or trained on; a matched personal value SHALL be masked and the rest
   used; a column tagged personal SHALL not be used. Go and Python SHALL
   read the patterns from one shared file.
3. NO path SHALL send data out of the account.
4. THE gate SHALL add an all-compute limit beside today's Glue limit:
   Glue, SageMaker training, transform and processing, Bedrock, and
   endpoint hours (reserved per day while an endpoint exists) all count
   against it. Today's Glue limit and its checks stay as they are. The
   stage compute budget is an owner setting in the stage config
   (`limits.computeUsd`); CEAP chooses no figure, and a stage with no
   figure starts no SageMaker or Bedrock-batch task.
5. SAGEMAKER jobs SHALL take a slot from one account-wide count per
   instance type and capacity type, with its maximum from the quota that
   preflight read; a `ResourceLimitExceeded` SHALL retry with backoff.
6. EVERY library that runs offline SHALL be pinned with its licence
   (language detector, fine-tune bases, video decoder).
7. SAGEMAKER jobs of one family SHALL run with that family's role,
   created by CEAP under a permissions boundary and a fixed path, scoped
   to the family's prefixes.
8. A needed quota that is 0 SHALL be named on the Settings page with the
   quota name and value to ask for. CEAP SHALL NOT ask by itself.

### Requirement 15: Docs in every push

1. EACH lane SHALL update, in the same push as its code, the README
   where it states what CEAP does, `docs/13-how-ceap-learns.md`,
   `docs/02-hld.md`, the milestone 51 row of
   `docs/04-implementation-plan.md` and its `tasks.md` check box.
2. EACH lane's done check SHALL say that the docs it names changed and
   that the doc link check passes; the integrator adds the doc link
   check to `make check` (it has none today, `Makefile:39`).
3. THE spec push SHALL list milestone 51 as planned in the README docs
   map and in `docs/04-implementation-plan.md`.

### Requirement 16: Public repo rules

1. CODE, docs and commits SHALL carry no personal information, no
   company or work terms, no credentials, and use the personal git
   identity.
2. NO code or rule SHALL name a proof dataset or family.

### Requirement 17: Phase 0, prove SageMaker works on dev

**User Story:** As the owner, I want SageMaker proven on dev with small
runs before any build lane starts, so that the build rests on measured
facts.

#### Acceptance Criteria

1. PHASE 0 SHALL run before 51i and SHALL fit today's dev quotas: GPU
   training 1 per type, GPU endpoints 1-2, CPU batch transform
   `ml.m5.xlarge` 4, GPU transform and processing 0.
2. IT SHALL run, on families no phase 0 code was tuned on: one tabular
   XGBoost training job, one text fine-tune, one batch scoring path and
   one real-time endpoint (design "Phase 0").
3. EACH step SHALL have a pass bar and SHALL record wall time, billable
   seconds and cost from the list price. The tabular job SHALL reach a
   test AUC within 0.01 of the Glue model on the same table, windows and
   test rows.
4. PHASE 0 SHALL change no Glue code and no Lambda scorer behaviour. It
   SHALL delete every endpoint, model and role it made, and prove it.
5. ITS estimated cost SHALL be in the spec, and its measured cost in its
   report, `docs/proof/51-phase0.md`. It runs only after the owner sets
   `limits.computeUsd` (or its stand-in for phase 0) for dev.
6. BUILD lanes SHALL start only after every phase 0 bar passes. A failed
   bar SHALL stop the milestone with a `question` and the numbers.
