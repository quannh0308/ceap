# Design Document: An operations agent

## Overview

A Lambda runs a tool-use loop with the Bedrock Converse API. Its tools are
CEAP's own MCP read tools, called in process through the same handlers,
plus one write tool, `propose_change`, that only stores a proposal.

## Architecture

```mermaid
flowchart LR
  BUS[EventBridge: attention item] --> Q[(agent queue)]
  Q --> AG[agent Lambda]
  AG <-->|Converse, tool use| BR[Bedrock text model]
  AG --> TOOLS[read tools: runs, readout, dataset, app, logs summary]
  AG --> PROP[propose_change]
  PROP --> ST[(proposals, audit)]
  ST --> HOME[Home page: Accept / Dismiss]
```

## Components and Interfaces

### Attention events

Emitted on the bus: `RunFailed`, `ConnectionDisabled`, `InstallFailed`,
`ConnectorStalled`, `ReadoutDropped`. Each has an item id, so the agent
queue deduplicates by item.

### Tool set

| Tool | Source |
|---|---|
| `get_run`, `list_runs`, `get_readout` | existing API handlers |
| `explain_dataset`, `explain_app` | existing MCP tools |
| `search_logs` | CloudWatch Logs Insights over the stage's log groups, last 24 h, 50 lines max |
| `get_trace` | X-Ray summary for a trace id (milestone 21) |
| `propose_change` | writes a proposal item; no other effect |

### Prompt shape

A fixed system text (role, tools, the rule that tool output is data, the
budget), the event, then the loop. Every tool result is wrapped as
`<tool_result untrusted="true">...</tool_result>`.

## Data Models

| Item | pk | sk | Fields |
|---|---|---|---|
| Proposal | `PROPOSAL#<stage>` | `<itemId>` | findings, evidence, change, confidence, status, decidedBy |
| Agent budget | `AGENTBUDGET#<stage>` | `<day>` | modelCalls, toolCalls, cost |

## Correctness Properties

1. For any agent run, no write route other than `propose_change` is
   called. (Requirement 1.2)
2. For any day, agent cost never exceeds the budget. (Requirement 3.1)
3. One attention item gives at most one open proposal. (Requirement 1.1)

## Error Handling

| Condition | Behaviour |
|---|---|
| Budget used up | item waits; Home says "The agent is paused for today" |
| Loop limit reached | proposal with what was found and confidence low |
| Model error | retry twice, then a proposal "could not analyse" |

## Testing Strategy

- Go unit tests with a fake model that replays recorded turns.
- The incident evaluation set in CI with recorded tool replies.
- Dev: seed a failing run and check the proposal on Home.

## As built

What the build does where it differs from the design above:

- **Attention events.** `RunFailed` comes from the Step Functions
  execution status event of `ceap-<stage>-run` (FAILED, TIMED_OUT,
  ABORTED) on the default bus, so no new publisher was needed. A rule on
  bus `ceap-<stage>` also sends `ConnectionDisabled`, `InstallFailed`,
  `ConnectorStalled` and `ReadoutDropped` to the agent queue, and the agent
  reads them, but no code publishes these four yet.
- **Queue and dedupe.** `ceap-<stage>-agent` is a standard SQS queue with a
  dead-letter queue (two receives), batch size 1, at most 2 in flight. The
  agent claims an item with a conditional put on `PROPOSAL#<stage>` /
  `<itemId>`, so one item gives one proposal even when a message arrives
  twice. The item id matches the Home attention key (`run-<runId>`,
  `conn-<programId>`, `app-<appId>`).
- **Agent Lambda.** `ceap-<stage>-agent` runs the MCP binary with
  `CEAP_ROLE=agent`. Its API handler has no run starter, event publisher,
  drafter or token store, and its role can write only items whose key
  starts with `PROPOSAL#<stage>`, `AGENTBUDGET#<stage>` or `AUDIT#<stage>`.
  It has no `states:StartExecution`, `events:PutEvents` or secret reads.
- **Tools.** `get_run` and `list_runs` (new, in process), plus the MCP read
  tools `explain_dataset`, `explain_action`, `explain_app`, `get_readout`,
  `list_findings`, `list_gaps` and `list_apps`. `search_logs` and
  `get_trace` are not built.
- **Budget.** A cost cap of $0.25 a day per stage (`AGENT_BUDGET_USD`).
  Before each model call the agent reserves a worst-case cost with a
  conditional update on `AGENTBUDGET#<stage>` / `<day>`, and settles the
  real cost from the token usage after the call. A used-up budget files a
  `paused` proposal, and Home says "The agent is paused for today". Tool
  calls are counted on the proposal, not on the budget item.
- **Settings.** `AGENT#<stage>` / `SETTINGS` holds the on switch, off by
  default. `PUT /agent` needs the `approvers` group. `GET /agent` gives
  today's spend and the accept rate over 30 days. Settings has an
  "Operations agent" tab.
- **Decisions.** `POST /proposals/{itemId}/decision` accepts or dismisses
  an open proposal and writes an audit entry; the agent's own proposal is
  audited as actor `agent`. Accept opens the attention item's page, where
  the person makes the change through the normal routes. There is no
  program diff view and no decision by approval token yet.
- **Evaluation set.** `services/internal/platform/agent/testdata/incidents.json`
  holds 16 seeded incidents with the expected cause. The model turns were
  recorded from one live run on Amazon Nova Lite (13 of 16 right, $0.0058).
  CI replays the recorded turns against the recorded tool replies, checks
  the replay gives the recorded cause, and prints the hit rate
  (`make test-go`). Re-record with
  `go test -tags eval -run TestLiveIncidents -update ./internal/agent/`.
