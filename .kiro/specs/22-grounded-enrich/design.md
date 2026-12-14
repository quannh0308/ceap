# Design Document: Grounded Enrich

## Overview

`rag-enrich` is a Lambda app (milestone 15 shape) with two parts: an
indexer connector and an Enrich method. Both run in the app's own stack
and role, so the core never holds embeddings or prompts.

## Architecture

```mermaid
flowchart LR
  SRC[(reference dataset<br/>or files)] --> IDX[indexer connector]
  IDX -->|embed| BR1[Bedrock embedding model]
  IDX --> VEC[(S3 Vectors index)]
  EX[executor] -->|enrich gap| M[enrich method]
  M --> VEC
  M -->|passages + masked record| BR2[Bedrock text model]
  M -->|value, citations, confidence| EX
```

## Components and Interfaces

### Manifest (summary)

```yaml
id: rag-enrich
runtime: lambda
connectors: [{id: index, schedule: daily}]
methods: [{kind: enrich, id: grounded}]
config:
  embeddingModel: {default: amazon.titan-embed-text-v2:0}
  textModel: {default: amazon.nova-lite-v1:0}
  topK: {default: 5}
permissions:
  bedrock: [invoke the two configured models]
  s3vectors: [own index only]
```

Model ids are config, so a retired model is a config change.

### Prompt contract

System text: answer only from the passages; if they don't contain the
answer, return `{"value": null}`. The reply is parsed as JSON and checked:
every citation id must be one of the retrieved passages, or the fill is
rejected.

### Program use

```yaml
actions:
  - kind: auto_fill
    method: lookup
  - kind: enrich
    method: app:rag-enrich/grounded
    minConfidence: 0.8
    costCapPerDay: 2.00
  - kind: ask
```

## Data Models

| Item | Where | Fields |
|---|---|---|
| Passage vector | S3 Vectors `ceap-<stage>-<program>` | vector, sourceId, offset, datasetVersion |
| Index state | app keys table | sourceId, contentHash, embeddingModel, indexedAt |
| Fill result | action result | value, citations, confidence, tokens, cost |

## Correctness Properties

1. For any fill, every citation id is one of the retrieved passage ids.
   (Requirement 2.2)
2. For any record, no PII column value reaches the embedding or the
   prompt. (Requirement 2.5)
3. A fill below `minConfidence` is never written. (Requirement 2.3)

## Error Handling

| Condition | Behaviour |
|---|---|
| Model reply is not valid JSON | `no_fill`, reason `bad_reply` |
| Citation not in retrieved set | `no_fill`, reason `ungrounded` |
| Cost cap reached | remaining gaps fall through, counted as "Over today's budget" |
| Bedrock throttling | rate limit from milestone 19, then retry |

## As built

- **The method answers at choose time.** The grounded method is a
  chooser estimator, like the exact-match lookup. In a real run the
  arbiter calls the app once per treated gap (at most 200 calls a run,
  4 at a time), so a `no_fill` falls through to Ask in the same run. The
  enrich executor then writes the chosen fills from the proposal batches,
  the same way Auto-fill does. A practice run calls the app only for the
  masked check and estimates what a real run would cost.
- **Masked check.** Each run hides the known value of 200 subjects (20 until
  2026-12-14), asks
  the app with the subject's own passages filtered out (dataset and source
  id), and scores the answers. Its correct share is the success chance a
  practice run uses. The run, the readout (`enrich`) and the run page show
  this accuracy next to Auto-fill's, for Gate C.
- **Cost cap.** The cap is the program budget `api_spend_usd_per_day`, an
  existing budget key, not a field on the action. A program with an enrich
  action must set it. Each call reserves the method's `costPerCallUsd`
  from the manifest before it runs; spend is kept in micro-USD on
  `BUDGET#<program>#api_spend` / `DAY#<day>`. A gap over the cap gets the
  note `over_budget` and falls through. Keys are snake_case
  (`min_confidence`, `top_k`).
- **Manifest.** Model ids are config defaults (`embedding_model`,
  `text_model`, `top_k`); `permissions` lists `bedrock: [...]` and
  `vectors: own`. The stack holds one vector bucket
  `ceap-<stage>-app-rag-enrich`; the app creates the index
  `ceap-<stage>-<program>` on its first batch (256 dimensions, cosine,
  `text` kept as non-filterable metadata). Before uninstall the API sends
  the app a signed `purge` call, so the bucket is empty when
  CloudFormation deletes it.
- **Indexer.** The connector has `kind: index` and the config keys
  `program`, `text_columns` and `source_column`. The worker reads the
  distinct text rows of the dataset's latest READY version through Athena
  (at most 50,000 rows), leaves out PII columns, replaces e-mail
  addresses and phone numbers, and sends batches of 200 documents as
  signed calls of kind `index`. The connector run ends `indexed` with a
  summary in its reason. Uploaded txt, md or pdf files are not read
  directly: upload them as a CSV dataset first. A source that leaves the
  dataset keeps its passages until the next purge.
- **Chunks.** Tokens are counted as 4 per 3 words; passages are 800
  tokens with 80 tokens of overlap.
- **Citations.** A fill's source is `grounded in N passages` followed by
  one `dataset/source@offset: text` line per cited passage. The example
  records on the run page list them.
- **Variant.** The variant is its own template app,
  `catalog-fill-grounded`, because a template's program id is its app id.
- **Live result on dev (2026-12-13).** The index connector indexed the
  400 `retail_catalog` entries (10,988 tokens, $0.0002). The first masked
  check on `online_retail` filled 20 of 20 and got 0 right ($0.00064):
  retrieval took the nearest vectors of any subject, and the citation
  check accepted a passage about another subject (stock code 20000 got
  "Black Vintage Clock", the entry for 20091). The fix scopes the query
  to the subject's passages (`sourceId` equal to the subject, and the
  masked check's exclude filter), and a citation of another subject is
  `ungrounded`. The next check got 13 of 20: the subject's own entry came
  back each time, but the model copied the whole entry ("Product name:
  Pink Star Box. Sold in packs of 12, ...") in 7 answers. The prompt now
  asks for the field value only, without labels or other sentences. The
  last check got 20 of 20 (accuracy 1.0, coverage 1.0) for $0.00044 of
  model calls; Auto-fill's masked accuracy on the same run is 1.0 at
  coverage 0.279. A practice run calls the app only for the masked check,
  so the run page shows no citations until a live run (estimated $0.0114
  for the 57 gaps). Indexing the UCI descriptions alone cannot help,
  because the masked check hides the only passage per stock code.
- **One-step create.** When an approver creates a new program that uses
  an installed app, creation enables the app for it, so a program from
  `catalog-fill-grounded` is created in one call.
- **Throttling.** Calls reuse the app call retries; there is no rate
  bucket for the method, only the per-run limit and the concurrency of 4.

## Testing Strategy

- Unit tests with a fake embedder and fake model; property tests for the
  three properties.
- One real call in the dev smoke on 50 UCI rows; masked accuracy reported.
