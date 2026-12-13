# Design Document: One side effect per action

## Overview

The executor already stores one result per `actionId`. This milestone
moves the guarantee to the edge where the side effect happens: the app.
The executor derives one key per action call and sends it on every retry;
the appkit records the key before it calls the outside service.

## Architecture

```mermaid
flowchart LR
  EX[executor] -->|Idempotency-Key, signed body| APP[app Lambda]
  EX --> RL[(token bucket<br/>state table)]
  APP --> KEYS[(app keys table<br/>TTL 24 h)]
  APP --> OUT[Slack / GitHub]
```

## Components and Interfaces

### Key

`ceap:<actionId>:<n>`, where `n` grows only when a person re-sends an
action on purpose; automatic retries keep `n`.

### Appkit flow

```text
1. conditional put {key, status: in_progress, expiresAt}   -> exists? go 4
2. call the outside service
3. put {key, status: done, result}                          -> return result
4. read item: done -> return stored result; in_progress -> 409 in_progress
```

Over Lambda, "409" is the reply body `{"status": "in_progress"}`; an HTTPS
app answers status 409. Both are retried by the executor with backoff. A
transient failure in step 2 (Slack or GitHub 429/5xx, network error) deletes
the `in_progress` item so the retry may act; a non-transient failure is stored
as the key's result like a success. The keys table is created for every
Lambda app stack, connectors included, so the stack shape stays one shape.

A crash between 2 and 3 leaves `in_progress`; after 5 minutes the item is
stale and the next retry may act once more. That window is the one place
a duplicate can still happen, and the readout names it.

### Rate limit

One item per bucket in the state table:
`pk = RATE#<stage>`, `sk = <appId>#<channel>`, fields `tokens`,
`updatedAt`. Taking a token reads the bucket, refills it at `perSecond`
up to `max(burst, 1)` tokens, and writes it back with a put that holds only
if `updatedAt` is still the value it read; a lost race reads again (at most
5 tries). When empty, the executor waits `1 / perSecond` seconds and tries
again, so the action is delayed, never failed, and the action item gets
`rateLimited = true`. The executor reads each channel's `rateLimit` from the
app catalog it embeds; `slack-ask` declares 1 per second, burst 1.

### Over the rate limit

`GET /runs/{id}` adds `counts.overRateLimit` (actions of the run with
`rateLimited = true`), and the run page shows "Over the rate limit: N waited
for their turn on the channel. None were dropped." when N is above 0.
`GET /programs/{id}/readout` adds `overRateLimit`, the sum over the live runs
whose run day falls in the readout window (the latest 100 runs).

## Data Models

| Item | Table | Key | Fields |
|---|---|---|---|
| Seen key | `ceap-<stage>-app-<id>-keys` | `key` | status, result, expiresAt (TTL) |
| Token bucket | state table | `RATE#<stage>`, `<appId>#<channel>` | tokens, updatedAt |

## Correctness Properties

1. For any sequence of retries, timeouts and concurrent calls with one
   key, the outside service is called at most once while the key item is
   not stale. (Requirements 2.2, 2.3, 4.1)
2. For any burst, calls per second never exceed `perSecond + max(burst, 1)`.
   (Requirement 3.2)

## Error Handling

| Condition | Behaviour |
|---|---|
| Key seen, done | 200 with the stored result |
| Key seen, in progress | 409 `in_progress`, executor retries with backoff |
| Bucket empty | action delayed, counted as over the rate limit |
| Keys table unavailable | 503, executor retries; the app never acts without a key record |
| Result cannot be stored after acting | the reply still goes back; the key stays `in_progress` until it is stale |

## Testing Strategy

- Go unit and `rapid` property tests for the appkit flow and the bucket.
- CDK assertions: the keys table has TTL and only the app role can use it.
- Dev smoke against a fake outside endpoint.
