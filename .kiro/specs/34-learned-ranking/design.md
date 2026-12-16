# Design: Learn what matters

## Overview

Two parts share one rule: a learned order is a candidate (milestone 23)
and must beat the fixed order it replaces, measured against a control.

1. **Question ranking** (`services/internal/understand/business/rank`): a
   Thompson-sampling bandit over arms (question kind x dataset role)
   reorders the milestone 33 questions per session.
2. **Ask lists** (`services/internal/understand/business/asklist`): a question
   whose action is "ask these people" becomes a list ordered by the
   propensity champion, split into holdout, random and ranked arms.

The language model plays no part in either. Mining, scores and the
version pin stay as in milestone 33.

## Events

`POST /datasets/{id}/questions/events` takes a batch:

```json
{
  "session_id": "01JF...",
  "policy": "learned",
  "events": [
    {"question_id": "relation:review_score:days", "arm": "relation|orders",
     "kind": "shown", "position": 1, "p_shown": 0.62}
  ]
}
```

`question_id` is the milestone 33 fact key (kind and columns), stable
across calls on the same versions. Events go to Firehose
`ceap-<stage>-results` with `type = question_event` and land in the
Iceberg table `question_events`. No question text and no row values are
sent. The GUI makes the session id when the card loads; MCP clients get
one in the `list_questions` answer.

## Arm state

| Item | pk | sk |
|---|---|---|
| Arm state | `RANK#<stage>` | `ARM#<kind>#<role>` |
| Ranking switch | `RANK#<stage>` | `SETTINGS` |

Each arm holds `alpha`, `beta`, `weighted_events`, `last_shown_session`
and `updated_at`. One account runs one stage, so "per account" is the
stage table. The keys are added to the structure steering file first.

An hourly EventBridge Scheduler rule runs `ceap-<stage>-arbiter` in a
`rank_update` mode. It reads new events from `question_events`, folds
them in and writes the arms with a condition on `updated_at`, so two
updates never double-count. Decay: before each fold, `alpha` and `beta`
move toward the prior by `0.98 ^ days since updated_at`.

## Prior and reward

- Prior: mean `m = s / (s + 1)` where `s` is the arm's best milestone 33
  score in this group, capped at 0.9; `alpha = 5m`, `beta = 5(1 - m)`.
- Reward per question per session: the largest of opened 0.2, expanded
  0.3, accepted 1.0; dismissed 0. A shown, untouched question adds
  `beta += 0.5`. A rewarded one adds `alpha += r`, `beta += 1 - r`.

## Ranking a session

1. Hash the session id: even goes to `learned`, odd to `score`, unless
   learning is off.
2. `score`: the milestone 33 order.
3. `learned`: draw `theta ~ Beta(alpha, beta)` per arm with a facts list;
   order arms by draw; take facts in milestone 33 score order inside
   each arm; then apply "at most 2 per kind first, 8 in total".
4. Exploration guard: if an arm with fewer than 20 weighted events has
   no slot, it takes slot 8 in 1 of 5 sessions (by session hash). If an
   arm has not been shown in the last 19 sessions, it takes slot 8.
5. `p_shown` per question is estimated with 200 extra draws of the same
   posterior, so replay can weight by it.

Thompson sampling is chosen over epsilon-greedy because it explores in
proportion to doubt and needs no rate to tune. A model with context
features beyond kind and role (dataset size, user role) waits until
real logs exist; with a few sessions a day it would not learn.

## Offline replay

`jobs/src/ceap_jobs/rank/replay.py` reads `question_events`, replays a
policy with inverse propensity weights clipped at 10, and writes a
milestone 23 scorecard (acted-on share, 95% bootstrap interval, 1,000
resamples). `simulate.py` builds seeded sessions from a click model
with fixed rewards per arm and a position discount of 1/log2(1+rank),
for tests and for the first scorecard.

## Ask lists

An ask list is a milestone 33 question whose action is `ask` with a
subject column of people, for example Olist customers who own products
with no review.

1. The eligible people are the question's SQL result at the pinned
   versions, minus opt-outs.
2. The milestone 8 holdout is drawn first, by the program's hash of the
   subject, at the program's holdout share.
3. The rest are scored by the ask program's champion, using the
   milestone 25 shared feature code. With no champion, the rule order
   is used and the card says "ordered by rule, no model yet".
4. Of the daily ask budget, 20% goes to people drawn at random from
   the scored pool (arm `random`), 80% to the top scores (arm
   `ranked`). Each action records its arm and score.
5. The readout adds `ranked`, `random` and `holdout`, with answers per
   1,000 asks and lifts with bootstrap intervals, as in milestone 23.

The list becomes a draft `review-request` style program; a person still
approves the first live run.

## Gate D sizes

- Ranking: with a base acted-on share near 12% and a lift of 5 points
  to detect, at 5% two-sided error and 80% power, the two-proportion
  formula gives about 780 sessions per arm, so the gate asks for 800 and
  14 days to cover weekday swings.
- Ask list: with answer rates near 10% (random) and 18% (ranked), the
  same formula gives about 290 asks per arm; the gate asks for 500
  because answers arrive late and some never close.

These base rates are guesses; the gate uses the measured interval, not
the guesses.

## What needs real users

- The ranking gate needs many people using one account. A dev stage
  with one person makes a few sessions a day and will not reach 800
  sessions per arm. Dev proves the plumbing and the replay on the
  simulated click model only.
- The ask-list gate can be checked on the Olist replay, but replayed
  answers are real reviews that the propensity model may have learned
  from. That result shows that the model orders people well on held-out
  rows; it does not show that a real ask is answered. A real channel
  and real people are needed for that.

## API, MCP and GUI

- `POST /datasets/{id}/questions/events`; `GET /ranking` and
  `PUT /ranking` (approvers: turn learning off, reset arms).
- MCP `list_questions` returns `session_id` and `policy`; read tool
  `explain_ranking` returns the arms, their means and event counts.
- Questions card: a small "why this order" line (learned, score, or
  explore) and a dismiss button. Ask list: the arms and "ordered by
  model `<name>` version `<n>`" or the rule fallback line.
