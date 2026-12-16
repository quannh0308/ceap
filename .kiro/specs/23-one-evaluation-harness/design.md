# Design Document: One evaluation harness

## Overview

One registry, one scoring job and one promotion rule for three kinds of
candidates. The XGBoost path from milestone 10 is refactored to register
its versions here.

## Architecture

```mermaid
flowchart LR
  SET[evaluation set job] --> ES[(eval sets<br/>Iceberg, frozen)]
  CAND[candidate: model / prompt / fill method] --> SCORE[scoring job]
  ES --> SCORE --> SC[(scorecards)]
  SC --> GATE{beats champion offline?}
  GATE -->|yes| ARM[challenger arm in runs]
  ARM --> RO[readout: champion, challenger, holdout]
  RO --> PROMO{beats champion live?}
  PROMO -->|yes| CH[champion pointer]
```

## Components and Interfaces

### Candidate record

```json
{
  "program": "catalog-fill",
  "kind": "fill_method",
  "id": "app:rag-enrich/grounded@prompt-3",
  "status": "offline_passed",
  "scorecard": {"accuracy": 0.91, "ci95": [0.88, 0.93], "costPerAction": 0.0004, "p95Ms": 820},
  "evalSet": "catalog-fill/2027-01-15/v1"
}
```

### Scoring job

A Glue Python job (or a Step Functions map over Lambda for app methods)
runs the candidate on every row of the set, writes one row per record to
`ceap.eval_results`, then computes the scorecard with a bootstrap of 1,000
draws.

### Challenger arm

The arbiter assigns a treated gap to champion or challenger by a stable
hash of the subject and the program, so a subject stays in one arm. The
holdout share is applied first and is not touched.

## Data Models

| Item | Where | Key | Fields |
|---|---|---|---|
| Evaluation set | Iceberg `ceap.eval_sets` | program, set id | rows, truth, frozenAt |
| Eval result | Iceberg `ceap.eval_results` | set id, candidate, subject | prediction, correct, cost, ms |
| Candidate | state table `CANDIDATE#<program>` | `<kind>#<id>` | status, scorecard, liveArm |
| Champion | state table `CANDIDATE#<program>` | `CHAMPION#<kind>` | candidate id, promotedAt |

## Correctness Properties

1. For any candidate, no evaluation row was in its training data.
   (Requirement 1.2)
2. For any assignment, the holdout share stays within 1 point of target
   with a challenger arm present. (Requirement 3.1)
3. A frozen evaluation set gives the same scorecard on re-run for a
   deterministic candidate. (Requirement 1.1)

## Error Handling

| Condition | Behaviour |
|---|---|
| Too few rows for a set | no set; the Candidates tab says how many are needed |
| Candidate fails on some rows | rows count as wrong; the failure rate shows on the scorecard |

## Testing Strategy

- Python tests for sets, bootstrap and scorecards; Go tests for arm
  assignment and the promotion rule; property tests for the three
  properties.
- Dev: score exact-match fill and grounded Enrich on one set; that is
  Gate C.

## As built (differences from the design above)

- **Sets come from the masked check.** A practice run already hides
  values and fills them (up to 1,000 rows for exact match, 200 for
  grounded Enrich). The arbiter now turns each of those checks into a
  candidate scorecard when it stores the preview. The set id is
  `<program>/<runDay>/<field>`; its selection is seeded by program, field
  and day, so a re-run of the day scores the same rows. The set is frozen
  as a `SET#<id>` item in the state table under `CANDIDATE#<program>`
  (written once, with `attribute_not_exists`), not as Iceberg tables
  `ceap.eval_sets` and `ceap.eval_results`. The set item keeps the row
  count and the truth source; per-row results are not stored yet.
- **Training overlap.** Fill methods never see the hidden value: exact
  match drops the hidden row from the counts and grounded Enrich excludes
  the subject's own passage. Models keep the time split of milestone 10.
- **Scoring in Go, not a Glue job.** `internal/act/candidate` scores counts
  with a seeded bootstrap of 1,000 draws. A row the method did not fill
  counts as wrong (`failed` and `coverage` on the scorecard). Cost per
  action is the method's per-call cost; p95 latency is in the scorecard
  type but is not measured by the masked checks yet, so it stays empty.
- **Champion.** The first fill method in the spec with at least 20 rows
  becomes the `fill_method` champion. Every other method passes offline
  only when its lower bound is above the champion's upper bound and its
  cost per correct fill (`costPerCorrect` on the scorecard: total cost
  over correct fills) times the run's eligible gaps fits within the
  program's `api_spend_usd_per_day`. A method that costs nothing always
  fits; a method that costs money and fills nothing right fails.
