# Requirements Document

## Introduction

After this milestone, CEAP answers three questions for every dataset,
without a program:

1. **What is this data?** One plain sentence, the roles (key, time,
   personal data), and a chart per column.
2. **What is wrong or missing?** Findings from deterministic checks, from
   checks the language model proposes and a person confirms, and from a
   learned anomaly scan.
3. **What would fix it?** For each finding, the cheapest action kind that
   fits, how many records it touches, and a "Fix it with a program" button
   that pre-fills the new program flow.

Charts and checks come from two first-party apps that are installed by
default: `data-insights` (checks and chart panels) and `anomaly-watch`
(the learned scan). The milestone also fixes the GUI bugs found on the
dataset page and in a bug sweep of every page. It is built right after
milestone 18; specs 19-26 keep their numbers.

Out of scope: streaming checks, checks across two datasets (joins), and
charts a user designs.

## Glossary

- **Check:** a named, versioned rule over one dataset, for example
  "`description` is not empty" or "`quantity` > 0 unless the invoice is a
  cancellation". A check has a kind, a column, a rule and a source
  (`built_in`, `proposed`, `learned`).
- **Finding:** the result of one check on one dataset version: how many
  rows fail, sample rows, and the trend against the previous version.
- **Fit:** how well an action kind can close a finding, from the action
  rules: Auto-fill when the value is predictable from other columns,
  Ask when a person who knows the answer is known, Fix when the cause is a
  load, Route when someone owns it, Hold when the record is risky, and
  "Explain only" when the rows are valid but surprising.
- **Default-installed app:** an app the stage installs on first deploy. A
  person can disable it, and the GUI says what then stops working.

## Requirements

### Requirement 1: What is this data

**User Story:** As a data owner, I want to see in one screen what my data
is, so that I trust CEAP read it right.

#### Acceptance Criteria

