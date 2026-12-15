# Company data: packs and personal data

This doc covers how CEAP reads company data that is not a shop. Milestone 39a adds role packs and personal data handling. Milestones 39b and 39c add their own sections later.

## Role packs (built in milestone 39a)

A **role pack** (pack) is a versioned file of column meanings for one domain. Each **pack role** names a column meaning, such as `balance`, and maps it to one role kind, such as `amount`. Packs live in `packs/<name>/pack.yaml` and are embedded in the services with `go:embed` (`packs/embed.go`).

- CEAP ships three packs: `general@1.0.0`, `shop@1.0.0` and `bank@1.0.0`.
- A family with no confirmed pack list reads `general` and `shop`. Its tags, facts and actions stay as before. `services/internal/home/packs_test.go` checks Olist against a stored copy.
- The role kinds are `text`, `amount`, `time`, `category`, `person`, `item`, `score`, `status`, `flag`, `key`, `other` and `entity`. Bank accounts, cards and loans have the kind `entity`, so product readers skip them.
- A column tag keeps its role kind in `Role` and gains `Pack`, `PackRole` and `Reason` when a domain pack matched it.
- `packs.Suggest` suggests a pack when at least 30% of the columns match it and its share is at least 0.15 above the next pack. On the repo's datasets it suggests `shop` for Olist and Online Retail and `bank` for PaySim ("11 of 11 columns match the bank pack").
- A released pack never changes: a test holds the sha256 of every released file.
- Planned (milestone 39a, after milestone 37): the packs API, the pack confirm on the Summary, and the outcome states on "What your data can answer".

## Personal data (built in milestone 39a)

A **personal column** holds data about a person, such as a name, phone number, citizen id, birth date code, account or card number, email, address or IP address.

### Detection

The ingest job is the only job that reads raw values. It runs the detectors (`jobs/src/ceap_jobs/personal/detect.py`) on up to 10,000 values per column. A value-based kind needs at least 80% of the sampled non-empty values to pass. The Go detectors (`services/internal/personal`) run the same rules on the shared case file `packs/testdata/personal-cases.json`. Each finding names its kind, its reason and its normaliser, for example `phone@1`. The proposer adds the findings to the schema proposal, and the person confirms or removes each one.

### Where raw values live

Lake Formation column grants do not protect data in CEAP's setup. Task 0 tested them on dev on 2026-12-15: a grant that excluded `phone` did not stop the worker, agent or reader probe roles from reading `phone`. CEAP sets up the S3 Tables catalog so that IAM decides access (`docs/07-install-on-aws.md`, section 2), so Lake Formation grants have no effect.

So CEAP keeps raw personal values in a separate place:

- **Personal table bucket** `ceap-<stage>-personal`, with its own KMS key. Each dataset with personal columns gets a table `ds_<id>` there with one row per distinct value: column, kind, normaliser, hash and value.
- **Shared lake** `ceap-<stage>-tables`: each personal column is replaced by `<column>__h`, the HMAC-SHA256 (hex) of the normalised value. Equal values give equal hashes, so hashed columns still join.
- **Ingest role** `ceap-<stage>-glue-ingest-<region>`: the only role with IAM rights on the personal bucket, its catalog, its KMS key and the hash key `ceap/<stage>/personal-key` in Secrets Manager. Every other role, including the shared Glue role, has rights on the shared lake only.
- A hashed value is still personal data (a pseudonym). Anyone who holds the key can guess low-entropy values such as birth dates and phone numbers, so the key grant stays this narrow.
- Rotating the key needs a re-ingest of every dataset.

### Denial test

`services/smoke/personal_test.go` asks IAM (`SimulatePrincipalPolicy`) whether each deployed role may call `s3tables:GetTableData`, `glue:GetTable` and `secretsmanager:GetSecretValue` on the personal bucket. On dev (account 945304529654) on 2026-12-15, the worker, agent, api, mcp, proposer, arbiter, executor, shared Glue, anomaly and scorer roles all got `implicitDeny` for all three actions, and the ingest role got `allowed` for all three.

### Prompt guard

Every model call in the proposer, the MCP agent, the MCP drafter and the `rag-enrich` app goes through `llm.NewGuardedClient`. It checks `Converse` input (system text, messages, tool use and tool results) and `InvokeModel` bodies for emails, phone numbers, card numbers, citizen ids and IBANs. On a hit it refuses the call with `llm.ErrPersonal`, logs `prompt_blocked` with the caller and the kind, and the caller takes its no-model path. The guard does not find names or bare account numbers in free text. Planned (milestone 39a, after milestone 37): the guard in the API main (role tagger, wording, the claim reader).

### Rules

In Vietnam, the Personal Data Protection Law (Law 91/2025/QH15) and Decree 356/2025/ND-CP are in force since 1 January 2026. They replaced Decree 13/2023/ND-CP, which set the rules from July 2023. CEAP hashes and separates raw columns by default so that a company's own teams can decide what to allow. This doc gives no legal advice.
