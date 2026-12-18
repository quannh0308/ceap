# Requirements Document

## Introduction

Milestone 45, **See your pipelines**, draws the flows CEAP runs for one
dataset, and the flows it proposes, on the dataset's Pipeline tab.

The owner asked for it on the Fin page. Its left menu says "Pipeline 1
need you". The tab shows the cold-start loop "How CEAP read your data"
(8 cards), the "Model health" loop (5 cards), a capability fold and the
lineage strips (`web/src/pages/work/Pipeline.tsx:79-86`). Nothing shows
what runs on a schedule, what runs when new data lands, when it runs
next, what it costs, or what waits on a person.

Today this is spread over five places:

- a program's schedule is a text field in its spec, `weekly(MON) 09:00`
  (`services/internal/act/program/spec.go:36`);
- its runs are a list of id, mode, status and start time
  (`api/openapi.yaml:3916`, `RunSummary`);
- the health check, the Monday relearn and the daily score are AWS
  resources that no page names (`infra/lib/monitor-job.ts:92`,
  `infra/lib/brain-schedule.ts:7`, `infra/lib/ml-schedules.ts:9`);
- the status columns job runs after every ingest and program run, and
  shows only "last written" (`api/openapi.yaml:6886`);
- proposals list their actions and cadence as text
  (`api/openapi.yaml:7050`, `ProposalAction`).

Milestone 45 reads these sources live, through the CEAP API and read-only
AWS calls. It draws each flow left to right in plain words. An engineer
view shows the same flow with AWS icons and console links.

The flows replace the "Model health" loop on the tab. Each piece of work
appears once.

Spec only. Milestone 45 depends on 40a (Pipeline tab), 41c (jobs by
unit), 43b (cost per step), 44a.5 (step times on the version item) and
44c (the `brainlearn` and `outcomescore` workflows). The build starts after 44c ships. Its `log_run` binding
lands after milestone 39c ends.

## Glossary

- **Flow**: one trigger and the steps it starts for one dataset, for
  example "Every Monday 09:00: approve, find customers, hold back 10%,
  send the ask, record results".
- **Live flow**: a flow whose trigger exists now: an EventBridge
  Scheduler schedule, an EventBridge rule, or an API call such as Learn.
- **Proposed flow**: a flow that an open proposal or a suggested action
  would start on Accept or Turn on.
- **Binding**: the AWS resource and state names behind one plain step.
- **Hidden state**: a state of a bound machine that no step draws, named
  on an explicit list with a reason.
- **Customer view**: the default view, plain words only.
- **Engineer view**: the same flow with AWS service icons, resource
  names and console links. Only a caller with the `administer` right on
  the owning unit gets it.

## Requirement 1: Live flows come from the real resources

**User story:** As a data owner, I want the drawing to show what really
runs, so that I can trust it.

1. WHEN the Pipeline tab opens, THEN CEAP SHALL list every live flow that
   touches the dataset family, read through `GET /families/{id}/flows`.
2. CEAP SHALL read each trigger at request time: schedule expression and
   state from EventBridge Scheduler, event pattern and state from
   EventBridge rules.
3. CEAP SHALL read each flow's steps from the Step Functions definition
   (`DescribeStateMachine`), the Glue job, or the Lambda call that the
   binding names.
4. IF a binding names a state that the live definition does not hold,
   THEN CEAP SHALL show the flow with the note "This drawing is out of
   date" and SHALL log the missing state name.
5. CEAP SHALL NOT store a drawn copy of any flow.
6. A test SHALL check both ways against the CDK stacks in `infra/lib`.
   Every bound name SHALL exist. Every state of a bound machine SHALL be
   bound or on the hidden list.
7. Program schedule names SHALL come from `gap.ProgramScheduleName`, not
   from a copied string.
8. The flows endpoint SHALL be read-only. It SHALL start, stop or change
   nothing.

## Requirement 2: Proposed flows

**User story:** As a data owner, I want to see what a proposal would
run before I accept it.

1. CEAP SHALL draw a proposed flow for each open goal proposal action and
   each suggested action that is not turned on.
2. CEAP SHALL draw each action id once. A proposal action and a
   suggested action share the action id (`brief/propose.go:315`), so the
   pair draws once.
3. The action kind SHALL pick the template: `campaign` to `campaign`,
   `status_columns` to `status_columns`, `data_request` to
   `data_request`, `program` to `install_app`. Any other kind SHALL draw
   its title only, with no steps.
