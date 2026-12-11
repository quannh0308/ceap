# Requirements Document

## Introduction

After this milestone, a retried app call never repeats its side effect,
and no channel sends faster than its limit. Today the executor stores one
result per action, but `slack-ask` can post twice when a call times out
and is retried. Out of scope: moving long calls off the API path
(milestone 20) and tracing (milestone 21).

## Glossary

- **Idempotency key:** `ceap:<actionId>:<attempt-group>`, the same for
  every retry of one action call.
- **Retry window:** 24 hours; a key seen inside it returns the first
  result instead of acting again.
- **Rate limit:** a token bucket per stage, app and channel, for example 1
  Slack message per second per channel.

## Requirements

### Requirement 1: Every app call carries a key

**User Story:** As an operator, I want every retry of an action to be
recognised, so that a customer is never asked twice by mistake.

#### Acceptance Criteria

1. THE executor SHALL send the header `Idempotency-Key` and the field
   `idempotencyKey` on every app call, the same value on every retry.
2. THE app contract in `docs/08-app-store.md` SHALL require apps to return
   the first result for a key seen in the retry window.

### Requirement 2: First-party apps keep their keys

**User Story:** As an operator, I want the first-party apps to be safe on
retry without extra setup.

#### Acceptance Criteria

1. THE appkit SHALL keep seen keys and their results in a per-app
   DynamoDB table `ceap-<stage>-app-<id>-keys` with a 24-hour TTL, created
   by the app stack.
2. WHEN a key is seen again, THE appkit SHALL return the stored result and
   SHALL NOT call the outside service.
3. WHEN two calls with one key arrive at the same time, THE appkit SHALL
   let one act and SHALL answer the other with 409 `in_progress`, which
   the executor retries.
4. `slack-ask` SHALL use the key; `github-route` SHALL keep its label and
   also use the key.

### Requirement 3: Channel rate limits

**User Story:** As an operator, I want CEAP to stay under each channel's
limit, so that the outside service does not block us.

#### Acceptance Criteria

1. A manifest channel MAY declare `rateLimit: {perSecond, burst}`.
2. THE executor SHALL take a token before each call and SHALL delay the
   action, not fail it, when the bucket is empty.
3. THE run readout SHALL count delayed actions under "Over the rate limit".

### Requirement 4: Proof

#### Acceptance Criteria

1. A property test SHALL show that for any interleaving of retries and
   timeouts, the fake outside service sees at most one call per action.
2. THE dev smoke SHALL call `slack-ask` twice with one key against a fake
   Slack endpoint and see one message.
