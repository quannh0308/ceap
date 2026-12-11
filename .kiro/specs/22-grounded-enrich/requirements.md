# Requirements Document

## Introduction

After this milestone, an Enrich action can fill a missing value from
reference text, not only from exact matching rows. The `rag-enrich` app
indexes reference documents in S3 Vectors, retrieves the closest passages
for each gap, asks a small Bedrock text model to fill the value only from
those passages, and returns the value with its citations and a
confidence. The holdout and the masked accuracy decide whether it helps.
Out of scope: the shared evaluation harness (milestone 23).

## Glossary

- **Reference source:** a dataset or an uploaded set of text files that a
  program names as the place to look things up.
- **Passage:** a chunk of a reference document, at most 800 tokens, with
  its source id and offset.
- **Grounded fill:** a value whose every fact appears in a cited passage.

## Requirements

### Requirement 1: Index reference sources

**User Story:** As a data owner, I want to point CEAP at my reference
text, so that it can fill gaps from it.

#### Acceptance Criteria

1. THE `rag-enrich` app SHALL offer a connector that builds an index from
   a dataset's text columns or from uploaded files (txt, md, csv, pdf
   text), chunked into passages with overlap.
2. THE index SHALL live in one S3 Vectors index per program and stage,
   with metadata source id, offset and dataset version.
3. THE index SHALL rebuild only changed sources, and SHALL record the
   embedding model id and version it used.

### Requirement 2: Fill only from retrieved passages

**User Story:** As a data owner, I want every filled value to show where
it came from, so that I can check it.

#### Acceptance Criteria

1. FOR each gap, THE app SHALL retrieve the top k passages (default 5) by
   vector search, filtered to the program's sources.
2. THE app SHALL prompt the text model with the record's masked fields and
   the passages, and SHALL accept only a JSON answer
   `{value, citations[], confidence}`.
3. WHEN no passage supports a value, or the confidence is below the
   program's threshold, THE action SHALL return `no_fill` and the chooser
   SHALL fall through to the next action (for example Ask).
4. EVERY fill SHALL store its citations; the run page SHALL show them.
5. PII columns SHALL be masked before embedding and before prompting.

### Requirement 3: Budgets and cost

#### Acceptance Criteria

1. THE program SHALL declare a daily cost cap for the app; the preview
   SHALL estimate embedding and model cost per run.
2. THE app SHALL report tokens and cost per action in its reply.

### Requirement 4: Proof

#### Acceptance Criteria

1. THE `catalog-fill` template SHALL gain a variant that uses
   `rag-enrich` when no exact match exists.
2. ON the UCI fixture, masked accuracy of grounded fills SHALL be reported
   next to exact-match fills; Gate C compares them.