4. A proposed flow SHALL use a dashed outline and the label "Proposed".
5. A proposed flow SHALL show its trigger, steps, expected cost per run
   and per month, and the decision it waits for ("Accept in Proposals",
   "Turn on in Actions").
6. The tab SHALL show at most 3 proposed flows. More SHALL show as "N
   more in Proposals and Actions", with a link.
7. WHEN a proposal is accepted and its trigger exists, THEN the flow
   SHALL show as live on the next read.
8. WHEN a `data_request` is accepted, THEN its flow SHALL become a live
   one-time flow that waits for the data owner's answer. WHEN the new
   version lands, THEN the request SHALL show as done and the work
   SHALL continue in the "When new data lands" flow.

## Requirement 3: Customer view first

**User story:** As a data owner who does not know AWS, I want each flow
in my words.

1. Each step SHALL have a plain name of at most 6 words, for example
   "Score new orders", "Hold back 10% as control", "Send the ask".
2. Each flow SHALL show its trigger in words: "Every Monday 09:00 UTC",
   "When new data lands", "When you press Learn".
3. Each flow SHALL show its last run (time, result and duration), its
   typical duration, its next run, and its cost per run and per month in
   USD (Requirement 10, Run times).
4. The holdout step SHALL show the program's own holdout share.
5. Each step that needs a person SHALL say what it needs and link to the
   page where the person acts.
6. The customer view SHALL show no AWS service, resource, state or error
   code name. Failure causes SHALL map from error codes to plain words,
   with a generic sentence as the fallback.

## Requirement 4: Engineer view

**User story:** As an engineer, I want the same flow with the AWS parts,
so that I can debug it.

1. The server SHALL return engineer fields only to a caller with the
   `administer` right on the dataset's owning unit. Other callers SHALL
   get no resource names, state names or execution ARNs.
2. A toggle "Customer view / Engineer view" SHALL switch the drawing. It
   SHALL show only when the server returned engineer fields. The choice
   SHALL persist per browser.
3. The engineer view SHALL show the official AWS Architecture Icons for
   EventBridge, EventBridge Scheduler, Step Functions, Glue, Athena,
   Lambda and S3 Tables. The icons SHALL be built at build time. No icon
   file SHALL go into the repo.
4. Each step SHALL show its resource name and state names.
5. Each run SHALL link to its Step Functions execution or Glue job run in
   the AWS console. The web SHALL build the link.

## Requirement 5: Live state

**User story:** As a data owner, I want to see what runs now and what
broke.

1. A campaign run that waits for approval SHALL show its first step
   "Approve the run" as "Waiting for you", read from `Run.status`.
2. A dry run SHALL show "Keep to the limits" and "Send the ask" as
   "Skipped in a dry run".
3. A running step SHALL be highlighted and labelled "Running".
4. A failed step SHALL be red and SHALL show the reason in plain words
   and the next action, for example "Over the 2 USD monthly limit. Raise
   the limit in Settings or wait until 1 January."
5. A step waiting on a person SHALL be amber and labelled "Waiting for
   you".
6. State SHALL NOT use colour alone. Each state SHALL have a text label
   and an icon shape.
7. WHILE a flow runs, the page SHALL read the flows again every 15
   seconds. It SHALL stop when no flow runs.

## Requirement 6: Layout and access

1. Flows SHALL draw left to right.
2. WHEN the flow area is 390 px wide or less, THEN each flow SHALL wrap
   to a vertical list. The rule SHALL use the content width, not the
   viewport.
3. Each flow SHALL be an ordered list that a screen reader reads in step
   order, with the state in the text. Arrows SHALL be `aria-hidden`.
4. All controls SHALL work by keyboard, with visible focus.
5. WHEN `prefers-reduced-motion` is set, THEN nothing SHALL move or pulse.
6. A polite live region SHALL announce state changes once per poll, in
   one combined sentence.

## Requirement 7: One place for each thing

1. The flows SHALL be the first section of the Pipeline tab. The
   cold-start cards SHALL follow as "How CEAP read your data".
2. The flows SHALL replace the "Model health" loop. Its 5 cards SHALL
   become steps of the "Check models on each new version" and "Every
   Monday: relearn" flows, with the same text and counts.
3. Status columns SHALL appear once: as a live flow when the setting is
   on, or as a proposed flow when it is off.
4. The menu count "N need you" SHALL count each waiting item once, across
   flows and cold-start cards.
5. The flows SHALL link to Actions, Proposals and What CEAP learned for
   decisions and numbers. They SHALL NOT repeat their buttons, model
   metrics or proposal text.
