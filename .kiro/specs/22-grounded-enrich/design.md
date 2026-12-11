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

## Testing Strategy

- Unit tests with a fake embedder and fake model; property tests for the
  three properties.
- One real call in the dev smoke on 50 UCI rows; masked accuracy reported.
