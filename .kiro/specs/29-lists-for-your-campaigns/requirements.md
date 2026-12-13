# Requirements Document

## Introduction

After this milestone, CEAP can find, every day or week, the customers a
business should act on (reward, protect, win back), hand that list to the
system that delivers the action (an email platform, a CRM, a campaign
tool), learn what was actually delivered, and prove the result from later
data against a control group. CEAP decides who, why and how many; it does
not send the campaign.

The first use is the "Know your best and most at-risk customers" pack for
a retail bank, on the PaySim fixture. Out of scope: building messages or
creatives, sending email for campaigns, credit or lending decisions.

## Glossary

- **Hand-off:** a new action kind. A run delivers its chosen actions of
  this kind as one batch (a file or one webhook call), not one call per
  record.
- **Delivery receipt:** the receiving system's report per action: `sent`,
  `skipped` (with a reason) or `failed`.
- **Outcome query:** SQL over later data that says, per subject, whether
  the program's success happened within a window after the action (for
  example "spent at least 10% more in the 30 days after").
- **Value tier:** a label per customer from their transactions: `top`
  (top 5% by spend over 90 days), `growing`, `at_risk` (spend down 50%
  against their own previous 90 days), `dormant` (no transaction in 60
  days), `new`.

## Requirements

### Requirement 1: Programs on a schedule

**User Story:** As a head of data, I want a program to run every day or
week on its own, so that the list is always fresh.

#### Acceptance Criteria

1. A program spec MAY declare `schedule: daily | weekly(<day>) | manual`
   with a time in UTC; the default stays `manual`.
2. THE stage SHALL create one EventBridge Scheduler schedule per scheduled
   program and SHALL remove it when the program is deleted or set to
   manual.
3. THE first real run of a program SHALL still need an approver; later
   scheduled runs SHALL run without one unless the program sets
   `approve: every_run`.
4. A scheduled run that would exceed a budget SHALL defer the rest, as
   today.

### Requirement 2: Hand-off action

**User Story:** As a head of data, I want CEAP to give my campaign tool a
clean list each run, so that my team keeps using the tools it knows.

#### Acceptance Criteria

1. THE System SHALL add action kind `hand_off` with destinations `s3`
   (CSV or JSON Lines in a bucket prefix the customer owns) and `webhook`
   (one signed call per run with the batch, or a signed link to the file
   when over 1 MB).
2. EACH row SHALL carry `runId`, `actionId`, `subject`, `reason` (plain
   words), `suggested` (a label such as `loyalty_offer`), `tier` when
   known, and `expiresAt`; personal-data columns SHALL be included only
   when the program lists them under `hand_off.include`.
3. Control-group subjects SHALL never be in a hand-off, and a test SHALL
   prove it for any assignment.
4. A hand-off SHALL be written once per run (idempotent on run id), and
   the run page SHALL link the file or show the webhook result.

### Requirement 3: Delivery receipts

**User Story:** As a head of data, I want to know what my campaign tool
actually sent, so that the result is measured on real contacts.

#### Acceptance Criteria

1. THE receiving system SHALL report receipts through the existing
   `POST /results` with `actionId` and status `sent`, `skipped` or
   `failed`, signed with the program's hand-off secret, or by dropping a
   receipts file next to the hand-off file.
2. THE readout SHALL measure the treated arm on `sent` actions, and SHALL
   show how many were handed off, sent, skipped and failed.
3. WHEN no receipt arrives within the program's receipt window (default
   3 days), THE action SHALL count as `unknown` and the readout SHALL say
   so instead of assuming it was sent.

### Requirement 4: Success from later behaviour

**User Story:** As a head of data, I want success measured from my own
data, so that I do not trust the campaign tool's report.

#### Acceptance Criteria

1. A program MAY declare `success: {query: outcomes.sql, window_days: N}`;
   the query returns one row per subject with `succeeded` (boolean) and
   optional `value` (for example extra spend).
2. THE outcomes job SHALL run the query for treated and control subjects
   once the window has passed, and the readout SHALL show the rate and,
   when `value` exists, the average value per subject with its interval.
3. Existing success kinds (`answered`, masked checks) SHALL keep working.

### Requirement 5: Customer value pack

**User Story:** As a head of data at a bank, I want to see my best and
most at-risk customers each week, so that I reward and keep them.

#### Acceptance Criteria

1. THE `customer-value` app (declarative) SHALL add value-tier checks for
   transaction datasets and three program templates: "Reward top
   customers", "Win back at-risk customers", "Wake up dormant customers",
   each with `hand_off`, a weekly schedule, a 60-day cooldown and a
   spend-based outcome query.
2. ON a transactions dataset, the dataset page SHALL show the tiers as a
   chart and the "needs" story SHALL name them ("312 top customers have
   had no offer in 90 days").
3. THE App Store pack "Know your best and most at-risk customers" SHALL
   list this app and SHALL say plainly that CEAP picks the customers and
   your campaign tool contacts them.

### Requirement 6: GUI

**User Story:** As a business user, I want to set up and watch a hand-off
without engineering help.

#### Acceptance Criteria

1. THE Setup tab SHALL have a "Hand off" card: destination (S3 prefix or
   webhook URL), file format, fields to include, a "Send a test batch"
   button, and the receipt secret shown once.
2. THE Setup tab SHALL have a "Schedule" card (manual, daily, weekly with a
   day and time) that says when the next run is.
3. THE Runs tab SHALL show per run: handed off, sent, skipped, failed,
   unknown; and a link to the file.
4. THE Overview tab SHALL lead with the result sentence from the outcome
   query, for example "Rewarded customers spent 12% more in the 30 days
   after than the control group (8% to 16%)."
5. THE new program flow SHALL offer the three templates when the dataset
   has transactions, and its "Connect actions" step SHALL use the Hand off
   card.

### Requirement 7: Proof

#### Acceptance Criteria

1. ON the PaySim fixture, a weekly "Win back at-risk customers" program
   SHALL run on dev with an S3 hand-off, a replayed receipt file, and a
   readout from the outcome query; the numbers SHALL be labelled
   simulated where the fixture is synthetic.
2. `docs/11-why-ceap.md` SHALL drop the *(coming)* marks for what this
   milestone builds.
