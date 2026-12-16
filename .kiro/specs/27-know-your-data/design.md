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
| `volume` | the time column | days whose row count is outside the median ± 3 MAD (on log counts) |

All checks of a version run as one Glue job, `ceap-<stage>-checks`
(`jobs/src/ceap_jobs/checks`). Every row check compiles to one Spark
condition, and one aggregate pass counts them all, one sum per check.
Three small reads come first: the row count, the shapes of the code
columns, and (for `unique_key`) the keys that repeat. Then each failing
check reads up to 5 example rows: the key, the time column and the checked
column, with personal-data columns shown as "(personal data)".

How each rule is read in code:

- `pattern`: a value's shape maps digits to `9` and letters to `A`. Every shape that holds at least 5% of the column's values
  is dominant; other values fail. A code column is a string column with at
  least 100 distinct values, whose top values are at most 12 characters
  long, and that is not personal data.
- `non_negative`: numeric columns whose name has a word such as quantity,
  amount, price, cost, total, fare or fee.
- `unique_key`: a one-column key with at least 99% distinct values.
- `fresh`: the update rhythm of a single version is unknown, so the check
  fails when the newest time value did not move past the previous
  version's newest; version 1 always passes.
- `volume`: the rows on days outside the median ± 3 MAD, from the
  profile's rows per day. It reads the log of each day's count and scales
  the MAD by 1.4826, so a busy season is not a finding but a near-empty
  or a several-times-normal day is.

The ingest workflow runs the job after the schema proposal (a failed check
run still ends in Ready). Confirming the schema starts it again, and
`POST /datasets/{id}/insights/run` starts it on demand. The job replaces
the version's finding items, so a rerun gives the same items.

An app manifest lists the built-in kinds it adds under `provides.checks`
(`- kind: not_empty`), and `default: true` marks an app the stage installs
on its own: the API treats a default app with no install item as installed
(`installedBy: ceap`), so no deploy step seeds it. Uninstalling it writes
a `disabled` install item; installing it again replaces that item.
`GET /apps` and `GET /apps/{id}` return `installedByDefault` and
`disabled`. `internal/understand/check` holds the kind list, the rule check and the
plain-words explanation of a finding.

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

The proposer sees the current findings in the facts block (kind, column,
failing count and up to 6 example values, personal data left out) and is
asked for checks that explain or sharpen them, never a restated min and
max. A model still writes useless rules (on dev, Nova Pro once proposed
four ranges such as `quantity >= -80995 AND quantity <= 80995`), so code
decides after `ValidateRule`: one Athena query,
`SELECT count(*), count_if(<rule 1>), ... FROM ds_<id> WHERE _dataset_version = ?`,
counts every candidate (when the combined query fails, each rule runs
alone and a rule that fails alone is dropped). A candidate is dropped when
it matches 0 rows or every row, or when it is a plain range on one column
(comparisons with numbers joined by `AND`, or `BETWEEN`) that holds at the
column's profile min and max (`check.FilterUseful`, `check.IsPlainRange`).
A candidate that matches more than 99.9% or less than 0.01% of the rows only
restates the column and is dropped too, unless it is an `expected` rule that
explains a finding: it names the finding's column and matches no more rows
than the finding has. Each new proposal also re-judges the stored,
unreviewed proposals by their stored counts and marks the useless ones
`dropped` (`check.SelectUseless`); dropped checks are not listed.
The kept check stores `matches` and `rows`; an edit clears `matches`
because the new rule was not measured. When the count query cannot run,
no proposed check is stored that time. The dropped rules and reasons are
logged.

### About this data and the fit

The proposer returns `story` with the schema proposal: `about` (1-3
sentences on what one row is, who and what it describes, the time span and
size), `goodFor` (1-3 phrases) and `rowNoun` (what one row is, such as
"product line"). They are stored with the schema and kept on confirm and
on schema reuse. A proposer event with `refreshStory: true` asks the
language model again and replaces only the summary, story and reasons of a
version, so a confirmed schema keeps its roles.

