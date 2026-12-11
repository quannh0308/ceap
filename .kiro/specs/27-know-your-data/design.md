# Design Document: Know your data

## Overview

One loop runs after every dataset version: profile, check, fit. The
profile job gains charts data. Two first-party apps add the checks: a
declarative one (`data-insights`, built-in and proposed checks as SQL) and
a Glue one (`anomaly-watch`, the learned scan). The fit step reuses the
chooser's rules, so a finding proposes the same action a program would.

## Architecture

```mermaid
flowchart LR
  UP[new dataset version] --> PROF[profile job<br/>+ histograms, rows per day]
  PROF --> PROP[proposer<br/>summary sentence, roles,<br/>proposed checks]
  PROP --> CONF{person confirms<br/>schema and checks}
  CONF --> CHK[check job<br/>built-in + accepted checks, SQL]
  PROF --> AW[anomaly-watch job<br/>isolation forest]
  CHK --> FND[(findings)]
  AW --> FND
  FND --> FIT[fit: chooser rules,<br/>predictability sample]
  FIT --> GUI[dataset page:<br/>what it is, health, fix it]
  FND --> HOME[attention items]
```

## Components and Interfaces

### Built-in checks

| Kind | When it applies | Rule |
|---|---|---|
| `not_empty` | every column | share of nulls and empty strings |
| `unique_key` | the key column(s) | duplicate key count, when the key is meant to be unique |
| `non_negative` | numeric columns named or typed as count, amount, price | values < 0 |
| `pattern` | code columns (string, many distinct, short) | values that do not match the column's dominant shape (letters and digits) |
| `fresh` | the time column | days since the newest value against the dataset's update rhythm |
| `volume` | the time column | days whose row count is outside the median ± 3 MAD |

Each check compiles to one Athena SQL statement over the dataset table;
all checks of a version run as one Glue job, one pass over the data with
one aggregate per check.

An app manifest lists the built-in kinds it adds under `provides.checks`
(`- kind: not_empty`), and `default: true` marks an app the stage installs
on first deploy. `internal/check` holds the kind list and the rule check.

### Proposed checks

The proposer prompt (milestone 3) gains a second output, `checks`:

```json
{
  "summary": "Sales lines of an online shop, one row per product line of an invoice.",
  "checks": [
    {"kind": "expected", "column": "quantity",
     "rule": "quantity < 0 AND invoice LIKE 'C%'",
     "explain": "Invoices starting with C are cancellations; their quantity is negative."},
    {"kind": "rule", "column": "stock_code",
     "rule": "regexp_like(stock_code, '^[0-9]{5}[A-Z]?$')",
     "explain": "Product codes are five digits and an optional letter; others are fees or notes."}
  ]
}
```

A rule is checked before it is shown: it must parse as a SQL boolean over
this dataset's columns only, with no subquery, function call outside an
allow list, or write. Rejected rules are dropped with the reason logged. The check reads the rule
as tokens: quoted strings, numbers, operators, `"quoted"` or bare column
names of this dataset, a keyword list, and functions from the allow list
(`regexp_like`, `length`, `lower`, `upper`, `trim`, `coalesce`, `abs`,
`substr`, `cast`, `round`). Anything else, a `;`, a comment, unbalanced
parentheses or a rule with no comparison is refused.

### anomaly-watch

A Glue Python shell job with scikit-learn: sample up to 1 million rows,
fit an isolation forest on numeric columns plus frequency-encoded codes,
score every row in Spark with the fitted trees (broadcast), write the top
0.1% as findings. Personal-data columns are never features.

### Fit

`fit(finding)` reuses the chooser's action rules. Predictability for an
empty-value finding: mask 5% of the filled rows (up to 10,000), try exact
match fill and, when a model exists, the model; the share filled right is
the estimate. Template match: an installed app's template whose gap query
targets the same column and failure.

### API

```text
GET  /datasets/{id}/insights            -> summary, charts, findings, fits
GET  /datasets/{id}/checks              -> built-in, proposed (pending), accepted
PUT  /datasets/{id}/checks/{checkId}    -> accept | edit | reject
POST /datasets/{id}/findings/{id}/expected -> mark as expected
```