1. THE dataset Overview SHALL open with a "What this data is" card: one
   sentence (for example "1,067,371 sales lines of an online shop,
   Dec 2009 to Dec 2011, one row per product line of an invoice"), and the
   key, time and personal-data roles as chips.
2. THE language model proposal SHALL include that sentence and SHALL be
   confirmed with the schema; the full explanation SHALL be stored, not cut
   at 200 characters.
3. THE Overview SHALL show one chart per column: a histogram for numbers,
   the top 10 values for text and codes, rows per day for the time column,
   and the share of empty values on every chart.
4. THE profile job SHALL add histogram buckets (20, robust to outliers by
   clipping at the 1st and 99th percentiles and counting the rest as
   "below" and "above") and rows per day to the profile.
5. THE top of the Overview SHALL be an "About this data" story that the
   proposer writes and the person confirms with the schema: 3-5 short
   paragraphs or bullets in plain words, saying what one row is, who and
   what it describes, the time span and size, what it is good for (the
   questions and programs it can serve), and what it needs (the top 3 gaps
   with counts, for example "4,382 product lines have no description",
   "about 1 in 5 orders has no customer, so CEAP cannot ask anyone about
   them", "returns and cancellations show as negative quantities; they are
   expected, not errors"). The numbers in "what it needs" SHALL come from
   the findings; the language model only words them. The role chips and
   then the charts SHALL follow the story. The one-sentence summary of
   criterion 1 is the fallback when there is no story yet.
6. THE charts SHALL use Apache ECharts: a histogram with below and above
   bars for numbers, a horizontal bar of the top 10 values for text and
   codes, an area line of rows per day for the time column, a 100%
   stacked bar of filled and empty per column ("Completeness"), and a
   horizontal bar of findings by rows affected ("Data health"). Each chart
   SHALL have a text or table fallback for screen readers.

### Requirement 2: What is wrong or missing

**User Story:** As a data owner, I want CEAP to find what is wrong with my
data, so that I don't write the checks myself.

#### Acceptance Criteria

1. AFTER every profile, THE `data-insights` app SHALL run built-in checks
   that it derives from the types and roles: empty values per column,
   duplicate keys, values outside a type's sane range (negative counts and
   prices), rare codes that do not match the column's usual pattern,
   freshness of the time column, and a drop or jump in rows per day.
2. THE language model SHALL propose up to 10 checks that need meaning, from
   the profile and 20 masked sample rows (for example "invoices starting
   with C are cancellations, so their negative quantities are expected");
   each proposed check SHALL wait until a person accepts, edits or rejects
   it, like the schema.
3. THE `anomaly-watch` app SHALL score every row with an isolation forest
   over the numeric columns and encoded codes, and SHALL report the rows
   above the 99.9th percentile score as one finding with examples.
4. EVERY finding SHALL show the failing row count and share, up to 5
   example rows with personal data masked, the check in plain words, its
   source (built-in, proposed, learned) and the change since the previous
   version.
5. A finding that grows by more than 50% between versions SHALL become an
   attention item on Home.

### Requirement 3: What would fix it

**User Story:** As a data owner, I want a proposed fix for each finding,
so that I go from a problem to a program in one click.

#### Acceptance Criteria

1. FOR each finding, THE System SHALL show the fit: the action kinds that
   could close it, the cheapest first, with a reason in plain words.
2. FOR an empty-value finding, THE System SHALL estimate how predictable
   the column is from the others (the share of a 5% sample whose value an
   exact match on the same entity key fills right), and SHALL propose
   Auto-fill when it is at least 80%, else Ask when a contact column
   exists. A model fill is out of scope here: the language model sees only
   masked values, so its guesses cannot be scored against the real value,
   and no column model exists yet. Milestone 23 (one evaluation harness)
   scores model fills against held-out values.
3. WHEN an installed app's template fits the finding, "Fix it with a
   program" SHALL open the new program flow at "Check the plan" with that
   template and the finding's rows; else it SHALL open "Describe the goal"
   with a drafted goal sentence.
4. A finding marked "Explain only" SHALL offer "Mark as expected", which
   turns the check into an exclusion for future programs on this dataset.

### Requirement 4: Default apps and panels

**User Story:** As a new user, I want charts and checks to work right
after deploy, so that I see value before I install anything.

#### Acceptance Criteria

1. THE stage SHALL install `data-insights` and `anomaly-watch` on first
   deploy, and the App Store SHALL label them "Installed by default".
2. THE app manifest SHALL gain `checks` (built-in check kinds a declarative
   app can add) and use the existing `panels` contribution for the dataset
   charts and the findings list.
3. WHEN a default app is disabled, THE dataset page SHALL say which cards
   are gone and link to the App Store.
4. `anomaly-watch` SHALL show its cost per run in the App Store and SHALL
   skip datasets above a row cap in the stage config (default 10 million).

### Requirement 5: GUI bugs

**User Story:** As any user, I want the GUI to work without surprises.

#### Acceptance Criteria

1. "Show more" on the dataset page SHALL show the full explanation
   (today it shows the same truncated text).
2. A bug sweep SHALL check every page in demo mode and on dev: no console
   error, no failed request other than an expected 404, no dead link, no
   text cut off at 320, 390, 840 and 1280 px, light and dark mode both
   readable.
3. EVERY bug found SHALL get a failing test first and then the fix; the
   list SHALL be recorded in `bugs.md` in this spec folder.

### Requirement 6: Quality

#### Acceptance Criteria

1. Coverage SHALL stay at or above 80% in every unit; property tests SHALL
   cover check counting and histogram buckets.
2. THE dev check SHALL run on `online_retail_full` and SHALL show at least
   the findings: 4,382 empty descriptions, 243,007 rows without a customer,
   negative quantities and prices, and non-product stock codes.

## Status after milestone 27

Checked on dev (`online_retail_full`, version 1) on 2026-12-12.

| Requirement | Status | Where | Reason if not Done |
|---|---|---|---|
| 1.1 "What this data is" card | Done | `web/src/pages/DatasetStory.tsx` | |
| 1.2 Sentence with the schema, full explanation | Done | `services/internal/platform/llm/bedrock.go`, `dataset/propose.go` | |
| 1.3 One chart per column | Done | `web/src/pages/DatasetCharts.tsx` | |
| 1.4 Histogram buckets, rows per day | Done | `jobs/src/ceap_jobs/profile/job.py` | |
| 1.5 "About this data" story | Done | `GET /datasets/{id}/insights` (`story`), `services/internal/understand/check/uses.go` | Good for lists only templates whose columns and findings exist in the dataset |
| 1.6 Apache ECharts with fallbacks | Done | `web/src/ui/Chart.tsx` | |
| 2.1 Built-in checks after every profile | Done | `jobs/src/ceap_jobs/checks/plan.py`, Glue `ceap-<stage>-checks` | |
| 2.2 Up to 10 proposed checks, reviewed | Done | `PUT /datasets/{id}/checks/{checkId}`, Checks tab | The model still proposes the two cancellation rules apart; a person edits one into the shared `expected` rule |
| 2.3 Isolation forest scan | Done | `jobs/src/ceap_jobs/anomaly` | |
| 2.4 Finding count, share, examples, source, change | Done | `GET /datasets/{id}/insights` | |
| 2.5 Growth over 50% on Home | Done | Home attention items | |
| 3.1 Fit per finding | Done | `services/internal/understand/check/story.go` | |
| 3.2 Predictability of empty values | Done | `jobs/src/ceap_jobs/checks/predict.py` | Exact match on a 5% sample; model fill moved out of scope (masked values cannot be scored), see the criterion |
| 3.3 "Fix it with a program" | Done | `web/src/pages/DatasetStory.tsx`, `/programs/new` | |
| 3.4 "Mark as expected" | Done | `POST /datasets/{id}/findings/{checkId}/expected` | |
| 4.1 Default install, App Store label | Done | `apps/data-insights`, `apps/anomaly-watch` | |
| 4.2 `checks` contribution and panels | Done | `services/internal/platform/app` | |
| 4.3 Disabled default app notes | Done | dataset page | |
| 4.4 Cost per run, row cap | Done | App Store, `anomalyRowCap` | |
| 5.1 "Show more" shows the full text | Done | `bugs.md` | |
| 5.2 Bug sweep, demo and dev | Done | `web/e2e/demo.sweep.spec.ts`, `web/e2e/dev.sweep.spec.ts`, `make e2e-dev` | The dev sweep signs in as the smoke user; its first run found 3 bugs, listed in `bugs.md` |
| 5.3 Failing test first, `bugs.md` | Done | `bugs.md` | |
| 6.1 Coverage 80%, property tests | Done | `make check`: Go 95.6%, Python 95.7%, web 97.2% lines | |
| 6.2 Findings on `online_retail_full` | Done | dev insights: 4,382 empty descriptions, 243,007 without a customer, 22,950 negative quantities (19,493 cancellations, 3,457 not), 5 negative prices, 7,465 non-product stock codes | |