`GET /datasets/{id}/insights` returns `story: {about, goodFor, needs,
source}`. `needs` is built in Go (`check.BuildNeeds`) from the findings at
read time, so its counts stay true after every new version: fixable gaps
with an installed template first, then empty values and duplicate keys,
then expected rows, then the rest, three at most. Without a stored story
(`source: rules`) `about` and `goodFor` come from the profile and roles
(`dataset.DescribeDataset`, `dataset.DescribeUses`): row count, time span by
month, a place column's distinct count, the key and personal data.

Each finding gains `sentence` (plain words with the row noun, no trend) and
`fit` (`check.FitFinding`): an empty value with an installed template
(`description` -> `catalog-fill`) is Auto-fill or Ask, an empty
personal-data column is Explain only, other empty values are Ask, negative
values and load checks are Fix, other code shapes and busy days are Explain
only, the learned scan is Hold.

The proposer gets a `facts` block that CEAP computes: the row count, the
time span by month, every column's distinct count, the top values of safe
columns, the key, personal data, the top 5 findings, the template apps and
the action kinds. The story may only reuse those numbers: `GroundStory`
drops `about` and the summary (the deterministic sentences take over) when
one number is not in the facts, and drops a `goodFor` point that has one.
The proposer uses its own model, `proposerModelId` in the stage config
(default: `bedrockModelId`); dev uses `amazon.nova-pro-v1:0` because Nova
Lite misread the rows. At about 8,000 input and 1,500 output tokens a
proposal costs about $0.011 with Nova Pro against $0.001 with Nova Lite.

Proposed checks are stored as `CHECK#<dataset>` items with status
`proposed`; a new proposal never overwrites a reviewed one (same rule, same
id). `PUT /datasets/{id}/checks/{checkId}` accepts, edits (the rule is
validated again; the explanation and the kind, `rule` or `expected`, may change too) or rejects; "Mark as expected" stores an accepted
`expected` check that `covers` the finding. The checks job runs accepted
rules in its single pass (a `rule` counts rows where the rule is not true,
an `expected` rule counts rows where it is), refuses a rule with `;`, a
comment, a backtick or a read or write keyword outside quotes, and writes
source `proposed`. An accepted `expected` rule splits every `pattern` and
`non_negative` finding on a column it names: the rows the rule explains keep
the finding's id with source `proposed` and are "Expected"; the rest become
`<checkId>:other` (source `built_in`) and keep their own fit, so for
example the negative quantities that are not on a C invoice stay a finding.
The rule itself is then not written as a separate finding.

Cancellations are one named deterministic special case, not a proposed
check: when a `pattern` finding on an invoice or order column has only
examples of the form `C` plus digits, those rows are cancellations. That
finding and a `non_negative` finding on a quantity column are then
"Expected", and the story words them as one point. An accepted `expected`
check replaces this rule; the special case stays as the fallback when there is none.

"Fix it with a program" saves a draft (`step 1`, the dataset, and the
template or the drafted goal) and opens `/programs/new`; with a template
the next step is "Check the plan". Home lists a finding whose failing count
grew by more than 50% against `previous` as an attention item.

### anomaly-watch

A Glue 5.0 Spark job, `ceap-<stage>-anomaly` (`jobs/src/ceap_jobs/anomaly`),
with scikit-learn 1.5.2 from `--additional-python-modules`. It writes one
finding, `anomaly:rows`, source `learned`, kind `anomaly`.

- Features: number columns cast to double, and code columns (string, at
  least 2 and at most half as many distinct values as rows) encoded as the
  share of rows that hold the value. Personal-data columns, the key and the
  time column are never features.
- Fit: a seeded sample of up to 1 million rows goes to the driver; an
  isolation forest (100 trees, seed 7) is fitted on it, with empty values
  set to the sample median. The sample's 5th and 95th percentiles are the
  "usual" range of each number column.
- Score: the fitted forest is broadcast and a pandas UDF scores every row.
  Rows above the 99.9th percentile score (`percentile_approx`) are the
  finding; the 5 highest distinct rows are its examples, ordered by score and key, with
  personal-data columns dropped before the collect and shown as
  "(personal data)".
- Why: each example has a `why` value naming up to two columns that made
  it unusual, for example "quantity 80,995 is far above the usual 1 to 24"
  or "stock code 'POST' is rare: 12 of 1,067,371 rows".
