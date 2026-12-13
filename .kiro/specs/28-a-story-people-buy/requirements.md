# Requirements Document

## Introduction

CEAP works, but it is described the way an engineer sees it (the target story is in
`docs/11-why-ceap.md`): "a gap-to-action
platform", "YAML programs", "holdout". A head of data at a bank reads the
README or the sign-in page and does not learn what CEAP would do for them on
Monday. After this milestone, the README, the GitHub description and the
GUI's first screens tell one story a buyer understands in 30 seconds, and
prove it with a worked example on bank-like data.

This milestone starts from a positioning review (`positioning.md` in this
folder). Out of scope: a hosted public demo, pricing, and new action kinds.

## Glossary

- **Headline promise:** the one sentence CEAP is sold on: "CEAP finds what
  is wrong or missing in your customer data, takes the cheapest action that
  fixes it, and proves the result against a control group."
- **Use case pack:** a named, installable set of templates, checks and demo
  data for one industry question, for example "Stop suspicious payments".
- **Proof line:** a measured result shown with its source, for example
  "1,016 of 1,036 descriptions filled right; control group 0 of 147".

## Requirements

### Requirement 1: One story, everywhere

**User Story:** As a head of data, I want to understand in 30 seconds what
CEAP does for me, so that I decide whether to look further.

#### Acceptance Criteria

1. THE README SHALL open with the headline promise, a three-step picture
   (Understand your data, Act on what is wrong, Prove it worked) and three
   proof lines from real runs, before any architecture.
2. THE README SHALL say who CEAP is for and who it is not for, in plain
   words (for: data teams that own customer, order or payment tables and
   must show results; not for: dashboards only, real-time streaming,
   teams without an AWS account).
3. THE GitHub repository description and topics SHALL match the headline
   promise (the owner sets them; the spec ships the exact text).
4. THE engineer content (flow, action kinds, YAML, architecture, stack)
   SHALL stay in the README under "How it works" and the docs, after the
   story.
5. EVERY screen title and empty state SHALL use the same words as the
   README: "understand", "act", "prove", "control group".

### Requirement 2: A front door, not a sign-in box

**User Story:** As a visitor, I want the site to tell me what CEAP is
before it asks me to sign in.

#### Acceptance Criteria

1. THE signed-out page SHALL show the headline promise, the three steps
   with one screenshot each, three proof lines, the use case packs, and
   two actions: "Sign in" and "Try the demo" (demo mode in the browser,
   no account).
2. THE signed-out page SHALL meet the same accessibility and width rules
   as the rest of the GUI.

### Requirement 3: Use case packs a buyer recognises

**User Story:** As a head of data at a bank, a shop or a marketplace, I
want to see my own problems named, so that I see CEAP is for me.

#### Acceptance Criteria

1. THE App Store SHALL group apps into use case packs with a business
   title and the question it answers, for example:
   - "Stop suspicious payments" (fraud-check, anomaly-watch): hold and
     confirm risky payments, measured against a control group.
   - "Complete your product catalog" (catalog-fill, data-insights).
   - "Hear from your customers" (review-request, slack-ask).
   - "Keep your data pipelines whole" (data-fix, github-route,
     csv-url-connector).
2. EACH pack SHALL state what data it needs in plain words and SHALL say
   what CEAP will not do (for example: "CEAP does not score credit or
   decide loans").
3. A new pack, "Know your best and most at-risk customers", SHALL be
   listed as "coming soon" until milestone 29 (`lists-for-your-campaigns`)
   builds it: value tiers from transactions, a weekly hand-off of the
   chosen customers to the customer's campaign tool, delivery receipts,
   and spend measured against a control group.

### Requirement 4: A bank walkthrough on real-shaped data

**User Story:** As a head of data at a bank, I want to see CEAP on data
that looks like mine.

#### Acceptance Criteria

1. THE demo mode SHALL include a "Retail bank" walkthrough on the PaySim
   fixture (synthetic mobile money payments): About this data, Data
   health, the fraud-check program, a practice run, a real run with the
   held payments, and the result against the control group.
2. `docs/11-for-banks.md` SHALL tell the same story in two pages: the
   problem, what CEAP does day 1, week 1 and month 1, what it needs
   (tables, roles, approvers), what stays in the bank's AWS account, and
   the honest limits.
3. EVERY number in the walkthrough SHALL come from a real run on the
   fixture or be labelled as illustrative.

### Requirement 5: Trust, said plainly

**User Story:** As a head of data in a regulated business, I want to know
CEAP is safe before I try it.

#### Acceptance Criteria

1. THE README and the signed-out page SHALL have a "Safe by design"
   section with facts that are true in the code: runs in your own AWS
   account, personal data masked before any model sees it, every real
   run needs an approver, budgets cap every action, every change is in
   the audit log, a control group is left alone on purpose.
2. EACH fact SHALL link to the doc or code that proves it.

### Requirement 6: Measure the story

#### Acceptance Criteria

1. A five-second test and a first-run task test SHALL be run with a
   reviewer that has no project context (a separate agent), on the README
   and the signed-out page; findings and fixes SHALL be recorded in
   `story-review.md`.
2. THE demo mode SHALL count, locally and without any network call, how
   far a visitor gets through the bank walkthrough, and SHALL show it in
   Settings > About for the owner's own testing only.