MCP read tools: `explain_dataset` gains summary and findings;
`list_findings` is new.

### GUI

Dataset Overview, top to bottom: the "About this data" story (confirmed
with the schema; its "what it needs" numbers come from the findings and the
language model only words them), the role chips, the charts, then "Data
health" sorted by rows affected, each row with the fit chip and "Fix it with
a program". A "Checks" tab lists built-in, proposed (to review) and accepted
checks.

Charts use Apache ECharts (owner decision, replacing the first cut's own
SVG bars): it is a standard library, themeable, has accessible decal
patterns and an SVG renderer, and tree-shakes through `echarts/core`. One
wrapper, `web/src/ui/Chart.tsx`, does init, a resize observer, dispose,
`aria` with decals and `renderer: 'svg'`. One M3 theme is built at run time
from the computed CSS variables, so light and dark both work. The dataset
page loads the charts with `React.lazy`, so the main bundle stays small.
Charts: histogram (bar) with below and above bars, top 10 values
(horizontal bar), rows per day (area line), Completeness (100% stacked
bar of filled and empty per column) and Data health (horizontal bar of
findings by rows affected, built with the findings in task 7.3). Same
margins, the M3 type scale, formatted tooltips, one accent hue per chart;
below, above and empty shares use the muted outline role with a hatch
decal, so they read without color. Each chart has a visually hidden table
fallback. Only bar, line, grid, tooltip, aria and the SVG renderer are
registered; the chart chunk is about 540 kB (180 kB gzip) and loads only on
the dataset page, so its size warning limit is 600 kB. Demo mode carries
`online_retail_full` with the real shape of the public file.

## Data Models

| Item | Where | Key | Fields |
|---|---|---|---|
| Profile (extended) | Iceberg `profiles` table, two new string columns added by `ALTER TABLE` when missing | dataset, version, column | `histogram` JSON (`low`, `high`, 20 `counts`, `below`, `above`, `empty`) for number columns; `rows_per_day` JSON (`day`, `count`) for date and time columns |
| Check | state table `CHECK#<dataset>` | `<checkId>` | kind, column, rule, source, status, explain |
| Finding | state table `FINDING#<dataset>#<version>` | `<checkId>` | failing, share, examples (masked), previous |
| Schema (extended) | state table | | `summary` (one sentence, at most 300 characters), reasons stored up to 2,000 characters each |

The API returns the charts on `ColumnProfile` as `histogram` and
`rowsPerDay`; both are null for a personal-data column. When the proposal
has no summary, the GUI builds one from the row count, key and time
column.

## Correctness Properties

1. For any column, histogram bucket counts plus "below" and "above" plus
   empty equal the row count. (Requirement 1.4)
2. For any check, the failing count equals a direct count of rows that
   break the rule on the fixture. (Requirement 2.4)
3. No example row in a finding shows a personal-data value.
   (Requirement 2.4)
4. A proposed rule that references another table or writes is never run.
   (Requirement 2.2)

## Error Handling

| Condition | Behaviour |
|---|---|
| A check's SQL fails | finding shows "check failed" with the reason; others still run |
| Language model unavailable | built-in checks run; the summary sentence is built from roles |
| Dataset above the anomaly row cap | anomaly finding says it was skipped and why |
| A default app disabled | its cards say what is gone and link to the App Store |

## Testing Strategy

- Python tests for histograms, checks SQL generation and the anomaly job
  on the fixture; Go tests for routes, rule validation and fit; property
  tests for the four properties.
- Web tests for the cards, charts and Checks tab with vitest-axe; unit
  tests mock `echarts/core` (in the test setup) and assert the table
  fallback and the option objects, plus a property test that histogram
  buckets keep every row.
- Bug sweep: Playwright with console and request listeners on every page,
  four widths, both color schemes; each bug gets a failing test first.
- Dev: ingest check on `online_retail_full` with the findings in
  Requirement 6.2.
