# Design Document: The App Store page

## Overview

Two GUI pages and a config form sit on the milestone 14-16 routes. Enable
per program is one new DynamoDB item and two routes. The draft path and
program validation start to require an enabled app. Two MCP read tools map
to the existing read routes.

## Architecture

```mermaid
flowchart LR
  USER[browser] --> PAGES[web /apps /apps/:id]
  PAGES --> API[HTTP API /apps /programs/id/apps]
  AGENT[AI agent] --> MCP[list_apps explain_app]
  MCP --> API
  API --> REG[(INSTALL# ENABLE#)]
  API --> SM[(secrets ceap/stage/app/id/)]
  API --> AUD[(audit log)]
```

## Components and Interfaces

### New REST routes

```text
PUT    /apps/{id}/config                 -> 204
PUT    /programs/{id}/apps/{appId}       -> 204 | 400 | 403
DELETE /programs/{id}/apps/{appId}       -> 204 | 404
```

`PUT /apps/{id}/config` takes `{ "values": { "default_channel": "#ops" },
"secrets": { "bot_token": "..." } }` and never returns secret values.

### `web/`

| Path | Main calls |
|---|---|
| `/apps` | `GET /apps` |
| `/apps/:id` | `GET /apps/{id}`, `POST /apps/{id}/install`, `PUT /apps/{id}/config`, `DELETE /apps/{id}/install` |
| `/programs/:id` (extended) | `PUT` and `DELETE /programs/{id}/apps/{appId}` |

### `internal/mcp`

`list_apps` and `explain_app` are generated read tools, like the milestone 9
tools.

## Data Models

| Item | pk | sk | Fields |
|---|---|---|---|
| App enable | `PROGRAM#<id>` | `APP#<appId>` | enabledBy, enabledAt |
| Audit entry | `AUDIT#<stage>` | `AT#<time>#<id>` | actor, action, target |

## Correctness Properties

1. For any uninstall, no program keeps an enable item for that app.
   (Requirements 2.3)
2. For any response, no secret config value appears. (Requirements 2.2)

## Error Handling

| Condition | Behaviour | Status |
|---|---|---|
| Enable an app that is not installed | no change | 400 `app_not_installed` |
| Program uses an app that is not enabled | program rejected | 400 with path |
| Caller not an approver | no change | 403 |

## Testing Strategy

- **Web unit:** each page and form with `msw`, including the permissions
  confirm step and write-only secrets.
- **Go unit:** enable routes, config route, audit writes, both MCP tools.
- **End to end:** demo mode Playwright walk of the App Store, and the dev
  smoke install, enable and uninstall.
