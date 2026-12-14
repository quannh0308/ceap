# Requirements Document

## Introduction

Milestone 33 mines facts across a dataset group and orders the questions
by a fixed interestingness score. That score says what is unusual in the
data, not what a person finds worth acting on. After this milestone CEAP
learns, per account, which kinds of question people open, expand and act
on, and shows those first, while it keeps trying the others. When a
question leads to "ask these people" (for example the 135 Olist
customers who own products with no review), CEAP orders the list by the
response-propensity champion and measures the answers against a
holdout.

Out of scope: learning across accounts, ranking the facts inside one
kind by a model, and any change to how facts are mined or scored in
milestone 33.

## Glossary

- **Arm:** one (question kind, dataset role) pair, for example
  `relation` on a dataset whose role is `orders`. The bandit learns one
  value per arm.
- **Session:** one load of the questions card for one dataset group by
  one signed-in user, with a session id.
- **Question event:** `shown`, `opened`, `expanded`, `action_accepted`
  or `dismissed`, with the session id, arm, position and the probability
  that the policy gave the shown order.
- **Acted on:** a shown question whose action a person accepted in the
  same session (it opened a program, a check, a segment or a data
  request).
- **Propensity champion:** the promoted response model of the program
  that would send the asks (milestones 10, 23 and 25).

## Requirements

### Requirement 1: Record what people do with questions

**User Story:** As a data owner, I want CEAP to notice which questions I
use, so that the useful ones come first next time.

#### Acceptance Criteria

1. THE GUI and MCP `list_questions` SHALL send question events through
   `POST /datasets/{id}/questions/events`, at most one `shown` per
   question per session.
2. Each event SHALL carry the session id, arm, position, policy name and
   the shown-order probability. THE System SHALL store no question text
   and no row values in an event.
3. AN event from a session older than 24 hours, or with an unknown
   question, SHALL be rejected with the standard error body.

### Requirement 2: Learned ranking with exploration

**User Story:** As a data owner, I want the ranking to learn from my
team, but still show me new kinds of question, so that one early click
does not hide everything else.

#### Acceptance Criteria

1. THE starting order SHALL be the milestone 33 order. Each arm SHALL
   start from a Beta prior whose mean comes from the interestingness
   score, worth at most 5 pseudo-events.
2. THE ranker SHALL use Thompson sampling over arms: one draw per arm
   per session, questions ordered by draw, then by milestone 33 score
   inside an arm. The 8-question cap and "at most 2 per kind first"
   SHALL still hold.
3. Rewards SHALL be weighted: `opened` 0.2, `expanded` 0.3,
   `action_accepted` 1.0, `dismissed` 0. A question shown and not
   touched SHALL count as a 0 reward with weight 0.5.
4. THE arm state SHALL be stored per account (one stage, one table),
   decay by a factor of 0.98 per day, and be readable and resettable by
   an approver.
5. A new or rarely shown arm (fewer than 20 weighted events) SHALL get
   one of the 8 slots in at least 1 of every 5 sessions.
6. THE ranker SHALL never drop a question kind for good: every arm with
   a fact SHALL be shown at least once in every 20 sessions.
7. A person SHALL be able to turn learning off per account; the card
   then uses the milestone 33 order.

### Requirement 3: Offline replay test

**User Story:** As a maintainer, I want to check a ranking policy on
past sessions before it reaches people.

#### Acceptance Criteria

1. THE System SHALL replay a policy over logged sessions with inverse
   propensity weighting, using the stored shown-order probability, and
   SHALL report the acted-on share with a 95% bootstrap interval.
2. UNTIL real logs exist, the test SHALL run on a seeded simulated
   click model in which arms have fixed, known rewards. On it the
   learned policy SHALL reach the best arm's reward within 10% after
   2,000 sessions, and SHALL show every arm at least once per 20
   sessions.
3. A policy SHALL reach the GUI only as a milestone 23 candidate with a
   replay scorecard.

### Requirement 4: Propensity-ranked ask lists

**User Story:** As a data owner, I want the people a question says to
ask ordered by who is likely to answer, so that a small daily budget
gets the most answers.

#### Acceptance Criteria

1. WHEN a question's action is an ask list, THE System SHALL score each
   person with the propensity champion of the ask program, with the
   same features code as batch scoring (milestone 25).
2. IF the program has no promoted champion, THE list SHALL use the
   program's rule order and SHALL say so on the card.
3. THE holdout from milestone 8 SHALL be drawn from the eligible people
   before ranking, so a person's propensity never changes their arm.
4. INSIDE the treated arm, a random-order arm (default 20% of the daily
   ask budget) SHALL take people at random, so ranked and random order
   are compared at the same budget.
5. THE readout SHALL show answers per 1,000 asks for ranked, random and
   holdout, and the lift of ranked over holdout and over random, each
   with a 95% interval.

### Requirement 5: Metrics and Gate D

#### Acceptance Criteria

1. THE System SHALL report per account, per day: sessions, questions
   shown, opened, expanded, acted on and dismissed, per policy.
2. A learned-ranking A/B SHALL assign each session to `learned` or
   `score` (the milestone 33 order) at 50/50 by a hash of the session
   id.
3. **Gate D, ranking:** the learned arm SHALL raise the acted-on share
   over the `score` arm, with the lower 95% bound of the difference
   above 0, over at least 800 sessions per arm and at least 14 days.
4. **Gate D, ask list:** ranked order SHALL beat random order on answer
   rate, with the lower 95% bound of the difference above 0, at the
   same daily budget, over at least 500 asks per arm.
5. Gate D SHALL be recorded in doc 04 with the numbers and the data
   source (real sessions or replay), and SHALL NOT be called met on
   simulated or replayed data alone.

### Requirement 6: Honest limits

#### Acceptance Criteria

1. THE docs SHALL state that the ranking half of Gate D needs real
   users: a dev stage with one person cannot reach 800 sessions per arm.
2. THE docs SHALL state that Olist answers are replayed from real
   reviews, so a ranked-vs-random result on Olist shows that the model
   orders people, not that a real ask gets answered.
