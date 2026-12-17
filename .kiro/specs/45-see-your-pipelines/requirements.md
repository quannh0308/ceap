# Requirements Document

## Introduction

Milestone 45, **See your pipelines**, draws the flows CEAP runs for one
dataset, and the flows it proposes, on the dataset's Pipeline tab.

The owner asked for it on the Fin page. Its left menu says "Pipeline 1
need you", yet the tab shows only the eight cards of milestone 40a,
"How CEAP read your data". Nothing shows what runs on a schedule, what
runs when new data lands, when it runs next, what it costs, or what is
waiting on a person.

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

Spec only. Milestone 45 depends on 40a (Pipeline tab), 43b (cost per
step) and, for its proposed flows, 44c (first model, score and drift).

## Glossary

- **Flow**: one trigger and the steps it starts for one dataset, for
  example "Every Monday 09:00: find customers, hold back 10%, send the
  ask, record results".
- **Live flow**: a flow whose trigger exists in AWS now (an EventBridge
  Scheduler schedule, an EventBridge rule, or an API call such as
  Learn).
- **Proposed flow**: a flow that an open proposal or a suggested action
  would start on Accept or Turn on.
- **Binding**: the AWS resource and state names behind one plain step.
- **Customer view**: the default view, plain words only.
- **Engineer view**: the same flow with AWS service icons, resource
  names and console links.

## Requirement 1: Live flows come from the real resources

**User story:** As a data owner, I want the drawing to show what really
runs, so that I can trust it.

1. WHEN the Pipeline tab opens, THEN CEAP SHALL list every live flow that
   touches the dataset family, read through `GET /families/{id}/flows`.
2. CEAP SHALL read each trigger from AWS at request time: the schedule
   expression and state from EventBridge Scheduler, the event pattern and
   state from EventBridge rules.
3. CEAP SHALL read each flow's steps from the Step Functions definition
   (`DescribeStateMachine`), the Glue job, or the Lambda call that the
   binding names.
4. IF a binding names a state that the live definition does not hold,
   THEN CEAP SHALL show the flow with the note "This drawing is out of
   date" and SHALL log the missing state name.
5. CEAP SHALL NOT store a drawn copy of any flow. A unit test SHALL check
   every binding against the CDK definitions in `infra/lib`.
6. The flows endpoint SHALL be read-only. It SHALL start, stop or change
   nothing.

## Requirement 2: Proposed flows

**User story:** As a data owner, I want to see what a proposal would
run before I accept it.

1. CEAP SHALL draw a proposed flow for each open goal proposal action and
   each suggested action that is not turned on.
2. A proposed flow SHALL use a dashed outline and the label "Proposed".
3. A proposed flow SHALL show its trigger, steps, expected cost per run
   and per month, and the decision it waits for ("Accept in Proposals",
   "Turn on in Actions").
4. WHEN the proposal is accepted and the trigger exists, THEN the flow
   SHALL show as live on the next read.
5. The spec 44 flow (label found, capped first model, Accept, score each
   version, drift, relearn) SHALL show as proposed until 44c ships its
   workflows, and SHALL then bind to them.

## Requirement 3: Customer view first

**User story:** As a data owner who does not know AWS, I want each flow
in my words.

1. Each step SHALL have a plain name of at most 6 words, for example
   "Score new orders", "Hold back 10% as control", "Send the ask".
2. Each flow SHALL show its trigger in words: "Every Monday 09:00 UTC",
   "When new data lands", "When you press Learn".
3. Each flow SHALL show its last run (time and result), its next run, and
   its cost per run and per month in USD.
4. The holdout step SHALL show the program's own holdout share.
5. Each step that needs a person SHALL say what it needs and link to the
   page where the person acts.
6. The customer view SHALL show no AWS service, resource or state name.

## Requirement 4: Engineer view

**User story:** As an engineer, I want the same flow with the AWS parts,
so that I can debug it.

1. A toggle "Customer view / Engineer view" SHALL switch the drawing. The
   choice SHALL persist per browser.
2. The engineer view SHALL show the official AWS Architecture Icons for
   EventBridge, EventBridge Scheduler, Step Functions, Glue, Athena,
   Lambda and S3 Tables.
3. Each step SHALL show its resource name and state names.
4. Each run SHALL link to its Step Functions execution or Glue job run in
   the AWS console.

## Requirement 5: Live state

**User story:** As a data owner, I want to see what runs now and what
broke.

1. A running step SHALL be highlighted and labelled "Running".
2. A failed step SHALL be red and SHALL show the reason in plain words
   and the next action, for example "Over the 2 USD monthly limit. Raise
   the limit in Settings or wait until 1 January."
3. A step waiting on a person SHALL be amber and labelled "Waiting for
   you".
4. State SHALL NOT use colour alone. Each state SHALL have a text label
   and an icon shape.
5. WHILE a flow runs, THEN the page SHALL read the flows again every 15
   seconds, and stop when no flow runs.

## Requirement 6: Layout and access

1. Flows SHALL draw left to right.
2. At 390 px wide and below, each flow SHALL wrap to a vertical list.
3. Each flow SHALL be an ordered list that a screen reader reads in step
   order, with the state in the text.
4. All controls SHALL work by keyboard, with visible focus.
5. WHEN `prefers-reduced-motion` is set, THEN nothing SHALL move or pulse.
6. A state change SHALL be announced once in a polite live region.

## Requirement 7: One place for each thing

1. The flows SHALL be the first section of the Pipeline tab. The 40a
   cards SHALL follow as "How CEAP read your data".
2. The menu count "N need you" SHALL count each waiting item once, across
   flows and 40a cards.
3. The flows SHALL link to Actions, Proposals and What CEAP learned for
   decisions and numbers. They SHALL NOT repeat their buttons, model
   metrics or proposal text.

## Requirement 8: Cost and limits

1. Cost per run SHALL be the sum of the run's step costs (43b
   `actualUsd`), or the estimate before the run ends.
2. Cost per month SHALL be the sum over the last 30 days of runs. For a
   flow with fewer than 2 runs, it SHALL be the expected runs per month
   times the estimate, labelled "estimate".
3. The flows endpoint SHALL answer in under 1 second at p95 for a family
   with 10 flows, using a cache of at most 30 seconds.
