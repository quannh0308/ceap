# Design Document: A GUI people understand

## Overview

The GUI moves from a map of the engine to a map of the user's job. Three
ideas carry the redesign:

1. **Home answers "is it working?"** Attention items first, then one card
   per program with its result sentence.
2. **One page per program.** Overview, Runs, Setup and Model are tabs of
   one page instead of five pages joined by a stage list.
3. **Setup is a guided flow.** The 8 stages survive only inside
   `/programs/new`, as six full-screen steps.

Look and feel follow Material Design 3, built with our own small React
components and CSS custom properties. No UI framework is added: the
bundle stays small, the demo mode and tests keep working, and the tokens
are ours to tune.

## Information architecture

```text
Today                          After
-----                          -----
Top bar: Data Programs         Navigation rail (>= 840 px) / bottom bar (< 840 px):
  Models App Store               Home | Data | Programs | Apps
  Agent tokens                 Top app bar: page title, Settings, account menu
Stage list 1-8 on every page   Settings: Models, Agent access, About (stage, version)

/                              /                      Home dashboard
/datasets, /datasets/new       /data, /data/new       list, upload
/datasets/:id                  /data/:id              tabs Overview | Columns
/programs, /programs/new       /programs              list
                               /programs/new          guided flow, 6 steps
/programs/:id/preview          /programs/:id?tab=...  tabs Overview | Runs | Setup | Model
/programs/:id/actions          (redirect to Setup)
/programs/:id/results          (redirect to Overview)
/runs/:id                      /runs/:id              run page
/models, /tokens               /settings/models, /settings/agents
/apps, /apps/:id               /apps, /apps/:id
```

Old paths redirect, so bookmarks and the guide's links keep working.

## Screens

### Home

```text
+--------------------------------------------------------------+
| CEAP                                      [settings] [account]|
+----+---------------------------------------------------------+
|Home| Good afternoon                                           |
|Data| CEAP finds missing or wrong values and fixes them.       |
|Prog|                                                          |
|Apps| Needs you (2)                                            |
|    | (!) Practice run of review-request waits for approval  > |
|    | (!) New dataset orders_2027 needs its columns confirmed > |
|    |                                                          |
|    | Your programs                                            |
|    | +---------------------------+ +-------------------------+|
|    | | Every order gets a review | | Every product has a     ||
|    | | [Live]                    | | description  [Live]     ||
|    | | 602 answers in 7 days     | | 1,016 filled in 7 days  ||
|    | | +56 pts vs control group  | | Waiting for outcomes    ||
|    | | Next run in 3 h           | | Next run tomorrow 06:00 ||
|    | +---------------------------+ +-------------------------+|
+----+---------------------------------------------------------+
```

### Program page, Overview tab

```text
Every order should get a review                      [Live] [...]
review-request . uses olist_orders . ranked by a model
[Overview] [Runs] [Setup] [Model]

Asked customers answered 56 points more often than the control group.
  Asked    ################################ 61.6%  (602 of 978)
  Control  ###                               5.7%  (6 of 106)
           range of the true difference: 51 to 61 points
  Window: [Real runs, Dec 11 - Feb 28 v]

Latest real run, 2 days ago
  2,000 rows > 751 missing > 542 can act > 488 asked . 54 control group
```

Programs have no run schedule of their own (a person or an agent starts
each run), so the home page shows when results next update: the daily
outcomes job at 02:00 UTC. A program card counts the records acted on in
the real runs of the last 7 days.

The funnel is one horizontal bar of segments with labels under it. Every
segment count comes from the run's preview, and the segments add up
(Requirement 5.2).

### New program flow

Six steps in a full-screen layout with an M3 linear progress bar, step
title, Back and Next. Leaving keeps the draft in `localStorage` under
`ceap.draft` (no secrets), so a person can come back.

| Step | Shows | Calls |
|---|---|---|
| Choose data | dataset picker cards, Upload a file | `GET /datasets` |
| Describe the goal | multi-line field, example chips, template cards | `GET /apps`, `POST /programs/draft` |
| Check the plan | the draft in plain words and its problems, "Show the files" | `POST /programs` (Next saves it) |
| Practice run | funnel, example records, "Nothing was changed" | `POST /programs/{id}/preview`, `GET /runs/{id}` |
| Connect actions | one card per action kind the program uses | `PUT /programs/{id}/actions` |
| Start | summary, budgets, control group, "Start a real run" dialog, or who may start it | `GET /programs/{id}/actions`, `POST /programs/{id}/runs` |

`POST /programs/{id}/check` is the online fraud scorer, not a program
check, so the plan step does not call it. The program files are shown read
only; editing YAML in the GUI was removed. Whether the person may start
the first real run comes from the ask approvers saved for the program
(empty means anyone signed in) compared with the email in the id token.

### Run page

Title "Every order should get a review: Real run, 2 days ago". Stat cards
stay. A funnel, then "What it did" with a chip per action kind, then
"Example records" as a table: record key (shortened, copy), what was
missing, action chip, value filled or question asked. An approve bar
appears at the bottom only when the status is `awaiting_approval`.
Today the run data (`Preview.sample`) holds the record key, the field and
the chosen action, not the filled value or the question text, so the table
shows those three; a record left out by a rule and a record where no action
fits get different chips.

### Data and dataset pages

The Data list is an M3 data table with name, rows, status chip, updated
(relative) and used by. The dataset page has a header (name, rows,
updated, status), then tabs. Columns is a table: column, meaning, role
chips (Key, Time, Personal data), example value. A confirmed schema shows
a success banner with Edit; an unconfirmed one shows the proposal with
role pickers and a Confirm button.

### Settings