- **Models.** The training workflow writes `model#<name>@<version>` with
  status `champion` or `rejected`, its lift and AUC, and on promotion the
  `CHAMPION#model` pointer. Training has no bootstrap interval yet.
- **Challenger arm.** In a live run the arbiter reads the candidate
  board. When a fill method other than the champion has status
  `offline_passed` or `live`, the holdout is split off first, then
  `chooser.SplitChallenger` gives a stable 20% of treated subjects to the
  challenger. Champion gaps are chosen with the spec minus the
  challenger's action; challenger gaps with the spec minus the champion's
  action, so each arm runs one fill method. The champion arm keeps the arm
  value `treated`, so earlier readouts and the lift stay as they were; the
  challenger arm is `challenger` on the proposal, the action item and the
  action record. The holdout share counts both treated arms.
- **Live rule.** `GET /programs/{id}/readout` returns `arms.challenger`
  when the window has challenger outcomes, and then applies
  `candidate.ApplyLive`: below 100 outcomes per arm the challenger is
  `live`; above it, a lift interval above the champion's promotes it (the
  old champion becomes `rejected`), otherwise it is `rejected`. The
  verdict is in the readout's `live` field. A `live` or `rejected`
  status survives later masked-check rescoring. The readout applies the
  rule because outcomes only become final there; no run completion
  handler sees them.
- **API.** `GET /programs/{id}/candidates` and
  `GET /programs/{id}/candidate?candidate=<id>` (a query parameter,
  because ids such as `enrich:app:rag-enrich/grounded` hold slashes).
- **Live result on dev (2026-12-13).** A practice run of `catalog-fill`
  on `online_retail` (run `01M9RCJ8SHZ572VKWH59G2KB5V`) froze the set
  `catalog-fill/2026-12-13/description` with 1,000 hidden values and
  scored `auto_fill:lookup_same_key` at 30.0% exact match (95% interval
  27.2% to 32.7%, coverage 30%, $0 per action), which made it the
  `fill_method` champion. Grounded Enrich was not scored then, because
  milestone 22 was fixing its retrieval.
- **Gate C on dev (2026-12-13).** The grounded smoke installed
  `rag-enrich` fresh, indexed 400 catalog texts ($0.0002 of embeddings)
  and ran a practice run of `catalog-fill-grounded`. On that run's set
  exact match scored 29.4% (interval 26.6% to 32.3%) on 1,000 hidden values and became the
  champion. Grounded Enrich filled 20 of 20 hidden descriptions right
  (SmallSample: the bootstrap interval of an all-correct sample is
  100% to 100%, the Wilson 95% lower bound is 83.9%), at $0.0002 per
  fill and $0.00044 spent on Bedrock, and was stored as
  `offline_passed` under the old rule. That rule also asked for the same
  or lower cost per fill, which a $0 champion makes impossible, so the
  owner changed it to the interval and daily spend rule above.
- **Gate C on dev (2026-12-14), new rule.** The grounded masked check now
  hides 200 values (`enrich.MaskedSample`). The grounded smoke ran a
  practice run of `smoke-grounded-202612141023` (run
  `01M9T1B1T11T89ES2P3GCG8S77`) on `online_retail`. Grounded Enrich
  filled 195 of 200 right: 97.5%, 95% interval 95.0% to 99.5%, coverage
  100%. Exact match scored 28.0% (interval 25.1% to 30.9%) on 1,000
  hidden values. Cost per fill is $0.0002 and cost per correct fill
  $0.00021; at the run's 57 eligible gaps that is $0.0117 a day against
  the $2.00 cap. The run spent $0.00444 on Bedrock and $0.0002 on
  embeddings. The stored reason: "exact_match lower bound 0.950 is above
  the champion's upper bound 0.309, and $0.00021 per correct fill x 57
  fills a day = $0.0117 a day against a cap of $2.00". Gate C is met;
  doc 04 records it.
- **Challenger arm on dev (2026-12-13).** The smoke
  `TestChallengerArmInALiveRun` seeds a catalog-fill program's board with
  `ask:` as an offline-passed challenger and runs it live on
  `online_retail` (57 gaps). The readout showed champion 10 of 35,
  challenger 0 of 14 and holdout 0 of 8 (holdout share 14.0% against a
  10% target, from 57 subjects), and the live check said `running`,
  needs 100 outcomes per arm. Firehose can land the action records after
  the first outcomes run, so the smoke reruns the outcomes job until the
  challenger arm shows.
