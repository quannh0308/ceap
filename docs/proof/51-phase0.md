# Spec 51 phase 0: SageMaker on dev, measured 2026-12-24

**Phase 0 passes: all five steps meet their bars.** SageMaker trains,
scores in batch and serves in real time on today's dev quotas, and a
family role cannot read another family's data. Measured compute cost of
every job, failed runs included: 0.64 USD. No endpoint, model, job or
proof data is left. The phase 0 stack (two IAM roles and a boundary
policy, which do not bill) still needs a person to delete it, because the
host policy refuses stack deletion from agents.

The harness is `proofs/phase0/run.py`. The job code is
`jobs/src/ceap_jobs/deep/` (lane S keeps it). The temporary stack was
`ceap-dev-sm-phase0` (one role per family under a permissions boundary,
tagged `ceap:phase0`). Every setting was frozen in the
harness commit before any proof data was loaded. No Glue job, judge,
`trees.json` writer or Lambda scorer file changed. The raw measurements
are in `proofs/phase0/out/`.

## Results

| Step | Bar | Measured | Result | Cost (USD) |
|---|---|---|---|---|
| P0.1 tabular XGBoost, `ml.m5.xlarge` spot | test AUC within 0.01 of Glue on the same test rows; Go registry matches the booster within 1e-5 on 1,000 rows; every test row scored | AUC 0.56951 vs Glue 0.56973 on the same 19,871 rows (gap -0.0002); worst Go gap 2.4e-7 on 1,000 rows; 19,871 of 19,871 scored | pass | 0.004 (2 runs) |
| P0.2 text fine-tune, `ml.g5.xlarge` spot | under 3 h; every test row scored; AUC gap lower bound over the category rule above 0 | 994 s wall; 58,616 of 58,616 scored; AUC 0.971 vs rule 0.771, gap 95% bounds +0.189 to +0.211 | pass | 0.284 |
| P0.3 CPU Batch Transform, `ml.m5.xlarge` | within 1e-3 of the in-job scores | 20,000 of 20,000 rows returned, worst gap 1.8e-6, all within 1e-3; 2,578 s on 1 instance (about 8 rows a second); a first run failed on the 120 s model server timeout | pass | 0.210 (2 runs) |
| P0.4 endpoint, `ml.g5.xlarge`, 200 calls | within 1e-3; p99 under 1 s on GPU; endpoint, config and model deleted | worst gap 3.3e-7 on 200 of 200; p50 74 ms, p99 210 ms, first call 615 ms; in service after 332 s; all three `Describe*` calls return "Could not find" | pass | 0.137 |
| P0.5 isolation | denied by policy simulation and by a live read | simulation: `implicitDeny` on the other family's objects and list; live job: `AccessDenied` on read and list, own read works | pass | 0.002 |

Costs are billable seconds times the on-demand list price read from the
AWS Price List API at 20:56Z (training `ml.m5.xlarge` 0.23, `ml.m5.large`
0.115, `ml.g5.xlarge` 1.408, hosting `ml.g5.xlarge` 1.408, transform
`ml.m5.xlarge` 0.23 USD an hour). Managed spot bills only billable seconds,
so spot savings show as billable time below training time. The endpoint
cost counts the whole life of the endpoint, create to delete.

## Data and settings

- P0.1 family: the dev Olist orders family, recipe
  `review-writer-olist-orders` version 3, which passed on Glue. The export
  is an Athena `UNLOAD` of the live feature table with the Glue run's own
  cuts and 13 features: 59,169 train, 19,633 calibration and 19,871 test
  rows, the same counts as the Glue run. The job runs Glue's 8-setting
  search and picks the same setting (depth 4, eta 0.05, 600 rounds). The
  rule AUC on the test rows is 0.5103 on both sides. Image
  `sagemaker-xgboost:1.7-1` carries xgboost 1.7.4; Glue uses 2.1.3.
