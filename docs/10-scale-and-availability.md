# CEAP: scale, availability and high load

**Status:** draft for review, 2026-12-11. Read doc 02, high-level design,
first.

**Summary:** CEAP is serverless and scales to zero, so it is cheap when
idle and every managed part already spans several Availability Zones. Its
limits under high load are a few fixed settings in our own code, not the
services: one executor call per action kind per run (240 s), an API
throttle of 50 requests per second, 2 Glue workers, and outside channels
such as email and Slack. This doc states the targets, today's limits, how
CEAP behaves when load or a dependency goes wrong, and the plan to prove
it (milestone 26, plus milestones 19-21 in doc 09).

## 1. Targets

| What | Target | Today |
|---|---|---|
| API availability | 99.9% monthly for reads and writes | not measured; no SLO alarms yet |
| API latency | p95 under 300 ms for reads | not measured |
| Run size | 10 million rows and 1 million gaps per run | 1,067,371 rows and 2,451 gaps measured (catalog-fill-full, 2026-12-10) |
| Actions per run | 100,000 per action kind | about 1,000 measured; one executor call per kind caps it lower (section 2) |
| Programs per stage | 100 active, each with a daily run | 5 on dev |
| Data loss | none for confirmed data (RPO 0 in one Region) | DynamoDB point-in-time recovery on; artifacts bucket versioned |
| Recovery in one Region | under 1 hour (RTO) for any single-service fault | not tested |

Targets are design goals for a single-tenant stage. Numbers marked
"measured" come from the dev stage; everything else is a goal to prove.

## 2. Where it breaks first

Ordered by which limit a growing customer hits first.

| Limit | Where it is set | Why it matters | Fix |
|---|---|---|---|
| Executor: one Lambda call per action kind per run, 235 s | `infra/lib/run-workflow.ts` (`EXECUTE_TIMEOUT_SECONDS`) | a run with tens of thousands of asks does not finish in one call | Step Functions distributed map over action batches of 500 (milestone 26) |
| Email sends | SES sandbox, the default for a new account: 200 per day, 1 per second | asks by email stop early | production access and a sending rate limit per channel (milestone 19) |
| Outside APIs (Slack, GitHub, Bedrock) | their quotas | 429s and bans | token buckets per channel (milestone 19) |
| API throttle | 50 rps, burst 100 (MCP 10 rps, burst 20) | many agents or GUI users at once | raise per stage in config; per-caller usage plans |
| Glue workers | 2 G.1X workers (`GLUE_WORKERS`) | a 10 million row run takes longer | workers from the dataset size, with a cap per stage |
| Connector runs, off the API path since milestone 20 | a 10-minute app call on the worker Lambda, 2 reserved slots; the 1,067,371-row file reached READY 6 min 17 s after the run started on dev (10 s to fetch and upload) | a source that takes longer than 10 minutes to fetch, or more than 2 runs at once wait in the queue | a connector that uploads in parts, or a Step Functions run per connector run |
| Athena | concurrent query quota per account | many readouts at once wait | readouts cached per window; 503 with Retry-After already in the API |
| Lambda concurrency | account quota, shared by all functions | one busy function can starve others | reserved concurrency for the API and the worker |

## 3. How CEAP behaves under high load

- **Buffer, don't drop.** Work that can wait goes through a queue (runs,
  connector runs, agent tasks). A full queue means a delay, not a loss.
- **Budgets are the first brake.** Each program's daily caps hold even
  when a run finds a million gaps; extra gaps are counted as "over
  today's budget" and wait for the next day.
- **Back pressure at the edge.** API throttles answer 429 with
  Retry-After; the CLI and MCP client retry with jitter.
- **Fair share between programs.** A run's actions are batched, and the
  arbiter caps one program's share of a channel per hour, so one large
  program can't use up a shared Slack or email limit.
- **Idempotent retries everywhere.** Every action, connector run and app
  call has one key (milestones 16 and 19), so a retry storm repeats
  nothing.

## 4. Availability and failure modes

Every managed service CEAP uses (Lambda, API Gateway, Step Functions,
DynamoDB, S3, SQS, EventBridge) runs across several Availability Zones in
one Region, so a zone failure needs no action from us. The table covers
the failures that remain.

| Failure | What the customer sees | Behaviour |
|---|---|---|
| Bedrock unavailable or throttled | schema proposals and grounded fills wait | Enrich falls through to Ask; schema confirm can be done by hand |
| An app or outside service down | asks through that channel are late | retries with backoff, then the dead-letter queue and an attention item |
| Athena or Glue slow | results show later | readout answers 503 with Retry-After; the GUI says "Results are being calculated" |
| A bad deploy | errors rise | CloudFormation rollback; one stage per deploy; dev before any other stage |
| Data deleted by mistake | lost rows or state | DynamoDB point-in-time recovery (35 days); S3 Tables snapshots; versioned artifacts bucket |
| Region outage | CEAP is down | out of scope for a single stage; section 5 gives the plan if needed |

**Degrade, don't fail.** A missing dependency turns one feature off, not
CEAP: the GUI shows the cause on the page that needs it, and the Home page
lists it as an attention item.

## 5. Beyond one Region (not planned)

If a customer needs a recovery time under an hour after a Region outage:
DynamoDB global tables for the state table, S3 replication for the lake
and artifacts, the CDK app deployed to a second Region in standby, and a
Route 53 health check in front of CloudFront and the API. Cost roughly
doubles the fixed part. No milestone builds this until a user asks for it.

## 6. How we prove it

Milestone 26, "Proven under load" (`.kiro/specs/26-proven-under-load/`):

- a synthetic data generator for 10 million rows and 1 million gaps;
- the distributed map executor in action batches;
- load tests of the API (k6) and of a full run, with results in this doc;
- SLO alarms for availability and latency, and a dashboard (milestone 21);
- game days: Bedrock denied, an app down, Athena slowed, a DynamoDB
  restore to a point in time, each with the expected behaviour above.