Three sections: Models (one card per model: "Picks the records most
likely to answer first. Finds 33% more answers than the simple rule.",
version, trained time, Train now only when it can train), Agent access
(what a token allows, the list of tokens, a create form with pickers),
and About (stage, version, API health).

## Components and Interfaces

### Design tokens, `web/src/styles/tokens.css`

Material 3 roles as CSS custom properties, generated once from the seed
`#1d4ed8` with the Material color utilities and pasted as constants, in
`:root` (light) and `@media (prefers-color-scheme: dark)` (dark):

```text
--md-sys-color-primary / on-primary / primary-container / on-primary-container
--md-sys-color-secondary... tertiary... error...
--md-sys-color-surface / on-surface / surface-variant / on-surface-variant
--md-sys-color-surface-container-lowest ... -highest
--md-sys-color-outline / outline-variant
--md-sys-typescale-{display,headline,title,body,label}-{large,medium,small}
--md-sys-elevation-level0 ... level3
--md-sys-shape-corner-{small,medium,large,extra-large,full}
--md-sys-motion-duration-short2 / medium2, --md-sys-motion-easing-standard
```

The old `--color-*` names are removed; every component reads the M3 roles.

### Components, `web/src/ui/`

| Component | M3 pattern | Notes |
|---|---|---|
| `AppShell` | navigation rail / navigation bar, top app bar | breakpoint 840 px |
| `Button` | filled, tonal, outlined, text | one filled button per screen area |
| `Card` | elevated, filled, outlined | |
| `Chip` | assist, filter, status | status chip colours from roles |
| `Tabs` | primary tabs | URL `?tab=` |
| `Dialog` | basic dialog | focus trap, Esc closes |
| `Snackbar` | snackbar | `aria-live="polite"` |
| `DataTable` | table that scrolls in its container, cards below 600 px | |
| `Funnel` | custom | segments add up, labels below |
| `ResultBars` | custom | treated vs control with CI whisker |
| `Skeleton`, `EmptyState`, `ErrorState` | | |
| `Stepper` | full-screen flow progress | only in `/programs/new` |
| `IdText` | | 8 characters + copy button |
| `RelativeTime` | | `<time>` with title |

The components are grouped by kind in a few files: `Button.tsx` (Button,
LinkButton, IconButton), `Surfaces.tsx` (Card, Banner, Skeleton,
EmptyState, ErrorState, PageHeader), `Text.tsx` (IdText, RelativeTime,
ShowMore), `Charts.tsx` (Funnel, ResultBars, Stepper), and one file each
for Chip, Tabs, Dialog, Snackbar, DataTable, Icon and AppShell. Icons are
inline SVG paths; no icon font is loaded.

### Words and formats, `web/src/lib/`

- `words.ts`: one `Record<string, string>` from engine term to plain
  label, plus `label(term)` with the sentence-case fallback. Includes
  action kinds, run modes, statuses, rule ids, metric names and roles.
- `format.ts`: `count`, `percent`, `points`, `money`, `relative`,
  `shortId`, using `Intl`.
- `sentences.ts`: the goal sentence (moved from today's GoalHelp), the
  result sentence from a readout, and the funnel steps from a preview.

### Backend changes

| Change | Where |
|---|---|
| `DatasetSummary.updatedAt` | `api/openapi.yaml`, dataset store, list handler |
| Funnel remainder in `Preview`: `holdout`, the exact eligible gaps held back in a live run (0 in a dry run) | run handler, `api/openapi.yaml` |
| `GET /programs/{id}/actions` with saved state, no secrets | API handler, `api/openapi.yaml` |
| Readout of catalog-fill-full returns no outcomes | the daily outcomes run replaced final outcomes with non-final ones; the MERGE now keeps a final row |

The unlabelled 13 gaps on the run page were the difference between the
holdout estimate (subjects times the share, 134) and the gaps really held
back (147). `holdout` is computed as `eligibleGaps - sum(proposed)`, so it
is exact for every stored run, old ones included. Budget deferrals happen
later, in arbitration, and the run page reads them from `counts.deferred`.

## Correctness Properties

1. For any preview, `eligibleGaps = sum(proposed) + holdout`; on the run
   page `sum(proposed without none) = executed + deferred + allowed +
   failed`. (Requirements 5.2, 9.2)
2. For any engine term, `label(term)` is non-empty, contains no `_` or
   `:`, and starts with a capital letter. (Requirement 2.1)
3. For any count `n`, `count(n)` parses back to `n` in the `en` locale.
   (Requirement 2.3)
4. For any page in demo mode at widths 320, 390, 840 and 1280 px, the
   document is no wider than the viewport. (Requirement 8.3)

## Error Handling

| Condition | What the person sees |
|---|---|
| API 401 | the page signs in again silently; on failure, the sign-in screen |
| API 403 `not_an_approver` | "Only approvers can do this. Ask an approver." |
| Readout `insufficient_data` | the waiting explanation, never 0% |
| Readout 503 | "Results are being calculated" skeleton, retry after `Retry-After` |
| Network error | error state with Retry |

## Testing Strategy

- **Unit (vitest + Testing Library + msw):** every component and page;
  property tests with fast-check for the four properties above.
- **Accessibility:** `vitest-axe` on every page render; Playwright with
  `@axe-core/playwright` in demo mode.
- **End to end (Playwright, demo mode, port 5193):** home, program page
  tabs, the new program flow to "Start", a run page, the dataset confirm,
  install and uninstall an app, at 1280 and 390 px.
- **Go unit:** `updatedAt`, the funnel remainder, `GET actions` without
  secrets, and the readout fix.
- **Live check on dev:** the walk in `ux-review.md` repeated on the
  deployed site.