- P0.2 data: NHTSA complaints received 2020-2024
  (`COMPLAINTS_RECEIVED_2020-2024.zip`, a US government work, layout in
  `CMPL.txt`), fetched by the job and cached in the family prefix. One row
  per complaint number: 291,985 rows; label `CRASH = Y` (3.1% in test);
  text `CDESCR`; time split on the received date at 0.6 and 0.8. The rule is
  today's category rule, picked on train among make, component, state and
  complaint type: it picked component. Base `distilbert/distilroberta-base`
  (82.8M parameters, Apache-2.0) at revision `fb53ab88`, 1 epoch, batch 32,
  learning rate 5e-5, fp16 training, fp32 scoring. Train 488 s, scoring
  calibration and test 206 s. The judge is today's `judge_cells` over cells
  built in pandas (`deep/common.py`, checked against the Spark
  `build_cells` in a test); the rare-rate gate also passed (PR-AUC 0.847 vs
  0.110). AUC 0.971 is under the too-good bar of 0.99.
- P0.3 and P0.4 use one `deep/infer.py` in the job, in `model.tar.gz` and
  in the serving container.
- Spot: 0 interruptions in all 4 training jobs. Spot quotas used:
  `ml.m5.xlarge for spot training job usage` 10, `ml.g5.xlarge for spot
  training job usage` 1, `ml.m5.large for spot training job usage` 10.
  Other quotas used: `ml.g5.xlarge for endpoint usage` 2 and
  `ml.m5.xlarge for transform job usage` 4.

## Images (pinned in `jobs/src/ceap_jobs/deep/images.json`)

| Use | Tag | Digest |
|---|---|---|
| XGBoost, probe | `sagemaker-xgboost:1.7-1` | `sha256:b4f13edb…121b8fc4` |
| Fine-tune | `pytorch-training:2.5.1-gpu-py311-cu124-ubuntu22.04-sagemaker` | `sha256:263daec9…5eb54` |
| Endpoint | `pytorch-inference:2.5.1-gpu-py311-cu124-ubuntu22.04-sagemaker` | `sha256:aaf6233a…dc1576` |
| Batch Transform | `pytorch-inference:2.5.1-cpu-py311-ubuntu22.04-sagemaker` | `sha256:7930397c…9371` |

## What it means for the build lanes

- Trees trained on SageMaker sit beside the Glue path with no change to
  it: the same windows and search give the same AUC, and `trees.json` from
  xgboost 1.7 loads in today's Go registry unchanged. Lane S can ship
  SageMaker XGBoost with no scorer change.
- The `sagemaker-xgboost:1.7-1` image runs Python 3.9, so code shared
  with it cannot use 3.10 features (the first P0.1 run failed on
  `zip(strict=)`). Lane S keeps `deep/` 3.9-safe, or picks a newer XGBoost
  image after checking its `trees.json` in the Go registry.
- Code reaches jobs as a CDK asset zip in a `code` channel, unpacked by
  `ContainerEntrypoint`; no script mode and no upload from the host.
- CPU Batch Transform of an 82M text model scores about 8 rows a second
  per `ml.m5.xlarge`. Lane V must shard input into one file per instance,
  run 1 model server worker and raise `SAGEMAKER_TS_RESPONSE_TIMEOUT`. At
  volume it needs the pending GPU transform quota.
- The GPU endpoint is in service after 332 s and answers at p99 210 ms.
  Rolling updates should plan for about 6 minutes per copy.
- The boundary plus one role per family holds: the live job gets
  `AccessDenied` on another family's prefix. `simulate-principal-policy`
  must be called once per resource, or it returns a templated ARN.
- Phase 0 jobs ran without `VpcConfig` and reached Hugging Face, NHTSA
  and PyPI over the internet. The private-subnet design needs the base
  model and Python packages baked into an image or cached first.

## Cleanup proof

Read with list and describe calls after the last step (raw:
`proofs/phase0/out/cleanup.json`):

- `list-endpoints`, `list-endpoint-configs` and `list-models` with
  `ceap-dev-p0`: empty. `describe-endpoint`, `describe-endpoint-config`
  and `describe-model` for the P0.4 names: "Could not find".
- No training or transform job in progress.
- `sagemaker/olist_orders/` and `sagemaker/nhtsa_complaints/` in the
  artifacts bucket: 0 objects (exports, scores, checkpoints, model, cache
  and transform output all deleted).
- Log streams of the phase 0 jobs and the endpoint log group: deleted.
- Left for a person: stack `ceap-dev-sm-phase0` (`UPDATE_COMPLETE`) with
  roles `ceap-dev-sm-p0-olist-orders`, `ceap-dev-sm-p0-nhtsa-complaints`
  and policy `ceap-dev-sm-phase0-boundary`, plus its two code zips in the
  CDK asset bucket.
