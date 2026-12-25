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

Before the first deploy, turn on the S3 Tables integration with AWS analytics
services for the account and region (S3 console, Table buckets). The Glue jobs
and Athena reach the table bucket through it. The schema proposal calls the
Bedrock model in the stage config `bedrockModelId`; turn on access to that
model in the Bedrock console for the region.