6. The "When new data lands" flow SHALL link to the Summary's "How long
   each step took" (spec 44, Requirement 19, How long the load took) for
   one version's steps, rows, cost and estimate. The flow SHALL NOT
   repeat that per-version list.

## Requirement 8: Cost and limits

1. A gated flow's cost per run SHALL be the sum of the run's 43b step
   costs (`actualUsd`), or the estimate before the run ends.
2. A flow outside the 43b gate (health check, status columns, and the
   relearn until its 43b record exists) SHALL take its cost from Glue
   `GetJobRuns` `DPUSeconds` times the DPU-hour price. It SHALL be
   labelled "measured from the job run".
3. Cost per month SHALL be the sum over the last 30 days of runs. For a
   flow with fewer than 2 runs, it SHALL be the expected runs per month
   times the estimate, labelled "estimate".
4. The flows endpoint SHALL answer in under 1 second at p95 for a family
   with 10 flows. It SHALL use a 10-second cache and parallel AWS reads.

## Requirement 9: Data stays inside its reach

1. CEAP SHALL call `GetExecutionHistory` with `includeExecutionData`
   false. No state input or output SHALL reach the response.
2. The handler SHALL keep only executions of the requested dataset and
   of the caller's 41c units before any field reaches the response.
3. A program that joins a dataset in another unit SHALL name that
   dataset only when the caller can read it.
4. The MCP role SHALL get none of the new AWS reads.

## Requirement 10: Run times

Added on 2026-12-17 at the owner's request ("how long does it take to
run the initial job?"). Spec 44, Requirement 19, How long the load took,
covers one version on the Summary. This requirement covers every flow
over time.

**User story:** As a data owner, I want to see how long each flow and
step usually takes, so that I can tell a slow run from a normal one.

1. Each live flow SHALL show its last run's duration and its typical
   duration: the median of its last 10 finished runs that succeeded.
2. With fewer than 3 such runs, the flow SHALL show the last duration
   only and say "too few runs for a typical time".
3. A running flow SHALL show "running for N minutes" and its typical
   duration. WHEN a run passes twice its typical duration, THEN the row
   SHALL say "slower than usual".
4. A campaign run's duration SHALL count from its approval to its end.
   The wait for approval SHALL show apart, as "waited N hours for
   approval".
5. Each step bound to a Glue job SHALL show its typical duration from
   the same 10 runs. Other steps SHALL show the last run's time only.
6. Each duration SHALL name its source in the engineer view: Step
   Functions execution `startDate` and `stopDate`, Glue job run
   `StartedOn` and `CompletedOn`, the campaign run record, or the
   version item that spec 44 writes.
7. A proposed flow SHALL show the expected duration of its first run,
   labelled "estimate", when CEAP has a sizing estimate for it, and no
   duration otherwise.

## Amendment of 2026-12-18: the drawing app

The owner asked for a drawing app, installed by default, that draws
pictures in the customer's dataset pages once CEAP understands a
dataset. The pictures use names from what the data means, for example
"Taxi rides 2011-2016" -> "Zone and hour summary" -> "Tip model
(weak)", not table ids. They use the card style of the README figures:
an icon card with a title and one plain line, grouped in labelled
lanes, left to right, with AI and PERSON badges.

Requirements 11 to 14 add this. The flows of Requirements 1 to 10 are
drawn by the same app in the same style. These requirements also
depend on spec 46: the cube (46a), the stored story and questions
(46a, 46b), the business actions and tests (46d) and the weak-model
label (46, Requirement 11.3). Spec 46 ships, with its proof on six
datasets, before 45.11 builds.

Revised on 2026-12-18 after a no-context review: the picture replaces
the Summary's "What it contains" card and only links, so that it
repeats no card of the Summary page.

## Requirement 11: A drawing app, installed by default

**User story:** As a data owner, I want CEAP to draw what it built for
my data without setup, so that I see it on day 1.

1. CEAP SHALL ship a declarative app `drawings` with `default: true`
   and two panels: `understood` and `flows`.
2. The `understood` panel SHALL replace the Summary page's "What it
   contains" card, titled "What CEAP understood". It SHALL keep that
   card's left-out tables, notes and "See products" link under the
   picture. The `flows` panel SHALL show on the Pipeline tab as
   Requirement 7, One place for each thing, orders it.
3. WHEN an admin turns the app off for the stage, THEN each panel SHALL
   show the same content as plain ordered lists, with no picture. The
   web SHALL read the install state from `GET /apps`.
4. The app SHALL run no code over the data and SHALL add no AWS
   resource. It SHALL only lay out what the API returns.