- Skips: a version above the stage's `anomalyRowCap` (stage config,
  default 10,000,000, passed as `--row_cap`), or with no feature column,
  gets a finding with failing 0 and a `note` that says why; the API shows
  the note as the finding's explanation.

The ingest workflow runs it after the checks job (a failure still ends in
Ready), and `POST /datasets/{id}/insights/run` starts both jobs. The job
has its own role: read the stage tables (Lake Formation SELECT and
DESCRIBE), read the dataset item, and put items under `FINDING#` only. The
checks job deletes only its own (`built_in`) stale items, so a rerun of
either job keeps the other's finding. The manifest's `costPerRun` (shown
by `GET /apps` as `costPerRun`) gives the estimate: about $0.05 a run.
On dev, `online_retail_full` (1,067,371 rows) took 152 seconds of run time
and 305 DPU-seconds, about $0.04 at $0.44 per DPU-hour, and found 1,074
rows.

### Fit

`fit(finding)` reuses the chooser's action rules. Predictability for an
empty-value finding is measured in the checks job
(`ceap_jobs/checks/predict.py`), only when the dataset has a one-column
key and the column is neither the key nor personal data: a seeded 5%
sample of the filled rows (at most 10,000, seed 7) is hidden, and each
hidden value is filled the way `lookup_same_key` fills it, with the most
common normalized value among the other rows of the same key. The share
filled right is stored on the finding as `fillable` (4 decimals) and
returned by the API. No model is tried yet: the model registry holds
program models (fraud, response), none that predicts a column, so the
exact match is the estimate. `check.FitFinding` reads it: at least 80% is
Auto-fill ("CEAP can fill about 86% of these from other rows of the same
stock code"), with the column's template when it is installed; below 80%
it is Ask when the dataset has a personal-data column (someone to ask),
else Explain only. Without a measured share the earlier rules apply. On
dev, `online_retail_full` `description` measured 0.86; the checks job ran
91 seconds and 183 DPU-seconds, about $0.02.

When `data-insights` or `anomaly-watch` is disabled, the dataset Overview
shows a warning note per app that names the cards that are gone (the
column charts and built-in checks, or the learned scan) and links to the
app's App Store page; the column charts are hidden while `data-insights`
is off. The App Store card and app page show `costPerRun` as "Cost per
run: ...". Template match: an installed app's template whose gap query
targets the same column and failure.

### API

```text
GET  /datasets/{id}/insights            -> summary, story, roles, findings with sentence and fit
POST /datasets/{id}/insights/run        -> start the checks job on demand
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
a program"; an Explain-only finding also has "Mark as expected" (POST
`/datasets/{id}/findings/{checkId}/expected`, a snackbar on success). A
"Checks" tab (`web/src/pages/DatasetChecks.tsx`) has three cards: Proposed,
to review (plain explain, the rule in a `details` disclosure, the measured
match count, Accept / Edit / Reject; Edit is a small form with the rule and
the explain, validated by the server, whose 400 message shows under the
form), Accepted, and Built-in (read only). Review buttons are enabled only
when the id token's `cognito:groups` holds `approvers` (the demo token
counts as one); others see them disabled with "Only approvers can review
checks." The server still decides (403). Demo mode serves the three routes
from `web/src/demo/checks.ts`, with three measured proposals for
`online_retail_full`, the cancellation one first.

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
| Check | state table `CHECK#<dataset>` | `<checkId>` | kind, column, rule, source, status, explain, covers, matches, rows |
| Finding | state table `FINDING#<dataset>#<version>` (version zero-padded to 6 digits) | `<checkId>` (`<kind>:<column>`; `anomaly:rows` for the learned scan) | kind, column, source, failing, rows, share, examples (masked, JSON), previous, newest (fresh only), note (skipped learned scan), fillable (measured empty values only), checkedAt |
| Schema (extended) | state table | | `summary` (one sentence, at most 300 characters), `about` and `goodFor` (3 points of at most 400 characters each, cut at a sentence end), `rowNoun`, reasons stored up to 2,000 characters each |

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
