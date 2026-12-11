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
