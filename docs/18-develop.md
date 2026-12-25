# Develop and deploy CEAP

Tools come from [mise](https://mise.jdx.dev) (`mise.toml`).

```text
make setup                                  install toolchains and dependencies
make check                                  lint and unit tests, the same as CI
cp infra/stages/example.json infra/stages/dev.json   then set account, region, alarm email
make deploy STAGE=dev                       deploy the web, foundation, data, control and ml stacks
make admin STAGE=dev EMAIL=you@example.com  create the first user
cd services && go run ./cmd/ceap login --stage dev
make login STAGE=dev                        dev only: sign in with the short admin login from ceap/dev/admin-login
cd services && go run ./cmd/ceap health --stage dev
cd services && go run ./cmd/ceap dataset upload ../fixtures/online_retail.csv --id retail --stage dev
cd services && go run ./cmd/ceap dataset show retail --profile --stage dev
cd services && go run ./cmd/ceap dataset confirm retail --stage dev   accept or edit the schema proposal
make fixtures                               rewrite fixtures/ from seed 42
make data STAGE=dev                         download UCI Online Retail II and upload it as online_retail
make smoke STAGE=dev                        run the smoke scenarios against a deployed stage
make destroy STAGE=dev
```

The infra tests synth every stack, and each synth writes a `cdk.out*` folder of about 200 MB to the temp
folder. `infra/test/temp-dir.ts` (a jest setup file) gives each test file its own temp folder and removes it after
the file. `make test-infra` runs `scripts/test-infra.sh`: jest runs in a fresh temp folder, and the example-stage
`cdk synth` writes to a second temp folder (`-o`), not `infra/cdk.out`. A trap removes both folders on every exit
path, including a failing or interrupted jest run. The script keeps jest's and the synth's exit codes, and it fails
when a `cdk.out*` is left in the jest folder or a new `infra/cdk.out` appears. A new infra test needs nothing for
this; it is covered by the setup file.

The object set import decodes HEIF and AVIF images with `pillow-heif`, pinned in two places on purpose:

- The Glue job (`OBJECT_MODULES` in `infra/lib/ingest-jobs.ts`) installs `pillow-heif==1.8.0`. It decodes untrusted
  customer images, and releases before 1.3.0 have PYSEC-2026-2258, a heap read past bounds on large image
  dimensions. An infra test fails if any Glue job's module list names a release below 1.3.0. It is 1.8.0, not the
  newest, because 1.9.0 needs Pillow 13 and the list pins `pillow==11.3.0`; Glue refuses a list pip cannot resolve, and
  the job then fails to launch, so after changing the list run one probe of the job and read its installer log.
- The jobs dev group (`jobs/pyproject.toml`) keeps `pillow-heif==1.0.0` for local tests only. Releases from 1.3.0 ship
  only `manylinux_2_28` wheels, which this build host (glibc 2.26) cannot install; 1.0.0 is the last with
  `manylinux2014` wheels. Never copy the dev pin into the Glue list.

Before the first deploy, turn on the S3 Tables integration with AWS analytics
services for the account and region (S3 console, Table buckets). The Glue jobs
and Athena reach the table bucket through it. The schema proposal calls the
Bedrock model in the stage config `bedrockModelId`; turn on access to that
model in the Bedrock console for the region.