## Requirement 12: What CEAP understood, per family

**User story:** As a data owner, I want one picture of what CEAP
understood about a family, so that I can check it at a glance.

1. CEAP SHALL serve `GET /families/{id}/understood`, read-only, with
   `x-ceap-right: read`, built from records CEAP has already stored.
   CEAP SHALL NOT store a drawn copy.
2. The handler SHALL read the stored story and questions blobs
   directly. It SHALL NOT start the question engine or tell a story,
   and SHALL run no Athena query. WHEN a blob is missing, THEN its card
   SHALL say "Not read yet".
3. The picture SHALL hold four lanes, left to right inside each lane:
   - **Your data**: one card per table, with its row count and role,
     and arrows for the links between tables, labelled with what they
     join on in words;
   - **What CEAP read**: the cube summary, the story, quality findings
     that block an answer, and outside data with its license;
   - **What CEAP can predict**: each label column and each model, with
     its result in words;
   - **What CEAP proposes**: one count card, for example "3 actions, in
     Actions", linking to the Actions page.
4. Each card SHALL link to the page or card that holds its detail. A
   card SHALL NOT carry a state chip, an action title, a button, a
   model metric or story text, because the Summary page shows those in
   its own cards (Requirement 7.5, and spec 46, Requirement 13.3).
5. A card for a meaning that an LLM proposed and a person has not
   confirmed SHALL carry the AI badge. A model or outside source that is
   proposed and not accepted SHALL draw dashed, as the legend says.
6. A model with an AUC under 0.65 SHALL show "(weak)" in its title,
   from spec 46, Requirement 11.3. A model that does not beat the rule
   SHALL show "rule decides".
7. The picture SHALL respect reach. A joined dataset of another unit
   SHALL draw as one card "A joined dataset" when the caller cannot
   read it.
8. The response SHALL answer in under 1 second at p95 for a family of
   10 tables, with a 10-second cache.
9. The reader behind this operation SHALL be the one reader of what
   CEAP understood. Spec 47 builds its knowledge entries from it.

## Requirement 13: Names from the data's intent

**User story:** As a data owner, I want the picture in my words, so
that I need no table ids to read it.

1. Each card title SHALL come from what CEAP understood:
   - a table with a calendar time column: its row noun and time span,
     for example "Taxi rides 2011-2016";
   - a table with a time index: its row noun and the index span, for
     example "PaySim transfers, 744 hours";
   - a snapshot table with no time: its row noun and "one row each",
     for example "Telco customers, one row each";
   - the cube: its grain in words, for example "Zone and hour summary";
   - a label or model: the outcome in words, for example "Tip model";
   - the proposals count card: the count and its page.
   The row noun SHALL come from the family record (`Family.Noun`).
2. The customer view SHALL show no table id, column id, AWS service
   name or resource name. A test SHALL fail when a customer-view title
   or line matches a table id, a column id or `^[a-z0-9_]+$`, or when a
   time span is empty.
3. WHEN CEAP has no words for a thing yet, THEN the title SHALL be the
   dataset's display name and the line SHALL say "Not read yet".
4. A title SHALL be at most 32 characters and a line at most 64.
5. The engineer view (Requirement 4, Engineer view) SHALL add the table
   ids, the join columns and the AWS service icons.

## Requirement 14: One card style

**User story:** As the owner, I want the pictures in the app to look
like the README figures, so that CEAP reads as one product.

1. A card SHALL show an icon, a bold title and one plain line, with an
   optional badge (AI, PERSON or GATE) at its top right.
2. Cards SHALL sit in labelled lanes and draw left to right with arrows.
   An arrow MAY carry a short label.
3. The layout SHALL use the constants of `docs/figures/build.py`: card
   width 226 px, gap 56 px, title wrap 18 and line wrap 32 characters.
   Cards a line SHALL follow the container width: 3 at 790 px or more,
   2 at 508 px or more, else 1, with arrows down. A test SHALL fail when
   the web constants and `build.py` differ.
4. The customer view SHALL use the official AWS Architecture Icons of
   the general resource set (users, document, chart, gear, magnifying
   glass, chat). The engineer view SHALL use the service icons. Both
   come from the build-time icon script of Requirement 4.3.
5. Planned or proposed cards SHALL draw dashed in amber, as in the
   README legend. Each picture SHALL carry a legend for its badges and
   for dashed cards.
6. Requirement 6, Layout and access, SHALL hold for both pictures:
   ordered lists for screen readers, arrows `aria-hidden`, keyboard
   focus, no motion under `prefers-reduced-motion`.
