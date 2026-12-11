# Requirements Document

## Introduction

After this milestone, an operations agent looks at every attention item
(failed run, disabled connection, stuck install, stalled connector,
readout drop), finds the likely cause with CEAP's read tools, and files a
proposal: a plain explanation and one suggested change. A person, or an
approval token, decides. The agent never changes anything itself. Out of
scope: agents that act without approval.

## Glossary

- **Proposal:** the agent's output for one attention item: findings,
  evidence links, a suggested change (a program edit, a rerun, a config
  change) and a confidence.
- **Agent budget:** the daily cap on model calls, tool calls and cost.

## Requirements

### Requirement 1: Triage every attention item

**User Story:** As an operator, I want each problem explained before I
look at it, so that I fix it in minutes.

#### Acceptance Criteria

1. WHEN an attention item appears, THE System SHALL start one agent task
   for it within 5 minutes, at most one task per item.
2. THE agent SHALL use only CEAP MCP read tools plus `propose_change`;
   it SHALL NOT hold tokens for `start_run`, `approve_run` or any write
   route.
3. THE agent SHALL stop after 20 tool calls or 2 minutes and file what it
   found.

### Requirement 2: Proposals people can act on

#### Acceptance Criteria

1. A proposal SHALL say what happened, why (with links to the run, trace
   and logs), and one suggested change with its expected effect.
2. THE Home page SHALL show the proposal under its attention item with
   Accept and Dismiss.
3. Accept SHALL open the change for review (for example the program diff)
   and apply it only through the normal routes, with the person as actor.
4. EVERY proposal and decision SHALL be in the audit log.

### Requirement 3: Safety and cost

#### Acceptance Criteria

1. THE agent SHALL have a daily budget per stage; when it is used up,
   items wait for a person and the Home page says so.
2. Tool results SHALL be passed to the model as data with a fixed wrapper,
   and record content SHALL never be followed as instructions.
3. THE agent SHALL be off by default and turned on per stage in Settings.

### Requirement 4: Measured, not trusted

#### Acceptance Criteria

1. THE repo SHALL hold an evaluation set of at least 15 past or seeded
   incidents with the expected cause; CI SHALL run the agent against
   recorded tool replies and report the hit rate.
2. THE Settings page SHALL show the agent's accept rate over 30 days.
